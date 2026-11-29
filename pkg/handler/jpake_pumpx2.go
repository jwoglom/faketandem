//go:build !tinygo

package handler

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/jwoglom/faketandem/pkg/log"

	"github.com/jwoglom/faketandem/pkg/jpake"
	"github.com/jwoglom/faketandem/pkg/pumpx2"
)

// PumpX2JPAKEAuthenticator uses pumpX2's actual server-side JPAKE implementation
type PumpX2JPAKEAuthenticator struct {
	pairingCode   string
	bridge        *pumpx2.Bridge
	pumpX2Path    string
	pumpX2Mode    string
	gradleCmd     string
	javaCmd       string
	pumpX2JarPath string

	// JPAKE state
	round int
	// failed, once set, makes every later round fail immediately with the
	// same cause instead of talking to a subprocess that is gone (or, worse,
	// silently starting a second one part-way through a handshake the client
	// is already half-way through with the first).
	failed error
	server *jpakeServerProcess
	// serverNonce is jpake-server's round 3 nonce, which with the derived
	// secret makes the session's signing key.
	serverNonce []byte

	// longTermSecret is the JPAKE derivedSecret, hex-decoded: what a later
	// quick-pair reconnect resumes from, and with serverNonce what this
	// session's messages are signed with.
	longTermSecret []byte

	// Response cache for each round
	round1aResponse map[string]interface{}
	round1bResponse map[string]interface{}
	round2Response  map[string]interface{}
	round3Response  map[string]interface{}
	round4Response  map[string]interface{}

	mutex sync.Mutex
}

// NewPumpX2JPAKEAuthenticator creates a new pumpX2-based JPAKE authenticator
func NewPumpX2JPAKEAuthenticator(pairingCode string, bridge *pumpx2.Bridge, pumpX2Path, pumpX2Mode, gradleCmd, javaCmd, pumpX2JarPath string) *PumpX2JPAKEAuthenticator {
	return &PumpX2JPAKEAuthenticator{
		pairingCode:   pairingCode,
		bridge:        bridge,
		pumpX2Path:    pumpX2Path,
		pumpX2Mode:    pumpX2Mode,
		gradleCmd:     gradleCmd,
		javaCmd:       javaCmd,
		pumpX2JarPath: pumpX2JarPath,
		round:         0,
	}
}

// Prepare starts Java and generates the initial ephemeral values before the
// phone sends round 1a. The prepared authenticator is used for one handshake.
func (j *PumpX2JPAKEAuthenticator) Prepare() error {
	j.mutex.Lock()
	defer j.mutex.Unlock()
	if j.failed != nil {
		return j.failed
	}
	if j.server != nil {
		return nil
	}
	if err := j.startJPAKEServerProcess(); err != nil {
		j.abortLocked(err)
		return err
	}
	if err := j.readServerRound1aResponse(); err != nil {
		j.abortLocked(err)
		return err
	}
	return nil
}

// responseParamNames maps each real JPAKE response message name to its
// constructor's parameter names, in order. jpake-server's own JSON output
// (e.g. the line after "JPAKE_1A: ") already ran these through cliparser's
// "encode" command for its own bookkeeping, so its "messageParams" array is
// positional in this same constructor-argument order (see cliparser's
// Main.encode/Main.encode(byte,Message,Object[])).
var responseParamNames = map[string][]string{
	"Jpake1aResponse":               {"appInstanceId", "centralChallengeHash"},
	"Jpake1bResponse":               {"appInstanceId", "centralChallengeHash"},
	"Jpake2Response":                {"appInstanceId", "centralChallengeHash"},
	"Jpake3SessionKeyResponse":      {"appInstanceId", "nonce", "reserved"},
	"Jpake4KeyConfirmationResponse": {"appInstanceId", "nonce", "reserved", "hashDigest"},
}

// convertServerResponseToParams converts one of jpake-server's own response
// envelopes (the full JSON dumped after "JPAKE_1A:"/"JPAKE_1B:"/etc, shaped for
// its own display/debugging with keys like messageName/txId/messageParams/
// packets/characteristic) into the flat {fieldName: value} shape that
// bridge.EncodeMessage needs to build the response message fresh with the
// real request's txID. Without this, the 6-key envelope was passed through
// wholesale and cliparser's "encode" (which picks a constructor purely by
// matching parameter count) failed to find a match.
func convertServerResponseToParams(envelope map[string]interface{}) (map[string]interface{}, error) {
	messageName, _ := envelope["messageName"].(string)
	fieldNames, ok := responseParamNames[messageName]
	if !ok {
		return nil, fmt.Errorf("unknown response message name for param extraction: %s", messageName)
	}

	rawParams, ok := envelope["messageParams"].([]interface{})
	if !ok {
		return nil, fmt.Errorf("response envelope for %s missing messageParams array", messageName)
	}
	if len(rawParams) != len(fieldNames) {
		return nil, fmt.Errorf("response envelope for %s has %d messageParams, expected %d", messageName, len(rawParams), len(fieldNames))
	}

	params := make(map[string]interface{}, len(fieldNames))
	for i, name := range fieldNames {
		params[name] = convertServerResponseValue(rawParams[i])
	}
	return params, nil
}

// convertServerResponseValue converts a single messageParams entry from
// jpake-server's JSON output into the shape cliparser's "encode" command
// expects for a byte[] constructor parameter: a hex string. org.json
// serializes a Java byte[] as a JSON array of signed byte values (e.g.
// [65,4,-116,...]); non-array values (e.g. the int appInstanceId) pass
// through unchanged.
func convertServerResponseValue(value interface{}) interface{} {
	arr, ok := value.([]interface{})
	if !ok {
		return value
	}
	b := make([]byte, len(arr))
	for i, v := range arr {
		if f, ok := v.(float64); ok {
			b[i] = byte(int64(f))
		}
	}
	return hex.EncodeToString(b)
}

// ProcessRound processes a JPAKE round using pumpX2's server-side implementation.
//
// Any failure ends the handshake here and now: the subprocess is torn down and
// this authenticator is poisoned, so the caller gets an error on this round
// (and on any later one) rather than waiting out a 30-second read against a
// process that has already given up. See abortLocked.
func (j *PumpX2JPAKEAuthenticator) ProcessRound(round int, requestData map[string]interface{}) (map[string]interface{}, error) {
	j.mutex.Lock()
	defer j.mutex.Unlock()

	if j.failed != nil {
		return nil, j.failed
	}

	params, err := j.processRoundLocked(round, requestData)
	if err != nil {
		j.abortLocked(err)
		return nil, err
	}
	return params, nil
}

// abortLocked ends the handshake: it kills the jpake-server subprocess and
// records cause so every later round fails with it immediately. Callers hold
// j.mutex.
//
// Killing the subprocess here is what guarantees the next pairing attempt gets
// a *fresh* server. JPAKESessionManager drops this authenticator on the same
// failure, so nothing reuses it; this makes sure that even if something did,
// it could not half-resume a handshake the client has already abandoned.
func (j *PumpX2JPAKEAuthenticator) abortLocked(cause error) {
	if j.failed != nil {
		return
	}
	j.failed = fmt.Errorf("JPAKE handshake abandoned: %w", cause)

	if j.server != nil {
		log.Warnf("Abandoning this JPAKE handshake and killing its jpake-server subprocess: %v", cause)
		j.server.close()
		j.server = nil
	}
}

// processRoundLocked runs one round. Callers hold j.mutex.
func (j *PumpX2JPAKEAuthenticator) processRoundLocked(round int, requestData map[string]interface{}) (map[string]interface{}, error) {
	log.Infof("Processing JPAKE round %d using pumpX2 server mode", round)

	// Start the jpake-server command if not started
	if j.server == nil {
		if err := j.startJPAKEServerProcess(); err != nil {
			return nil, fmt.Errorf("failed to start JPAKE server process: %w", err)
		}

		// Read only the initial JPAKE_1A response
		// JPAKE_1B is read after we send the client's 1a request
		if err := j.readServerRound1aResponse(); err != nil {
			return nil, fmt.Errorf("failed to read server round 1a response: %w", err)
		}
	}

	switch round {
	case 1:
		return j.processRound1(requestData)
	case 2:
		return j.processRound2(requestData)
	case 3:
		return j.processRound3(requestData)
	case 4:
		return j.processRound4(requestData)
	default:
		return nil, fmt.Errorf("invalid JPAKE round: %d", round)
	}
}

// getRepoRoot returns the absolute path to the git repository root
// Falls back to current working directory if not in a git repo
func getRepoRoot() string {
	cmd := exec.Command("git", "rev-parse", "--show-toplevel")
	output, err := cmd.Output()
	if err != nil {
		// Not in a git repo, use current working directory
		cwd, err := os.Getwd()
		if err != nil {
			log.Warnf("Failed to get current working directory: %v", err)
			return "."
		}
		return cwd
	}
	return strings.TrimSpace(string(output))
}

// startJPAKEServerProcess starts the pumpX2 jpake-server command over plain
// stdin/stdout pipes (see jpakeServerProcess for why not a pty).
func (j *PumpX2JPAKEAuthenticator) startJPAKEServerProcess() error {
	var scriptPath string
	var args []string

	if j.pumpX2Mode == "gradle" {
		// Use wrapper script that handles directory change and gradle invocation
		// Get absolute path to the script in the repo
		repoRoot := getRepoRoot()
		scriptPath = filepath.Join(repoRoot, "scripts", "cliparser-gradle.sh")
		args = []string{
			j.pumpX2Path,
			"jpake-server",
			j.pairingCode,
		}
	} else {
		// JAR mode - run java directly
		jarPath := j.pumpX2JarPath
		if jarPath == "" {
			jarPath = filepath.Join(j.pumpX2Path, "cliparser/build/libs/pumpx2-cliparser-all.jar")
		}
		scriptPath = j.javaCmd
		args = []string{
			"-jar",
			jarPath,
			"jpake-server",
			j.pairingCode,
		}
	}

	log.Infof("Starting pumpX2 JPAKE server process: %s %v", scriptPath, args)

	server, err := startJPAKEServer(scriptPath, args)
	if err != nil {
		log.Errorf("Failed to start %s %v: %v", scriptPath, args, err)
		return err
	}
	j.server = server

	log.Debug("pumpX2 JPAKE server process started successfully")

	return nil
}

// jpakeServerTimeout bounds how long the pump waits for jpake-server to print
// each of its own messages. It matches the old goexpect timeout.
const jpakeServerTimeout = 30 * time.Second

// jpakeEnvelopeRegex builds the matcher for one of jpake-server's output lines,
// e.g. "JPAKE_1A: {json}". JSONObject.toString() emits single-line JSON, so one
// stdout line always carries the whole envelope.
func jpakeEnvelopeRegex(label string) *regexp.Regexp {
	return regexp.MustCompile(label + `:\s*(\{.*\})`)
}

// readServerEnvelope waits for jpake-server's next "<label>: {json}" line and
// unmarshals it into dst.
func (j *PumpX2JPAKEAuthenticator) readServerEnvelope(label string, dst *map[string]interface{}) error {
	matches, err := j.server.expect(jpakeEnvelopeRegex(label), jpakeServerTimeout)
	if err != nil {
		log.Errorf("Failed to read %s from jpake-server: %v", label, err)
		return fmt.Errorf("failed to read %s from pumpX2: %w", label, err)
	}

	if err := json.Unmarshal([]byte(matches[1]), dst); err != nil {
		log.Errorf("Failed to unmarshal %s JSON: %s. Error: %v", label, matches[1], err)
		return fmt.Errorf("failed to unmarshal %s response: %w", label, err)
	}

	log.Debugf("Got server %s response: %+v", label, *dst)
	return nil
}

// sendClientRequest forwards the client's encoded request to jpake-server.
//
// A write failure is returned, not just logged: stdin only fails once the JVM
// on the other end is gone, and continuing on to wait 30 seconds for a reply
// from a dead process is exactly the stall this path has to avoid.
func (j *PumpX2JPAKEAuthenticator) sendClientRequest(messageName string, requestData map[string]interface{}) error {
	requestHex := j.encodeClientRequest(requestData)

	log.Debugf("Sending client %s to pumpX2: %s", messageName, requestHex)
	if err := j.server.send(requestHex); err != nil {
		return fmt.Errorf("failed to send %s to pumpX2 jpake-server: %w", messageName, err)
	}
	return nil
}

// readServerRound1aResponse reads only the server's initial JPAKE_1A response.
// JPAKE_1B is read after sending client's round 1a request (pumpX2 waits for
// input).
func (j *PumpX2JPAKEAuthenticator) readServerRound1aResponse() error {
	return j.readServerEnvelope("JPAKE_1A", &j.round1aResponse)
}

// readServerRound1bResponse reads the server's JPAKE_1B response after sending client's 1a
func (j *PumpX2JPAKEAuthenticator) readServerRound1bResponse() error {
	return j.readServerEnvelope("JPAKE_1B", &j.round1bResponse)
}

// processRound1 handles round 1 (combines 1a and 1b)
func (j *PumpX2JPAKEAuthenticator) processRound1(requestData map[string]interface{}) (map[string]interface{}, error) {
	// The round 1a involves two sub-rounds
	// First call (round==0): Send client's 1a, read JPAKE_1B, return round1aResponse
	// Second call (round==1): Send client's 1b, read JPAKE_2, return round1bResponse

	if j.round == 0 {
		// First call - send client's Jpake1aRequest
		if err := j.sendClientRequest("Jpake1aRequest", requestData); err != nil {
			return nil, err
		}

		// Now read JPAKE_1B (pumpX2 outputs it after receiving client's 1a)
		if err := j.readServerRound1bResponse(); err != nil {
			return nil, fmt.Errorf("failed to read JPAKE_1B after sending client 1a: %w", err)
		}

		j.round = 1
		return convertServerResponseToParams(j.round1aResponse)
	}

	// Second call - send client's Jpake1bRequest
	if err := j.sendClientRequest("Jpake1bRequest", requestData); err != nil {
		return nil, err
	}

	// Read server's round 2 response (pumpX2 sends it after receiving round 1b)
	if err := j.readServerEnvelope("JPAKE_2", &j.round2Response); err != nil {
		return nil, err
	}

	return convertServerResponseToParams(j.round1bResponse)
}

// processRound2 handles round 2
//
// jpake-server's Main.jpakeAuthServer does NOT print anything in response to
// the client's round 2 request (Jpake2Request) -- its own round 2 public value
// was already sent proactively as "JPAKE_2:" right after round 1b (see
// processRound1), before it ever reads the client's round 2 message. It reads
// Jpake2Request from stdin and then, without printing, immediately blocks
// trying to read the client's round 3 request (Jpake3SessionKeyRequest) next;
// only once *that* arrives does it print "JPAKE_3:". So this function must
// only forward the client's request and return the already-cached
// Jpake2Response -- trying to read "JPAKE_3:" here (as an earlier version of
// this code did) deadlocks, since jpake-server won't produce it until the
// round 3 request (sent by processRound3, on a later call) has also arrived.
func (j *PumpX2JPAKEAuthenticator) processRound2(requestData map[string]interface{}) (map[string]interface{}, error) {
	if err := j.sendClientRequest("Jpake2Request", requestData); err != nil {
		return nil, err
	}

	j.round = 2

	return convertServerResponseToParams(j.round2Response)
}

// processRound3 handles round 3
func (j *PumpX2JPAKEAuthenticator) processRound3(requestData map[string]interface{}) (map[string]interface{}, error) {
	// Send client's Jpake3SessionKeyRequest. jpake-server has been blocked
	// waiting for exactly this since it finished reading round 2 (see
	// processRound2) -- only once it arrives does jpake-server print "JPAKE_3:".
	if err := j.sendClientRequest("Jpake3SessionKeyRequest", requestData); err != nil {
		return nil, err
	}

	if err := j.readServerEnvelope("JPAKE_3", &j.round3Response); err != nil {
		return nil, err
	}

	j.round = 3

	// The nonce is the second of the response's parameters, which the
	// envelope gives in order and convertServerResponseToParams names.
	params, err := convertServerResponseToParams(j.round3Response)
	if err != nil {
		return nil, err
	}
	nonceHex, _ := params["nonce"].(string)
	if nonce, decErr := hex.DecodeString(nonceHex); decErr == nil && len(nonce) > 0 {
		j.serverNonce = nonce
	} else {
		log.Warnf("jpake-server's round 3 response has no nonce: %v", params["nonce"])
	}

	return params, nil
}

// processRound4 handles round 4
func (j *PumpX2JPAKEAuthenticator) processRound4(requestData map[string]interface{}) (map[string]interface{}, error) {
	// Send client's Jpake4KeyConfirmationRequest
	if err := j.sendClientRequest("Jpake4KeyConfirmationRequest", requestData); err != nil {
		return nil, err
	}

	// Read server's round 4 response
	if err := j.readServerEnvelope("JPAKE_4", &j.round4Response); err != nil {
		return nil, err
	}

	j.readDerivedSecret()

	j.round = 4

	return convertServerResponseToParams(j.round4Response)
}

// readDerivedSecret picks up the final line jpake-server prints once the
// handshake completes, which carries the derived long-term secret.
//
// A failure here is logged rather than returned: the handshake itself already
// succeeded from the client's point of view, and the caller's round 4 response
// is what keeps the connection alive. Only a later quick-pair reconnect needs
// the secret.
func (j *PumpX2JPAKEAuthenticator) readDerivedSecret() {
	resultRegex := regexp.MustCompile(`(\{[^{}]*"derivedSecret"[^{}]*\})`)
	matches, err := j.server.expect(resultRegex, jpakeServerTimeout)
	if err != nil {
		log.Errorf("Failed to read derivedSecret from jpake-server: %v", err)
		return
	}

	var result map[string]interface{}
	if err := json.Unmarshal([]byte(matches[1]), &result); err != nil {
		log.Warnf("Failed to unmarshal derivedSecret JSON %s: %v", matches[1], err)
		return
	}

	derivedSecretHex, ok := result["derivedSecret"].(string)
	if !ok {
		log.Warnf("jpake-server result had no derivedSecret string: %v", result)
		return
	}

	if raw, decErr := hex.DecodeString(derivedSecretHex); decErr == nil {
		j.longTermSecret = raw
	} else {
		log.Warnf("Failed to hex-decode derivedSecret for long-term key caching: %v", decErr)
	}
	log.Infof("Extracted derived secret from pumpX2: %s", derivedSecretHex)
}

// encodeClientRequest encodes a client request using pumpX2's format
// Always returns a non-empty string (uses fallback if encoding fails)
func (j *PumpX2JPAKEAuthenticator) encodeClientRequest(requestData map[string]interface{}) string {
	// Extract message name from request data
	messageName, ok := requestData["messageName"].(string)
	if !ok {
		log.Warnf("Request data missing messageName")
		return "00"
	}

	// If the caller gave us the client's original raw BLE fragments, forward
	// them to jpake-server verbatim instead of re-encoding through a second
	// cliparser JVM invocation -- jpake-server doesn't validate the request's
	// txID, so the original bytes work as-is and this avoids ~1s+ of JVM
	// startup latency per JPAKE round (a real device+app capture showed the
	// phone disconnecting shortly after round 3, and cumulative per-round
	// latency from spawning a JVM both to forward the request and to build the
	// response is the leading suspect).
	if rawPacketsHex, ok := requestData["rawPacketsHex"].([]string); ok && len(rawPacketsHex) > 0 {
		result := strings.Join(rawPacketsHex, " ")
		log.Debugf("Forwarding client request verbatim (no re-encode): %s -> %s", messageName, result)
		return result
	}

	// Try to use the bridge to encode the message if available
	if j.bridge != nil {
		// Build params map excluding messageName and cargo. cliparser's "encode"
		// picks a constructor purely by matching parameter *count*, so any extra
		// key makes it fail to find one -- "cargo" is a base Message field our
		// output parser always includes (every message's toString() has it), but
		// it's never an actual constructor parameter (constructors take the
		// specific named fields, e.g. appInstanceId/centralChallenge; "cargo" is
		// set internally from those during parse()).
		params := make(map[string]interface{})
		for key, value := range requestData {
			if key != "messageName" && key != "cargo" {
				params[key] = value
			}
		}

		// Jpake3SessionKeyRequest has only one real field (challengeParam, an
		// int) besides cargo, so excluding "cargo" above leaves exactly one
		// param -- which collides with the class's OTHER one-arg constructor,
		// Jpake3SessionKeyRequest(byte[] rawCargo). cliparser's "encode" picks
		// whichever constructor Class.getConstructors() happens to return first
		// for that parameter count, and empirically that's the byte[] one, which
		// then fails to convert challengeParam's plain int/JSON-number value to
		// byte[] ("Cannot convert java.lang.Integer to byte[]"). Route around
		// the ambiguity by targeting that raw-cargo constructor deliberately: it
		// reconstructs an identical message from the same bytes.
		if messageName == "Jpake3SessionKeyRequest" {
			params = map[string]interface{}{"cargo": requestData["cargo"]}
		}

		// Use bridge to encode the message
		// Use txID 0 for simplicity - pumpX2 jpake-server doesn't validate txID
		encoded, err := j.bridge.EncodeMessage(0, messageName, params)
		if err == nil && len(encoded.Packets) > 0 {
			// jpake-server reads one line from stdin and hands it directly to
			// cliparser's "parse" command, which expects each raw BLE fragment as
			// its own whitespace-delimited token (see Main.splitRawHexPackets) --
			// NOT one concatenated blob.
			result := strings.Join(encoded.Packets, " ")
			log.Debugf("Encoded client request via bridge: %s -> %s", messageName, result)
			return result
		}
		// Bridge encoding failed or returned no packets - fall through to fallback
		if err != nil {
			log.Debugf("Bridge encoding failed (will use fallback): %v", err)
		} else {
			log.Debugf("Bridge encoding returned no packets (will use fallback)")
		}
	}

	// Fallback: extract the hex data directly from request params
	// pumpX2's cliparser may not support encoding JPAKE request messages,
	// so we construct a minimal message from the raw data
	if hexData, ok := requestData["centralChallengeHash"].(string); ok && len(hexData) > 0 {
		previewLen := 40
		if len(hexData) < previewLen {
			previewLen = len(hexData)
		}
		log.Debugf("Using centralChallengeHash as fallback for %s: %s...", messageName, hexData[:previewLen])
		return hexData
	}

	// For messages without centralChallengeHash (like Jpake3SessionKeyRequest),
	// return a placeholder that won't crash pumpX2's parse function
	// pumpX2 will reject it, but at least it won't crash on empty input
	log.Debugf("No fallback data available for %s, using placeholder", messageName)
	return "00"
}

// GetSharedSecret returns the session's signing key. It fails when
// jpake-server's nonce or derived secret could not be read: without both there
// is no key the client would also hold.
func (j *PumpX2JPAKEAuthenticator) GetSharedSecret() ([]byte, error) {
	j.mutex.Lock()
	defer j.mutex.Unlock()

	if j.round < 4 {
		return nil, fmt.Errorf("JPAKE not complete, current round: %d", j.round)
	}
	if len(j.serverNonce) == 0 || len(j.longTermSecret) == 0 {
		return nil, fmt.Errorf("jpake-server gave no round 3 nonce or no derived secret")
	}

	return jpake.SessionKey(j.serverNonce, j.longTermSecret), nil
}

// GetLongTermSecret returns the properly decoded JPAKE derivedSecret bytes,
// suitable for caching and reuse by a later quick-pair reconnect (only valid
// after round 4).
func (j *PumpX2JPAKEAuthenticator) GetLongTermSecret() ([]byte, error) {
	j.mutex.Lock()
	defer j.mutex.Unlock()

	if j.round < 4 {
		return nil, fmt.Errorf("JPAKE not complete, current round: %d", j.round)
	}

	return j.longTermSecret, nil
}

// IsComplete returns true if JPAKE authentication is complete
func (j *PumpX2JPAKEAuthenticator) IsComplete() bool {
	j.mutex.Lock()
	defer j.mutex.Unlock()

	return j.round == 4
}

// Close terminates the jpake-server subprocess, if one was started.
//
// JPAKESessionManager.Remove and RemoveAll call this on handshake completion
// and on every BLE disconnect; without it each pairing attempt would leak one
// JVM for the lifetime of the emulator.
func (j *PumpX2JPAKEAuthenticator) Close() error {
	j.mutex.Lock()
	defer j.mutex.Unlock()

	if j.server != nil {
		j.server.close()
		j.server = nil
	}

	return nil
}

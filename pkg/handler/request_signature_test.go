package handler

import (
	"encoding/hex"
	"testing"

	"github.com/jwoglom/faketandem/pkg/bluetooth"
	"github.com/jwoglom/faketandem/pkg/protocol"
	"github.com/jwoglom/faketandem/pkg/pumpx2"
	"github.com/jwoglom/faketandem/pkg/pumpx2/messages/currentstatus"
)

// resumePumpingRequestOpcode is pumpX2's -102 as the byte on the wire.
const resumePumpingRequestOpcode uint8 = 0x9a

const signedResumeTxID = 7

// signedResume is a ResumePumpingRequest as an app frames it, signed with key.
func signedResume(t *testing.T, key []byte) *pumpx2.ParsedMessage {
	t.Helper()
	fragments, err := protocol.EncodeMessage(protocol.MessageSpec{
		Opcode:         resumePumpingRequestOpcode,
		TxID:           signedResumeTxID,
		Signed:         true,
		AuthKey:        key,
		TimeSinceReset: 1234,
	})
	if err != nil {
		t.Fatal(err)
	}
	raw := make([]string, 0, len(fragments))
	for _, f := range fragments {
		raw = append(raw, hex.EncodeToString(f))
	}
	return &pumpx2.ParsedMessage{
		Opcode:        -102,
		TxID:          signedResumeTxID,
		MessageType:   "ResumePumpingRequest",
		Cargo:         map[string]interface{}{},
		RawPacketsHex: raw,
	}
}

func TestSignedRequestUnderTheSessionKeyIsHandled(t *testing.T) {
	r := newProcedureRig(t)

	if err := r.router.RouteMessage(bluetooth.CharControl, signedResume(t, r.ps.GetAuthKey())); err != nil {
		t.Fatal(err)
	}

	if r.ps.IsPumpingSuspended() {
		t.Error("a request signed with the session key was not acted on")
	}
}

func TestSignedRequestUnderAnotherKeyIsRefusedWithAnErrorResponse(t *testing.T) {
	cases := map[string][]byte{
		"a different key":         []byte("not the session key, but 32 byte"),
		"the key's hex text":      []byte(hex.EncodeToString([]byte("0123456789abcdef0123456789abcdef"))),
		"a truncated session key": []byte("0123456789abcdef"),
	}
	for name, key := range cases {
		t.Run(name, func(t *testing.T) {
			r := newProcedureRig(t)

			if err := r.router.RouteMessage(bluetooth.CharControl, signedResume(t, key)); err != nil {
				t.Fatal(err)
			}

			if !r.ps.IsPumpingSuspended() {
				t.Error("the pump acted on a request whose signature does not verify")
			}
			assertErrorResponse(t, r, signedResumeTxID, resumePumpingRequestOpcode, currentstatus.ErrorCodeInvalidAuthenticationError)
		})
	}
}

func TestSignedRequestWithATamperedByteIsRefused(t *testing.T) {
	r := newProcedureRig(t)
	msg := signedResume(t, r.ps.GetAuthKey())

	// The timeSinceReset sits in the four bytes before the digest, so flipping
	// one changes what was signed. The CRC is recomputed so only the HMAC is wrong.
	body, err := protocol.MessageBodyFromFragmentsHex(msg.RawPacketsHex)
	if err != nil {
		t.Fatal(err)
	}
	signedEnd := len(body) - 2 - 20
	body[signedEnd-1] ^= 0x01
	copy(body[len(body)-2:], protocol.CalculateCRC16(body[:len(body)-2]))
	fragments, err := protocol.RefragmentHex(
		[]string{hex.EncodeToString(append([]byte{0, signedResumeTxID}, body...))}, signedResumeTxID, protocol.DefaultMaxChunkPayload)
	if err != nil {
		t.Fatal(err)
	}
	msg.RawPacketsHex = fragments

	if err := r.router.RouteMessage(bluetooth.CharControl, msg); err != nil {
		t.Fatal(err)
	}

	if !r.ps.IsPumpingSuspended() {
		t.Error("the pump acted on a request whose signed bytes were altered")
	}
	assertErrorResponse(t, r, signedResumeTxID, resumePumpingRequestOpcode, currentstatus.ErrorCodeInvalidAuthenticationError)
}

func TestSignedRequestWithNoSessionKeyIsRefused(t *testing.T) {
	r := newProcedureRig(t)
	msg := signedResume(t, r.ps.GetAuthKey())
	r.ps.Lock()
	r.ps.AuthKey = nil
	r.ps.Unlock()

	if err := r.router.RouteMessage(bluetooth.CharControl, msg); err != nil {
		t.Fatal(err)
	}

	if !r.ps.IsPumpingSuspended() {
		t.Error("the pump acted on a signed request with no key to verify it against")
	}
	assertErrorResponse(t, r, signedResumeTxID, resumePumpingRequestOpcode, currentstatus.ErrorCodeInvalidAuthenticationError)
}

// assertErrorResponse checks the one notification the pump sent is an
// ErrorResponse on CURRENT_STATUS for the request's opcode and txID.
func assertErrorResponse(t *testing.T, r *procedureRig, txID, requestOpcode uint8, code currentstatus.ErrorCode) {
	t.Helper()
	if len(r.transport.notifications) != 1 {
		t.Fatalf("pump sent %d notifications, want the single ErrorResponse", len(r.transport.notifications))
	}
	n := r.transport.notifications[0]
	if n.charType != bluetooth.CharCurrentStatus {
		t.Errorf("ErrorResponse went out on %s, want %s", n.charType, bluetooth.CharCurrentStatus)
	}
	body, err := protocol.ParseMessageBody(n.data[2:])
	if err != nil {
		t.Fatalf("ErrorResponse %x does not frame: %v", n.data, err)
	}
	if body.Opcode != 77 || body.TxID != txID {
		t.Errorf("sent opcode %d txID %d, want an ErrorResponse (77) for txID %d", body.Opcode, body.TxID, txID)
	}
	if len(body.Payload) < 2 || body.Payload[0] != requestOpcode || body.Payload[1] != uint8(code) {
		t.Errorf("ErrorResponse payload %x, want request opcode %#x and code %s", body.Payload, requestOpcode, code)
	}
}

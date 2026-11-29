// Package emulator assembles the pump: its state, the message router, the
// background simulator and the harness's request log and fault registry, over
// whichever transport the host program brings. The faketandem binary builds
// its pump here and adds the HTTP API; a program with a radio of its own
// (bluetooth.HostedTransport) builds the same pump with nothing else.
//
// The package and everything it imports build without a JVM, a Linux
// Bluetooth stack or a network, which TestCoreStaysPortable holds it to.
package emulator

import (
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/jwoglom/faketandem/pkg/bluetooth"
	"github.com/jwoglom/faketandem/pkg/faults"
	"github.com/jwoglom/faketandem/pkg/handler"
	"github.com/jwoglom/faketandem/pkg/log"
	"github.com/jwoglom/faketandem/pkg/protocol"
	"github.com/jwoglom/faketandem/pkg/pumpx2"
	"github.com/jwoglom/faketandem/pkg/reqlog"
	"github.com/jwoglom/faketandem/pkg/state"
)

// JPAKE modes, as -jpake-mode names them.
const (
	JPAKEModeGo     = "go"
	JPAKEModePumpX2 = "pumpx2"
)

// DefaultRequestLogSize is how many messages the request log keeps when
// Options leaves it unset.
const DefaultRequestLogSize = 4096

// Events is told what a user interface shows beyond the pump's state: each
// write as it arrives, how pairing is going, and when to read the state again.
// *api.Server is one.
type Events interface {
	SendWriteEvent(charType bluetooth.CharacteristicType, data []byte)
	SendPairingProgress(message string, failed bool)
	SendPairingState(pairingCode string, authenticated bool, longTermKey []byte)
	SendPumpState()
}

type noEvents struct{}

func (noEvents) SendWriteEvent(bluetooth.CharacteristicType, []byte) {}
func (noEvents) SendPairingProgress(string, bool)                    {}
func (noEvents) SendPairingState(string, bool, []byte)               {}
func (noEvents) SendPumpState()                                      {}

// Options is what New builds a pump from. Only Transport is required.
type Options struct {
	// Transport is the link to the central.
	Transport bluetooth.Transport
	// PumpState is the pump to serve. Nil makes a new one.
	PumpState *state.PumpState
	// Bridge parses and encodes messages. Nil uses the Go message types.
	Bridge *pumpx2.Bridge
	// JPAKEMode is JPAKEModeGo (the default) or JPAKEModePumpX2, which runs
	// pumpX2's jpake-server from the paths below.
	JPAKEMode     string
	PumpX2Path    string
	PumpX2Mode    string
	GradleCmd     string
	JavaCmd       string
	PumpX2JarPath string
	// LongTermKey, when set, is the JPAKE long-term key of an earlier
	// pairing, so its central can reconnect without pairing again.
	LongTermKey []byte
	// RequestLogSize is how many messages the request log keeps.
	RequestLogSize int
}

// Emulator is one pump and what serves it.
type Emulator struct {
	State     *state.PumpState
	Simulator *state.Simulator
	Router    *handler.Router
	Bridge    *pumpx2.Bridge
	Transport bluetooth.Transport
	Requests  *reqlog.Log
	Faults    *faults.Registry

	reassembler *protocol.Reassembler
}

// New builds a pump over opts.Transport. It answers nothing until Attach, and
// its delivery and battery do not move until Start.
func New(opts Options) (*Emulator, error) {
	if opts.Transport == nil {
		return nil, errors.New("emulator: no transport")
	}
	bridge := opts.Bridge
	if bridge == nil {
		bridge = pumpx2.NewNativeBridge()
	}
	pumpState := opts.PumpState
	if pumpState == nil {
		pumpState = state.NewPumpState()
	}
	jpakeMode := opts.JPAKEMode
	if jpakeMode == "" {
		jpakeMode = JPAKEModeGo
	}
	requestLogSize := opts.RequestLogSize
	if requestLogSize == 0 {
		requestLogSize = DefaultRequestLogSize
	}

	reassembler := protocol.NewReassembler(30 * time.Second)
	txManager := protocol.NewTransactionManager(10 * time.Second)
	log.Debugf("Protocol components initialized: reassembler timeout=30s, transaction timeout=10s")

	// Keep the bridge's copy of the pairing code in step with pump state,
	// whichever API changes it: the websocket setPairingCode command, the
	// harness's PUT/PATCH /api/state, or anything else that reaches
	// PumpState.SetPairingCode.
	bridge.SetPairingCode(pumpState.GetPairingCode())
	pumpState.OnPairingCodeChange(bridge.SetPairingCode)

	if len(opts.LongTermKey) > 0 {
		pumpState.SetLongTermKey(opts.LongTermKey)
		log.Infof("Seeded JPAKE long-term key (%d bytes); quick-pair reconnects will be honored", len(opts.LongTermKey))
	}

	simulator := state.NewSimulator(pumpState, 1*time.Second)

	router := handler.NewRouter(bridge, pumpState, opts.Transport, txManager, jpakeMode,
		opts.PumpX2Path, opts.PumpX2Mode, opts.GradleCmd, opts.JavaCmd, opts.PumpX2JarPath)
	log.Info("Message router initialized")
	if err := router.PreparePairing(); err != nil {
		router.ClosePairing()
		reassembler.Stop()
		return nil, fmt.Errorf("failed to prepare JPAKE pairing: %w", err)
	}
	pumpState.OnPairingCodeChange(func(string) {
		router.ResetJPAKESession()
		preparePairingLater(router)
	})

	// Integration-harness plumbing: the pump-side message record and the fault
	// injector. Both are inert until a harness uses them -- an empty registry
	// injects nothing, and the log only observes.
	requestLog := reqlog.New(requestLogSize)
	requestLog.SetClock(pumpState.Now)
	faultRegistry := faults.NewRegistry()
	router.SetRequestLog(requestLog)
	router.SetFaultRegistry(faultRegistry)

	simulator.SetEventNotifier(router.GetQualifyingEventsNotifier())
	log.Info("Qualifying events notifier connected to simulator")

	return &Emulator{
		State:       pumpState,
		Simulator:   simulator,
		Router:      router,
		Bridge:      bridge,
		Transport:   opts.Transport,
		Requests:    requestLog,
		Faults:      faultRegistry,
		reassembler: reassembler,
	}, nil
}

// Start sets the pump running: basal delivery, boluses in progress and the
// battery follow the clock from here.
func (e *Emulator) Start() {
	e.Simulator.Start()
	log.Info("Background simulator started (update interval: 1s)")
}

// Attach begins answering the transport's central, reporting to events, which
// may be nil.
func (e *Emulator) Attach(events Events) {
	HandleConnections(e.Transport, events, e.Router, e.State, e.Requests, e.reassembler)
	HandleWrites(e.Transport, events, e.Bridge, e.Router, e.State, e.reassembler)
	e.Transport.SetReadHandler(func(charType bluetooth.CharacteristicType) []byte {
		log.Debugf("Read request on %s", charType)
		return nil
	})
}

// Close stops the simulator and releases what pairing and reassembly hold.
// It leaves the transport and the bridge to whoever made them.
func (e *Emulator) Close() {
	e.Simulator.Stop()
	e.Router.ClosePairing()
	e.reassembler.Stop()
}

// isQualifyingEventAck reports whether data is a central's acknowledgement of a
// QualifyingEvents notification (four zero bytes written to that
// characteristic), rather than a pump protocol message.
func isQualifyingEventAck(charType bluetooth.CharacteristicType, data []byte) bool {
	if charType != bluetooth.CharQualifyingEvents || len(data) != 4 {
		return false
	}
	for _, b := range data {
		if b != 0x00 {
			return false
		}
	}
	return true
}

// HandleWrites routes every message the central writes on transport to
// router. events may be nil.
func HandleWrites(transport bluetooth.Transport, events Events, bridge *pumpx2.Bridge, router *handler.Router, pumpState *state.PumpState, reassembler *protocol.Reassembler) {
	if events == nil {
		events = noEvents{}
	}
	// Set up write handler to log incoming data and notify websocket clients
	transport.SetWriteHandler(func(charType bluetooth.CharacteristicType, data []byte) {
		protocol.LogPacket("RX", charType, data)
		events.SendWriteEvent(charType, data)

		// A central acknowledges every QualifyingEvents notification by writing
		// four zero bytes back to that characteristic. It is not a pump message:
		// feeding it to the reassembler and then to the parser produces garbage
		// (QualifyingEvents has no pumpX2 characteristic enum, so the opcode is
		// guessed). Consume it here.
		if isQualifyingEventAck(charType, data) {
			log.Debugf("Consumed QualifyingEvents acknowledgement write: %s", hex.EncodeToString(data))
			return
		}

		// Reassemble multi-packet messages
		message, rawPacketsHex, isComplete, err := reassembler.AddPacket(charType, data)
		if err != nil {
			log.Errorf("Failed to add packet to reassembler: %v", err)
			return
		}

		if !isComplete {
			log.Trace("Waiting for more packets...")
			return
		}

		// We have a complete message, parse it
		log.Infof("Received complete message on %s: %s", charType, hex.EncodeToString(message))
		pairingRequest := charType == bluetooth.CharAuthorization
		if pairingRequest {
			events.SendPairingProgress("Pairing request received; processing authentication...", false)
		}

		// Parse the message the way pumpX2's cliparser does
		parsed, err := bridge.ParseMessage(charType, rawPacketsHex)
		if err != nil {
			log.Errorf("Failed to parse message: %v", err)
			if pairingRequest {
				events.SendPairingProgress(fmt.Sprintf("Could not parse pairing request: %v", err), true)
			}
			return
		}
		if !transport.IsConnected() {
			return // The central left while parsing; do not start a stale handshake.
		}

		log.Infof("Parsed message: type=%s, txID=%d, opcode=%d",
			parsed.MessageType, parsed.TxID, parsed.Opcode)

		// Route to handler
		if err := router.RouteMessage(charType, parsed); err != nil {
			log.Errorf("Failed to route message: %v", err)
			if pairingRequest {
				events.SendPairingProgress(fmt.Sprintf("Pairing failed at %s: %v", parsed.MessageType, err), true)
			}
			if errors.Is(err, handler.ErrJPAKEQuickPairRejected) {
				log.Warn("Dropping connection to force client back to full pairing (no cached long-term JPAKE key available for this quick-pair reconnect)")
				transport.ShutdownConnection()
			}
			if errors.Is(err, handler.ErrJPAKEHandshakeFailed) {
				// No response to this round is ever coming: a proof or key
				// confirmation did not verify, or pumpX2's jpake-server gave
				// up. Cut the link instead of leaving the client to sit out
				// its own 30-90 second pairing timeout; it reconnects and
				// pairs again from scratch.
				log.Warn("Dropping connection: this JPAKE pairing cannot complete. The client should pair again.")
				router.ResetJPAKESession()
				transport.ShutdownConnection()
			}
			return
		}
		if pairingRequest {
			message := fmt.Sprintf("%s completed; waiting for the app's next pairing request.", parsed.MessageType)
			if pumpState.Authenticated() {
				message = "Pairing completed successfully."
			}
			events.SendPairingProgress(message, false)
			events.SendPairingState(pumpState.GetPairingCode(), pumpState.Authenticated(), pumpState.GetLongTermKey())
		}
	})
}

// HandleConnections resets the session each time transport's central leaves,
// and records each connection in requestLog, which may be nil, as events may.
func HandleConnections(transport bluetooth.Transport, events Events, router *handler.Router, pumpState *state.PumpState, requestLog *reqlog.Log, reassembler *protocol.Reassembler) {
	if events == nil {
		events = noEvents{}
	}
	transport.SetConnectionHandler(func(connected bool) {
		events.SendPumpState()
		if requestLog != nil {
			requestLog.RecordConnection(connected, "")
		}
		if connected {
			log.Info("BLE central connected; updated websocket clients.")
			events.SendPairingProgress("App connected; waiting for an authentication request.", false)
			return
		}
		log.Info("BLE central disconnected; updated websocket clients.")
		// Clear any in-progress JPAKE authenticator so a stale/broken one
		// is never reused by the next connection attempt.
		wasAuthenticated := pumpState.Authenticated()
		reassembler.Reset()
		router.ResetJPAKESession()
		// A real pump derives a fresh session key per connection, so a central
		// that reconnects must authenticate again before any auth-gated message
		// is served. Leaving IsAuthenticated set across a disconnect let a
		// reconnecting central skip authentication entirely, which would mask
		// reconnect-auth regressions in the driver under test.
		//
		// This clears the per-connection session key only. The cached JPAKE
		// long-term key (PumpState.LongTermKey) deliberately survives, so the
		// quick-reconnect flow -- rounds 3/4 against the cached secret -- still
		// works on the next connection.
		pumpState.ResetAuthentication()
		events.SendPairingState(pumpState.GetPairingCode(), false, pumpState.GetLongTermKey())
		if wasAuthenticated {
			events.SendPairingProgress("App disconnected. Authentication is required on reconnect.", false)
		} else {
			events.SendPairingProgress("App disconnected before authentication completed. Retry pairing with the configured PIN.", true)
		}
		preparePairingLater(router)
	})
}

// preparePairingLater readies the next pumpX2 handshake, which starts a JVM,
// off the caller's goroutine. The Go JPAKE has nothing to prepare.
func preparePairingLater(router *handler.Router) {
	if !router.PreparesPairing() {
		return
	}
	go func() {
		if err := router.PreparePairing(); err != nil {
			log.Errorf("Failed to prepare the next JPAKE pairing attempt: %v", err)
		}
	}()
}

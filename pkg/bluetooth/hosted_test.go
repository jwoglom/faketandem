package bluetooth

import (
	"bytes"
	"errors"
	"testing"
)

type recordingRadio struct {
	notified    [][]byte
	disconnects int
	advertised  []PairingState
	transport   *HostedTransport
}

func (r *recordingRadio) Notify(_ CharacteristicType, data []byte) error {
	r.notified = append(r.notified, data)
	return nil
}

func (r *recordingRadio) Disconnect() {
	r.disconnects++
	r.transport.CentralDisconnected()
}

func (r *recordingRadio) Advertise(state PairingState) { r.advertised = append(r.advertised, state) }

func newHostedForTest(t *testing.T) (*HostedTransport, *recordingRadio) {
	t.Helper()
	radio := &recordingRadio{}
	transport := NewHosted(radio)
	radio.transport = transport
	return transport, radio
}

func TestHostedRefusesACentralUntilDiscoverable(t *testing.T) {
	transport, radio := newHostedForTest(t)
	if transport.CentralConnected(DefaultATTMTU) {
		t.Fatal("a pump that is not discoverable took a connection")
	}
	if err := transport.SetPairingState(PairingStatePairStep1); err != nil {
		t.Fatal(err)
	}
	if len(radio.advertised) != 1 || radio.advertised[0] != PairingStatePairStep1 {
		t.Fatalf("advertised %v, want PairStep1 once", radio.advertised)
	}
	if !transport.CentralConnected(DefaultATTMTU) {
		t.Fatal("a discoverable pump refused a connection")
	}
	if transport.CentralConnected(DefaultATTMTU) {
		t.Fatal("a second central attached")
	}
}

func TestHostedReportsConnectionsAndWrites(t *testing.T) {
	transport, _ := newHostedForTest(t)
	var events []bool
	var written []byte
	transport.SetConnectionHandler(func(connected bool) { events = append(events, connected) })
	transport.SetWriteHandler(func(_ CharacteristicType, data []byte) { written = data })

	transport.Written(CharCurrentStatus, []byte{1})
	if written != nil {
		t.Fatal("a write was handled with no central attached")
	}
	_ = transport.SetPairingState(PairingStateDiscoverableOnly)
	transport.CentralConnected(247)
	transport.Written(CharCurrentStatus, []byte{1, 2, 3})
	transport.CentralDisconnected()
	transport.CentralDisconnected()

	if !bytes.Equal(written, []byte{1, 2, 3}) {
		t.Errorf("handled %x, want 010203", written)
	}
	if len(events) != 2 || !events[0] || events[1] {
		t.Errorf("connection events %v, want one connect then one disconnect", events)
	}
}

func TestHostedNotifiesOnlyASubscribedCentralWithinTheMTU(t *testing.T) {
	transport, radio := newHostedForTest(t)
	if err := transport.Notify(CharCurrentStatus, []byte{1}); !errors.Is(err, ErrNoCentral) {
		t.Fatalf("with no central: %v, want ErrNoCentral", err)
	}
	_ = transport.SetPairingState(PairingStateDiscoverableOnly)
	transport.CentralConnected(DefaultATTMTU)
	if err := transport.Notify(CharCurrentStatus, []byte{1}); !errors.Is(err, ErrNotSubscribed) {
		t.Fatalf("before subscribing: %v, want ErrNotSubscribed", err)
	}
	transport.Subscribed(CharCurrentStatus, true)
	if err := transport.Notify(CharCurrentStatus, make([]byte, 20)); err != nil {
		t.Fatalf("a 20-byte notification at MTU 23: %v", err)
	}
	if err := transport.Notify(CharCurrentStatus, make([]byte, 21)); err == nil {
		t.Fatal("a 21-byte notification went out at MTU 23")
	}
	transport.MTUChanged(247)
	if err := transport.Notify(CharCurrentStatus, make([]byte, 244)); err != nil {
		t.Fatalf("a 244-byte notification at MTU 247: %v", err)
	}
	if len(radio.notified) != 2 {
		t.Fatalf("the radio sent %d notifications, want 2", len(radio.notified))
	}
	if got := transport.Subscriptions(); len(got) != 1 || got[0] != "CURRENT_STATUS" {
		t.Errorf("subscriptions %v, want CURRENT_STATUS", got)
	}

	transport.CentralDisconnected()
	_ = transport.SetPairingState(PairingStateDiscoverableOnly)
	transport.CentralConnected(DefaultATTMTU)
	if err := transport.Notify(CharCurrentStatus, []byte{1}); !errors.Is(err, ErrNotSubscribed) {
		t.Fatalf("after reconnecting: %v, want ErrNotSubscribed", err)
	}
}

func TestHostedDropsTheCentralWhenNoLongerDiscoverable(t *testing.T) {
	transport, radio := newHostedForTest(t)
	_ = transport.SetPairingState(PairingStatePairStep1)
	transport.CentralConnected(DefaultATTMTU)
	if err := transport.SetPairingState(PairingStateNotDiscoverable); err != nil {
		t.Fatal(err)
	}
	if radio.disconnects != 1 || transport.IsConnected() {
		t.Fatalf("disconnects %d, connected %v: want the central dropped", radio.disconnects, transport.IsConnected())
	}
	if err := transport.SetPairingState("Sideways"); err == nil {
		t.Fatal("an unknown pairing state was accepted")
	}
}

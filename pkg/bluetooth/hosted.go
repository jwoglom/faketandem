package bluetooth

import (
	"fmt"
	"sync"
)

// Radio is what a HostedTransport asks of the program that runs the radio.
// Its methods are called without the transport's lock held, on whichever
// goroutine the emulator is sending from.
type Radio interface {
	// Notify sends one notification, already cut to the link's ATT MTU.
	Notify(charType CharacteristicType, data []byte) error
	// Disconnect drops the central. The host reports the link gone with
	// CentralDisconnected, as it does when the central leaves.
	Disconnect()
	// Advertise is called when the pairing state changes: the host advertises
	// ManufacturerData(state), and takes no connection in
	// PairingStateNotDiscoverable.
	Advertise(state PairingState)
}

// HostedTransport is a Transport for a program that runs the radio itself,
// such as firmware with its own GATT server: the host reports what the
// central does (CentralConnected, Subscribed, Written, Read,
// CentralDisconnected) and sends what the emulator asks through a Radio.
//
// Written runs the emulator's handler before it returns, so the host decides
// the threading: it calls Written for one write at a time, in the order the
// central made them, and acknowledges the ATT write before it calls, as a pump
// does.
type HostedTransport struct {
	radio Radio

	mu                sync.Mutex
	writeHandler      WriteHandler
	readHandler       ReadHandler
	connectionHandler ConnectionHandler
	charData          map[CharacteristicType][]byte
	pairingState      PairingState
	connected         bool
	subscribed        map[CharacteristicType]bool
	attMTU            int
}

var (
	_ Transport            = (*HostedTransport)(nil)
	_ MTUNegotiator        = (*HostedTransport)(nil)
	_ SubscriptionReporter = (*HostedTransport)(nil)
)

// NewHosted returns a transport over the host's radio. Like a pump, it starts
// in PairingStateNotDiscoverable.
func NewHosted(radio Radio) *HostedTransport {
	return &HostedTransport{
		radio:        radio,
		charData:     map[CharacteristicType][]byte{},
		pairingState: PairingStateNotDiscoverable,
		subscribed:   map[CharacteristicType]bool{},
		attMTU:       DefaultATTMTU,
	}
}

// CentralConnected reports a new link and the ATT MTU negotiated on it. It
// returns false, and the host drops the link, when the pump takes no
// connection: it is not discoverable, or a central is already attached.
func (t *HostedTransport) CentralConnected(attMTU int) bool {
	t.mu.Lock()
	if t.connected || t.pairingState == PairingStateNotDiscoverable {
		t.mu.Unlock()
		return false
	}
	t.connected = true
	t.subscribed = map[CharacteristicType]bool{}
	t.attMTU = clampATTMTU(attMTU)
	handler := t.connectionHandler
	t.mu.Unlock()
	if handler != nil {
		handler(true)
	}
	return true
}

// CentralDisconnected reports the link gone, whichever side ended it.
func (t *HostedTransport) CentralDisconnected() {
	t.mu.Lock()
	if !t.connected {
		t.mu.Unlock()
		return
	}
	t.connected = false
	t.subscribed = map[CharacteristicType]bool{}
	t.attMTU = DefaultATTMTU
	handler := t.connectionHandler
	t.mu.Unlock()
	if handler != nil {
		handler(false)
	}
}

// Subscribed reports the central turning a characteristic's notifications on
// or off.
func (t *HostedTransport) Subscribed(charType CharacteristicType, enabled bool) {
	t.mu.Lock()
	if t.connected {
		t.subscribed[charType] = enabled
	}
	t.mu.Unlock()
}

// Written reports one ATT write and handles it.
func (t *HostedTransport) Written(charType CharacteristicType, data []byte) {
	t.mu.Lock()
	handler := t.writeHandler
	connected := t.connected
	t.mu.Unlock()
	if handler != nil && connected {
		handler(charType, append([]byte(nil), data...))
	}
}

// Read returns the value to answer a read of a pump characteristic with.
func (t *HostedTransport) Read(charType CharacteristicType) []byte {
	t.mu.Lock()
	handler := t.readHandler
	stored := append([]byte(nil), t.charData[charType]...)
	t.mu.Unlock()
	if handler != nil {
		if data := handler(charType); data != nil {
			return data
		}
	}
	return stored
}

// MTUChanged reports an ATT MTU negotiated after the link came up.
func (t *HostedTransport) MTUChanged(attMTU int) {
	t.mu.Lock()
	if t.connected {
		t.attMTU = clampATTMTU(attMTU)
	}
	t.mu.Unlock()
}

func clampATTMTU(mtu int) int {
	if mtu < DefaultATTMTU {
		return DefaultATTMTU
	}
	if mtu > MaxATTMTU {
		return MaxATTMTU
	}
	return mtu
}

// SetWriteHandler implements Transport.
func (t *HostedTransport) SetWriteHandler(handler WriteHandler) {
	t.mu.Lock()
	t.writeHandler = handler
	t.mu.Unlock()
}

// SetReadHandler implements Transport.
func (t *HostedTransport) SetReadHandler(handler ReadHandler) {
	t.mu.Lock()
	t.readHandler = handler
	t.mu.Unlock()
}

// SetConnectionHandler implements Transport.
func (t *HostedTransport) SetConnectionHandler(handler ConnectionHandler) {
	t.mu.Lock()
	t.connectionHandler = handler
	t.mu.Unlock()
}

// SetCharacteristicData implements Transport.
func (t *HostedTransport) SetCharacteristicData(charType CharacteristicType, data []byte) {
	t.mu.Lock()
	t.charData[charType] = append([]byte(nil), data...)
	t.mu.Unlock()
}

// Notify implements Transport. A notification the link could not carry is
// refused, as on the virtual transport, so a fragmentation fault cannot pass
// here and fail on a phone.
func (t *HostedTransport) Notify(charType CharacteristicType, data []byte) error {
	t.mu.Lock()
	connected, subscribed, mtu := t.connected, t.subscribed[charType], t.attMTU
	t.mu.Unlock()
	if !connected {
		return fmt.Errorf("%w: %s notification not sent", ErrNoCentral, charType)
	}
	if !subscribed {
		return fmt.Errorf("%w to %s: notification dropped", ErrNotSubscribed, charType)
	}
	if maxBytes := MaxNotificationBytes(mtu); len(data) > maxBytes {
		return fmt.Errorf("notification of %d bytes on %s exceeds the %d bytes an ATT MTU of %d allows",
			len(data), charType, maxBytes, mtu)
	}
	return t.radio.Notify(charType, data)
}

// IsConnected implements Transport.
func (t *HostedTransport) IsConnected() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.connected
}

// ShutdownConnection implements Transport.
func (t *HostedTransport) ShutdownConnection() {
	if t.IsConnected() {
		t.radio.Disconnect()
	}
}

// SetPairingState implements Transport. Leaving the discoverable states drops
// the central, as the other transports do.
func (t *HostedTransport) SetPairingState(state PairingState) error {
	switch state {
	case PairingStateNotDiscoverable, PairingStateDiscoverableOnly, PairingStatePairStep1, PairingStatePairStep2:
	default:
		return fmt.Errorf("unknown pairing state %q", state)
	}
	t.mu.Lock()
	changed := t.pairingState != state
	t.pairingState = state
	connected := t.connected
	t.mu.Unlock()
	if changed {
		t.radio.Advertise(state)
	}
	if connected && state == PairingStateNotDiscoverable {
		t.radio.Disconnect()
	}
	return nil
}

// GetPairingState implements Transport.
func (t *HostedTransport) GetPairingState() PairingState {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.pairingState
}

// ATTMTU implements MTUNegotiator: the MTU the host reported for this link.
func (t *HostedTransport) ATTMTU() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.attMTU
}

// SetATTMTU implements MTUNegotiator. The radio negotiates the MTU, so this
// only records what the emulator should fragment to.
func (t *HostedTransport) SetATTMTU(mtu int) error {
	if err := ValidateATTMTU(mtu); err != nil {
		return err
	}
	t.mu.Lock()
	t.attMTU = mtu
	t.mu.Unlock()
	return nil
}

// Subscriptions implements SubscriptionReporter.
func (t *HostedTransport) Subscriptions() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	names := []string{}
	for _, ct := range allCharacteristicTypes {
		if t.subscribed[ct] {
			names = append(names, SubscriptionName(ct))
		}
	}
	return names
}

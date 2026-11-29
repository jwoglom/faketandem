//go:build !tinygo

package emulator

import (
	"encoding/hex"
	"os/exec"
	"strings"
	"testing"

	"github.com/jwoglom/faketandem/pkg/bluetooth"
	"github.com/jwoglom/faketandem/pkg/pumpx2/messages"
)

type hostRadio struct {
	transport *bluetooth.HostedTransport
	notified  map[bluetooth.CharacteristicType][]string
}

func (r *hostRadio) Notify(charType bluetooth.CharacteristicType, data []byte) error {
	r.notified[charType] = append(r.notified[charType], hex.EncodeToString(data))
	return nil
}

func (r *hostRadio) Disconnect() { r.transport.CentralDisconnected() }

func (r *hostRadio) Advertise(bluetooth.PairingState) {}

func hostedPump(t *testing.T) (*Emulator, *hostRadio) {
	t.Helper()
	radio := &hostRadio{notified: map[bluetooth.CharacteristicType][]string{}}
	radio.transport = bluetooth.NewHosted(radio)
	emu, err := New(Options{Transport: radio.transport})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(emu.Close)
	emu.Attach(nil)
	if err := radio.transport.SetPairingState(bluetooth.PairingStatePairStep1); err != nil {
		t.Fatal(err)
	}
	return emu, radio
}

func write(t *testing.T, radio *hostRadio, charType bluetooth.CharacteristicType, txID int, name string) {
	t.Helper()
	request, err := messages.Encode(txID, name, nil, messages.EnvFromOS())
	if err != nil {
		t.Fatal(err)
	}
	for _, packet := range request.Packets {
		raw, err := hex.DecodeString(packet)
		if err != nil {
			t.Fatal(err)
		}
		radio.transport.Written(charType, raw)
	}
}

func TestAHostedPumpAnswersOverTheHostsRadio(t *testing.T) {
	_, radio := hostedPump(t)
	if !radio.transport.CentralConnected(bluetooth.DefaultATTMTU) {
		t.Fatal("the pump refused the central")
	}
	radio.transport.Subscribed(bluetooth.CharCurrentStatus, true)

	write(t, radio, bluetooth.CharCurrentStatus, 3, "ApiVersionRequest")

	got := radio.notified[bluetooth.CharCurrentStatus]
	if len(got) != 1 {
		t.Fatalf("notified %v, want one ApiVersionResponse", got)
	}
	response, err := messages.ParseFragments("CURRENT_STATUS", got, messages.EnvFromOS())
	if err != nil {
		t.Fatalf("the response %v does not parse: %v", got, err)
	}
	if text := messages.ToString(response); !strings.HasPrefix(text, "ApiVersionResponse[") {
		t.Fatalf("answered with %s, want an ApiVersionResponse", text)
	}
}

func TestAHostedPumpForgetsTheSessionWhenTheCentralLeaves(t *testing.T) {
	emu, radio := hostedPump(t)
	radio.transport.CentralConnected(bluetooth.DefaultATTMTU)
	emu.State.SetAuthenticated([]byte("session-key"))

	radio.transport.CentralDisconnected()

	if emu.State.Authenticated() {
		t.Fatal("the session key outlived the connection")
	}
}

func TestNewNeedsATransport(t *testing.T) {
	if _, err := New(Options{}); err == nil {
		t.Fatal("a pump was built with no transport")
	}
}

// A TinyGo build (the tinygo tag) of the pump takes the standard library and
// faketandem's own packages and nothing else, and none of what a
// microcontroller lacks: a process to start, a network, a host Bluetooth stack.
func TestCoreStaysPortable(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-tags", "tinygo", ".").CombinedOutput()
	if err != nil {
		t.Skipf("go list: %v\n%s", err, out)
	}
	banned := map[string]bool{"os/exec": true, "net": true, "net/http": true, "os/signal": true, "plugin": true}
	for _, pkg := range strings.Fields(string(out)) {
		first := strings.SplitN(pkg, "/", 2)[0]
		switch {
		case strings.HasPrefix(pkg, "github.com/jwoglom/faketandem/pkg/"):
		case strings.Contains(first, "."):
			t.Errorf("the pump depends on %s, outside the standard library", pkg)
		case banned[pkg]:
			t.Errorf("the pump depends on %s", pkg)
		}
	}
}

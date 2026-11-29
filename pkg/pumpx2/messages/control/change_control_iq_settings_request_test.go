package control_test

import (
	"encoding/hex"
	"reflect"
	"testing"

	"github.com/jwoglom/faketandem/pkg/pumpx2/messages"
	"github.com/jwoglom/faketandem/pkg/pumpx2/messages/control"
	"github.com/jwoglom/faketandem/pkg/pumpx2/messages/parity"
)

func TestChangeControlIQSettingsRequest(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled bool
		txID    int
		packets []string
	}{
		{"turn on", true, 87, []string{"0157ca571e019600014b0127eaee1fe2a83a5338", "00578298cbe960ee83e35b3d3fde85b38d7eba"}},
		{"turn off", false, 92, []string{"015cca5c1e009600014b012ceaee1f556e63dee5", "005ce9516bf5a6d77eb884dc557e841663bea5"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			parsed := parity.TestMessage(t, tc.packets[0], tc.txID, 1, messages.Control,
				control.NewChangeControlIQSettingsRequest(tc.enabled, 150, 75), tc.packets[1:]...).(*control.ChangeControlIQSettingsRequest)
			if parsed.Enabled != tc.enabled || parsed.WeightLbs != 150 || parsed.TotalDailyInsulinUnits != 75 {
				t.Errorf("parsed %+v", *parsed)
			}
		})
	}
}

func TestChangeControlIQSettingsRequestReadsALargeTotalDailyInsulinAsNegative(t *testing.T) {
	if got := control.NewChangeControlIQSettingsRequest(true, 150, 200).TotalDailyInsulinUnits; got != -56 {
		t.Errorf("200 units read back as %d, want -56", got)
	}
}

func TestChangeControlIQSettingsRequestFlagsEnabledByDefault(t *testing.T) {
	m := control.NewChangeControlIQSettingsRequest(true, 150, 75)
	if m.ChangeBitmaskRaw != 1 {
		t.Errorf("change bitmask %d, want 1", m.ChangeBitmaskRaw)
	}
	if want := []control.ChangeControlIQSettingsChangeBitmask{control.ChangeControlIQSettingsChangeBitmaskEnabled}; !reflect.DeepEqual(m.ChangeBitmask, want) {
		t.Errorf("change bitmask %v, want %v", m.ChangeBitmask, want)
	}
}

func TestChangeControlIQSettingsRequestChangeBitmaskIsTheLastByte(t *testing.T) {
	want := []control.ChangeControlIQSettingsChangeBitmask{
		control.ChangeControlIQSettingsChangeBitmaskWeight, control.ChangeControlIQSettingsChangeBitmaskTotalDailyInsulin,
	}
	m := control.NewChangeControlIQSettingsRequestWithBitmask(false, 171, 35, want)
	if got := hex.EncodeToString(m.Cargo()); got != "00ab00012306" {
		t.Errorf("cargo %s", got)
	}
	if m.ChangeBitmaskRaw != 6 {
		t.Errorf("change bitmask %d, want 6", m.ChangeBitmaskRaw)
	}
	parsed, err := control.NewChangeControlIQSettingsRequestFromCargo(m.Cargo())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(parsed.ChangeBitmask, want) {
		t.Errorf("parsed change bitmask %v, want %v", parsed.ChangeBitmask, want)
	}
}

func TestChangeControlIQSettingsRequestMatchesJar(t *testing.T) {
	parity.CheckClass(t, "ChangeControlIQSettingsRequest")
}

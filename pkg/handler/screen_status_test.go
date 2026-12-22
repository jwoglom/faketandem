package handler

import (
	"fmt"
	"testing"
	"time"

	"github.com/jwoglom/faketandem/pkg/pumpx2"
	"github.com/jwoglom/faketandem/pkg/settings"
	"github.com/jwoglom/faketandem/pkg/state"
)

func screenManager(t *testing.T) *settings.Manager {
	t.Helper()
	manager := settings.NewManager()
	settings.RegisterDefaults(manager)
	return manager
}

func wantFields(t *testing.T, parsed *pumpx2.ParsedMessage, want map[string]interface{}) {
	t.Helper()
	for k, v := range want {
		if got := fmt.Sprint(parsed.Cargo[k]); got != fmt.Sprint(v) {
			t.Errorf("%s.%s = %s, want %v", parsed.MessageType, k, got, v)
		}
	}
}

// TestHomeScreenMirrorFollowsDelivery: a driver that reads the basal icon (as
// controlX2 does) sees the pump suspend, resume and run a temp rate.
func TestHomeScreenMirrorFollowsDelivery(t *testing.T) {
	bridge := testBridge(t)
	h := NewScreenStatusHandler(bridge, screenManager(t), "HomeScreenMirrorRequest", homeScreenMirror)
	ps := state.NewPumpState()
	now := time.Now()

	cases := []struct {
		name  string
		stage func()
		want  map[string]interface{}
	}{
		{"profile basal", func() {}, map[string]interface{}{"basalStatusIconId": basalIconBasal, "apControlStateIconId": iconHidden, "cgmAlertIconId": cgmAlertNoError}},
		{"suspended", func() { ps.PumpingSuspended = true }, map[string]interface{}{"basalStatusIconId": basalIconSuspend}},
		{"suspended under Control-IQ", func() { ps.ClosedLoopEnabled = true }, map[string]interface{}{"apControlStateIconId": apIconSuspended}},
		{"Control-IQ", func() { ps.PumpingSuspended = false }, map[string]interface{}{"basalStatusIconId": basalIconBasal, "apControlStateIconId": apIconGray}},
		{"temp rate", func() {
			ps.ClosedLoopEnabled = false
			ps.Basal.TempBasalActive, ps.Basal.TempBasalRate = true, 1.2
			ps.Basal.TempBasalStart, ps.Basal.TempBasalEnd = now, now.Add(time.Hour)
		}, map[string]interface{}{"basalStatusIconId": basalIconTempRate}},
		{"zero temp rate", func() { ps.Basal.TempBasalRate = 0 }, map[string]interface{}{"basalStatusIconId": basalIconZeroTempRate}},
		{"high glucose", func() { ps.CGM.CurrentEGV = 401 }, map[string]interface{}{"cgmAlertIconId": cgmAlertHigh}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.stage()
			wantFields(t, handleAndParse(t, bridge, h, ps), c.want)
		})
	}
}

func TestCGMResponsesFollowState(t *testing.T) {
	bridge := testBridge(t)
	manager := screenManager(t)
	ps := state.NewPumpState()
	ps.CGM.CurrentEGV = 123

	for _, req := range []string{"CurrentEGVGuiDataRequest", "CurrentEgvGuiDataV2Request"} {
		parsed := handleAndParse(t, bridge, NewScreenStatusHandler(bridge, manager, req, egvGuiData), ps)
		wantFields(t, parsed, map[string]interface{}{"cgmReading": 123, "egvStatusId": egvStatusValid})
	}
	status := NewScreenStatusHandler(bridge, manager, "CGMStatusRequest", cgmSession)
	wantFields(t, handleAndParse(t, bridge, status, ps), map[string]interface{}{"sessionStateId": cgmSessionActive, "transmitterBatteryStatusId": transmitterBatteryOK})

	ps.CGM.SessionActive = false
	wantFields(t, handleAndParse(t, bridge, status, ps), map[string]interface{}{"sessionStateId": cgmSessionStopped})
	egv := NewScreenStatusHandler(bridge, manager, "CurrentEGVGuiDataRequest", egvGuiData)
	wantFields(t, handleAndParse(t, bridge, egv, ps), map[string]interface{}{"cgmReading": 0, "egvStatusId": egvStatusUnavailable})
}

// TestConfiguredResponseWins: a response set through /api/settings is answered
// as set, whatever the pump is doing.
func TestConfiguredResponseWins(t *testing.T) {
	bridge := testBridge(t)
	manager := screenManager(t)
	if err := manager.SetConfig("CurrentEGVGuiDataRequest", &settings.ResponseConfig{Mode: settings.ModeConstant, Value: map[string]interface{}{
		"bgReadingTimestampSeconds": 5, "cgmReading": 77, "egvStatusId": 1, "trendRate": 0,
	}}); err != nil {
		t.Fatal(err)
	}
	h := NewScreenStatusHandler(bridge, manager, "CurrentEGVGuiDataRequest", egvGuiData)
	wantFields(t, handleAndParse(t, bridge, h, state.NewPumpState()), map[string]interface{}{"cgmReading": 77, "bgReadingTimestampSeconds": 5})
}

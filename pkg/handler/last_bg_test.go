package handler

import (
	"testing"

	"github.com/jwoglom/faketandem/pkg/pumpx2"
	"github.com/jwoglom/faketandem/pkg/settings"
	"github.com/jwoglom/faketandem/pkg/state"
)

// TestLastBGMatchesPumpX2 answers with pumpX2's own LastBGResponseTest vectors.
func TestLastBGMatchesPumpX2(t *testing.T) {
	manager := screenManager(t)
	h := NewLastBGHandler(manager)
	answer := func(txID int) string {
		t.Helper()
		resp, err := h.HandleMessage(&pumpx2.ParsedMessage{TxID: txID, MessageType: "LastBGRequest"}, state.NewPumpState())
		if err != nil {
			t.Fatal(err)
		}
		return resp.NativeResponse.PacketsHex()[0]
	}

	if got, want := answer(3), "0003330307000000000000003117"; got != want {
		t.Errorf("default = %s, want %s", got, want)
	}
	set := func(value interface{}) {
		t.Helper()
		if err := manager.SetConfig("LastBGRequest", &settings.ResponseConfig{Mode: settings.ModeConstant, Value: map[string]interface{}{
			"bgTimestamp": float64(542807828), "bgValue": value, "bgSourceId": 0,
		}}); err != nil {
			t.Fatal(err)
		}
	}
	set(169)
	if got, want := answer(0xd7), "00d733d70714975a20a90000cc8f"; got != want {
		t.Errorf("configured = %s, want %s", got, want)
	}
	set(-1)
	if _, err := h.HandleMessage(&pumpx2.ParsedMessage{MessageType: "LastBGRequest"}, state.NewPumpState()); err == nil {
		t.Error("a negative BG was answered")
	}
}

package handler

import (
	"fmt"
	"strconv"

	"github.com/jwoglom/faketandem/pkg/protocol"
	"github.com/jwoglom/faketandem/pkg/pumpx2"
	"github.com/jwoglom/faketandem/pkg/settings"
	"github.com/jwoglom/faketandem/pkg/state"
)

// LastBGHandler answers LastBGRequest with the BG set in the settings, which is
// none by default. controlX2 offers no bolus until it has this answer.
type LastBGHandler struct {
	settingsManager *settings.Manager
}

// NewLastBGHandler creates a new last BG handler.
func NewLastBGHandler(manager *settings.Manager) *LastBGHandler {
	return &LastBGHandler{settingsManager: manager}
}

// MessageType returns the message type this handler processes.
func (h *LastBGHandler) MessageType() string { return "LastBGRequest" }

// RequiresAuth returns true.
func (h *LastBGHandler) RequiresAuth() bool { return true }

// HandleMessage answers with the configured BG.
func (h *LastBGHandler) HandleMessage(msg *pumpx2.ParsedMessage, _ *state.PumpState) (*Response, error) {
	values, err := h.settingsManager.GetResponse(h.MessageType())
	if err != nil {
		return nil, fmt.Errorf("failed to get settings response: %w", err)
	}
	fields := make(map[string]uint32, 3)
	for name, max := range map[string]float64{"bgTimestamp": 1<<32 - 1, "bgValue": 1<<16 - 1, "bgSourceId": 1<<8 - 1} {
		v, err := strconv.ParseFloat(fmt.Sprint(values[name]), 64)
		if err != nil || v < 0 || v > max {
			return nil, fmt.Errorf("LastBGResponse %s is %v", name, values[name])
		}
		fields[name] = uint32(v)
	}
	response, err := protocol.BuildLastBGResponse(uint8(msg.TxID), fields["bgTimestamp"], uint16(fields["bgValue"]), uint8(fields["bgSourceId"]))
	if err != nil {
		return nil, fmt.Errorf("failed to build LastBGResponse: %w", err)
	}
	return &Response{NativeResponse: response, Immediate: true}, nil
}

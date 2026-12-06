package handler

import (
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math"

	"github.com/jwoglom/faketandem/pkg/pumpx2"
	"github.com/jwoglom/faketandem/pkg/state"

	"github.com/jwoglom/faketandem/pkg/log"
)

// basalModifiedBitmask values reported by CurrentBasalStatusResponse. See the
// discussion in CurrentBasalStatusHandler.HandleMessage for how these were
// established and what is still unconfirmed.
const (
	// basalModifiedSuspend reports that insulin delivery is suspended.
	basalModifiedSuspend = 0x01
	// basalModifiedTempRate reports that a temp rate is in effect.
	basalModifiedTempRate = 0x02
)

// CurrentBolusStatusHandler returns dynamic bolus status from pump state
type CurrentBolusStatusHandler struct {
	bridge *pumpx2.Bridge
}

// NewCurrentBolusStatusHandler creates a new current bolus status handler
func NewCurrentBolusStatusHandler(bridge *pumpx2.Bridge) *CurrentBolusStatusHandler {
	return &CurrentBolusStatusHandler{bridge: bridge}
}

// MessageType returns the message type this handler processes
func (h *CurrentBolusStatusHandler) MessageType() string {
	return "CurrentBolusStatusRequest"
}

// RequiresAuth returns true
func (h *CurrentBolusStatusHandler) RequiresAuth() bool {
	return true
}

// HandleMessage returns dynamic bolus status from pump state
func (h *CurrentBolusStatusHandler) HandleMessage(msg *pumpx2.ParsedMessage, pumpState *state.PumpState) (*Response, error) {
	pumpState.RLock()
	bolus := *pumpState.Bolus
	currentTime := pumpState.CurrentTime
	pumpState.RUnlock()

	// CurrentBolusStatusResponse(int statusId, int bolusId, long timestamp,
	// long requestedVolume, int bolusSourceId, int bolusTypeBitmask)
	//
	// timestamp is the bolus's DELIVERY START, in pump-epoch seconds (seconds
	// since 2008-01-01), not a Unix timestamp and not "now": drivers use it as
	// the start of the dose they report. Emitting time.Now().Unix() here put
	// the delivery start ~38 years in the future.
	cargo := map[string]interface{}{}
	if bolus.Active {
		startTime := bolus.StartTime
		if startTime.IsZero() {
			startTime = currentTime
		}
		cargo["statusId"] = 1
		cargo["bolusId"] = bolus.BolusID
		cargo["timestamp"] = pumpState.PumpTimeFor(startTime)
		cargo["requestedVolume"] = int(bolus.UnitsTotal * 1000)
		cargo["bolusSourceId"] = bolus.SourceID
		cargo["bolusTypeBitmask"] = bolus.TypeBitmask
	} else {
		cargo["statusId"] = 0
		cargo["bolusId"] = 0
		cargo["timestamp"] = pumpState.PumpTimeFor(currentTime)
		cargo["requestedVolume"] = 0
		cargo["bolusSourceId"] = 0
		cargo["bolusTypeBitmask"] = 0
	}

	log.Debugf("CurrentBolusStatus: active=%v, bolusId=%v", bolus.Active, cargo["bolusId"])

	response, err := h.bridge.EncodeMessage(msg.TxID, "CurrentBolusStatusResponse", cargo)
	if err != nil {
		return nil, fmt.Errorf("failed to encode CurrentBolusStatusResponse: %w", err)
	}

	return &Response{
		ResponseMessage: response,
		Immediate:       true,
	}, nil
}

// CurrentBasalStatusHandler returns dynamic basal status from pump state
type CurrentBasalStatusHandler struct {
	bridge *pumpx2.Bridge
}

// NewCurrentBasalStatusHandler creates a new current basal status handler
func NewCurrentBasalStatusHandler(bridge *pumpx2.Bridge) *CurrentBasalStatusHandler {
	return &CurrentBasalStatusHandler{bridge: bridge}
}

// MessageType returns the message type this handler processes
func (h *CurrentBasalStatusHandler) MessageType() string {
	return "CurrentBasalStatusRequest"
}

// RequiresAuth returns true
func (h *CurrentBasalStatusHandler) RequiresAuth() bool {
	return true
}

// HandleMessage returns dynamic basal status from pump state
func (h *CurrentBasalStatusHandler) HandleMessage(msg *pumpx2.ParsedMessage, pumpState *state.PumpState) (*Response, error) {
	pumpState.RLock()
	basal := *pumpState.Basal
	suspended := pumpState.PumpingSuspended
	pumpState.RUnlock()

	// basalModifiedBitmask semantics: 0x01 = suspended, 0x02 = temp rate,
	// anything else = ordinary profile basal.
	//
	// pumpX2's CurrentBasalStatusResponse carries this as an opaque int and
	// defines no enum, so it was previously read as "0x01 = temp, 0x02 =
	// suspend" here -- the exact inverse of how TandemKit decodes it, which
	// made every suspend look like a temp basal to the driver and vice versa.
	// The ordering above is the one supported by real captured pump traffic in
	// pumpX2's own btsnoop logs (scripts/discord-switchkill/parse-stdout.log):
	// CurrentBasalStatusResponse[basalModifiedBitmask=1, currentBasalRate=0,
	// profileBasalRate=1000] appears alongside a TempRateResponse[active=false]
	// and a HomeScreenMirrorResponse[basalStatusIcon=4] (= BasalStatusIcon
	// .SUSPEND) in the same exchange -- i.e. bit 0x01 on a *suspended* pump
	// with no temp rate running. pumpX2's own unit fixture agrees in shape
	// (profileBasalRate=800, currentBasalRate=0, bitmask=1).
	//
	// TODO: bit 0x02 == temp rate is inferred from TandemKit's decoding and is
	// NOT directly attested -- no capture we have contains a pump with a temp
	// rate running. A real Tandem Mobi capture taken during an active temp rate
	// must confirm it. Note also that this is treated as an enumerated value,
	// not a true bitmask: suspend wins when a temp rate is also active, because
	// OR-ing both bits produces 0x03, which TandemKit maps to plain basal.
	currentRate := basal.CurrentRate
	basalModifiedBitmask := 0
	if basal.TempBasalActive {
		currentRate = basal.TempBasalRate
		basalModifiedBitmask = basalModifiedTempRate
	}
	if suspended {
		currentRate = 0
		basalModifiedBitmask = basalModifiedSuspend
	}

	// CurrentBasalStatusResponse(long profileBasalRate, long currentBasalRate,
	// int basalModifiedBitmask)
	cargo := map[string]interface{}{
		"profileBasalRate":     int(basal.CurrentRate * 1000),
		"currentBasalRate":     int(currentRate * 1000),
		"basalModifiedBitmask": basalModifiedBitmask,
	}

	log.Debugf("CurrentBasalStatus: profileRate=%v, currentRate=%v, suspended=%v",
		basal.CurrentRate, currentRate, suspended)

	response, err := h.bridge.EncodeMessage(msg.TxID, "CurrentBasalStatusResponse", cargo)
	if err != nil {
		return nil, fmt.Errorf("failed to encode CurrentBasalStatusResponse: %w", err)
	}

	return &Response{
		ResponseMessage: response,
		Immediate:       true,
	}, nil
}

// TempRateStatusHandler returns dynamic temp rate status from pump state
type TempRateStatusHandler struct {
	bridge *pumpx2.Bridge
}

// NewTempRateStatusHandler creates a new temp rate status handler
func NewTempRateStatusHandler(bridge *pumpx2.Bridge) *TempRateStatusHandler {
	return &TempRateStatusHandler{bridge: bridge}
}

// MessageType returns the message type this handler processes
func (h *TempRateStatusHandler) MessageType() string {
	return "TempRateStatusRequest"
}

// RequiresAuth returns true
func (h *TempRateStatusHandler) RequiresAuth() bool {
	return true
}

// HandleMessage returns the temp rate in force, from pump state.
//
// TempRateStatusResponse has only a raw byte[] constructor, so the 16 bytes
// are built here in the order pumpX2 parses them: active, tempRateId (u16),
// percentage, startTimeRaw (pump-epoch seconds, u32), secondsSincePumpReset
// (u32) and duration (u32), all little-endian.
//
// As in TempRateResponse, duration's unit is undocumented and no capture of an
// active temp rate settles it; seconds is used, as there. Every temp-rate field
// is zero once the temp rate is over, and the time since reset is always the
// pump's own.
func (h *TempRateStatusHandler) HandleMessage(msg *pumpx2.ParsedMessage, pumpState *state.PumpState) (*Response, error) {
	temp := pumpState.GetTempRate()

	raw := make([]byte, 16)
	if temp.Active {
		raw[0] = 1
		binary.LittleEndian.PutUint16(raw[1:3], uint16(temp.TempRateID))
		raw[3] = byte(temp.Percent)
		binary.LittleEndian.PutUint32(raw[4:8], pumpState.PumpTimeFor(temp.StartTime))
		if !temp.EndTime.IsZero() && !temp.StartTime.IsZero() {
			binary.LittleEndian.PutUint32(raw[12:16], uint32(temp.EndTime.Sub(temp.StartTime).Seconds()))
		}
	}
	binary.LittleEndian.PutUint32(raw[8:12], pumpState.GetTimeSinceReset())

	cargo := map[string]interface{}{
		"raw": hex.EncodeToString(raw),
	}

	response, err := h.bridge.EncodeMessage(msg.TxID, "TempRateStatusResponse", cargo)
	if err != nil {
		return nil, fmt.Errorf("failed to encode TempRateStatusResponse: %w", err)
	}

	return &Response{
		ResponseMessage: response,
		Immediate:       true,
	}, nil
}

// InsulinStatusHandler returns dynamic insulin/reservoir status from pump state
type InsulinStatusHandler struct {
	bridge *pumpx2.Bridge
}

// NewInsulinStatusHandler creates a new insulin status handler
func NewInsulinStatusHandler(bridge *pumpx2.Bridge) *InsulinStatusHandler {
	return &InsulinStatusHandler{bridge: bridge}
}

// MessageType returns the message type this handler processes
func (h *InsulinStatusHandler) MessageType() string {
	return "InsulinStatusRequest"
}

// RequiresAuth returns true
func (h *InsulinStatusHandler) RequiresAuth() bool {
	return true
}

// HandleMessage returns dynamic insulin status
func (h *InsulinStatusHandler) HandleMessage(msg *pumpx2.ParsedMessage, pumpState *state.PumpState) (*Response, error) {
	// InsulinStatusResponse(long currentInsulinAmount, boolean isEstimate,
	// long insulinLowAmount)
	//
	// currentInsulinAmount is WHOLE UNITS, not hundredths. Both decoders read
	// it straight through with no scaling -- TandemKit's fetchReservoirStatus
	// does "Double(response.currentInsulinAmount)" -- and the real captures in
	// TandemKit's PumpingSuspendedHistoryLogTests (whose insulinAmount field is
	// documented as byte-identical to this one) carry 31/150/180 for a 200-unit
	// cartridge. Scaling by 100 here reported a 137 U reservoir as 13699 U.
	pumpState.RLock()
	cargo := map[string]interface{}{
		"currentInsulinAmount": int(pumpState.Reservoir.CurrentUnits),
		"isEstimate":           0,
		"insulinLowAmount":     0,
	}
	pumpState.RUnlock()

	response, err := h.bridge.EncodeMessage(msg.TxID, "InsulinStatusResponse", cargo)
	if err != nil {
		return nil, fmt.Errorf("failed to encode InsulinStatusResponse: %w", err)
	}

	return &Response{
		ResponseMessage: response,
		Immediate:       true,
	}, nil
}

// CurrentBatteryHandler returns dynamic battery status from pump state
type CurrentBatteryHandler struct {
	bridge  *pumpx2.Bridge
	msgType string
	resType string
}

// NewCurrentBatteryHandler creates a battery handler for V1 or V2
func NewCurrentBatteryHandler(bridge *pumpx2.Bridge, version string) *CurrentBatteryHandler {
	return &CurrentBatteryHandler{
		bridge:  bridge,
		msgType: "CurrentBattery" + version + "Request",
		resType: "CurrentBattery" + version + "Response",
	}
}

// MessageType returns the message type this handler processes
func (h *CurrentBatteryHandler) MessageType() string {
	return h.msgType
}

// RequiresAuth returns true
func (h *CurrentBatteryHandler) RequiresAuth() bool {
	return true
}

// HandleMessage returns dynamic battery status
func (h *CurrentBatteryHandler) HandleMessage(msg *pumpx2.ParsedMessage, pumpState *state.PumpState) (*Response, error) {
	pumpState.RLock()
	batteryPercent := pumpState.Battery.Percentage
	charging := pumpState.Battery.Charging
	pumpState.RUnlock()

	// CurrentBatteryV1Response(int currentBatteryAbc, int currentBatteryIbc)
	// CurrentBatteryV2Response(int currentBatteryAbc, int currentBatteryIbc,
	// int chargingStatus, int unknown1, int unknown2, int unknown3, int unknown4)
	// Neither constructor has a boolean charging field.
	var cargo map[string]interface{}
	if h.resType == "CurrentBatteryV2Response" {
		chargingStatus := 0
		if charging {
			chargingStatus = 1
		}
		cargo = map[string]interface{}{
			"currentBatteryAbc": batteryPercent,
			"currentBatteryIbc": batteryPercent,
			"chargingStatus":    chargingStatus,
			"unknown1":          0,
			"unknown2":          0,
			"unknown3":          0,
			"unknown4":          0,
		}
	} else {
		cargo = map[string]interface{}{
			"currentBatteryAbc": batteryPercent,
			"currentBatteryIbc": batteryPercent,
		}
	}

	response, err := h.bridge.EncodeMessage(msg.TxID, h.resType, cargo)
	if err != nil {
		return nil, fmt.Errorf("failed to encode %s: %w", h.resType, err)
	}

	return &Response{
		ResponseMessage: response,
		Immediate:       true,
	}, nil
}

// ControlIQIOBHandler returns dynamic IOB from pump state
type ControlIQIOBHandler struct {
	bridge  *pumpx2.Bridge
	msgType string
	resType string
}

// NewControlIQIOBHandler creates an IOB handler
func NewControlIQIOBHandler(bridge *pumpx2.Bridge, msgType string) *ControlIQIOBHandler {
	resType := msgType[:len(msgType)-7] + "Response"
	return &ControlIQIOBHandler{bridge: bridge, msgType: msgType, resType: resType}
}

// MessageType returns the message type
func (h *ControlIQIOBHandler) MessageType() string { return h.msgType }

// RequiresAuth returns true
func (h *ControlIQIOBHandler) RequiresAuth() bool { return true }

// HandleMessage returns dynamic IOB
func (h *ControlIQIOBHandler) HandleMessage(msg *pumpx2.ParsedMessage, pumpState *state.PumpState) (*Response, error) {
	iob := pumpState.ReadIOB()
	milliunits := func(units float64) int64 { return int64(math.Round(units * 1000)) }
	timeRemaining := int64(iob.TimeRemaining.Seconds())

	// ControlIQIOBResponse(long mudaliarIOB, long timeRemainingSeconds,
	// long mudaliarTotalIOB, long swan6hrIOB, int iobType)
	// NonControlIQIOBResponse(long iob, long timeRemaining, long totalIOB)
	var cargo map[string]interface{}
	if h.resType == "ControlIQIOBResponse" {
		cargo = map[string]interface{}{
			"mudaliarIOB":          milliunits(iob.Mudaliar),
			"timeRemainingSeconds": timeRemaining,
			"mudaliarTotalIOB":     milliunits(iob.MudaliarTotal),
			"swan6hrIOB":           milliunits(iob.Swan6Hr),
			"iobType":              iob.Type,
		}
	} else {
		cargo = map[string]interface{}{
			"iob":           milliunits(iob.Mudaliar),
			"timeRemaining": timeRemaining,
			"totalIOB":      milliunits(iob.MudaliarTotal),
		}
	}

	response, err := h.bridge.EncodeMessage(msg.TxID, h.resType, cargo)
	if err != nil {
		return nil, fmt.Errorf("failed to encode %s: %w", h.resType, err)
	}

	return &Response{
		ResponseMessage: response,
		Immediate:       true,
	}, nil
}

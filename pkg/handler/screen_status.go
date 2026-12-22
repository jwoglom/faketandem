package handler

import (
	"time"

	"github.com/jwoglom/faketandem/pkg/pumpx2"
	"github.com/jwoglom/faketandem/pkg/settings"
	"github.com/jwoglom/faketandem/pkg/state"
)

// Icon and status ids of the home screen and CGM responses (pumpX2's enums of
// the same names).
const (
	iconHidden = 200

	basalIconBasal        = 0
	basalIconZeroBasal    = 1
	basalIconTempRate     = 2
	basalIconZeroTempRate = 3
	basalIconSuspend      = 4

	apIconGray      = 0
	apIconSuspended = 1

	bolusIconBolus = 0

	cgmAlertLow     = 16
	cgmAlertHigh    = 17
	cgmAlertNoError = 255

	egvStatusValid       = 1
	egvStatusLow         = 2
	egvStatusHigh        = 3
	egvStatusUnavailable = 4

	cgmSessionStopped = 0
	cgmSessionActive  = 2

	transmitterBatteryUnavailable = 0
	transmitterBatteryOK          = 3

	// A Dexcom sensor reports outside this range as LOW and HIGH.
	egvLowest  = 40
	egvHighest = 400
	egvPeriod  = 5 * time.Minute
)

// ScreenStatusHandler answers what the pump's screen shows (the home screen's
// icons, the CGM reading and session) from pump state. A response configured
// through /api/settings wins over it.
type ScreenStatusHandler struct {
	configured *GenericSettingsHandler
	values     func(*state.PumpState) map[string]interface{}
}

// NewScreenStatusHandler creates the handler for one of the screen's requests.
func NewScreenStatusHandler(bridge *pumpx2.Bridge, manager *settings.Manager, messageType string, values func(*state.PumpState) map[string]interface{}) *ScreenStatusHandler {
	return &ScreenStatusHandler{
		configured: NewGenericSettingsHandler(bridge, manager, messageType, true),
		values:     values,
	}
}

// MessageType returns the message type this handler processes
func (h *ScreenStatusHandler) MessageType() string {
	return h.configured.MessageType()
}

// RequiresAuth returns true
func (h *ScreenStatusHandler) RequiresAuth() bool {
	return true
}

// HandleMessage answers from pump state, or as configured
func (h *ScreenStatusHandler) HandleMessage(msg *pumpx2.ParsedMessage, pumpState *state.PumpState) (*Response, error) {
	if h.configured.settingsManager.IsConfigured(h.MessageType()) {
		return h.configured.HandleMessage(msg, pumpState)
	}
	return h.configured.respond(msg, h.values(pumpState))
}

// homeScreenMirror is HomeScreenMirrorResponse's fields. The ids shown with no
// CGM and Control-IQ off (hidden icons 200, cgmAlertIcon 255) and the suspend
// icon are those of real captures (pumpX2 HomeScreenMirrorResponseTest and
// scripts/discord-switchkill). Control-IQ's own basal icons (increased,
// attenuated) are not modeled.
func homeScreenMirror(ps *state.PumpState) map[string]interface{} {
	temp := ps.GetTempRate()
	ps.RLock()
	defer ps.RUnlock()

	basal := basalIconBasal
	switch {
	case ps.PumpingSuspended:
		basal = basalIconSuspend
	case temp.Active && ps.Basal.TempBasalRate == 0:
		basal = basalIconZeroTempRate
	case temp.Active:
		basal = basalIconTempRate
	case ps.Basal.CurrentRate == 0:
		basal = basalIconZeroBasal
	}

	ap := iconHidden
	if ps.ClosedLoopEnabled {
		ap = apIconGray
		if ps.PumpingSuspended {
			ap = apIconSuspended
		}
	}

	bolus := iconHidden
	if ps.Bolus.Active {
		bolus = bolusIconBolus
	}

	alert := cgmAlertNoError
	if ps.CGM.SessionActive {
		switch {
		case ps.CGM.CurrentEGV < egvLowest:
			alert = cgmAlertLow
		case ps.CGM.CurrentEGV > egvHighest:
			alert = cgmAlertHigh
		}
	}

	return map[string]interface{}{
		"cgmTrendIconId":           0,
		"cgmAlertIconId":           alert,
		"statusIcon0Id":            iconHidden,
		"statusIcon1Id":            iconHidden,
		"bolusStatusIconId":        bolus,
		"basalStatusIconId":        basal,
		"apControlStateIconId":     ap,
		"remainingInsulinPlusIcon": false,
		"cgmDisplayData":           ps.CGM.SessionActive,
	}
}

// egvGuiData is the fields of CurrentEGVGuiDataResponse and its V2: the reading
// of the CGM's latest 5-minute period, or UNAVAILABLE with no session.
func egvGuiData(ps *state.PumpState) map[string]interface{} {
	ps.RLock()
	cgm, now := *ps.CGM, ps.CurrentTime
	ps.RUnlock()

	if !cgm.SessionActive {
		return map[string]interface{}{
			"bgReadingTimestampSeconds": 0,
			"cgmReading":                0,
			"egvStatusId":               egvStatusUnavailable,
			"trendRate":                 0,
		}
	}
	status := egvStatusValid
	switch {
	case cgm.CurrentEGV < egvLowest:
		status = egvStatusLow
	case cgm.CurrentEGV > egvHighest:
		status = egvStatusHigh
	}
	return map[string]interface{}{
		"bgReadingTimestampSeconds": ps.PumpTimeFor(now.Truncate(egvPeriod)),
		"cgmReading":                cgm.CurrentEGV,
		"egvStatusId":               status,
		"trendRate":                 0,
	}
}

// cgmSession is the fields CGMStatusResponse and CgmStatusV2Response share.
func cgmSession(ps *state.PumpState) map[string]interface{} {
	ps.RLock()
	active := ps.CGM.SessionActive
	ps.RUnlock()

	session, battery := cgmSessionStopped, transmitterBatteryUnavailable
	if active {
		session, battery = cgmSessionActive, transmitterBatteryOK
	}
	return map[string]interface{}{
		"sessionStateId":             session,
		"lastCalibrationTimestamp":   0,
		"sensorStartedTimestamp":     0,
		"transmitterBatteryStatusId": battery,
	}
}

func cgmStatusV2(ps *state.PumpState) map[string]interface{} {
	cargo := cgmSession(ps)
	ps.RLock()
	sensor := ps.CGM.SensorType
	ps.RUnlock()
	cargo["sessionDurationSeconds"] = 0
	cargo["sessionTimeRemainingSeconds"] = 0
	cargo["cgmSensorTypeId"] = sensor
	cargo["gracePeriod"] = false
	return cargo
}

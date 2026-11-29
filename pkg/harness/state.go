package harness

import (
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/jwoglom/faketandem/pkg/bluetooth"
	"github.com/jwoglom/faketandem/pkg/state"

	"github.com/jwoglom/faketandem/pkg/log"
)

// historySnapshotLimit bounds how many history-log records the snapshot
// carries. A scenario asserting on history reads the tail; the full log is
// available through the protocol's own HistoryLog messages.
const historySnapshotLimit = 50

// Snapshot is the harness's view of the whole pump: everything a driver could
// observe through the protocol, plus the pump-side truth behind it.
type Snapshot struct {
	Identity   identitySnapshot   `json:"identity"`
	Clock      clockBody          `json:"clock"`
	Auth       authSnapshot       `json:"auth"`
	Connection connectionSnapshot `json:"connection"`
	Basal      basalSnapshot      `json:"basal"`
	BasalCycle basalCycleSnapshot `json:"basal_cycle"`
	Bolus      bolusSnapshot      `json:"bolus"`
	LastBolus  *lastBolusSnapshot `json:"last_bolus"`
	ControlIQ  controlIQSnapshot  `json:"control_iq"`
	Limits     limitsSnapshot     `json:"limits"`
	Insulin    insulinSnapshot    `json:"insulin"`
	Battery    batterySnapshot    `json:"battery"`
	CGM        cgmSnapshot        `json:"cgm"`
	// Alerts is every standing notification: alerts, alarms, malfunctions,
	// reminders and CGM alerts, each with the bit it sets.
	Alerts []alertSnapshot `json:"alerts"`
	// Notifications is the live bitmask of each category, as its status
	// response carries it, and the names of the bits it sets.
	Notifications notificationsSnapshot `json:"notifications"`
	// Refusals are the pump refusals that are on (see state.Refusals).
	Refusals state.Refusals `json:"refusals"`
	// AlarmsHistory is every alarm that has been raised and cleared, with the
	// instant it was cleared. Alerts only ever reports what is standing now, so
	// without this an alarm that came and went left nothing a timeline could
	// place an interval from.
	AlarmsHistory []clearedAlarmSnapshot `json:"alarms_history"`
	// WorkflowMode is the cartridge procedure the pump has open: none,
	// change_cartridge or fill_tubing.
	WorkflowMode string `json:"workflow_mode"`
	// FillTubingButtonDown is whether the pump's button is held in fill tubing mode.
	FillTubingButtonDown bool `json:"fill_tubing_button_down"`
	// Cartridge is the rest of a cartridge change, tubing fill and cannula fill: the load state
	// LoadStatusResponse reports, and the procedures' timings.
	Cartridge state.CartridgeSnapshot `json:"cartridge"`
	// IDPProfiles are the insulin delivery profiles in slot order; slot 0 is active.
	IDPProfiles []state.IDPProfile `json:"idp_profiles"`
	History     historySnapshot    `json:"history"`
	RequestLog  requestLogSnapshot `json:"request_log"`
}

type identitySnapshot struct {
	SerialNumber    string `json:"serial_number"`
	Model           string `json:"model"`
	FirmwareVersion string `json:"firmware_version"`
	APIVersionMajor int    `json:"api_version_major"`
	APIVersionMinor int    `json:"api_version_minor"`
}

type authSnapshot struct {
	Authenticated      bool   `json:"authenticated"`
	PairingCode        string `json:"pairing_code"`
	LongTermKeyPresent bool   `json:"long_term_key_present"`
	PairingState       string `json:"pairing_state"`
}

type connectionSnapshot struct {
	Connected bool `json:"connected"`
	// RadioEnabled is reported only for transports that can switch their radio
	// (the virtual link); it reads true for the real BLE transport.
	RadioEnabled bool `json:"radio_enabled"`
	// Subscribed lists the characteristics the attached central has
	// subscribed to (CURRENT_STATUS, QUALIFYING_EVENTS, ...). A central is
	// connected before it has re-subscribed, and a notification sent in
	// between is dropped. Absent for a transport that cannot tell.
	Subscribed *[]string `json:"subscribed,omitempty"`
}

type basalSnapshot struct {
	ProfileRate      float64 `json:"profile_rate"`
	CurrentRate      float64 `json:"current_rate"`
	Suspended        bool    `json:"suspended"`
	SuspendReason    string  `json:"suspend_reason,omitempty"`
	TempActive       bool    `json:"temp_active"`
	TempRate         float64 `json:"temp_rate"`
	TempPercent      int     `json:"temp_percent"`
	TempStart        string  `json:"temp_start,omitempty"`
	TempEnd          string  `json:"temp_end,omitempty"`
	TempRateID       int     `json:"temp_rate_id"`
	TempPumpTimeSecs uint32  `json:"temp_start_pump_seconds,omitempty"`
}

// basalCycleSnapshot is the 5-minute basal cycle (basal_cycle_enabled): when
// the next BasalDelivery record is due, and what the latest one said.
type basalCycleSnapshot struct {
	Enabled              bool    `json:"enabled"`
	NextCycle            string  `json:"next_cycle,omitempty"`
	NextCyclePumpSeconds uint32  `json:"next_cycle_pump_seconds,omitempty"`
	LatestCycle          string  `json:"latest_cycle,omitempty"`
	Rate                 float64 `json:"rate"`
	Source               int     `json:"source"`
	DailyTotalBasal      float64 `json:"daily_total_basal"`
	PCM                  int     `json:"pcm"`
	CGMAvailable         bool    `json:"cgm_available"`
	// ControlIQAlgorithmRate is negative while Control-IQ runs the profile rate.
	ControlIQAlgorithmRate float64 `json:"controliq_algorithm_rate"`
}

type bolusSnapshot struct {
	Active             bool    `json:"active"`
	Stalled            bool    `json:"stalled"`
	BolusID            uint32  `json:"bolus_id"`
	UnitsTotal         float64 `json:"units_total"`
	UnitsDelivered     float64 `json:"units_delivered"`
	SourceID           int     `json:"source_id"`
	TypeBitmask        int     `json:"type_bitmask"`
	StartTime          string  `json:"start_time,omitempty"`
	StartPumpSeconds   uint32  `json:"start_pump_seconds,omitempty"`
	RateUnitsPerSecond float64 `json:"rate_units_per_second"`
}

type lastBolusSnapshot struct {
	BolusID           uint32  `json:"bolus_id"`
	RequestedUnits    float64 `json:"requested_units"`
	DeliveredUnits    float64 `json:"delivered_units"`
	SourceID          int     `json:"source_id"`
	TypeBitmask       int     `json:"type_bitmask"`
	EndReasonID       int     `json:"end_reason_id"`
	EndTime           string  `json:"end_time"`
	EndPumpSeconds    uint32  `json:"end_pump_seconds"`
	SecondsSinceReset uint32  `json:"seconds_since_reset"`
}

type controlIQSnapshot struct {
	ClosedLoopEnabled bool `json:"closed_loop_enabled"`
	Mode              int  `json:"mode"`
	Weight            int  `json:"weight"`
	TotalDailyInsulin int  `json:"total_daily_insulin"`
}

// limitsSnapshot is the pump's delivery limits, in milliunits (per hour for basal).
type limitsSnapshot struct {
	MaxBolusMilliunits        int `json:"max_bolus_milliunits"`
	MaxBolusDefaultMilliunits int `json:"max_bolus_default_milliunits"`
	MaxBasalMilliunits        int `json:"max_basal_milliunits"`
	MaxBasalDefaultMilliunits int `json:"max_basal_default_milliunits"`
}

type insulinSnapshot struct {
	ReservoirUnits float64 `json:"reservoir_units"`
	ReservoirMax   float64 `json:"reservoir_max"`
	// IOB is the one the pump shows: MudaliarIOB, bolus insulin alone, with
	// Control-IQ off (iob_type 0), and Swan6HrIOB, which also counts basal above
	// and below the profile, with it on (iob_type 1).
	IOB         float64 `json:"iob"`
	IOBType     int     `json:"iob_type"`
	MudaliarIOB float64 `json:"mudaliar_iob"`
	Swan6HrIOB  float64 `json:"swan_iob"`
	TDD         float64 `json:"tdd"`
}

type batterySnapshot struct {
	Percentage int  `json:"percentage"`
	Charging   bool `json:"charging"`
}

type cgmSnapshot struct {
	SensorType    int    `json:"sensor_type"`
	SessionActive bool   `json:"session_active"`
	CurrentEGV    int    `json:"current_egv"`
	TransmitterID string `json:"transmitter_id"`
}

type alertSnapshot struct {
	ID       uint32 `json:"id"`
	Type     int    `json:"type"`
	TypeName string `json:"type_name"`
	Priority int    `json:"priority"`
	Message  string `json:"message"`
	// Time is the true instant the alarm was raised, on the pump's Clock;
	// PumpSeconds is the same instant as the wire carries it.
	Time         string `json:"time"`
	PumpSeconds  uint32 `json:"pump_seconds"`
	Acknowledged bool   `json:"acknowledged"`
	// Category, Bit and Name are the status bitmask the alert sets and
	// pumpX2's name for its bit; category "none" sets none.
	Category string `json:"category"`
	Bit      uint   `json:"bit"`
	Name     string `json:"name"`
	FaultID  uint32 `json:"fault_id,omitempty"`
}

// notificationsSnapshot is each category's live bitmask.
type notificationsSnapshot struct {
	Alert       notificationMaskSnapshot `json:"alert"`
	Alarm       notificationMaskSnapshot `json:"alarm"`
	Malfunction notificationMaskSnapshot `json:"malfunction"`
	Reminder    notificationMaskSnapshot `json:"reminder"`
	CGMAlert    notificationMaskSnapshot `json:"cgm_alert"`
}

type notificationMaskSnapshot struct {
	// Bitmask is the 64-bit mask, as a decimal string so JSON keeps every bit.
	Bitmask string   `json:"bitmask"`
	Names   []string `json:"names"`
}

func notificationMask(ps *state.PumpState, c state.NotificationCategory) notificationMaskSnapshot {
	mask := ps.NotificationBitmask(c)
	names := make([]string, 0)
	for bit := uint(0); bit < 64; bit++ {
		if mask&(uint64(1)<<bit) != 0 {
			names = append(names, state.NotificationName(c, bit))
		}
	}
	return notificationMaskSnapshot{Bitmask: strconv.FormatUint(mask, 10), Names: names}
}

func notificationsOf(ps *state.PumpState) notificationsSnapshot {
	return notificationsSnapshot{
		Alert:       notificationMask(ps, state.NotificationAlert),
		Alarm:       notificationMask(ps, state.NotificationAlarm),
		Malfunction: notificationMask(ps, state.NotificationMalfunction),
		Reminder:    notificationMask(ps, state.NotificationReminder),
		CGMAlert:    notificationMask(ps, state.NotificationCGMAlert),
	}
}

func alertSnapshotOf(ps *state.PumpState, a state.Alert) alertSnapshot {
	return alertSnapshot{
		ID:           a.ID,
		Type:         int(a.Type),
		TypeName:     a.TypeName(),
		Priority:     int(a.Priority),
		Message:      a.Message,
		Time:         formatTime(a.Timestamp),
		PumpSeconds:  pumpTimeOrZero(ps, a.Timestamp),
		Acknowledged: a.Acknowledged,
		Category:     a.Category.String(),
		Bit:          a.Bit,
		Name:         a.Name(),
		FaultID:      a.FaultID,
	}
}

// clearedAlarmSnapshot is an alarm that stood and has since been cleared, with
// both ends of the interval.
type clearedAlarmSnapshot struct {
	ID                 uint32 `json:"id"`
	Type               int    `json:"type"`
	TypeName           string `json:"type_name"`
	Priority           int    `json:"priority"`
	Message            string `json:"message"`
	Time               string `json:"time"`
	PumpSeconds        uint32 `json:"pump_seconds"`
	ClearedTime        string `json:"cleared_time"`
	ClearedPumpSeconds uint32 `json:"cleared_pump_seconds"`
	Category           string `json:"category"`
	Bit                uint   `json:"bit"`
	Name               string `json:"name"`
}

type requestLogSnapshot struct {
	Entries int `json:"entries"`
	LastSeq int `json:"last_seq"`
}

func (h *Harness) handleState(w http.ResponseWriter, r *http.Request) {
	if h.pumpState == nil {
		writeError(w, http.StatusInternalServerError, "no pump state attached")
		return
	}

	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, h.Snapshot())

	case http.MethodPut, http.MethodPatch:
		var body stateUpdate
		if err := decodeBody(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, "%v", err)
			return
		}
		if body.WorkflowMode != nil {
			if _, ok := state.ParseWorkflowMode(*body.WorkflowMode); !ok {
				writeError(w, http.StatusBadRequest, "unknown workflow_mode %q", *body.WorkflowMode)
				return
			}
		}
		if err := body.validate(); err != nil {
			writeError(w, http.StatusBadRequest, "%v", err)
			return
		}
		if body.IDPProfiles != nil && len(*body.IDPProfiles) > state.MaxIDPProfiles {
			writeError(w, http.StatusBadRequest, "%d idp_profiles; a pump holds at most %d", len(*body.IDPProfiles), state.MaxIDPProfiles)
			return
		}
		applied := h.applyStateUpdate(body)
		log.Infof("harness: applied state update: %v", applied)
		writeJSON(w, http.StatusOK, map[string]interface{}{
			"applied": applied,
			"state":   h.Snapshot(),
		})

	default:
		writeError(w, http.StatusMethodNotAllowed, "method %s not allowed on /api/state", r.Method)
	}
}

// Snapshot builds the full pump-state view.
func (h *Harness) Snapshot() Snapshot {
	ps := h.pumpState

	ps.RLock()
	identity := identitySnapshot{
		SerialNumber:    ps.SerialNumber,
		Model:           ps.Model,
		FirmwareVersion: ps.FirmwareVersion,
		APIVersionMajor: ps.APIVersionMajor,
		APIVersionMinor: ps.APIVersionMinor,
	}
	basal := *ps.Basal
	bolus := *ps.Bolus
	suspended := ps.PumpingSuspended
	suspendReason := ps.SuspendReason()
	workflowMode := ps.WorkflowModeUnlocked()
	fillTubingButtonDown := ps.FillTubingButtonDownUnlocked()
	cartridge := ps.CartridgeSnapshotUnlocked()
	idpProfiles := ps.IDPProfilesUnlocked()
	iob := ps.ReadIOBUnlocked()
	insulin := insulinSnapshot{
		ReservoirUnits: ps.Reservoir.CurrentUnits,
		ReservoirMax:   ps.Reservoir.MaxUnits,
		IOB:            iob.Displayed(),
		IOBType:        iob.Type,
		MudaliarIOB:    iob.Mudaliar,
		Swan6HrIOB:     iob.Swan6Hr,
		TDD:            ps.TDD,
	}
	battery := batterySnapshot{Percentage: ps.Battery.Percentage, Charging: ps.Battery.Charging}
	cgm := cgmSnapshot{
		SensorType:    ps.CGM.SensorType,
		SessionActive: ps.CGM.SessionActive,
		CurrentEGV:    ps.CGM.CurrentEGV,
		TransmitterID: ps.CGM.TransmitterID,
	}
	bolusRate := ps.BolusRateUnitsPerSecond
	authenticated := ps.IsAuthenticated
	pairingCode := ps.PairingCode
	hasLTK := len(ps.LongTermKey) > 0
	activeAlerts := make([]state.Alert, len(ps.ActiveAlerts))
	copy(activeAlerts, ps.ActiveAlerts)
	ps.RUnlock()

	alerts := make([]alertSnapshot, 0, len(activeAlerts))
	for _, a := range activeAlerts {
		alerts = append(alerts, alertSnapshotOf(ps, a))
	}

	clearedAlarms := make([]clearedAlarmSnapshot, 0)
	for _, c := range ps.GetClearedAlerts() {
		clearedAlarms = append(clearedAlarms, clearedAlarmSnapshot{
			ID:                 c.ID,
			Type:               int(c.Type),
			TypeName:           c.TypeName(),
			Priority:           int(c.Priority),
			Message:            c.Message,
			Time:               formatTime(c.Timestamp),
			PumpSeconds:        pumpTimeOrZero(ps, c.Timestamp),
			ClearedTime:        formatTime(c.ClearedAt),
			ClearedPumpSeconds: pumpTimeOrZero(ps, c.ClearedAt),
			Category:           c.Category.String(),
			Bit:                c.Bit,
			Name:               c.Name(),
		})
	}

	controlIQ := ps.GetControlIQInfo()
	lastBolus := h.lastBolusSnapshot()
	cycle := ps.GetBasalCycle()
	nextCycle := time.Time{}
	if cycle.Enabled {
		nextCycle = cycle.Next
	}

	return Snapshot{
		Identity: identity,
		Clock:    h.clockSnapshot(),
		Auth: authSnapshot{
			Authenticated:      authenticated,
			PairingCode:        pairingCode,
			LongTermKeyPresent: hasLTK,
			PairingState:       h.pairingState(),
		},
		Connection: h.connectionSnapshot(),
		Basal: basalSnapshot{
			ProfileRate:      basal.CurrentRate,
			CurrentRate:      currentBasalRate(basal, suspended),
			Suspended:        suspended,
			SuspendReason:    suspendReason,
			TempActive:       basal.TempBasalActive,
			TempRate:         basal.TempBasalRate,
			TempPercent:      basal.TempBasalPercent,
			TempStart:        formatTime(basal.TempBasalStart),
			TempEnd:          formatTime(basal.TempBasalEnd),
			TempRateID:       basal.TempRateID,
			TempPumpTimeSecs: pumpTimeOrZero(ps, basal.TempBasalStart),
		},
		Bolus: bolusSnapshot{
			Active:             bolus.Active,
			Stalled:            bolus.Stalled,
			BolusID:            bolus.BolusID,
			UnitsTotal:         bolus.UnitsTotal,
			UnitsDelivered:     bolus.UnitsDelivered,
			SourceID:           bolus.SourceID,
			TypeBitmask:        bolus.TypeBitmask,
			StartTime:          formatTime(bolus.StartTime),
			StartPumpSeconds:   pumpTimeOrZero(ps, bolus.StartTime),
			RateUnitsPerSecond: bolusRate,
		},
		BasalCycle: basalCycleSnapshot{
			Enabled:                cycle.Enabled,
			NextCycle:              formatTime(nextCycle),
			NextCyclePumpSeconds:   pumpTimeOrZero(ps, nextCycle),
			LatestCycle:            formatTime(cycle.Latest),
			Rate:                   cycle.Rate,
			Source:                 cycle.Source,
			DailyTotalBasal:        cycle.DailyTotalBasal,
			PCM:                    cycle.PCM,
			CGMAvailable:           cycle.CGMAvailable,
			ControlIQAlgorithmRate: cycle.AlgorithmRate,
		},
		LastBolus: lastBolus,
		ControlIQ: controlIQSnapshot{
			ClosedLoopEnabled: controlIQ.ClosedLoopEnabled,
			Mode:              controlIQ.CurrentUserModeType,
			Weight:            controlIQ.Weight,
			TotalDailyInsulin: controlIQ.TotalDailyInsulin,
		},
		Limits:               limitsSnapshot(ps.GetDeliveryLimits()),
		Insulin:              insulin,
		Battery:              battery,
		CGM:                  cgm,
		Alerts:               alerts,
		AlarmsHistory:        clearedAlarms,
		WorkflowMode:         string(workflowMode),
		FillTubingButtonDown: fillTubingButtonDown,
		Cartridge:            cartridge,
		Notifications:        notificationsOf(ps),
		Refusals:             ps.GetRefusals(),
		IDPProfiles:          idpProfiles,
		History:              h.historySnapshot(),
		RequestLog:           h.requestLogSnapshot(),
	}
}

// currentBasalRate is the rate actually being delivered, which is what
// CurrentBasalStatusResponse reports: zero while suspended, the temp rate
// while one runs, otherwise the profile rate.
func currentBasalRate(basal state.BasalState, suspended bool) float64 {
	switch {
	case suspended:
		return 0
	case basal.TempBasalActive:
		return basal.TempBasalRate
	default:
		return basal.CurrentRate
	}
}

func (h *Harness) lastBolusSnapshot() *lastBolusSnapshot {
	record, ok := h.pumpState.GetLastBolus()
	if !ok {
		return nil
	}
	return &lastBolusSnapshot{
		BolusID:           record.BolusID,
		RequestedUnits:    record.RequestedUnits,
		DeliveredUnits:    record.DeliveredUnits,
		SourceID:          record.SourceID,
		TypeBitmask:       record.TypeBitmask,
		EndReasonID:       record.EndReasonID,
		EndTime:           formatTime(record.EndTime),
		EndPumpSeconds:    h.pumpState.PumpTimeFor(record.EndTime),
		SecondsSinceReset: record.SecondsSinceReset,
	}
}

func (h *Harness) historySnapshot() historySnapshot {
	first, last := h.pumpState.GetHistoryLogSequenceRange()
	count := h.pumpState.GetHistoryLogCount()

	from := uint32(0)
	if last > historySnapshotLimit {
		from = last - historySnapshotLimit + 1
	}
	entries := h.pumpState.GetHistoryLogEntries(from, last)

	snapshot := historySnapshot{
		Count:         count,
		FirstSequence: first,
		LastSequence:  last,
		Entries:       historyEntrySnapshots(entries),
	}
	if latest := h.pumpState.LatestHistoryTime(); !latest.IsZero() {
		snapshot.LatestTime = formatTime(latest)
	}
	return snapshot
}

func (h *Harness) requestLogSnapshot() requestLogSnapshot {
	if h.requests == nil {
		return requestLogSnapshot{}
	}
	return requestLogSnapshot{Entries: h.requests.Len(), LastSeq: h.requests.LastSeq()}
}

func (h *Harness) connectionSnapshot() connectionSnapshot {
	if h.transport == nil {
		return connectionSnapshot{RadioEnabled: true}
	}
	radio := true
	if rc, ok := h.transport.(bluetooth.RadioController); ok {
		radio = rc.RadioEnabled()
	}
	snap := connectionSnapshot{Connected: h.transport.IsConnected(), RadioEnabled: radio}
	if sr, ok := h.transport.(bluetooth.SubscriptionReporter); ok {
		subs := sr.Subscriptions()
		snap.Subscribed = &subs
	}
	return snap
}

func (h *Harness) pairingState() string {
	if h.transport == nil {
		return ""
	}
	return string(h.transport.GetPairingState())
}

// stateUpdate is the PUT/PATCH body: every field is optional, and only those
// present are applied. Pointers rather than values, so "set the battery to 0"
// is distinguishable from "do not touch the battery".
type stateUpdate struct {
	ReservoirUnits  *float64 `json:"reservoir_units,omitempty"`
	BatteryPercent  *int     `json:"battery_percent,omitempty"`
	BatteryCharging *bool    `json:"battery_charging,omitempty"`
	BasalRate       *float64 `json:"basal_rate,omitempty"`
	Suspended       *bool    `json:"suspended,omitempty"`
	// IOB stages insulin on board as one dose given now, in place of every
	// dose the pump has counted; it then wears off like a bolus.
	IOB               *float64 `json:"iob,omitempty"`
	TDD               *float64 `json:"tdd,omitempty"`
	ClosedLoopEnabled *bool    `json:"closed_loop_enabled,omitempty"`
	ControlIQMode     *int     `json:"control_iq_mode,omitempty"`
	Weight            *int     `json:"weight,omitempty"`
	TotalDailyInsulin *int     `json:"total_daily_insulin,omitempty"`
	BolusRate         *float64 `json:"bolus_rate_units_per_second,omitempty"`
	CGMEGV            *int     `json:"cgm_egv,omitempty"`
	CGMSessionActive  *bool    `json:"cgm_session_active,omitempty"`
	PairingCode       *string  `json:"pairing_code,omitempty"`
	TimeSinceReset    *uint32  `json:"time_since_reset,omitempty"`
	APIVersionMajor   *int     `json:"api_version_major,omitempty"`
	APIVersionMinor   *int     `json:"api_version_minor,omitempty"`
	// ClearAlerts drops every standing notification, malfunctions included.
	ClearAlerts *bool `json:"clear_alerts,omitempty"`
	// Refusals switches individual pump refusals; fields left out keep their value.
	Refusals     *refusalsUpdate `json:"refusals,omitempty"`
	WorkflowMode *string         `json:"workflow_mode,omitempty"`
	// IDPProfiles replaces every profile; an empty list leaves the pump with none.
	IDPProfiles *[]state.IDPProfile `json:"idp_profiles,omitempty"`
	// MaxBolusMilliunits and MaxBasalMilliunits stage the pump's delivery limits
	// (milliunits; per hour for basal), as SetMax*LimitRequest would set them.
	MaxBolusMilliunits *int `json:"max_bolus_milliunits,omitempty"`
	MaxBasalMilliunits *int `json:"max_basal_milliunits,omitempty"`
	// BasalCycleEnabled delivers basal in 5-minute cycles, each with its
	// BasalDelivery record (see state/basal_cycle.go). Turning it on writes the
	// first record at once.
	BasalCycleEnabled *bool `json:"basal_cycle_enabled,omitempty"`
	// ControlIQAlgorithmRate is the rate, in U/hr, Control-IQ runs at each
	// cycle while closed loop is on; negative runs the profile rate.
	ControlIQAlgorithmRate *float64 `json:"controliq_algorithm_rate,omitempty"`
	// CGMAvailable is whether Control-IQ has a CGM. Without one it runs the
	// profile from the next cycle.
	CGMAvailable *bool `json:"cgm_available,omitempty"`
	cartridgeUpdate
}

// cartridgeUpdate stages the cartridge procedures: their timings, and a new cartridge waiting for
// its tubing fill.
type cartridgeUpdate struct {
	CartridgeReadySeconds    *float64 `json:"cartridge_ready_seconds,omitempty"`
	CartridgeDetectSeconds   *float64 `json:"cartridge_detect_seconds,omitempty"`
	CartridgeDetectOnInsert  *bool    `json:"cartridge_detect_on_insert,omitempty"`
	FillTubingUnitsPerSecond *float64 `json:"fill_tubing_units_per_second,omitempty"`
	MaxFillSeconds           *float64 `json:"max_fill_seconds,omitempty"`
	FillCannulaStreamLost    *bool    `json:"fill_cannula_stream_lost,omitempty"`
	CartridgeLoaded          *bool    `json:"cartridge_loaded,omitempty"`
}

func (u cartridgeUpdate) validate() error {
	for name, v := range map[string]*float64{
		"cartridge_ready_seconds":      u.CartridgeReadySeconds,
		"cartridge_detect_seconds":     u.CartridgeDetectSeconds,
		"fill_tubing_units_per_second": u.FillTubingUnitsPerSecond,
	} {
		if v != nil && *v < 0 {
			return fmt.Errorf("%s must not be negative", name)
		}
	}
	if u.MaxFillSeconds != nil && *u.MaxFillSeconds <= 0 {
		return fmt.Errorf("max_fill_seconds must be positive")
	}
	return nil
}

func applyCartridge(ps *state.PumpState, u cartridgeUpdate) []string {
	var applied []string
	set := func(name string, present bool, apply func(*state.CartridgeSettings)) {
		if present {
			ps.UpdateCartridgeSettings(apply)
			applied = append(applied, name)
		}
	}
	set("cartridge_ready_seconds", u.CartridgeReadySeconds != nil, func(s *state.CartridgeSettings) { s.ReadySeconds = *u.CartridgeReadySeconds })
	set("cartridge_detect_seconds", u.CartridgeDetectSeconds != nil, func(s *state.CartridgeSettings) { s.DetectSeconds = *u.CartridgeDetectSeconds })
	set("cartridge_detect_on_insert", u.CartridgeDetectOnInsert != nil, func(s *state.CartridgeSettings) { s.DetectOnInsert = *u.CartridgeDetectOnInsert })
	set("fill_tubing_units_per_second", u.FillTubingUnitsPerSecond != nil, func(s *state.CartridgeSettings) { s.FillTubingUnitsPerSecond = *u.FillTubingUnitsPerSecond })
	set("max_fill_seconds", u.MaxFillSeconds != nil, func(s *state.CartridgeSettings) { s.MaxFillSeconds = *u.MaxFillSeconds })
	set("fill_cannula_stream_lost", u.FillCannulaStreamLost != nil, func(s *state.CartridgeSettings) { s.FillCannulaStreamLost = *u.FillCannulaStreamLost })
	if u.CartridgeLoaded != nil {
		ps.SetCartridgeLoaded(*u.CartridgeLoaded)
		applied = append(applied, "cartridge_loaded")
	}
	return applied
}

func applyBasalCycle(ps *state.PumpState, u stateUpdate) []string {
	var applied []string
	if u.ControlIQAlgorithmRate != nil {
		ps.SetControlIQAlgorithmRate(*u.ControlIQAlgorithmRate)
		applied = append(applied, "controliq_algorithm_rate")
	}
	if u.CGMAvailable != nil {
		ps.SetCGMAvailable(*u.CGMAvailable)
		applied = append(applied, "cgm_available")
	}
	if u.BasalCycleEnabled != nil {
		ps.SetBasalCycleEnabled(*u.BasalCycleEnabled)
		applied = append(applied, "basal_cycle_enabled")
	}
	return applied
}

// refusalsUpdate is state.Refusals with every field optional.
type refusalsUpdate struct {
	TempRateUnderControlIQ *bool `json:"temp_rate_under_control_iq,omitempty"`
	TempRateWhileRunning   *bool `json:"temp_rate_while_running,omitempty"`
	TempRateBelowMinimum   *bool `json:"temp_rate_below_minimum,omitempty"`
	TempRateAboveMaxBasal  *bool `json:"temp_rate_above_max_basal,omitempty"`
	BolusWhileBusy         *bool `json:"bolus_while_busy,omitempty"`
}

func applyRefusals(ps *state.PumpState, u stateUpdate) []string {
	if u.Refusals == nil {
		return nil
	}
	r := ps.GetRefusals()
	for _, f := range []struct {
		set *bool
		to  *bool
	}{
		{u.Refusals.TempRateUnderControlIQ, &r.TempRateUnderControlIQ},
		{u.Refusals.TempRateWhileRunning, &r.TempRateWhileRunning},
		{u.Refusals.TempRateBelowMinimum, &r.TempRateBelowMinimum},
		{u.Refusals.TempRateAboveMaxBasal, &r.TempRateAboveMaxBasal},
		{u.Refusals.BolusWhileBusy, &r.BolusWhileBusy},
	} {
		if f.set != nil {
			*f.to = *f.set
		}
	}
	ps.SetRefusals(r)
	return []string{"refusals"}
}

func applyIOB(ps *state.PumpState, u stateUpdate) []string {
	if u.IOB == nil {
		return nil
	}
	ps.SetIOB(*u.IOB)
	return []string{"iob"}
}

func applyDeliveryLimits(ps *state.PumpState, u stateUpdate) []string {
	var applied []string
	if u.MaxBolusMilliunits != nil {
		ps.SetMaxBolusMilliunits(*u.MaxBolusMilliunits)
		applied = append(applied, "max_bolus_milliunits")
	}
	if u.MaxBasalMilliunits != nil {
		ps.SetMaxBasalMilliunits(*u.MaxBasalMilliunits)
		applied = append(applied, "max_basal_milliunits")
	}
	return applied
}

// applyStateUpdate writes the named fields and returns the names it applied.
//
// Deliberately dumb: it sets exactly what it is told and raises no qualifying
// events. Setting a field is for staging a starting position (a pump that was
// already suspended before the driver connected); the action endpoints exist
// for changes that have to look to the driver like the pump doing something.
func (h *Harness) applyStateUpdate(u stateUpdate) []string {
	ps := h.pumpState
	var applied []string

	if u.ReservoirUnits != nil {
		ps.SetReservoirLevel(*u.ReservoirUnits)
		applied = append(applied, "reservoir_units")
	}
	applied = append(applied, applyDeliveryLimits(ps, u)...)
	if u.BatteryPercent != nil {
		ps.SetBatteryLevel(*u.BatteryPercent)
		applied = append(applied, "battery_percent")
	}
	if u.BasalRate != nil {
		basal := ps.GetTempRate()
		ps.SetBasalState(&state.BasalState{
			CurrentRate:      *u.BasalRate,
			TempBasalActive:  basal.Active,
			TempBasalRate:    basal.Rate,
			TempBasalEnd:     basal.EndTime,
			TempBasalPercent: basal.Percent,
			TempBasalStart:   basal.StartTime,
			TempRateID:       basal.TempRateID,
		})
		applied = append(applied, "basal_rate")
	}
	applied = append(applied, applyIOB(ps, u)...)
	if u.Suspended != nil {
		// Staging only: the flag moves, but nothing is ended and no
		// PumpingSuspended/PumpingResumed record is written. POST
		// /api/state/suspend and /api/state/resume are the transitions.
		ps.SetPumpingSuspended(*u.Suspended)
		applied = append(applied, "suspended")
	}
	if u.ClosedLoopEnabled != nil {
		ps.SetClosedLoopEnabled(*u.ClosedLoopEnabled)
		applied = append(applied, "closed_loop_enabled")
	}
	if u.ControlIQMode != nil {
		ps.SetControlIQMode(*u.ControlIQMode)
		applied = append(applied, "control_iq_mode")
	}
	if u.BolusRate != nil {
		ps.SetBolusRate(*u.BolusRate)
		applied = append(applied, "bolus_rate_units_per_second")
	}
	if u.PairingCode != nil {
		ps.SetPairingCode(*u.PairingCode)
		applied = append(applied, "pairing_code")
	}
	if u.APIVersionMajor != nil || u.APIVersionMinor != nil {
		major, minor := ps.GetAPIVersionMajor(), ps.GetAPIVersionMinor()
		if u.APIVersionMajor != nil {
			major = *u.APIVersionMajor
		}
		if u.APIVersionMinor != nil {
			minor = *u.APIVersionMinor
		}
		ps.SetAPIVersion(major, minor)
		applied = append(applied, "api_version")
	}

	if u.ClearAlerts != nil && *u.ClearAlerts {
		// Staged, not enacted: PUT /api/state writes no history, so the alarms
		// move into the cleared-alarm log without an AlarmCleared record.
		// POST /api/state/resume is the path that records the clearing.
		ps.ClearAllNotifications(ps.Now())
		applied = append(applied, "clear_alerts")
	}
	applied = append(applied, applyRefusals(ps, u)...)

	applied = append(applied, h.applyWorkflowMode(u)...)
	applied = append(applied, applyCartridge(ps, u.cartridgeUpdate)...)
	applied = append(applied, h.applyIDPProfiles(u)...)
	applied = append(applied, h.applyDirectFields(u)...)
	// Last, so the first 279 sees everything else this update staged.
	applied = append(applied, applyBasalCycle(ps, u)...)
	return applied
}

// applyWorkflowMode stages the open cartridge procedure with none of the checks a request goes
// through. handleState has already validated the name.
func (h *Harness) applyWorkflowMode(u stateUpdate) []string {
	if u.WorkflowMode == nil {
		return nil
	}
	mode, _ := state.ParseWorkflowMode(*u.WorkflowMode)
	h.pumpState.SetWorkflowMode(mode)
	return []string{"workflow_mode"}
}

// applyIDPProfiles stages the profiles with none of the checks a request goes through.
func (h *Harness) applyIDPProfiles(u stateUpdate) []string {
	if u.IDPProfiles == nil {
		return nil
	}
	h.pumpState.SetIDPProfiles(*u.IDPProfiles)
	return []string{"idp_profiles"}
}

// applyDirectFields writes the fields that have no setter of their own and are
// poked straight into the struct under the state lock.
func (h *Harness) applyDirectFields(u stateUpdate) []string {
	ps := h.pumpState
	var applied []string

	ps.Lock()
	defer ps.Unlock()

	if u.BatteryCharging != nil {
		ps.Battery.Charging = *u.BatteryCharging
		applied = append(applied, "battery_charging")
	}
	if u.TDD != nil {
		ps.TDD = *u.TDD
		applied = append(applied, "tdd")
	}
	if u.Weight != nil {
		ps.Weight = *u.Weight
		applied = append(applied, "weight")
	}
	if u.TotalDailyInsulin != nil {
		ps.TotalDailyInsulin = *u.TotalDailyInsulin
		applied = append(applied, "total_daily_insulin")
	}
	if u.CGMEGV != nil {
		ps.CGM.CurrentEGV = *u.CGMEGV
		applied = append(applied, "cgm_egv")
	}
	if u.CGMSessionActive != nil {
		ps.CGM.SessionActive = *u.CGMSessionActive
		applied = append(applied, "cgm_session_active")
	}
	if u.TimeSinceReset != nil {
		ps.TimeSinceReset = *u.TimeSinceReset
		ps.StartTime = ps.Now().Add(-time.Duration(*u.TimeSinceReset) * time.Second)
		applied = append(applied, "time_since_reset")
	}
	return applied
}

// formatTime renders a time for the snapshot, or "" when it is unset.
func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

// pumpTimeOrZero converts an instant to pump-epoch seconds, or 0 when unset.
func pumpTimeOrZero(ps *state.PumpState, t time.Time) uint32 {
	if t.IsZero() {
		return 0
	}
	return ps.PumpTimeFor(t)
}

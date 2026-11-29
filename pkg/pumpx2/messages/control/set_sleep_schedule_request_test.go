package control_test

import (
	"encoding/hex"
	"reflect"
	"testing"

	"github.com/jwoglom/faketandem/pkg/pumpx2/messages"
	"github.com/jwoglom/faketandem/pkg/pumpx2/messages/control"
	"github.com/jwoglom/faketandem/pkg/pumpx2/messages/currentstatus"
	"github.com/jwoglom/faketandem/pkg/pumpx2/messages/models"
	"github.com/jwoglom/faketandem/pkg/pumpx2/messages/parity"
)

var (
	everyDay = models.MultiDays
	weekdays = []models.MultiDay{models.Monday, models.Tuesday, models.Wednesday, models.Thursday, models.Friday}
	satSun   = []models.MultiDay{models.Saturday, models.Sunday}
	noDays   = []models.MultiDay{}
)

type sleepScheduleChange = control.SetSleepScheduleChangeBitmask

const (
	changeBase       = control.SetSleepScheduleChangeBitmaskBase
	changeEnabled    = control.SetSleepScheduleChangeBitmaskEnabled
	changeActiveDays = control.SetSleepScheduleChangeBitmaskActiveDays
	changeStartTime  = control.SetSleepScheduleChangeBitmaskStartTime
	changeEndTime    = control.SetSleepScheduleChangeBitmaskEndTime
)

func sleepSchedule(enabled int32, days []models.MultiDay, start, end models.MinsTime) currentstatus.SleepSchedule {
	return currentstatus.SleepSchedule{
		Enabled: enabled, ActiveDays: models.MultiDayToBitmask(days...), StartTime: start.Encode(), EndTime: end.Encode(),
	}
}

func hm(hour, minute int32) models.MinsTime { return models.MinsTime{Hour: hour, Min: minute} }

func checkSleepScheduleRequest(t *testing.T, m *control.SetSleepScheduleRequest, slot, enabled int32, days []models.MultiDay,
	start, end models.MinsTime, changes []sleepScheduleChange) {
	t.Helper()
	s := m.SleepSchedule()
	if m.Slot != slot || s.Enabled != enabled {
		t.Errorf("slot %d enabled %d, want slot %d enabled %d", m.Slot, s.Enabled, slot, enabled)
	}
	if !reflect.DeepEqual(s.Days(), days) {
		t.Errorf("days %v, want %v", s.Days(), days)
	}
	if s.Start() != start || s.End() != end {
		t.Errorf("from %v to %v, want %v to %v", s.Start(), s.End(), start, end)
	}
	if !reflect.DeepEqual(m.ChangeBitmask, changes) {
		t.Errorf("change bitmask %v, want %v", m.ChangeBitmask, changes)
	}
	if want := control.SetSleepScheduleChangeBitmaskToBitmask(changes...); m.Flag != want {
		t.Errorf("flag %d, want %d", m.Flag, want)
	}
}

// Schedule 1 every day from 00:00 to 23:59, turned on and then off.
func TestSetSleepScheduleRequest(t *testing.T) {
	tester := parity.MessageTester{Env: messages.Env{TimeSinceReset: "1905836"}}
	for _, tc := range []struct {
		name    string
		enabled int32
		packets []string
		txID    int
	}{
		{"on", 1, []string{"02a2cea22000017f00009f0503ff978b1e828836", "01a222d3b77a25443cc291be989dc841df1a8a75", "00a266"}, -94},
		{"off", 0, []string{"02abceab2000007f00009f050311988b1ef9651b", "01abc15275490acd94a3416d8cfc038cd7ff461a", "00ab0c"}, -85},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expected, err := control.NewSetSleepScheduleRequestFromCargo([]byte{0, byte(tc.enabled), 127, 0, 0, 0x9f, 5, 3})
			if err != nil {
				t.Fatal(err)
			}
			parsed := tester.Test(t, tc.packets[0], tc.txID, 3, messages.Control, expected, tc.packets[1:]...).(*control.SetSleepScheduleRequest)
			checkSleepScheduleRequest(t, parsed, 0, tc.enabled, everyDay, hm(0, 0), hm(23, 59), []sleepScheduleChange{changeBase, changeEnabled})
		})
	}
}

func TestSetSleepScheduleRequestConstructorSetsFields(t *testing.T) {
	m := control.NewSetSleepScheduleRequest(1, currentstatus.SleepSchedule{Enabled: 1, ActiveDays: 31, StartTime: 60, EndTime: 600}, 5)
	if got := hex.EncodeToString(m.Cargo()); got != "01011f3c00580205" {
		t.Errorf("cargo %s", got)
	}
	checkSleepScheduleRequest(t, m, 1, 1, weekdays, hm(1, 0), hm(10, 0), []sleepScheduleChange{changeBase, changeActiveDays})
}

func TestSetSleepScheduleRequestFromARawScheduleOfTheWrongLengthFails(t *testing.T) {
	if _, err := control.NewSetSleepScheduleRequestFromRawSchedule(0, []byte{1, 127, 0, 0, 0x9f}, 3); err == nil {
		t.Error("a five-byte schedule built a request")
	}
}

func TestSetSleepScheduleRequestReadsFlagUnsigned(t *testing.T) {
	m, err := control.NewSetSleepScheduleRequestFromCargo([]byte{0, 1, 127, 0, 0, 0x9f, 5, 0x91})
	if err != nil {
		t.Fatal(err)
	}
	if m.Flag != 145 || !reflect.DeepEqual(m.ChangeBitmask, []sleepScheduleChange{changeBase, changeEndTime}) {
		t.Errorf("flag %d change bitmask %v", m.Flag, m.ChangeBitmask)
	}
}

// Every SetSleepScheduleRequest the Mobi app sent while editing sleep
// schedules in pumpX2's 2026-10-27 capture, in order. before is the pump's
// schedule for the slot just before the change.
func TestSetSleepScheduleRequestFromTheMobiApp(t *testing.T) {
	monSatSun := []models.MultiDay{models.Monday, models.Saturday, models.Sunday}
	for _, tc := range []struct {
		name           string
		timeSinceReset string
		slot           int32
		before, after  currentstatus.SleepSchedule
		packets        []string
		txID           int
		cargo          string
		changes        []sleepScheduleChange
	}{
		{
			"ss1 end time", "430", 0,
			sleepSchedule(1, everyDay, hm(0, 0), hm(23, 59)), sleepSchedule(1, everyDay, hm(0, 0), hm(10, 0)),
			[]string{"02b5ceb52000017f0000580211f2836723fff760", "01b55e84de41869b4ea538d52f5879ee2475a666", "00b50e"}, -75,
			"00017f0000580211", []sleepScheduleChange{changeBase, changeEndTime},
		},
		{
			"ss1 start time", "430", 0,
			sleepSchedule(1, everyDay, hm(0, 0), hm(10, 0)), sleepSchedule(1, everyDay, hm(1, 0), hm(10, 0)),
			[]string{"02baceba2000017f3c00580209fa836723e2e9a2", "01ba815b878f67ac33a97deded2039513ab6a64c", "00ba10"}, -70,
			"00017f3c00580209", []sleepScheduleChange{changeBase, changeStartTime},
		},
		{
			"ss1 weekdays", "430", 0,
			sleepSchedule(1, everyDay, hm(1, 0), hm(10, 0)), sleepSchedule(1, weekdays, hm(1, 0), hm(10, 0)),
			[]string{"02c2cec22000011f3c0058020500846723ed34d8", "01c24bc95ba9e349eb782b6c92649df7745c2793", "00c2c2"}, -62,
			"00011f3c00580205", []sleepScheduleChange{changeBase, changeActiveDays},
		},
		{
			"ss1 days, start and end", "430", 0,
			sleepSchedule(1, weekdays, hm(1, 0), hm(10, 0)), sleepSchedule(1, satSun, hm(2, 0), hm(9, 0)),
			[]string{"02c7cec72000016078001c021d0d846723c98b05", "01c757fadab087b57780e086f7d1e3b0b8d877b8", "00c754"}, -57,
			"00016078001c021d", []sleepScheduleChange{changeBase, changeActiveDays, changeStartTime, changeEndTime},
		},
		{
			// Days and times are sent unchanged.
			"ss1 off", "430", 0,
			sleepSchedule(1, satSun, hm(2, 0), hm(9, 0)), sleepSchedule(0, satSun, hm(2, 0), hm(9, 0)),
			[]string{"02cecece2000006078001c0203128467232a4518", "01ce9d02175972937e30eb4481835d97a4208762", "00cef1"}, -50,
			"00006078001c0203", []sleepScheduleChange{changeBase, changeEnabled},
		},
		{
			"ss1 on every night", "491", 0,
			sleepSchedule(0, satSun, hm(2, 0), hm(9, 0)), sleepSchedule(1, everyDay, hm(23, 0), hm(7, 0)),
			[]string{"02d7ced72000017f6405a4011f1f846723f7e789", "01d7503f2bd9ee97f5980c77c0ff851e95d988be", "00d799"}, -41,
			"00017f6405a4011f", []sleepScheduleChange{changeBase, changeEnabled, changeActiveDays, changeStartTime, changeEndTime},
		},
		{
			// before is the pump's default for an unused slot.
			"ss2 on", "551", 1,
			sleepSchedule(0, noDays, hm(23, 0), hm(7, 0)), sleepSchedule(1, satSun, hm(9, 0), hm(10, 0)),
			[]string{"02e2cee2200101601c0258021f63846723cfb8f3", "01e2cb0689ce18bd82e003125636d15fd1be3ae1", "00e25e"}, -30,
			"0101601c0258021f", []sleepScheduleChange{changeBase, changeEnabled, changeActiveDays, changeStartTime, changeEndTime},
		},
		{
			"ss2 add Monday", "551", 1,
			sleepSchedule(1, satSun, hm(9, 0), hm(10, 0)), sleepSchedule(1, monSatSun, hm(9, 0), hm(10, 0)),
			[]string{"02e6cee6200101611c02580205678467230fc6c0", "01e68467c2008897e598426ad718c43034640839", "00e6dd"}, -26,
			"0101611c02580205", []sleepScheduleChange{changeBase, changeActiveDays},
		},
		{
			"ss2 remove Monday", "551", 1,
			sleepSchedule(1, monSatSun, hm(9, 0), hm(10, 0)), sleepSchedule(1, satSun, hm(9, 0), hm(10, 0)),
			[]string{"02eeceee200101601c025802056c846723cb135f", "01eead956cbeef7e1f4329c216ff1cd502cfe098", "00eee1"}, -18,
			"0101601c02580205", []sleepScheduleChange{changeBase, changeActiveDays},
		},
		{
			"ss2 off", "551", 1,
			sleepSchedule(1, satSun, hm(9, 0), hm(10, 0)), sleepSchedule(0, satSun, hm(9, 0), hm(10, 0)),
			[]string{"02f2cef2200100601c025802037084672312acd1", "01f202a405d291c66d9c48d071558e3ca57779ad", "00f2d2"}, -14,
			"0100601c02580203", []sleepScheduleChange{changeBase, changeEnabled},
		},
		{
			"ss1 off again", "551", 0,
			sleepSchedule(1, everyDay, hm(23, 0), hm(7, 0)), sleepSchedule(0, everyDay, hm(23, 0), hm(7, 0)),
			[]string{"02facefa2000007f6405a4010376846723c27b25", "01fa965219d450fb1dcc66e92d8d285df26bf9ff", "00fabd"}, -6,
			"00007f6405a40103", []sleepScheduleChange{changeBase, changeEnabled},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tester := parity.MessageTester{Env: messages.Env{TimeSinceReset: tc.timeSinceReset}}
			expected := control.NewSetSleepScheduleRequestBetween(tc.slot, tc.before, tc.after)
			parsed := tester.Test(t, tc.packets[0], tc.txID, 3, messages.Control, expected, tc.packets[1:]...).(*control.SetSleepScheduleRequest)
			if got := hex.EncodeToString(parsed.Cargo()); got != tc.cargo {
				t.Errorf("cargo %s, want %s", got, tc.cargo)
			}
			checkSleepScheduleRequest(t, parsed, tc.slot, tc.after.Enabled, tc.after.Days(), tc.after.Start(), tc.after.End(), tc.changes)
		})
	}
}

func TestSetSleepScheduleRequestMatchesJar(t *testing.T) {
	parity.CheckClass(t, "SetSleepScheduleRequest")
}

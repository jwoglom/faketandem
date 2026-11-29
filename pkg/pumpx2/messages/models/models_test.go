package models

import (
	"reflect"
	"testing"
)

func TestMinsTime(t *testing.T) {
	m := NewMinsTime(605)
	if m.Hour != 10 || m.Min != 5 || m.Encode() != 605 || m.String() != "10:05" {
		t.Errorf("NewMinsTime(605) = %+v %s", m, m)
	}
}

func TestMultiDayFromBitmask(t *testing.T) {
	for _, tc := range []struct {
		mask int32
		want []MultiDay
	}{
		{127, MultiDays},
		{31, []MultiDay{Monday, Tuesday, Wednesday, Thursday, Friday}},
		{96, []MultiDay{Saturday, Sunday}},
		{97, []MultiDay{Monday, Saturday, Sunday}},
		{2, []MultiDay{Tuesday}},
		{0, []MultiDay{}},
	} {
		if got := MultiDayFromBitmask(tc.mask); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("MultiDayFromBitmask(%d) = %v, want %v", tc.mask, got, tc.want)
		}
	}
}

func TestMultiDayToBitmask(t *testing.T) {
	if got := MultiDayToBitmask(Saturday, Sunday); got != 96 {
		t.Errorf("Saturday and Sunday = %d", got)
	}
	if got := MultiDayToBitmask(MultiDays...); got != 127 {
		t.Errorf("every day = %d", got)
	}
	if got := MultiDayToBitmask(Monday, Monday); got != 1 {
		t.Errorf("Monday twice = %d", got)
	}
	for i := int32(0); i < 128; i++ {
		if got := MultiDayToBitmask(MultiDayFromBitmask(i)...); got != i {
			t.Errorf("%d round-trips to %d", i, got)
		}
	}
}

func TestBloodGlucoseReadingFromIDFallsBackToUnknown(t *testing.T) {
	if BloodGlucoseReadingTypeFromID(7) != BloodGlucoseReadingTypeUnknown || BloodGlucoseReadingSourceFromID(-1) != BloodGlucoseReadingSourceUnknown {
		t.Error("an unknown ID is not Unknown")
	}
	if BloodGlucoseReadingTypeFromID(1).String() != "AUTO" || BloodGlucoseReadingSourceFromID(1).String() != "REMOTE" {
		t.Error("known IDs do not print their names")
	}
}

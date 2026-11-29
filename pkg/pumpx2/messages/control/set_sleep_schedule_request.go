package control

import (
	"fmt"
	"reflect"

	"github.com/jwoglom/faketandem/pkg/pumpx2/messages"
	"github.com/jwoglom/faketandem/pkg/pumpx2/messages/currentstatus"
	"github.com/jwoglom/faketandem/pkg/pumpx2/messages/helpers"
)

// SetSleepScheduleRequest sets Control-IQ sleep schedule Slot to the six
// bytes of a currentstatus.SleepSchedule. Flag, the last payload byte, is a
// SetSleepScheduleChangeBitmask of the fields the pump applies.
type SetSleepScheduleRequest struct {
	messages.Base
	ChangeBitmask []SetSleepScheduleChangeBitmask `pumpx2:"changeBitmask"`
	Flag          int32                           `pumpx2:"flag"`
	RawSchedule   []byte                          `pumpx2:"rawSchedule"`
	Slot          int32                           `pumpx2:"slot"`
}

var setSleepScheduleRequestProps = messages.Props{OpCode: -50, Size: 8, Signed: true, Type: messages.Request, Characteristic: messages.Control,
	MinAPI: "MOBI_API_V3_5", SupportedDevices: "MOBI_ONLY", Response: "SetSleepScheduleResponse"}

func init() {
	messages.Register("SetSleepScheduleRequest", &SetSleepScheduleRequest{}, setSleepScheduleRequestProps,
		messages.Constructor{Params: "byte[] raw", Func: NewSetSleepScheduleRequestFromCargo},
		messages.Constructor{
			Params: "int slot, ControlIQSleepScheduleResponse.SleepSchedule previous, ControlIQSleepScheduleResponse.SleepSchedule updated",
			Func:   NewSetSleepScheduleRequestBetween,
		},
		messages.Constructor{
			Params: "int slot, ControlIQSleepScheduleResponse.SleepSchedule schedule, Set<SetSleepScheduleRequest.ChangeBitmask> changes",
			Func:   NewSetSleepScheduleRequestWithChanges,
		},
		messages.Constructor{Params: "int slot, byte[] rawSchedule, int flag", Func: NewSetSleepScheduleRequestFromRawSchedule},
		messages.Constructor{Params: "int slot, ControlIQSleepScheduleResponse.SleepSchedule schedule, int flag", Func: NewSetSleepScheduleRequest},
	)
}

// NewSetSleepScheduleRequestFromCargo parses a request's payload.
func NewSetSleepScheduleRequestFromCargo(raw []byte) (*SetSleepScheduleRequest, error) {
	m := &SetSleepScheduleRequest{}
	return m, m.Parse(raw)
}

// NewSetSleepScheduleRequest builds the request with flag as its last byte.
func NewSetSleepScheduleRequest(slot int32, schedule currentstatus.SleepSchedule, flag int32) *SetSleepScheduleRequest {
	m, err := NewSetSleepScheduleRequestFromRawSchedule(slot, schedule.Build(), flag)
	if err != nil {
		panic(err) // A schedule always builds to six bytes.
	}
	return m
}

// NewSetSleepScheduleRequestWithChanges builds the request flagging changes,
// plus SetSleepScheduleChangeBitmaskBase, which is always set.
func NewSetSleepScheduleRequestWithChanges(slot int32, schedule currentstatus.SleepSchedule, changes []SetSleepScheduleChangeBitmask) *SetSleepScheduleRequest {
	return NewSetSleepScheduleRequest(slot, schedule,
		SetSleepScheduleChangeBitmaskToBitmask(changes...)|SetSleepScheduleChangeBitmaskBase.ID())
}

// NewSetSleepScheduleRequestBetween replaces the schedule in slot with
// updated, flagging the fields that differ from previous (as last read with
// ControlIQSleepScheduleRequest), as the Mobi app does.
func NewSetSleepScheduleRequestBetween(slot int32, previous, updated currentstatus.SleepSchedule) *SetSleepScheduleRequest {
	return NewSetSleepScheduleRequestWithChanges(slot, updated, SetSleepScheduleChangeBitmaskBetween(previous, updated))
}

// NewSetSleepScheduleRequestFromRawSchedule builds the request from a
// schedule's six bytes. Any other length fails, as pumpX2's parse does.
func NewSetSleepScheduleRequestFromRawSchedule(slot int32, rawSchedule []byte, flag int32) (*SetSleepScheduleRequest, error) {
	m := &SetSleepScheduleRequest{}
	return m, m.Parse(helpers.Combine([]byte{byte(slot)}, rawSchedule, []byte{byte(flag)}))
}

// Parse implements messages.Message.
func (m *SetSleepScheduleRequest) Parse(raw []byte) error {
	raw = messages.RemoveSignedRequestHmacBytes(setSleepScheduleRequestProps, raw)
	if len(raw) != setSleepScheduleRequestProps.Size {
		return messages.InvalidLength("SetSleepScheduleRequest", len(raw), setSleepScheduleRequestProps.Size)
	}
	m.SetCargo(raw)
	m.Slot = int32(int8(raw[0]))
	m.RawSchedule = helpers.DropLastN(helpers.DropFirstN(raw, 1), 1)
	m.Flag = int32(raw[7])
	m.ChangeBitmask = SetSleepScheduleChangeBitmaskFromBitmask(m.Flag)
	return nil
}

// SleepSchedule is RawSchedule decoded. It panics on a request with no
// RawSchedule, the zero value.
func (m *SetSleepScheduleRequest) SleepSchedule() currentstatus.SleepSchedule {
	return currentstatus.ReadSleepSchedule(m.RawSchedule, 0)
}

// SetSleepScheduleChangeBitmask is pumpX2's
// SetSleepScheduleRequest.ChangeBitmask: one field of the schedule the
// request applies, as a bit of Flag. Its Java name is taken in this package
// by SetPumpSoundsRequest's ChangeBitmask.
//
// The Mobi app sends Base plus one bit for each field that differs from the
// schedule on the pump, which then records one AaSleepScheduleChange history
// log per flagged field. Whether the pump ignores a changed field whose bit
// is not set is untested.
type SetSleepScheduleChangeBitmask int32

// The fields, by their bits. The Mobi app sets Base on every request; its
// meaning is unknown.
const (
	SetSleepScheduleChangeBitmaskBase       SetSleepScheduleChangeBitmask = 1
	SetSleepScheduleChangeBitmaskEnabled    SetSleepScheduleChangeBitmask = 2
	SetSleepScheduleChangeBitmaskActiveDays SetSleepScheduleChangeBitmask = 4
	SetSleepScheduleChangeBitmaskStartTime  SetSleepScheduleChangeBitmask = 8
	SetSleepScheduleChangeBitmaskEndTime    SetSleepScheduleChangeBitmask = 16
)

// SetSleepScheduleChangeBitmasks are the fields in pumpX2's declaration
// order.
var SetSleepScheduleChangeBitmasks = []SetSleepScheduleChangeBitmask{
	SetSleepScheduleChangeBitmaskBase, SetSleepScheduleChangeBitmaskEnabled, SetSleepScheduleChangeBitmaskActiveDays,
	SetSleepScheduleChangeBitmaskStartTime, SetSleepScheduleChangeBitmaskEndTime,
}

// SetSleepScheduleChangeBitmaskFromBitmask is the fields whose bits mask
// sets, in declaration order; never nil.
func SetSleepScheduleChangeBitmaskFromBitmask(mask int32) []SetSleepScheduleChangeBitmask {
	out := []SetSleepScheduleChangeBitmask{}
	for _, b := range SetSleepScheduleChangeBitmasks {
		if mask&int32(b) != 0 {
			out = append(out, b)
		}
	}
	return out
}

// SetSleepScheduleChangeBitmaskToBitmask ORs the fields' bits.
func SetSleepScheduleChangeBitmaskToBitmask(items ...SetSleepScheduleChangeBitmask) int32 {
	var mask int32
	for _, b := range items {
		mask |= int32(b)
	}
	return mask
}

// SetSleepScheduleChangeBitmaskBetween is the fields that differ between two
// schedules, not including Base, in declaration order.
func SetSleepScheduleChangeBitmaskBetween(previous, updated currentstatus.SleepSchedule) []SetSleepScheduleChangeBitmask {
	out := []SetSleepScheduleChangeBitmask{}
	if previous.Enabled != updated.Enabled {
		out = append(out, SetSleepScheduleChangeBitmaskEnabled)
	}
	if !reflect.DeepEqual(previous.Days(), updated.Days()) {
		out = append(out, SetSleepScheduleChangeBitmaskActiveDays)
	}
	if previous.Start() != updated.Start() {
		out = append(out, SetSleepScheduleChangeBitmaskStartTime)
	}
	if previous.End() != updated.End() {
		out = append(out, SetSleepScheduleChangeBitmaskEndTime)
	}
	return out
}

// ID is the field's bit.
func (b SetSleepScheduleChangeBitmask) ID() int32 { return int32(b) }

func (b SetSleepScheduleChangeBitmask) String() string {
	switch b {
	case SetSleepScheduleChangeBitmaskBase:
		return "BASE"
	case SetSleepScheduleChangeBitmaskEnabled:
		return "ENABLED"
	case SetSleepScheduleChangeBitmaskActiveDays:
		return "ACTIVE_DAYS"
	case SetSleepScheduleChangeBitmaskStartTime:
		return "START_TIME"
	case SetSleepScheduleChangeBitmaskEndTime:
		return "END_TIME"
	}
	return fmt.Sprintf("SetSleepScheduleRequest.ChangeBitmask(%d)", int32(b))
}

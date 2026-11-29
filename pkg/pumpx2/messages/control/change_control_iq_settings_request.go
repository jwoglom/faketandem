package control

import (
	"fmt"

	"github.com/jwoglom/faketandem/pkg/pumpx2/messages"
	"github.com/jwoglom/faketandem/pkg/pumpx2/messages/helpers"
)

// ChangeControlIQSettingsRequest turns Control-IQ on or off and sets its
// weight, in pounds, and total daily insulin, in units. ChangeBitmaskRaw, the
// last payload byte, flags which of the three the pump applies.
type ChangeControlIQSettingsRequest struct {
	messages.Base
	ChangeBitmask    []ChangeControlIQSettingsChangeBitmask `pumpx2:"changeBitmask"`
	ChangeBitmaskRaw int32                                  `pumpx2:"changeBitmaskRaw"`
	Enabled          bool                                   `pumpx2:"enabled"`
	WeightLbs        int32                                  `pumpx2:"weightLbs"`
	// TotalDailyInsulinUnits is read as a signed byte, so a total over 127
	// reads back negative.
	TotalDailyInsulinUnits int32 `pumpx2:"totalDailyInsulinUnits"`
}

var changeControlIQSettingsRequestProps = messages.Props{OpCode: -54, Size: 6, Signed: true, Type: messages.Request, Characteristic: messages.Control,
	Response: "ChangeControlIQSettingsResponse"}

func init() {
	messages.Register("ChangeControlIQSettingsRequest", &ChangeControlIQSettingsRequest{}, changeControlIQSettingsRequestProps,
		messages.Constructor{
			Params: "boolean enabled, int weightLbs, int totalDailyInsulinUnits, int changeBitmaskRaw",
			Func:   NewChangeControlIQSettingsRequestWithBitmaskRaw,
		},
		messages.Constructor{
			Params: "boolean enabled, int weightLbs, int totalDailyInsulinUnits, Set<ChangeControlIQSettingsRequest.ChangeBitmask> changeBitmask",
			Func:   NewChangeControlIQSettingsRequestWithBitmask,
		},
		messages.Constructor{Params: "boolean enabled, int weightLbs, int totalDailyInsulinUnits", Func: NewChangeControlIQSettingsRequest},
		messages.Constructor{Params: "byte[] raw", Func: NewChangeControlIQSettingsRequestFromCargo},
	)
}

// NewChangeControlIQSettingsRequest builds the request flagging only
// Enabled, as pumpX2 does by default.
func NewChangeControlIQSettingsRequest(enabled bool, weightLbs, totalDailyInsulinUnits int32) *ChangeControlIQSettingsRequest {
	return NewChangeControlIQSettingsRequestWithBitmaskRaw(enabled, weightLbs, totalDailyInsulinUnits, ChangeControlIQSettingsChangeBitmaskEnabled.ID())
}

// NewChangeControlIQSettingsRequestWithBitmask builds the request flagging
// the settings in changeBitmask.
func NewChangeControlIQSettingsRequestWithBitmask(enabled bool, weightLbs, totalDailyInsulinUnits int32,
	changeBitmask []ChangeControlIQSettingsChangeBitmask) *ChangeControlIQSettingsRequest {
	return NewChangeControlIQSettingsRequestWithBitmaskRaw(enabled, weightLbs, totalDailyInsulinUnits,
		ChangeControlIQSettingsChangeBitmaskToBitmask(changeBitmask...))
}

// NewChangeControlIQSettingsRequestWithBitmaskRaw builds the request with
// changeBitmaskRaw as its last byte. Its fields are what the payload reads
// back as.
func NewChangeControlIQSettingsRequestWithBitmaskRaw(enabled bool, weightLbs, totalDailyInsulinUnits, changeBitmaskRaw int32) *ChangeControlIQSettingsRequest {
	m := &ChangeControlIQSettingsRequest{}
	// pumpX2 always writes 1 to byte 3, which it does not name.
	m.decode(helpers.Combine(
		[]byte{helpers.Bool(enabled)},
		helpers.FirstTwoBytesLittleEndian(weightLbs),
		[]byte{1, byte(totalDailyInsulinUnits), byte(changeBitmaskRaw)},
	))
	return m
}

// NewChangeControlIQSettingsRequestFromCargo parses a request's payload.
func NewChangeControlIQSettingsRequestFromCargo(raw []byte) (*ChangeControlIQSettingsRequest, error) {
	m := &ChangeControlIQSettingsRequest{}
	return m, m.Parse(raw)
}

// Parse implements messages.Message.
func (m *ChangeControlIQSettingsRequest) Parse(raw []byte) error {
	raw = messages.RemoveSignedRequestHmacBytes(changeControlIQSettingsRequestProps, raw)
	if len(raw) != changeControlIQSettingsRequestProps.Size {
		return messages.InvalidLength("ChangeControlIQSettingsRequest", len(raw), changeControlIQSettingsRequestProps.Size)
	}
	m.decode(raw)
	return nil
}

func (m *ChangeControlIQSettingsRequest) decode(raw []byte) {
	m.SetCargo(raw)
	m.Enabled = raw[0] == 1
	m.WeightLbs = helpers.ReadShort(raw, 1)
	m.TotalDailyInsulinUnits = int32(int8(raw[4]))
	m.ChangeBitmaskRaw = int32(int8(raw[5]))
	m.ChangeBitmask = ChangeControlIQSettingsChangeBitmaskFromBitmask(m.ChangeBitmaskRaw)
}

// ChangeControlIQSettingsChangeBitmask is pumpX2's
// ChangeControlIQSettingsRequest.ChangeBitmask: one setting the request
// applies, as a bit of ChangeBitmaskRaw. Its Java name is taken in this
// package by SetPumpSoundsRequest's ChangeBitmask.
type ChangeControlIQSettingsChangeBitmask int32

// The settings, by their bits.
const (
	ChangeControlIQSettingsChangeBitmaskEnabled           ChangeControlIQSettingsChangeBitmask = 1
	ChangeControlIQSettingsChangeBitmaskWeight            ChangeControlIQSettingsChangeBitmask = 2
	ChangeControlIQSettingsChangeBitmaskTotalDailyInsulin ChangeControlIQSettingsChangeBitmask = 4
)

// ChangeControlIQSettingsChangeBitmasks are the settings in pumpX2's
// declaration order.
var ChangeControlIQSettingsChangeBitmasks = []ChangeControlIQSettingsChangeBitmask{
	ChangeControlIQSettingsChangeBitmaskEnabled, ChangeControlIQSettingsChangeBitmaskWeight, ChangeControlIQSettingsChangeBitmaskTotalDailyInsulin,
}

// ChangeControlIQSettingsChangeBitmaskFromBitmask is the settings whose bits
// mask sets, in declaration order; never nil.
func ChangeControlIQSettingsChangeBitmaskFromBitmask(mask int32) []ChangeControlIQSettingsChangeBitmask {
	out := []ChangeControlIQSettingsChangeBitmask{}
	for _, b := range ChangeControlIQSettingsChangeBitmasks {
		if mask&int32(b) != 0 {
			out = append(out, b)
		}
	}
	return out
}

// ChangeControlIQSettingsChangeBitmaskToBitmask ORs the settings' bits.
func ChangeControlIQSettingsChangeBitmaskToBitmask(items ...ChangeControlIQSettingsChangeBitmask) int32 {
	var mask int32
	for _, b := range items {
		mask |= int32(b)
	}
	return mask
}

// ID is the setting's bit.
func (b ChangeControlIQSettingsChangeBitmask) ID() int32 { return int32(b) }

func (b ChangeControlIQSettingsChangeBitmask) String() string {
	switch b {
	case ChangeControlIQSettingsChangeBitmaskEnabled:
		return "ENABLED"
	case ChangeControlIQSettingsChangeBitmaskWeight:
		return "WEIGHT"
	case ChangeControlIQSettingsChangeBitmaskTotalDailyInsulin:
		return "TOTAL_DAILY_INSULIN"
	}
	return fmt.Sprintf("ChangeControlIQSettingsRequest.ChangeBitmask(%d)", int32(b))
}

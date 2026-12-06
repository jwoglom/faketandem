package control

import "github.com/jwoglom/faketandem/pkg/pumpx2/messages"

// SetLocalizationResponse is the pump's answer to a SetLocalizationRequest, as a one-byte status. pumpX2 has not confirmed its size
// against a capture.
type SetLocalizationResponse struct {
	messages.Base
	Status int32 `pumpx2:"status"`
}

var setLocalizationResponseProps = messages.Props{OpCode: -117, Size: 1, VariableSize: true, Type: messages.Response, Characteristic: messages.Control, Request: "SetLocalizationRequest"}

func init() {
	messages.Register("SetLocalizationResponse", &SetLocalizationResponse{}, setLocalizationResponseProps,
		messages.Constructor{Params: "byte[] raw", Func: NewSetLocalizationResponseFromCargo},
	)
}

// NewSetLocalizationResponseFromCargo parses a response's payload.
func NewSetLocalizationResponseFromCargo(raw []byte) (*SetLocalizationResponse, error) {
	m := &SetLocalizationResponse{}
	return m, m.Parse(raw)
}

// Parse implements messages.Message. A payload of any length parses, its
// first byte read where present.
func (m *SetLocalizationResponse) Parse(raw []byte) error {
	m.SetCargo(raw)
	if len(raw) >= 1 {
		m.Status = int32(int8(raw[0]))
	}
	return nil
}

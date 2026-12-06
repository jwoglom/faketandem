package control

import "github.com/jwoglom/faketandem/pkg/pumpx2/messages"

// HistoryLogEraseResponse is the pump's answer to a HistoryLogEraseRequest, as a one-byte status. pumpX2 has not confirmed its size
// against a capture.
type HistoryLogEraseResponse struct {
	messages.Base
	Status int32 `pumpx2:"status"`
}

var historyLogEraseResponseProps = messages.Props{OpCode: -21, Size: 1, VariableSize: true, Type: messages.Response, Characteristic: messages.Control, Request: "HistoryLogEraseRequest"}

func init() {
	messages.Register("HistoryLogEraseResponse", &HistoryLogEraseResponse{}, historyLogEraseResponseProps,
		messages.Constructor{Params: "byte[] raw", Func: NewHistoryLogEraseResponseFromCargo},
	)
}

// NewHistoryLogEraseResponseFromCargo parses a response's payload.
func NewHistoryLogEraseResponseFromCargo(raw []byte) (*HistoryLogEraseResponse, error) {
	m := &HistoryLogEraseResponse{}
	return m, m.Parse(raw)
}

// Parse implements messages.Message. A payload of any length parses, its
// first byte read where present.
func (m *HistoryLogEraseResponse) Parse(raw []byte) error {
	m.SetCargo(raw)
	if len(raw) >= 1 {
		m.Status = int32(int8(raw[0]))
	}
	return nil
}

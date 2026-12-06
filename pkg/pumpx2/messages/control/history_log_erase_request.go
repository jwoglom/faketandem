package control

import "github.com/jwoglom/faketandem/pkg/pumpx2/messages"

// HistoryLogEraseRequest erases the pump's history log, a service and
// factory command. It has no payload.
type HistoryLogEraseRequest struct {
	messages.Base
}

var historyLogEraseRequestProps = messages.Props{OpCode: -22, VariableSize: true, Signed: true, Type: messages.Request, Characteristic: messages.Control, Response: "HistoryLogEraseResponse"}

func init() {
	messages.Register("HistoryLogEraseRequest", &HistoryLogEraseRequest{}, historyLogEraseRequestProps,
		messages.Constructor{Func: NewHistoryLogEraseRequest},
	)
}

// NewHistoryLogEraseRequest builds the request.
func NewHistoryLogEraseRequest() *HistoryLogEraseRequest {
	m := &HistoryLogEraseRequest{}
	m.SetCargo([]byte{})
	return m
}

// Parse implements messages.Message. As in pumpX2 it first drops a signed
// request's 24-byte trailer. A payload of any length parses.
func (m *HistoryLogEraseRequest) Parse(raw []byte) error {
	raw = messages.RemoveSignedRequestHmacBytes(historyLogEraseRequestProps, raw)
	m.SetCargo(raw)
	return nil
}

package control

import "github.com/jwoglom/faketandem/pkg/pumpx2/messages"

// ExerciseControlResponse is the pump's answer to an ExerciseControlRequest, as a one-byte status. pumpX2 has not confirmed its size
// against a capture.
type ExerciseControlResponse struct {
	messages.Base
	Status int32 `pumpx2:"status"`
}

var exerciseControlResponseProps = messages.Props{OpCode: -9, Size: 1, VariableSize: true, Type: messages.Response, Characteristic: messages.Control, Request: "ExerciseControlRequest"}

func init() {
	messages.Register("ExerciseControlResponse", &ExerciseControlResponse{}, exerciseControlResponseProps,
		messages.Constructor{Params: "byte[] raw", Func: NewExerciseControlResponseFromCargo},
	)
}

// NewExerciseControlResponseFromCargo parses a response's payload.
func NewExerciseControlResponseFromCargo(raw []byte) (*ExerciseControlResponse, error) {
	m := &ExerciseControlResponse{}
	return m, m.Parse(raw)
}

// Parse implements messages.Message. A payload of any length parses, its
// first byte read where present.
func (m *ExerciseControlResponse) Parse(raw []byte) error {
	m.SetCargo(raw)
	if len(raw) >= 1 {
		m.Status = int32(int8(raw[0]))
	}
	return nil
}

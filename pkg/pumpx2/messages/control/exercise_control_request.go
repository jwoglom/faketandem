package control

import "github.com/jwoglom/faketandem/pkg/pumpx2/messages"

// ExerciseControlRequest starts, stops or saves Control-IQ exercise:
// RequestType is ExerciseControlRequestTypeStart, Stop or Save, and
// ChoiceType ExerciseControlChoiceContinuous or Duration. pumpX2 infers the
// layout; no capture confirms it yet.
type ExerciseControlRequest struct {
	messages.Base
	RequestType int32 `pumpx2:"requestType"`
	ChoiceType  int32 `pumpx2:"choiceType"`
}

// pumpX2's ExerciseControlRequest constants.
const (
	ExerciseControlRequestTypeStart int32 = 0
	ExerciseControlRequestTypeStop  int32 = 1
	ExerciseControlRequestTypeSave  int32 = 2

	ExerciseControlChoiceContinuous int32 = 0
	ExerciseControlChoiceDuration   int32 = 1
)

var exerciseControlRequestProps = messages.Props{OpCode: -10, Size: 2, VariableSize: true, Signed: true, Type: messages.Request, Characteristic: messages.Control, Response: "ExerciseControlResponse"}

func init() {
	messages.Register("ExerciseControlRequest", &ExerciseControlRequest{}, exerciseControlRequestProps,
		messages.Constructor{Params: "int requestType, int choiceType", Func: NewExerciseControlRequest},
	)
}

// NewExerciseControlRequest builds the request.
func NewExerciseControlRequest(requestType, choiceType int32) *ExerciseControlRequest {
	m := &ExerciseControlRequest{RequestType: requestType, ChoiceType: choiceType}
	m.SetCargo([]byte{byte(requestType), byte(choiceType)})
	return m
}

// Parse implements messages.Message. As in pumpX2 it first drops a signed
// request's 24-byte trailer. A payload of any length parses, its first two
// bytes read where present.
func (m *ExerciseControlRequest) Parse(raw []byte) error {
	raw = messages.RemoveSignedRequestHmacBytes(exerciseControlRequestProps, raw)
	m.SetCargo(raw)
	if len(raw) >= 1 {
		m.RequestType = int32(int8(raw[0]))
	}
	if len(raw) >= 2 {
		m.ChoiceType = int32(int8(raw[1]))
	}
	return nil
}

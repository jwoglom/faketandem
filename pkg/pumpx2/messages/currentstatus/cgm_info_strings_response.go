package currentstatus

import "github.com/jwoglom/faketandem/pkg/pumpx2/messages"

// CGMInfoStringsResponse is the CGM transmitter's information strings. pumpX2
// keeps only the raw payload, as its layout is not yet known.
type CGMInfoStringsResponse struct {
	messages.Base
}

var cgmInfoStringsResponseProps = messages.Props{OpCode: -121, VariableSize: true, Type: messages.Response, Request: "CGMInfoStringsRequest"}

func init() {
	messages.Register("CGMInfoStringsResponse", &CGMInfoStringsResponse{}, cgmInfoStringsResponseProps,
		messages.Constructor{Params: "byte[] raw", Func: NewCGMInfoStringsResponseFromCargo},
	)
}

// NewCGMInfoStringsResponseFromCargo parses a response's payload.
func NewCGMInfoStringsResponseFromCargo(raw []byte) (*CGMInfoStringsResponse, error) {
	m := &CGMInfoStringsResponse{}
	return m, m.Parse(raw)
}

// Parse implements messages.Message. A payload of any length parses.
func (m *CGMInfoStringsResponse) Parse(raw []byte) error {
	m.SetCargo(raw)
	return nil
}

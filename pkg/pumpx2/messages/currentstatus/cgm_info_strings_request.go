package currentstatus

import "github.com/jwoglom/faketandem/pkg/pumpx2/messages"

// CGMInfoStringsRequest asks for the CGM transmitter's information strings.
type CGMInfoStringsRequest struct {
	messages.Base
}

var cgmInfoStringsRequestProps = messages.Props{OpCode: -122, Type: messages.Request, Response: "CGMInfoStringsResponse"}

func init() {
	messages.Register("CGMInfoStringsRequest", &CGMInfoStringsRequest{}, cgmInfoStringsRequestProps,
		messages.Constructor{Func: NewCGMInfoStringsRequest},
	)
}

// NewCGMInfoStringsRequest is the request, which has no payload.
func NewCGMInfoStringsRequest() *CGMInfoStringsRequest {
	m := &CGMInfoStringsRequest{}
	m.SetCargo([]byte{})
	return m
}

// Parse implements messages.Message.
func (m *CGMInfoStringsRequest) Parse(raw []byte) error {
	if len(raw) != cgmInfoStringsRequestProps.Size {
		return messages.InvalidLength("CGMInfoStringsRequest", len(raw), cgmInfoStringsRequestProps.Size)
	}
	m.SetCargo(raw)
	return nil
}

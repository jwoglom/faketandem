package control

import "github.com/jwoglom/faketandem/pkg/pumpx2/messages"

// FuelGaugeDataRequest asks for the pump battery's fuel-gauge readings. It
// has no payload.
type FuelGaugeDataRequest struct {
	messages.Base
}

var fuelGaugeDataRequestProps = messages.Props{OpCode: -48, Signed: true, Type: messages.Request, Characteristic: messages.Control, Response: "FuelGaugeDataResponse"}

func init() {
	messages.Register("FuelGaugeDataRequest", &FuelGaugeDataRequest{}, fuelGaugeDataRequestProps,
		messages.Constructor{Func: NewFuelGaugeDataRequest},
	)
}

// NewFuelGaugeDataRequest builds the request.
func NewFuelGaugeDataRequest() *FuelGaugeDataRequest {
	m := &FuelGaugeDataRequest{}
	m.SetCargo([]byte{})
	return m
}

// Parse implements messages.Message. As in pumpX2 it first drops a signed
// request's 24-byte trailer, so only an empty payload parses.
func (m *FuelGaugeDataRequest) Parse(raw []byte) error {
	raw = messages.RemoveSignedRequestHmacBytes(fuelGaugeDataRequestProps, raw)
	if len(raw) != fuelGaugeDataRequestProps.Size {
		return messages.InvalidLength("FuelGaugeDataRequest", len(raw), fuelGaugeDataRequestProps.Size)
	}
	m.SetCargo(raw)
	return nil
}

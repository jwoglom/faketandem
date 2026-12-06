package control

import (
	"github.com/jwoglom/faketandem/pkg/pumpx2/messages"
	"github.com/jwoglom/faketandem/pkg/pumpx2/messages/helpers"
)

// FuelGaugeDataResponse is the pump battery's fuel-gauge readings: voltage,
// current (negative while charging), and remaining and full charge
// capacity. pumpX2 does not yet know the units.
type FuelGaugeDataResponse struct {
	messages.Base
	BatteryVoltage          int32 `pumpx2:"batteryVoltage"`
	BatteryCurrent          int32 `pumpx2:"batteryCurrent"`
	RemainingChargeCapacity int32 `pumpx2:"remainingChargeCapacity"`
	FullChargeCapacity      int32 `pumpx2:"fullChargeCapacity"`
}

var fuelGaugeDataResponseProps = messages.Props{OpCode: -47, Size: 8, Type: messages.Response, Characteristic: messages.Control, Request: "FuelGaugeDataRequest"}

func init() {
	messages.Register("FuelGaugeDataResponse", &FuelGaugeDataResponse{}, fuelGaugeDataResponseProps,
		messages.Constructor{
			Params: "int batteryVoltage, int batteryCurrent, int remainingChargeCapacity, int fullChargeCapacity",
			Func:   NewFuelGaugeDataResponse,
		},
		messages.Constructor{Params: "byte[] raw", Func: NewFuelGaugeDataResponseFromCargo},
	)
}

// NewFuelGaugeDataResponse builds the response.
func NewFuelGaugeDataResponse(batteryVoltage, batteryCurrent, remainingChargeCapacity, fullChargeCapacity int32) *FuelGaugeDataResponse {
	m := &FuelGaugeDataResponse{
		BatteryVoltage:          batteryVoltage,
		BatteryCurrent:          batteryCurrent,
		RemainingChargeCapacity: remainingChargeCapacity,
		FullChargeCapacity:      fullChargeCapacity,
	}
	m.SetCargo(helpers.Combine(
		helpers.FirstTwoBytesLittleEndian(batteryVoltage),
		helpers.FirstTwoBytesLittleEndian(batteryCurrent),
		helpers.FirstTwoBytesLittleEndian(remainingChargeCapacity),
		helpers.FirstTwoBytesLittleEndian(fullChargeCapacity),
	))
	return m
}

// NewFuelGaugeDataResponseFromCargo parses a response's payload.
func NewFuelGaugeDataResponseFromCargo(raw []byte) (*FuelGaugeDataResponse, error) {
	m := &FuelGaugeDataResponse{}
	return m, m.Parse(raw)
}

// Parse implements messages.Message.
func (m *FuelGaugeDataResponse) Parse(raw []byte) error {
	if len(raw) != fuelGaugeDataResponseProps.Size {
		return messages.InvalidLength("FuelGaugeDataResponse", len(raw), fuelGaugeDataResponseProps.Size)
	}
	m.SetCargo(raw)
	m.BatteryVoltage = helpers.ReadShort(raw, 0)
	m.BatteryCurrent = int32(int16(helpers.ReadShort(raw, 2)))
	m.RemainingChargeCapacity = helpers.ReadShort(raw, 4)
	m.FullChargeCapacity = helpers.ReadShort(raw, 6)
	return nil
}

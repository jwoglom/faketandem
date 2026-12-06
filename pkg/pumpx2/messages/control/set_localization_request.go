package control

import "github.com/jwoglom/faketandem/pkg/pumpx2/messages"

// SetLocalizationRequest sets the pump's glucose unit, language and region,
// one byte each. pumpX2 infers the layout from LocalizationResponse; no
// capture confirms it yet.
type SetLocalizationRequest struct {
	messages.Base
	GlucoseUOM       int32 `pumpx2:"glucoseUOM"`
	LanguageSelected int32 `pumpx2:"languageSelected"`
	RegionSetting    int32 `pumpx2:"regionSetting"`
}

var setLocalizationRequestProps = messages.Props{OpCode: -118, Size: 3, VariableSize: true, Signed: true, Type: messages.Request, Characteristic: messages.Control, Response: "SetLocalizationResponse"}

func init() {
	messages.Register("SetLocalizationRequest", &SetLocalizationRequest{}, setLocalizationRequestProps,
		messages.Constructor{Params: "int glucoseUOM, int languageSelected, int regionSetting", Func: NewSetLocalizationRequest},
	)
}

// NewSetLocalizationRequest builds the request.
func NewSetLocalizationRequest(glucoseUOM, languageSelected, regionSetting int32) *SetLocalizationRequest {
	m := &SetLocalizationRequest{GlucoseUOM: glucoseUOM, LanguageSelected: languageSelected, RegionSetting: regionSetting}
	m.SetCargo([]byte{byte(glucoseUOM), byte(languageSelected), byte(regionSetting)})
	return m
}

// Parse implements messages.Message. As in pumpX2 it first drops a signed
// request's 24-byte trailer. A payload of any length parses, its first
// three bytes read where present.
func (m *SetLocalizationRequest) Parse(raw []byte) error {
	raw = messages.RemoveSignedRequestHmacBytes(setLocalizationRequestProps, raw)
	m.SetCargo(raw)
	if len(raw) >= 1 {
		m.GlucoseUOM = int32(int8(raw[0]))
	}
	if len(raw) >= 2 {
		m.LanguageSelected = int32(int8(raw[1]))
	}
	if len(raw) >= 3 {
		m.RegionSetting = int32(int8(raw[2]))
	}
	return nil
}

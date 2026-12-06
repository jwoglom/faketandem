package control_test

import (
	"testing"

	"github.com/jwoglom/faketandem/pkg/pumpx2/messages/parity"
)

func TestSetLocalizationRequestMatchesJar(t *testing.T) {
	parity.CheckClass(t, "SetLocalizationRequest")
}

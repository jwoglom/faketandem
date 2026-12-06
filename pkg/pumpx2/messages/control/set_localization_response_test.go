package control_test

import (
	"testing"

	"github.com/jwoglom/faketandem/pkg/pumpx2/messages/parity"
)

func TestSetLocalizationResponseMatchesJar(t *testing.T) {
	parity.CheckClass(t, "SetLocalizationResponse")
}

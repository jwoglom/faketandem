package currentstatus_test

import (
	"testing"

	"github.com/jwoglom/faketandem/pkg/pumpx2/messages/parity"
)

func TestCGMInfoStringsResponseMatchesJar(t *testing.T) {
	parity.CheckClass(t, "CGMInfoStringsResponse")
}

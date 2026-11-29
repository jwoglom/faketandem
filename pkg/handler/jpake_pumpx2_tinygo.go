//go:build tinygo

package handler

import (
	"errors"

	"github.com/jwoglom/faketandem/pkg/pumpx2"
)

var errNoPumpX2JPAKE = errors.New("this build has no pumpX2 jpake-server: use -jpake-mode go")

// PumpX2JPAKEAuthenticator stands in for the authenticator that runs pumpX2's
// jpake-server, which a TinyGo build cannot start. Every round fails.
type PumpX2JPAKEAuthenticator struct {
	pairingCode string
}

// NewPumpX2JPAKEAuthenticator returns an authenticator whose rounds fail.
func NewPumpX2JPAKEAuthenticator(pairingCode string, _ *pumpx2.Bridge, _, _, _, _, _ string) *PumpX2JPAKEAuthenticator {
	return &PumpX2JPAKEAuthenticator{pairingCode: pairingCode}
}

// Prepare fails.
func (j *PumpX2JPAKEAuthenticator) Prepare() error { return errNoPumpX2JPAKE }

// ProcessRound fails.
func (j *PumpX2JPAKEAuthenticator) ProcessRound(int, map[string]interface{}) (map[string]interface{}, error) {
	return nil, errNoPumpX2JPAKE
}

// GetSharedSecret fails.
func (j *PumpX2JPAKEAuthenticator) GetSharedSecret() ([]byte, error) { return nil, errNoPumpX2JPAKE }

// GetLongTermSecret fails.
func (j *PumpX2JPAKEAuthenticator) GetLongTermSecret() ([]byte, error) { return nil, errNoPumpX2JPAKE }

// IsComplete reports false.
func (j *PumpX2JPAKEAuthenticator) IsComplete() bool { return false }

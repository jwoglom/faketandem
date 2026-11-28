//go:build tinygo

package pumpx2

import "errors"

// newCliparserRunner fails: a TinyGo build cannot run a JVM, so only the Go
// codec is there.
func newCliparserRunner(_, _, _, _, _ string) (Runner, error) {
	return nil, errors.New("this build has no pumpX2 cliparser: use the native message codec")
}

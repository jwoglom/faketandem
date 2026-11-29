//go:build !tinygo

package pumpx2

import (
	"fmt"

	"github.com/jwoglom/faketandem/pkg/log"
)

// newCliparserRunner starts pumpX2's cliparser: through gradle, from the jar
// at jarPath, or from a jar built out of the pumpX2 checkout.
func newCliparserRunner(pumpX2Path, mode, gradleCmd, javaCmd, jarPath string) (Runner, error) {
	switch {
	case mode == "gradle":
		log.Info("Using gradle mode for cliparser")
		return NewGradleRunner(pumpX2Path, gradleCmd), nil
	case jarPath != "":
		log.Infof("Using prebuilt cliparser JAR: %s", jarPath)
		return NewServeRunner(jarPath, javaCmd), nil
	default:
		log.Info("Using JAR mode for cliparser")
		builtJarPath, err := BuildCliParserJAR(pumpX2Path, gradleCmd)
		if err != nil {
			return nil, fmt.Errorf("failed to initialize cliparser JAR: %w", err)
		}
		log.Infof("Using cliparser JAR: %s", builtJarPath)
		return NewServeRunner(builtJarPath, javaCmd), nil
	}
}

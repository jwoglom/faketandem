// Package logruslog sends the emulator's log lines (pkg/log) through logrus,
// so they share its formatter and output with everything else that logs
// there.
package logruslog

import (
	"github.com/sirupsen/logrus"

	"github.com/jwoglom/faketandem/pkg/log"
)

// Install routes pkg/log's lines to logrus's standard logger.
func Install() {
	log.SetOutput(func(l log.Level, msg string) {
		logrus.StandardLogger().Log(logrus.Level(l), msg)
	})
}

// SetLevel sets the level of pkg/log and of logrus's standard logger.
func SetLevel(l log.Level) {
	log.SetLevel(l)
	logrus.SetLevel(logrus.Level(l))
}

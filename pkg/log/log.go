// Package log is the emulator's logging: leveled, printf-style, and with no
// dependency beyond the standard library, so the packages that make up the
// pump build wherever Go does. A program chooses where the lines go with
// SetOutput; pkg/log/logruslog sends them through logrus, as the faketandem
// binary does.
package log

import (
	"fmt"
	"os"
	"sync"
	"sync/atomic"
)

// Level is a line's severity. The values are logrus's, so the two convert
// directly.
type Level uint32

// The levels, most severe first.
const (
	FatalLevel Level = iota + 1
	ErrorLevel
	WarnLevel
	InfoLevel
	DebugLevel
	TraceLevel
)

func (l Level) String() string {
	switch l {
	case FatalLevel:
		return "fatal"
	case ErrorLevel:
		return "error"
	case WarnLevel:
		return "warning"
	case InfoLevel:
		return "info"
	case DebugLevel:
		return "debug"
	case TraceLevel:
		return "trace"
	}
	return "unknown"
}

// Output receives each line at or above the level in force.
type Output func(level Level, msg string)

var (
	level    = uint32(InfoLevel)
	outputMu sync.RWMutex
	output   Output = stderr
	// exit ends the program after a Fatal line. Tests replace it.
	exit = osExit
)

func osExit(code int) { os.Exit(code) }

func stderr(l Level, msg string) {
	fmt.Fprintf(os.Stderr, "%s: %s\n", l, msg)
}

// SetLevel sets the least severe level that is logged. The default is
// InfoLevel.
func SetLevel(l Level) { atomic.StoreUint32(&level, uint32(l)) }

// GetLevel returns the least severe level that is logged.
func GetLevel() Level { return Level(atomic.LoadUint32(&level)) }

// IsLevelEnabled reports whether a line at l would be logged.
func IsLevelEnabled(l Level) bool { return l <= GetLevel() }

// SetOutput sets where lines go. Nil restores the default, which writes
// them to standard error.
func SetOutput(o Output) {
	if o == nil {
		o = stderr
	}
	outputMu.Lock()
	output = o
	outputMu.Unlock()
}

func emit(l Level, msg string) {
	outputMu.RLock()
	o := output
	outputMu.RUnlock()
	o(l, msg)
}

func logf(l Level, format string, args []interface{}) {
	if IsLevelEnabled(l) {
		emit(l, fmt.Sprintf(format, args...))
	}
}

func logln(l Level, args []interface{}) {
	if IsLevelEnabled(l) {
		emit(l, fmt.Sprint(args...))
	}
}

// Tracef logs at TraceLevel.
func Tracef(format string, args ...interface{}) { logf(TraceLevel, format, args) }

// Debugf logs at DebugLevel.
func Debugf(format string, args ...interface{}) { logf(DebugLevel, format, args) }

// Infof logs at InfoLevel.
func Infof(format string, args ...interface{}) { logf(InfoLevel, format, args) }

// Warnf logs at WarnLevel.
func Warnf(format string, args ...interface{}) { logf(WarnLevel, format, args) }

// Errorf logs at ErrorLevel.
func Errorf(format string, args ...interface{}) { logf(ErrorLevel, format, args) }

// Fatalf logs at FatalLevel, whatever level is in force, and exits with
// status 1.
func Fatalf(format string, args ...interface{}) {
	emit(FatalLevel, fmt.Sprintf(format, args...))
	exit(1)
}

// Trace logs its operands, formatted as fmt.Sprint does, at TraceLevel.
func Trace(args ...interface{}) { logln(TraceLevel, args) }

// Debug logs its operands at DebugLevel.
func Debug(args ...interface{}) { logln(DebugLevel, args) }

// Info logs its operands at InfoLevel.
func Info(args ...interface{}) { logln(InfoLevel, args) }

// Warn logs its operands at WarnLevel.
func Warn(args ...interface{}) { logln(WarnLevel, args) }

// Error logs its operands at ErrorLevel.
func Error(args ...interface{}) { logln(ErrorLevel, args) }

// Fatal logs its operands at FatalLevel and exits with status 1.
func Fatal(args ...interface{}) {
	emit(FatalLevel, fmt.Sprint(args...))
	exit(1)
}

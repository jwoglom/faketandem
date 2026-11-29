package log

import (
	"testing"
)

type line struct {
	level Level
	msg   string
}

func capture(t *testing.T) *[]line {
	t.Helper()
	var lines []line
	SetOutput(func(l Level, msg string) { lines = append(lines, line{l, msg}) })
	before := GetLevel()
	t.Cleanup(func() {
		SetOutput(nil)
		SetLevel(before)
	})
	return &lines
}

func TestLinesBelowTheLevelAreDropped(t *testing.T) {
	lines := capture(t)
	SetLevel(InfoLevel)
	Debugf("dropped %d", 1)
	Trace("dropped")
	Infof("kept %d", 2)
	Warn("kept ", 3)
	Errorf("kept %s", "too")
	want := []line{{InfoLevel, "kept 2"}, {WarnLevel, "kept 3"}, {ErrorLevel, "kept too"}}
	if len(*lines) != len(want) {
		t.Fatalf("logged %v, want %v", *lines, want)
	}
	for i, w := range want {
		if (*lines)[i] != w {
			t.Errorf("line %d is %v, want %v", i, (*lines)[i], w)
		}
	}
}

func TestTraceLevelLogsEverything(t *testing.T) {
	lines := capture(t)
	SetLevel(TraceLevel)
	Tracef("a")
	Debug("b")
	if len(*lines) != 2 {
		t.Fatalf("logged %v, want two lines", *lines)
	}
}

func TestFatalLogsAndExitsWhateverTheLevel(t *testing.T) {
	lines := capture(t)
	SetLevel(ErrorLevel)
	status := -1
	exit = func(code int) { status = code }
	t.Cleanup(func() { exit = osExit })
	Fatalf("gone: %s", "why")
	if status != 1 {
		t.Errorf("exit status %d, want 1", status)
	}
	if len(*lines) != 1 || (*lines)[0] != (line{FatalLevel, "gone: why"}) {
		t.Errorf("logged %v", *lines)
	}
}

package logging

import (
	"bytes"
	"strings"
	"sync"
	"testing"
)

func TestParseLevelAndString(t *testing.T) {
	cases := []struct {
		raw  string
		want Level
		text string
	}{
		{"debug", LevelDebug, "debug"},
		{" INFO ", LevelInfo, "info"},
		{"warn", LevelWarn, "warn"},
		{"warning", LevelWarn, "warn"},
		{"error", LevelError, "error"},
		{"", LevelInfo, "info"},
		{"verbose", LevelInfo, "info"},
	}
	for _, tc := range cases {
		got := ParseLevel(tc.raw)
		if got != tc.want {
			t.Fatalf("ParseLevel(%q) = %v, want %v", tc.raw, got, tc.want)
		}
		if got.String() != tc.text {
			t.Fatalf("Level(%v).String() = %q, want %q", got, got.String(), tc.text)
		}
	}
}

func TestThresholdFiltering(t *testing.T) {
	cases := []struct {
		level string
		want  []string
	}{
		{"debug", []string{"debug", "info", "warn", "error"}},
		{"info", []string{"info", "warn", "error"}},
		{"warn", []string{"warn", "error"}},
		{"error", []string{"error"}},
	}
	for _, tc := range cases {
		t.Run(tc.level, func(t *testing.T) {
			var buf bytes.Buffer
			l := New(&buf, ParseLevel(tc.level))
			l.Debugf("d %d", 1)
			l.Infof("i %d", 2)
			l.Warnf("w %d", 3)
			l.Errorf("e %d", 4)
			lines := strings.Split(strings.TrimSuffix(buf.String(), "\n"), "\n")
			if len(tc.want) == 0 {
				if buf.Len() != 0 {
					t.Fatalf("output = %q, want empty", buf.String())
				}
				return
			}
			if len(lines) != len(tc.want) {
				t.Fatalf("lines = %q, want %d records", lines, len(tc.want))
			}
			for i, name := range tc.want {
				wantPrefix := "fwdstack: " + name + ": "
				if !strings.HasPrefix(lines[i], wantPrefix) {
					t.Fatalf("line %d = %q, want prefix %q", i, lines[i], wantPrefix)
				}
			}
		})
	}
}

func TestEnabledAndNilSafety(t *testing.T) {
	var nilLogger *Logger
	if nilLogger.Enabled(LevelError) {
		t.Fatal("nil logger enabled")
	}
	nilLogger.Debugf("ignored")
	nilLogger.Warnf("ignored")

	var buf bytes.Buffer
	l := New(&buf, LevelWarn)
	if l.Enabled(LevelInfo) || !l.Enabled(LevelWarn) || !l.Enabled(LevelError) {
		t.Fatalf("Enabled threshold wrong: info=%v warn=%v error=%v",
			l.Enabled(LevelInfo), l.Enabled(LevelWarn), l.Enabled(LevelError))
	}
	if l.Level() != LevelWarn {
		t.Fatalf("Level() = %v, want warn", l.Level())
	}
	discard := Discard()
	if discard.Enabled(LevelError) {
		t.Fatal("Discard logger enabled")
	}
	discard.Errorf("ignored")
}

func TestNewlinesEscapedAndConcurrentSafe(t *testing.T) {
	var buf bytes.Buffer
	l := New(&buf, LevelDebug)
	l.Warnf("first\nsecond\r\nthird")
	if got := buf.String(); got != "fwdstack: warn: first\\nsecond\\nthird\n" {
		t.Fatalf("output = %q, want escaped single line", got)
	}

	var conc bytes.Buffer
	cl := New(&conc, LevelDebug)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				cl.Debugf("line %d", j)
			}
		}()
	}
	wg.Wait()
	lines := strings.Split(strings.TrimSuffix(conc.String(), "\n"), "\n")
	if len(lines) != 400 {
		t.Fatalf("concurrent lines = %d, want 400", len(lines))
	}
	for _, line := range lines {
		if !strings.HasPrefix(line, "fwdstack: debug: line ") {
			t.Fatalf("malformed concurrent line %q", line)
		}
	}
}

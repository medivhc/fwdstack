// Package logging implements the process-level leveled diagnostic logger used
// by the fwdstack CLI. It is stdlib-only and nil-safe so tests and embedders
// can pass a zero logger without branching.
//
// Diagnostics are written to one writer (stderr in the CLI) as single lines:
//
//	fwdstack: <level>: <message>
//
// The level threshold is the configured log_level: debug enables debug/info/
// warn/error diagnostics, info enables warn/error (the default), warn enables
// warn/error, and error keeps only error diagnostics. Operator-facing lifecycle
// lines on stdout and fatal CLI errors are not routed through this logger, so
// their established format stays unchanged.
package logging

import (
	"fmt"
	"io"
	"strings"
	"sync"
)

// Level is the severity of a diagnostic record. Lower values are more verbose.
type Level int

const (
	LevelDebug Level = iota
	LevelInfo
	LevelWarn
	LevelError
)

// ParseLevel maps the normalized config spelling (and the lenient "warning"
// alias) to a Level. Empty or unrecognized input falls back to LevelInfo, which
// matches config.Default() and keeps direct library callers safe after they
// bypass config.Validate.
func ParseLevel(raw string) Level {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "debug":
		return LevelDebug
	case "warn", "warning":
		return LevelWarn
	case "error":
		return LevelError
	default:
		return LevelInfo
	}
}

// String returns the stable lowercase spelling used in log lines.
func (l Level) String() string {
	switch l {
	case LevelDebug:
		return "debug"
	case LevelInfo:
		return "info"
	case LevelWarn:
		return "warn"
	case LevelError:
		return "error"
	default:
		return "info"
	}
}

// Logger filters and writes leveled diagnostics. It is safe for concurrent use
// and a nil *Logger discards every record.
type Logger struct {
	mu    sync.Mutex
	w     io.Writer
	level Level
}

// New returns a logger writing to w at or above level. A nil writer discards
// output while still answering Enabled queries.
func New(w io.Writer, level Level) *Logger {
	if w == nil {
		w = io.Discard
	}
	return &Logger{w: w, level: level}
}

// Discard returns a logger that drops every record.
func Discard() *Logger {
	return &Logger{w: io.Discard, level: LevelError + 1}
}

// Level returns the configured minimum level.
func (l *Logger) Level() Level {
	if l == nil {
		return LevelError + 1
	}
	return l.level
}

// Enabled reports whether a record at level would be written.
func (l *Logger) Enabled(level Level) bool {
	if l == nil {
		return false
	}
	return level >= l.level
}

// Logf formats and writes one diagnostic record when level passes the
// threshold. Newlines in the formatted message are escaped so each record
// stays a single line.
func (l *Logger) Logf(level Level, format string, args ...any) {
	if !l.Enabled(level) {
		return
	}
	msg := fmt.Sprintf(format, args...)
	msg = strings.ReplaceAll(msg, "\r\n", "\\n")
	msg = strings.ReplaceAll(msg, "\n", "\\n")
	msg = strings.ReplaceAll(msg, "\r", "\\n")
	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = fmt.Fprintf(l.w, "fwdstack: %s: %s\n", level.String(), msg)
}

// Debugf writes a debug diagnostic.
func (l *Logger) Debugf(format string, args ...any) { l.Logf(LevelDebug, format, args...) }

// Infof writes an info diagnostic.
func (l *Logger) Infof(format string, args ...any) { l.Logf(LevelInfo, format, args...) }

// Warnf writes a warning diagnostic.
func (l *Logger) Warnf(format string, args ...any) { l.Logf(LevelWarn, format, args...) }

// Errorf writes an error diagnostic.
func (l *Logger) Errorf(format string, args ...any) { l.Logf(LevelError, format, args...) }

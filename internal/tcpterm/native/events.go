package native

import (
	"time"

	"github.com/medivhc/fwdstack/internal/trace"
)

const (
	traceLevelInfo = trace.LevelInfo
	traceLevelWarn = trace.LevelWarn
)

func traceStr(key, value string) trace.Field       { return trace.Str(key, value) }
func traceInt(key string, value int64) trace.Field { return trace.Int(key, value) }
func traceUint(key string, value uint64) trace.Field {
	return trace.Uint(key, value)
}
func traceDur(key string, value time.Duration) trace.Field { return trace.Dur(key, value) }

// emit writes a root-span event when tracing is configured. The trace wrapper
// is nil-safe, but the guard avoids building field slices in the hot path.
func (e *Engine) emit(level trace.Level, name string, fields ...trace.Field) {
	if e.cfg.Trace == nil {
		return
	}
	e.cfg.Trace.EmitRoot(level, name, fields...)
}

func (c *conn) emit(level trace.Level, name string, fields ...trace.Field) {
	c.stack.emit(level, name, fields...)
}

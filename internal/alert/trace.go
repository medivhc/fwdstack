package alert

import (
	"github.com/medivhc/fwdstack/internal/trace"
)

// TracePublisher writes alerts into the structured trace ring as events under
// the process root span. It is the default integration point for a deployment
// that already collects NDJSON traces but has no external alert channel yet.
type TracePublisher struct {
	Tracer *trace.Tracer
}

// Publish implements Publisher.
func (p TracePublisher) Publish(a Alert) {
	if p.Tracer == nil {
		return
	}
	level := trace.LevelInfo
	switch a.Severity {
	case Critical:
		level = trace.LevelError
	case Warning:
		level = trace.LevelWarn
	}
	name := a.Name
	if name == "" {
		name = "alert"
	}
	fields := make([]trace.Field, 0, 5+len(a.Fields))
	fields = append(fields,
		trace.Str("severity", a.Severity.String()),
		trace.Str("component", a.Component),
		trace.Str("message", a.Message),
	)
	if a.Fingerprint != "" {
		fields = append(fields, trace.Str("fingerprint", a.Fingerprint))
	}
	for _, key := range SortedFields(a) {
		fields = append(fields, trace.Str(key, a.Fields[key]))
	}
	p.Tracer.EmitRoot(level, "alert."+name, fields...)
}

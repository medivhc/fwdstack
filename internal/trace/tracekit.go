package trace

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"medivhc/tracekit"
)

// DefaultPath is the default NDJSON trace location. tracekit writes immutable
// segment files (tracekit-<start>-<seq>.ndjson) into the parent directory.
const DefaultPath = "./out/trace.ndjson"

// Span, Level and Field alias tracekit's value types so packages can emit
// traces without importing tracekit directly.
type (
	Span  = tracekit.Span
	Level = tracekit.Level
	Field = tracekit.Field
	Stats = tracekit.Stats
)

// Levels mirror tracekit.
const (
	LevelTrace = tracekit.LevelTrace
	LevelDebug = tracekit.LevelDebug
	LevelInfo  = tracekit.LevelInfo
	LevelWarn  = tracekit.LevelWarn
	LevelError = tracekit.LevelError
	LevelFatal = tracekit.LevelFatal
)

// Field constructors mirror tracekit's allocation-free builders.
func Str(key, value string) Field         { return tracekit.Str(key, value) }
func Int(key string, value int64) Field   { return tracekit.Int(key, value) }
func Uint(key string, value uint64) Field { return tracekit.Uint(key, value) }
func Bool(key string, value bool) Field   { return tracekit.Bool(key, value) }
func Float(key string, value float64) Field {
	return tracekit.Float(key, value)
}
func Dur(key string, value time.Duration) Field { return tracekit.Dur(key, value) }

// Config configures the process tracer.
type Config struct {
	// Path is the NDJSON output location. Empty means DefaultPath and "-"
	// disables persistence (memory ring only). A path ending in .ndjson uses
	// its parent directory because tracekit writes rotating segments.
	Path string
	// Component names the root span. Default "fwdstack".
	Component string
	Capacity  int
	// FlushInterval is the background drain period. Default 100ms.
	FlushInterval time.Duration
	MinLevel      Level

	// StorageProbe validates that the trace directory is writable before
	// persistence is enabled. A nil probe uses ProbeStorage. Tests and
	// embedders can inject ENOSPC/EACCES to exercise the degraded path without
	// filling a real filesystem.
	StorageProbe func(dir string) error
	// OnStorageError is called once when persistence is disabled because the
	// startup probe failed or CheckStorage observed a write failure. The
	// callback runs on the calling goroutine and must not block the data path;
	// wire it to a buffered alert publisher.
	OnStorageError func(error)
}

// Tracer wraps a tracekit tracer with a process root span and nil-safe
// helpers. A nil *Tracer is a no-op.
type Tracer struct {
	tk   *tracekit.Tracer
	root Span
	path string
	dir  string

	stateMu        sync.RWMutex
	degraded       bool
	storageErr     error
	onStorageError func(error)

	closeOnce sync.Once
	closeErr  error
}

// New starts a tracer, installs it as tracekit's process default and creates
// a root span. The caller must Close the tracer to flush NDJSON segments.
//
// If the configured storage probe fails (for example ENOSPC), New still
// succeeds and falls back to a memory-only ring. The returned tracer reports
// Degraded() == true and emits a trace.degraded event; the data plane can keep
// forwarding because tracing never blocks on disk.
func New(cfg Config) (*Tracer, error) {
	path := cfg.Path
	if path == "" {
		path = DefaultPath
	}
	dir := resolveDir(path)
	if cfg.Component == "" {
		cfg.Component = "fwdstack"
	}

	var degraded bool
	var storageErr error
	if dir != "" {
		probe := cfg.StorageProbe
		if probe == nil {
			probe = ProbeStorage
		}
		if err := probe(dir); err != nil {
			degraded = true
			storageErr = err
			dir = ""
		}
	}

	tk, err := tracekit.Init(tracekit.Config{
		Capacity:      cfg.Capacity,
		Dir:           dir,
		FlushInterval: cfg.FlushInterval,
		MinLevel:      cfg.MinLevel,
	})
	if err != nil {
		return nil, err
	}
	t := &Tracer{
		tk:             tk,
		root:           tk.StartSpan(tracekit.Span{}, cfg.Component),
		path:           path,
		dir:            dir,
		degraded:       degraded,
		storageErr:     storageErr,
		onStorageError: cfg.OnStorageError,
	}
	t.EmitRoot(LevelInfo, "trace.start",
		Str("path", path),
		Str("dir", dir),
		Bool("persist", dir != ""),
	)
	if degraded {
		t.EmitRoot(LevelWarn, "trace.degraded",
			Str("reason", "storage_unavailable"),
			Str("path", path),
			Str("error", storageErr.Error()),
		)
		if cfg.OnStorageError != nil {
			cfg.OnStorageError(storageErr)
		}
	}
	return t, nil
}

// ProbeStorage verifies that dir exists and can be written by creating,
// syncing and removing a small probe file. It is intentionally cheap and runs
// once at startup.
func ProbeStorage(dir string) error {
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("trace: create storage directory %s: %w", dir, err)
	}
	f, err := os.CreateTemp(dir, ".fwdstack-storage-probe-*")
	if err != nil {
		return fmt.Errorf("trace: probe storage %s: %w", dir, err)
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err := f.WriteString("fwdstack storage probe\n"); err != nil {
		_ = f.Close()
		return fmt.Errorf("trace: write probe %s: %w", name, err)
	}
	if err := f.Sync(); err != nil {
		_ = f.Close()
		return fmt.Errorf("trace: sync probe %s: %w", name, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("trace: close probe %s: %w", name, err)
	}
	return nil
}

// resolveDir maps a configured output path to tracekit's segment directory.
func resolveDir(path string) string {
	if path == "-" {
		return ""
	}
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return path
	}
	if filepath.Ext(path) == "" {
		return path
	}
	return filepath.Dir(path)
}

// Root returns the process root span.
func (t *Tracer) Root() Span {
	if t == nil {
		return Span{}
	}
	return t.root
}

// Child starts a child span. A zero parent uses the process root span, so
// every emitted event carries a non-zero trace id.
func (t *Tracer) Child(parent Span, name string) Span {
	if t == nil || t.tk == nil {
		return Span{}
	}
	if parent.IsZero() {
		parent = t.root
	}
	return t.tk.StartSpan(parent, name)
}

// Start starts a context-carried child span for cross-package propagation.
func (t *Tracer) Start(ctx context.Context, name string) (context.Context, Span) {
	if t == nil || t.tk == nil {
		return ctx, Span{}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return t.tk.StartSpanContext(ctx, name)
}

// End finishes a span and emits span.end.
func (t *Tracer) End(span Span) {
	if t == nil || t.tk == nil || span.IsZero() {
		return
	}
	t.tk.End(span)
}

// EndContext finishes the span carried by ctx.
func (t *Tracer) EndContext(ctx context.Context) {
	if t == nil || t.tk == nil {
		return
	}
	t.tk.EndSpanContext(ctx)
}

// Emit records an event under span. A zero span falls back to the root span.
func (t *Tracer) Emit(span Span, level Level, event string, kv ...Field) {
	if t == nil || t.tk == nil {
		return
	}
	if span.IsZero() {
		span = t.root
	}
	t.tk.EmitSpan(span, level, event, kv...)
}

// EmitRoot records an event under the process root span.
func (t *Tracer) EmitRoot(level Level, event string, kv ...Field) {
	t.Emit(t.Root(), level, event, kv...)
}

// Observe implements Observer by mapping diagnostic events onto the root span.
func (t *Tracer) Observe(ev Event) {
	if t == nil || t.tk == nil || ev.Name == "" {
		return
	}
	keys := make([]string, 0, len(ev.Fields))
	for k := range ev.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fields := make([]Field, 0, len(keys))
	for _, k := range keys {
		fields = append(fields, Str(k, ev.Fields[k]))
	}
	t.Emit(t.root, LevelInfo, ev.Name, fields...)
}

// Flush drains the ring into NDJSON. It is a no-op without persistence. Once
// storage has been degraded, Flush returns the original storage error and does
// not reopen the failed segment; events remain available in Snapshot.
func (t *Tracer) Flush() error {
	if t == nil || t.tk == nil {
		return nil
	}
	if t.Degraded() {
		return t.StorageError()
	}
	return t.tk.Flush()
}

// CheckStorage flushes pending events and verifies that the trace writer made
// progress. If the flush fails or the write-error counter grew, persistence is
// disabled and the tracer falls back to the in-memory ring; OnStorageError (if
// configured) is invoked once. Runtime callers should call this periodically
// from their health loop, never from the packet hot path.
func (t *Tracer) CheckStorage() error {
	if t == nil || t.tk == nil {
		return nil
	}
	if t.Degraded() {
		return t.StorageError()
	}
	before := t.tk.Stats().WriteErrors
	err := t.tk.Flush()
	if err == nil {
		if delta := t.tk.Stats().WriteErrors - before; delta > 0 {
			err = fmt.Errorf("trace: %d write error(s) while flushing", delta)
		}
	}
	if err != nil {
		t.degradeStorage(err)
	}
	return err
}

// Degraded reports whether persistence is disabled and events are kept only in
// the in-memory ring.
func (t *Tracer) Degraded() bool {
	if t == nil {
		return false
	}
	t.stateMu.RLock()
	defer t.stateMu.RUnlock()
	return t.degraded
}

// StorageError returns the error that triggered the degraded state, if any.
func (t *Tracer) StorageError() error {
	if t == nil {
		return nil
	}
	t.stateMu.RLock()
	defer t.stateMu.RUnlock()
	return t.storageErr
}

func (t *Tracer) degradeStorage(err error) bool {
	if t == nil || t.tk == nil {
		return false
	}
	t.stateMu.Lock()
	if t.degraded {
		t.stateMu.Unlock()
		return false
	}
	t.degraded = true
	t.storageErr = err
	t.stateMu.Unlock()

	// Stop the NDJSON writer so a full disk does not cause an endless stream
	// of failed flushes. Emit and Snapshot continue to use the ring.
	_ = t.tk.Close()
	t.EmitRoot(LevelWarn, "trace.degraded",
		Str("reason", "storage_write_error"),
		Str("error", err.Error()),
	)
	if t.onStorageError != nil {
		t.onStorageError(err)
	}
	return true
}

// Close stops the writer, drains pending events and closes the segment.
//
// In memory-only mode (Path "-", or a storage probe that degraded at startup)
// t.dir is empty and tracekit has no writer goroutine or open segment. We must
// not call tracekit's Close there: it drains the ring through openSegmentLocked
// without the dir=="" guard that Flush honours, producing
// "/tracekit-<...>.ndjson" in the filesystem root (EACCES for unprivileged
// users, a stray file for root). Skipping Close keeps the events in the ring
// for Snapshot and leaves disk-backed Close untouched.
func (t *Tracer) Close() error {
	if t == nil || t.tk == nil {
		return nil
	}
	t.closeOnce.Do(func() {
		t.EmitRoot(LevelInfo, "trace.stop")
		if t.dir == "" || t.Degraded() {
			// Memory-only and runtime-degraded tracers have no live writer;
			// degradeStorage already closed tracekit once. Calling Close again
			// would reopen the failed segment and surface a storage error on an
			// otherwise clean shutdown.
			return
		}
		t.closeErr = t.tk.Close()
	})
	return t.closeErr
}

// Path returns the configured NDJSON path ("-" means memory only).
func (t *Tracer) Path() string {
	if t == nil {
		return ""
	}
	return t.path
}

// Dir returns tracekit's segment directory. Empty means persistence is
// disabled, either by configuration ("-") or by disk-full degradation.
func (t *Tracer) Dir() string {
	if t == nil || t.Degraded() {
		return ""
	}
	return t.dir
}

// Snapshot returns the events currently resident in the ring.
func (t *Tracer) Snapshot() []tracekit.Event {
	if t == nil || t.tk == nil {
		return nil
	}
	return t.tk.Snapshot()
}

// Stats returns tracekit counters. Persist is forced false while degraded so
// operators do not believe events reached disk.
func (t *Tracer) Stats() Stats {
	if t == nil || t.tk == nil {
		return Stats{}
	}
	s := t.tk.Stats()
	if t.Degraded() {
		s.Persist = false
	}
	return s
}

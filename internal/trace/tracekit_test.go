package trace

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

type wireEvent struct {
	Version int            `json:"v"`
	TS      string         `json:"ts"`
	Level   string         `json:"level"`
	Trace   string         `json:"trace"`
	Span    string         `json:"span"`
	Parent  string         `json:"parent"`
	Event   string         `json:"event"`
	KV      map[string]any `json:"kv"`
}

func wireID(id uint64) string {
	if id == 0 {
		return "0"
	}
	return fmt.Sprintf("0x%x", id)
}

func readWireEvents(t *testing.T, dir string) []wireEvent {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(dir, "*.ndjson"))
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	if len(files) == 0 {
		t.Fatalf("no NDJSON segments in %s", dir)
	}
	var out []wireEvent
	for _, name := range files {
		f, err := os.Open(name)
		if err != nil {
			t.Fatalf("open %s: %v", name, err)
		}
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
		for sc.Scan() {
			var ev wireEvent
			if err := json.Unmarshal(sc.Bytes(), &ev); err != nil {
				f.Close()
				t.Fatalf("%s: bad NDJSON line: %v", name, err)
			}
			out = append(out, ev)
		}
		if err := sc.Err(); err != nil {
			f.Close()
			t.Fatalf("%s: scan: %v", name, err)
		}
		f.Close()
	}
	return out
}

func TestDefaultPath(t *testing.T) {
	if DefaultPath != "./out/trace.ndjson" {
		t.Fatalf("DefaultPath = %q, want ./out/trace.ndjson", DefaultPath)
	}
	if got := resolveDir(DefaultPath); got != "out" {
		t.Fatalf("resolveDir(%q) = %q, want out", DefaultPath, got)
	}
}

func TestNDJSONEventsCarryTraceContext(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "trace.ndjson")
	tr, err := New(Config{Path: path, FlushInterval: 5 * time.Millisecond})
	if err != nil {
		t.Fatalf("New: %v", err)
	}

	root := tr.Root()
	child := tr.Child(root, "udp.endpoint")
	tr.Emit(child, LevelInfo, "test.child", Str("k", "v"))
	tr.End(child)
	if err := tr.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	events := readWireEvents(t, dir)
	if len(events) == 0 {
		t.Fatal("no events written")
	}
	wantTrace := wireID(root.TraceID)
	var sawStart, sawChild, sawStop bool
	for _, ev := range events {
		if ev.Trace == "" || ev.Trace == "0" || ev.Trace == "0x0" {
			t.Fatalf("event %q has no trace id: %+v", ev.Event, ev)
		}
		if ev.Trace != wantTrace {
			t.Fatalf("event %q trace = %s, want %s", ev.Event, ev.Trace, wantTrace)
		}
		switch ev.Event {
		case "trace.start":
			sawStart = true
		case "trace.stop":
			sawStop = true
		case "test.child":
			sawChild = true
			if ev.Span != wireID(child.ID) {
				t.Fatalf("child span = %s, want %s", ev.Span, wireID(child.ID))
			}
			if ev.Parent != wireID(root.ID) {
				t.Fatalf("child parent = %s, want %s", ev.Parent, wireID(root.ID))
			}
			if got, _ := ev.KV["k"].(string); got != "v" {
				t.Fatalf("child kv k = %v, want v", ev.KV["k"])
			}
		}
	}
	if !sawStart || !sawChild || !sawStop {
		t.Fatalf("missing lifecycle events: start=%v child=%v stop=%v", sawStart, sawChild, sawStop)
	}
}

func TestMemoryOnlyPath(t *testing.T) {
	tr, err := New(Config{Path: "-"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer tr.Close()
	if tr.Dir() != "" {
		t.Fatalf("Dir = %q, want empty for memory-only", tr.Dir())
	}
	tr.EmitRoot(LevelInfo, "memory.event")
	if got := len(tr.Snapshot()); got == 0 {
		t.Fatal("memory-only tracer lost events")
	}
}

// segmentPaths returns the tracekit segment files present in dir as a set, so
// tests can assert that a code path created no new segments.
func segmentPaths(t *testing.T, dir string) map[string]struct{} {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "tracekit-*.ndjson"))
	if err != nil {
		t.Fatalf("glob %s: %v", dir, err)
	}
	set := make(map[string]struct{}, len(matches))
	for _, m := range matches {
		set[m] = struct{}{}
	}
	return set
}

// TestMemoryOnlyCloseWritesNoSegments pins the regression behind
// TestContractFaultRecoveryReachesTrace: Path "-" is memory-only, so Close must
// not create tracekit segments in the working directory or the filesystem
// root. tracekit v0.1.0's Close drains the ring even when Dir is empty, which
// openSegmentLocked turns into "/tracekit-<...>.ndjson" — EACCES for
// unprivileged users and a stray root file for root.
func TestMemoryOnlyCloseWritesNoSegments(t *testing.T) {
	work := t.TempDir()
	prev, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	if err := os.Chdir(work); err != nil {
		t.Fatalf("Chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(prev) })

	rootBefore := segmentPaths(t, string(filepath.Separator))

	tr, err := New(Config{Path: "-", Component: "fwdstack", Capacity: 64})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	tr.EmitRoot(LevelInfo, "memory.close.event", Str("k", "v"))
	if err := tr.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Memory-only Close must keep events in the ring, not spill them to disk.
	if got := len(tr.Snapshot()); got == 0 {
		t.Fatal("memory-only tracer lost events after Close")
	}
	if got := segmentPaths(t, work); len(got) != 0 {
		t.Fatalf("memory-only Close wrote segments in working directory: %v", got)
	}
	for path := range segmentPaths(t, string(filepath.Separator)) {
		if _, existed := rootBefore[path]; !existed {
			t.Fatalf("memory-only Close wrote segment in filesystem root: %s", path)
		}
	}
}

func TestDirectoryPathIsConfigurable(t *testing.T) {
	dir := t.TempDir()
	tr, err := New(Config{Path: dir})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if tr.Path() != dir || tr.Dir() != dir {
		t.Fatalf("Path/Dir = %q/%q, want %q", tr.Path(), tr.Dir(), dir)
	}
	tr.EmitRoot(LevelInfo, "dir.event")
	if err := tr.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if events := readWireEvents(t, dir); len(events) == 0 {
		t.Fatal("no NDJSON written into configured directory")
	}
}

func TestObserveMapsLegacyEvents(t *testing.T) {
	tr, err := New(Config{Path: "-"})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer tr.Close()
	tr.Observe(Event{Name: "legacy.event", Fields: map[string]string{"a": "b"}})
	events := tr.Snapshot()
	for _, ev := range events {
		if ev.Name != "legacy.event" {
			continue
		}
		if got, _ := ev.KV["a"].(string); got != "b" {
			t.Fatalf("legacy event kv a = %v, want b", ev.KV["a"])
		}
		if ev.TraceID != tr.Root().TraceID {
			t.Fatalf("legacy event trace = %d, want root %d", ev.TraceID, tr.Root().TraceID)
		}
		return
	}
	t.Fatal("legacy event not emitted")
}

func TestNilTracerIsNoop(t *testing.T) {
	var tr *Tracer
	ctx, span := tr.Start(context.Background(), "nil")
	if ctx == nil || !span.IsZero() {
		t.Fatal("nil tracer Start returned a span")
	}
	tr.EmitRoot(LevelInfo, "nil.event")
	tr.Emit(tr.Child(tr.Root(), "nil.child"), LevelInfo, "nil.child")
	tr.End(span)
	tr.EndContext(ctx)
	tr.Observe(Event{Name: "nil.observe"})
	if err := tr.Flush(); err != nil {
		t.Fatalf("nil Flush: %v", err)
	}
	if err := tr.Close(); err != nil {
		t.Fatalf("nil Close: %v", err)
	}
	if tr.Path() != "" || tr.Dir() != "" {
		t.Fatal("nil tracer reported a path")
	}
	if got := tr.Snapshot(); got != nil {
		t.Fatalf("nil Snapshot = %v, want nil", got)
	}
	if got := tr.Stats(); got != (Stats{}) {
		t.Fatalf("nil Stats = %+v, want zero", got)
	}
}

func TestDiskFullFallsBackToMemoryOnly(t *testing.T) {
	var callbackErr error
	tr, err := New(Config{
		Path: filepath.Join(t.TempDir(), "trace.ndjson"),
		StorageProbe: func(string) error {
			return syscall.ENOSPC
		},
		OnStorageError: func(err error) { callbackErr = err },
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer tr.Close()

	if !tr.Degraded() {
		t.Fatal("tracer did not report degraded storage")
	}
	if !errors.Is(tr.StorageError(), syscall.ENOSPC) {
		t.Fatalf("StorageError = %v, want ENOSPC", tr.StorageError())
	}
	if !errors.Is(callbackErr, syscall.ENOSPC) {
		t.Fatalf("OnStorageError = %v, want ENOSPC", callbackErr)
	}
	if tr.Dir() != "" {
		t.Fatalf("Dir = %q, want empty while degraded", tr.Dir())
	}
	if tr.Path() == "" {
		t.Fatal("Path lost after degradation")
	}
	if stats := tr.Stats(); stats.Persist {
		t.Fatalf("Stats.Persist = true while degraded: %+v", stats)
	}

	tr.EmitRoot(LevelInfo, "still.in.memory", Str("k", "v"))
	var sawDegraded bool
	for _, ev := range tr.Snapshot() {
		if ev.Name == "trace.degraded" {
			sawDegraded = true
		}
	}
	if !sawDegraded {
		t.Fatal("missing trace.degraded event")
	}
	if err := tr.CheckStorage(); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("CheckStorage = %v, want ENOSPC", err)
	}
}

func TestProbeStorageRejectsFileAsDirectory(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	if err := ProbeStorage(filepath.Join(blocker, "trace")); err == nil {
		t.Fatal("ProbeStorage accepted a regular file as a directory")
	}
}

func TestProbeStorageCreatesWritableDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "nested", "trace")
	if err := ProbeStorage(dir); err != nil {
		t.Fatalf("ProbeStorage: %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("probe left %d file(s) behind", len(entries))
	}
}

func TestCheckStorageSucceedsForHealthyDirectory(t *testing.T) {
	tr, err := New(Config{Path: filepath.Join(t.TempDir(), "trace.ndjson")})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer tr.Close()
	tr.EmitRoot(LevelInfo, "healthy.event")
	if err := tr.CheckStorage(); err != nil {
		t.Fatalf("CheckStorage: %v", err)
	}
	if tr.Degraded() {
		t.Fatal("healthy tracer was degraded")
	}
}

func TestCheckStorageFallsBackOnRuntimeWriteFailure(t *testing.T) {
	dir := t.TempDir()
	var callbackErr error
	tr, err := New(Config{
		Path:          filepath.Join(dir, "trace.ndjson"),
		FlushInterval: time.Hour, // keep the background writer out of the test
		OnStorageError: func(err error) {
			callbackErr = err
		},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer tr.Close()

	// The startup probe succeeded, then the directory disappears. Replacing it
	// with a regular file makes the next segment open fail with ENOTDIR.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatalf("RemoveAll: %v", err)
	}
	if err := os.WriteFile(dir, []byte("not a directory"), 0o644); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	tr.EmitRoot(LevelInfo, "runtime.event")
	if err := tr.CheckStorage(); err == nil {
		t.Fatal("CheckStorage succeeded after the trace directory disappeared")
	}
	if !tr.Degraded() {
		t.Fatal("tracer did not degrade after a runtime write failure")
	}
	if callbackErr == nil {
		t.Fatal("OnStorageError was not called")
	}
	if tr.Dir() != "" {
		t.Fatalf("Dir = %q, want empty while degraded", tr.Dir())
	}
	if tr.Stats().Persist {
		t.Fatal("Stats.Persist is true after runtime degradation")
	}
	if len(tr.Snapshot()) == 0 {
		t.Fatal("memory ring lost events after runtime degradation")
	}
	if err := tr.Close(); err != nil {
		t.Fatalf("Close after runtime degradation = %v, want nil", err)
	}
	if len(tr.Snapshot()) == 0 {
		t.Fatal("memory ring lost events after degraded Close")
	}
}

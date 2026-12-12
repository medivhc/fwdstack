package alert

import (
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/trace"
)

func TestTracePublisherEmitsStructuredAlert(t *testing.T) {
	tr, err := trace.New(trace.Config{Path: "-"})
	if err != nil {
		t.Fatalf("trace.New: %v", err)
	}
	defer tr.Close()

	TracePublisher{Tracer: tr}.Publish(Alert{
		Name:      "fault.disk_full.raised",
		Severity:  Critical,
		Component: "trace",
		Message:   "injected ENOSPC",
		Fields:    map[string]string{"fault": "disk_full"},
	})
	for _, ev := range tr.Snapshot() {
		if ev.Name != "alert.fault.disk_full.raised" {
			continue
		}
		if ev.Level != trace.LevelError {
			t.Fatalf("level = %v, want error", ev.Level)
		}
		if got, _ := ev.KV["severity"].(string); got != "critical" {
			t.Fatalf("severity = %q, want critical", got)
		}
		if got, _ := ev.KV["fault"].(string); got != "disk_full" {
			t.Fatalf("fault = %q, want disk_full", got)
		}
		return
	}
	t.Fatal("alert event not found in trace snapshot")
}

func TestDeduperSuppressesWithinWindowAndAllowsAfter(t *testing.T) {
	now := int64(1_000)
	rec := NewRecorder()
	d := NewDeduper(rec, 10*time.Second, func() int64 { return now })
	a := Alert{Name: "fault.node_disconnected.raised", Component: "iface/tun0", Fingerprint: "node/tun0", Severity: Critical}

	d.Publish(a)
	d.Publish(a)
	if rec.Len() != 1 {
		t.Fatalf("recorded %d alerts, want 1", rec.Len())
	}
	if d.Suppressed() != 1 {
		t.Fatalf("suppressed = %d, want 1", d.Suppressed())
	}

	now += int64(11 * time.Second)
	d.Publish(a)
	if rec.Len() != 2 {
		t.Fatalf("recorded %d alerts after window, want 2", rec.Len())
	}
}

func TestDeduperUsesComponentAndNameWhenFingerprintMissing(t *testing.T) {
	now := int64(0)
	rec := NewRecorder()
	d := NewDeduper(rec, time.Second, func() int64 { return now })

	d.Publish(Alert{Name: "a", Component: "one"})
	d.Publish(Alert{Name: "a", Component: "two"})
	d.Publish(Alert{Name: "b", Component: "one"})
	d.Publish(Alert{Name: "a", Component: "one"})
	if rec.Len() != 3 {
		t.Fatalf("recorded %d alerts, want 3 distinct", rec.Len())
	}
}

// TestDeduperKeepsRaisedAndClearedDistinct fixes the recovery contract: a
// raised/cleared pair shares one fingerprint but is two operator-visible events.
// The window may coalesce repeats of the same event, never swallow the recovery.
func TestDeduperKeepsRaisedAndClearedDistinct(t *testing.T) {
	now := int64(0)
	rec := NewRecorder()
	d := NewDeduper(rec, 30*time.Second, func() int64 { return now })

	raised := Alert{Name: "fault.x.raised", Component: "iface/tun0", Fingerprint: "3/iface/tun0/1", Severity: Critical}
	cleared := raised
	cleared.Name = "fault.x.cleared"
	cleared.Severity = Info

	d.Publish(raised)
	d.Publish(cleared)
	now += int64(time.Second)
	d.Publish(raised)
	d.Publish(cleared)

	if rec.Len() != 2 {
		t.Fatalf("recorded %d alerts, want raised and cleared: %+v", rec.Len(), rec.Alerts())
	}
	if d.Suppressed() != 2 {
		t.Fatalf("suppressed = %d, want 2", d.Suppressed())
	}
	if rec.Alerts()[0].Severity != Critical || rec.Alerts()[1].Severity != Info {
		t.Fatalf("severities = %v/%v, want critical/info", rec.Alerts()[0].Severity, rec.Alerts()[1].Severity)
	}
}

func TestFanoutPublishesToEveryChild(t *testing.T) {
	first, second := NewRecorder(), NewRecorder()
	var called int
	Fanout{first, nil, Func(func(Alert) { called++ }), second}.Publish(Alert{Name: "x"})
	if first.Len() != 1 || second.Len() != 1 || called != 1 {
		t.Fatalf("fanout first=%d second=%d func=%d", first.Len(), second.Len(), called)
	}
}

func TestRecorderCopiesFields(t *testing.T) {
	rec := NewRecorder()
	fields := map[string]string{"k": "v"}
	rec.Publish(Alert{Name: "x", Fields: fields})
	fields["k"] = "changed"
	got := rec.Alerts()
	if got[0].Fields["k"] != "v" {
		t.Fatalf("recorded field = %q, want v", got[0].Fields["k"])
	}
}

func TestNilPublishersAreSafe(t *testing.T) {
	var f Func
	f.Publish(Alert{})
	var n Nop
	n.Publish(Alert{})
	var d *Deduper
	d.Publish(Alert{})
	if d.Suppressed() != 0 {
		t.Fatal("nil deduper reported suppression")
	}
	var zero Deduper
	zero.Publish(Alert{Name: "zero"})
	var r *Recorder
	r.Publish(Alert{})
	if r.Len() != 0 || r.Alerts() != nil {
		t.Fatal("nil recorder was not inert")
	}
}

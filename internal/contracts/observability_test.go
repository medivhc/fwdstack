package contracts_test

import (
	"strings"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/alert"
	"github.com/medivhc/fwdstack/internal/resilience"
	"github.com/medivhc/fwdstack/internal/trace"
)

// TestContractFaultRecoveryReachesTrace fixes the resilience -> alert -> trace
// chain: one fault transition must produce exactly one operator-visible event,
// an active fault must surface at error level, and the recovery must not be
// hidden by the alert deduper just because it shares the fault fingerprint.
func TestContractFaultRecoveryReachesTrace(t *testing.T) {
	tr, err := trace.New(trace.Config{Path: "-", Component: "fwdstack", Capacity: 128})
	if err != nil {
		t.Fatalf("trace.New: %v", err)
	}
	defer func() {
		if err := tr.Close(); err != nil {
			t.Fatalf("trace.Close: %v", err)
		}
	}()

	now := int64(1_000)
	rec := alert.NewRecorder()
	deduper := alert.NewDeduper(
		alert.Fanout{rec, alert.TracePublisher{Tracer: tr}},
		30*time.Second,
		func() int64 { return now },
	)
	ctrl := resilience.New(resilience.DefaultPolicy(), deduper, nil)

	raised := resilience.Signal{
		Fault:     resilience.NodeDisconnected,
		Active:    true,
		Component: "iface/tun0",
		Interface: 1,
		Time:      100,
	}
	if d := ctrl.Report(raised); !d.Changed || d.Alert.Severity != alert.Critical {
		t.Fatalf("first raise = %+v, want changed critical alert", d)
	}
	// Repeating an active fault is idempotent at the controller, so the
	// deduper never even sees a second raised event.
	if d := ctrl.Report(raised); d.Changed {
		t.Fatalf("duplicate raise changed state: %+v", d)
	}

	now += int64(2 * time.Second)
	cleared := raised
	cleared.Active = false
	cleared.Time = 200
	if d := ctrl.Report(cleared); !d.Changed || d.Alert.Severity != alert.Info {
		t.Fatalf("clear = %+v, want changed info alert", d)
	}

	if got := rec.Len(); got != 2 {
		t.Fatalf("recorded alerts = %d, want raised and cleared: %+v", got, rec.Alerts())
	}
	if got := deduper.Suppressed(); got != 0 {
		t.Fatalf("deduper suppressed %d alert(s); recovery must stay visible", got)
	}

	events := tr.Snapshot()
	byName := make(map[string]int)
	for _, ev := range events {
		byName[ev.Name]++
	}
	if got := byName["alert.fault.node_disconnected.raised"]; got != 1 {
		t.Fatalf("raised events = %d, want 1 (all events: %v)", got, byName)
	}
	if got := byName["alert.fault.node_disconnected.cleared"]; got != 1 {
		t.Fatalf("cleared events = %d, want 1 (all events: %v)", got, byName)
	}

	wantLevel := map[string]trace.Level{
		"alert.fault.node_disconnected.raised":  trace.LevelError,
		"alert.fault.node_disconnected.cleared": trace.LevelInfo,
	}
	wantSeverity := map[string]string{
		"alert.fault.node_disconnected.raised":  "critical",
		"alert.fault.node_disconnected.cleared": "info",
	}
	for _, ev := range events {
		level, ok := wantLevel[ev.Name]
		if !ok {
			continue
		}
		if ev.Level != level {
			t.Fatalf("%s level = %v, want %v", ev.Name, ev.Level, level)
		}
		if got := ev.KV["severity"]; got != wantSeverity[ev.Name] {
			t.Fatalf("%s severity = %v, want %q", ev.Name, got, wantSeverity[ev.Name])
		}
		if got := ev.KV["component"]; got != "iface/tun0" {
			t.Fatalf("%s component = %v, want iface/tun0", ev.Name, got)
		}
		if got, _ := ev.KV["fingerprint"].(string); got == "" {
			t.Fatalf("%s has no fingerprint", ev.Name)
		}
		if ev.TraceID != tr.Root().TraceID {
			t.Fatalf("%s trace id = %d, want root %d", ev.Name, ev.TraceID, tr.Root().TraceID)
		}
	}
}

// TestContractAlertDeduperKeepsTransitionsDistinct pins the alert-level
// contract behind the chain above: a deduper window applies per event, not per
// condition, so a state transition with the same fingerprint still gets out.
func TestContractAlertDeduperKeepsTransitionsDistinct(t *testing.T) {
	now := int64(0)
	rec := alert.NewRecorder()
	d := alert.NewDeduper(rec, 30*time.Second, func() int64 { return now })

	raised := alert.Alert{
		Name:        "fault.portmap_bind.raised",
		Component:   "portmap",
		Fingerprint: "portmap/tun0/0",
		Severity:    alert.Critical,
	}
	cleared := raised
	cleared.Name = "fault.portmap_bind.cleared"
	cleared.Severity = alert.Info

	d.Publish(raised)
	d.Publish(cleared)
	now += int64(time.Second)
	d.Publish(raised)
	d.Publish(cleared)

	if got := rec.Len(); got != 2 {
		t.Fatalf("recorded alerts = %d, want one raised and one cleared: %+v", got, rec.Alerts())
	}
	if got := d.Suppressed(); got != 2 {
		t.Fatalf("suppressed = %d, want 2 within the window", got)
	}
	for i, want := range []string{"fault.portmap_bind.raised", "fault.portmap_bind.cleared"} {
		if got := rec.Alerts()[i].Name; !strings.HasPrefix(got, want) {
			t.Fatalf("alert %d = %q, want %q", i, got, want)
		}
	}
}

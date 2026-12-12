package resilience

import (
	"strings"
	"sync"
	"testing"

	"github.com/medivhc/fwdstack/internal/alert"
)

func newController() (*Controller, *alert.Recorder, *[]Decision) {
	rec := alert.NewRecorder()
	var decisions []Decision
	return New(DefaultPolicy(), rec, func(d Decision) { decisions = append(decisions, d) }), rec, &decisions
}

func TestNodeDisconnectFailsClosedAndRaisesCriticalAlert(t *testing.T) {
	ctrl, rec, decisions := newController()

	d := ctrl.Report(Signal{Fault: NodeDisconnected, Active: true, Component: "iface/tun0", Interface: 1, Time: 100})
	if !d.Changed || d.Action != ActionFailClosed {
		t.Fatalf("decision = %+v, want changed fail_closed", d)
	}
	if !d.Degraded || !ctrl.Degraded() {
		t.Fatal("controller not degraded")
	}
	if rec.Len() != 1 {
		t.Fatalf("alerts = %d, want 1", rec.Len())
	}
	got := rec.Alerts()[0]
	if got.Severity != alert.Critical || !strings.Contains(got.Name, "raised") {
		t.Fatalf("alert = %+v, want critical raised", got)
	}
	if len(*decisions) != 1 || (*decisions)[0].Action != ActionFailClosed {
		t.Fatalf("hook decisions = %+v", *decisions)
	}
}

func TestDuplicateRaiseIsIdempotent(t *testing.T) {
	ctrl, rec, decisions := newController()
	s := Signal{Fault: NodeDisconnected, Active: true, Component: "iface/tun0", Time: 1}

	first := ctrl.Report(s)
	second := ctrl.Report(s)
	if !first.Changed || second.Changed {
		t.Fatalf("changed first=%v second=%v, want true false", first.Changed, second.Changed)
	}
	if rec.Len() != 1 || len(*decisions) != 1 {
		t.Fatalf("alerts=%d hooks=%d, want 1/1", rec.Len(), len(*decisions))
	}
}

func TestRecoveryRestoresAndRaisesInfoAlert(t *testing.T) {
	ctrl, rec, decisions := newController()
	ctrl.Report(Signal{Fault: NodeDisconnected, Active: true, Component: "iface/tun0", Time: 1})

	d := ctrl.Report(Signal{Fault: NodeDisconnected, Active: false, Component: "iface/tun0", Time: 2})
	if !d.Changed || d.Action != ActionRestore || d.Degraded {
		t.Fatalf("decision = %+v, want restore and healthy", d)
	}
	if ctrl.Degraded() {
		t.Fatal("controller still degraded")
	}
	if rec.Len() != 2 {
		t.Fatalf("alerts = %d, want 2", rec.Len())
	}
	if got := rec.Alerts()[1]; got.Severity != alert.Info || !strings.Contains(got.Name, "cleared") {
		t.Fatalf("recovery alert = %+v, want info cleared", got)
	}
	if last := (*decisions)[len(*decisions)-1]; last.Action != ActionRestore {
		t.Fatalf("last hook = %+v, want restore", last)
	}
}

func TestClearUnknownFaultIsNoop(t *testing.T) {
	ctrl, rec, decisions := newController()
	d := ctrl.Report(Signal{Fault: DiskFull, Active: false, Component: "trace"})
	if d.Changed || d.Action != ActionNone || d.Degraded {
		t.Fatalf("decision = %+v, want no-op", d)
	}
	if rec.Len() != 0 || len(*decisions) != 0 {
		t.Fatal("no-op clear emitted an alert or hook")
	}
}

func TestDefaultActionsAndSeverities(t *testing.T) {
	cases := []struct {
		fault  Fault
		action Action
		sev    alert.Severity
	}{
		{NodeDisconnected, ActionFailClosed, alert.Critical},
		{NetworkJitter, ActionThrottle, alert.Warning},
		{DiskFull, ActionMemoryOnly, alert.Critical},
		{QueueSaturated, ActionDropNewest, alert.Warning},
		{TraceWriteError, ActionMemoryOnly, alert.Critical},
	}
	for _, tc := range cases {
		ctrl, rec, _ := newController()
		d := ctrl.Report(Signal{Fault: tc.fault, Active: true, Component: "test"})
		if d.Action != tc.action {
			t.Errorf("%s action = %s, want %s", tc.fault, d.Action, tc.action)
		}
		if got := rec.Alerts()[0].Severity; got != tc.sev {
			t.Errorf("%s severity = %s, want %s", tc.fault, got, tc.sev)
		}
	}
}

func TestPolicyOverride(t *testing.T) {
	policy := DefaultPolicy()
	policy.Actions[NetworkJitter] = ActionFailClosed
	policy.Severities[NetworkJitter] = alert.Critical
	ctrl := New(policy, nil, nil)
	d := ctrl.Report(Signal{Fault: NetworkJitter, Active: true, Component: "iface/tun0"})
	if d.Action != ActionFailClosed || d.Alert.Severity != alert.Critical {
		t.Fatalf("decision = %+v, want override", d)
	}
}

func TestSnapshotSortedAndMultipleFaults(t *testing.T) {
	ctrl, _, _ := newController()
	ctrl.Report(Signal{Fault: NetworkJitter, Active: true, Component: "b", Time: 1})
	ctrl.Report(Signal{Fault: NodeDisconnected, Active: true, Component: "a", Time: 2})
	snap := ctrl.Snapshot()
	if !snap.Degraded || len(snap.Faults) != 2 {
		t.Fatalf("snapshot = %+v", snap)
	}
	if snap.Faults[0].Component != "a" || snap.Faults[1].Component != "b" {
		t.Fatalf("snapshot order = %+v", snap.Faults)
	}
	ctrl.Report(Signal{Fault: NodeDisconnected, Active: false, Component: "a", Time: 3})
	if snap := ctrl.Snapshot(); !snap.Degraded || len(snap.Faults) != 1 {
		t.Fatalf("after one recovery = %+v", snap)
	}
	ctrl.Report(Signal{Fault: NetworkJitter, Active: false, Component: "b", Time: 4})
	if snap := ctrl.Snapshot(); snap.Degraded || len(snap.Faults) != 0 {
		t.Fatalf("after all recoveries = %+v", snap)
	}
}

func TestConcurrentReportsAreSafe(t *testing.T) {
	rec := alert.NewRecorder()
	ctrl := New(DefaultPolicy(), rec, nil)
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			ctrl.Report(Signal{Fault: QueueSaturated, Active: i%2 == 0, Component: "iface", Interface: i % 4})
		}(i)
	}
	wg.Wait()
	if ctrl.Degraded() && rec.Len() == 0 {
		t.Fatal("degraded without alerts")
	}
}

func TestNilController(t *testing.T) {
	var c *Controller
	if d := c.Report(Signal{}); d.Changed || d.Action != ActionNone {
		t.Fatalf("nil report = %+v", d)
	}
	if c.Degraded() || len(c.Snapshot().Faults) != 0 {
		t.Fatal("nil controller not inert")
	}
}

package chaos

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/medivhc/fwdstack/internal/alert"
	"github.com/medivhc/fwdstack/internal/resilience"
	"github.com/medivhc/fwdstack/internal/trace"
)

// Step is one assertion inside a drill.
type Step struct {
	Name   string
	OK     bool
	Detail string
}

// Result is the outcome of one drill. A result is successful only when every
// step succeeded.
type Result struct {
	Name  string
	Steps []Step
}

// OK reports whether every step passed.
func (r Result) OK() bool {
	for _, s := range r.Steps {
		if !s.OK {
			return false
		}
	}
	return true
}

// FirstError returns the first failed step as an error.
func (r Result) FirstError() error {
	for _, s := range r.Steps {
		if !s.OK {
			return fmt.Errorf("%s: %s", s.Name, s.Detail)
		}
	}
	return nil
}

// String renders a compact drill report.
func (r Result) String() string {
	status := "PASS"
	if !r.OK() {
		status = "FAIL"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s", r.Name, status)
	for _, s := range r.Steps {
		stepStatus := "ok"
		if !s.OK {
			stepStatus = "FAIL"
		}
		fmt.Fprintf(&b, "\n  - %s: %s", s.Name, stepStatus)
		if s.Detail != "" && !s.OK {
			fmt.Fprintf(&b, " (%s)", s.Detail)
		}
	}
	return b.String()
}

// Options customizes drill execution. WorkDir is reused by the disk-full drill;
// an empty value creates a temporary directory.
type Options struct {
	WorkDir string
}

type builder struct {
	result Result
}

func (b *builder) step(name string, fn func() error) {
	err := fn()
	s := Step{Name: name, OK: err == nil}
	if err != nil {
		s.Detail = err.Error()
	}
	b.result.Steps = append(b.result.Steps, s)
}

// RunAll runs the three P7 GA drills in a deterministic order.
func RunAll(opts Options) []Result {
	return []Result{
		RunNodeDisconnect(opts),
		RunNetworkJitter(opts),
		RunDiskFull(opts),
	}
}

// RunNodeDisconnect injects a link disappearance, asserts the tunio.Device
// contract, verifies the fail-closed degradation decision and checks recovery.
func RunNodeDisconnect(Options) Result {
	b := &builder{result: Result{Name: "node-disconnect"}}
	clock := NewClock(1_000_000_000)
	link := NewLink("chaos0", 1500, clock.Now)
	defer link.Close()
	recorder := alert.NewRecorder()
	var actions []resilience.Action
	ctrl := resilience.New(resilience.DefaultPolicy(), recorder, func(d resilience.Decision) {
		actions = append(actions, d.Action)
	})

	b.step("link accepts traffic before the fault", func() error {
		if _, err := link.Write([][]byte{[]byte("before")}, 0); err != nil {
			return err
		}
		got, err := readLink(link, "before")
		if err != nil {
			return err
		}
		if got != "before" {
			return fmt.Errorf("read %q, want before", got)
		}
		return nil
	})

	b.step("disconnect surfaces io.EOF on read and ErrLinkDown on write", func() error {
		link.Disconnect()
		if !link.Down() {
			return errors.New("link still reports up")
		}
		if _, err := link.Read([][]byte{make([]byte, 64)}, []int{0}, 0); !errors.Is(err, io.EOF) {
			return fmt.Errorf("Read after disconnect = %v, want io.EOF", err)
		}
		if _, err := link.Write([][]byte{[]byte("dropped")}, 0); !errors.Is(err, ErrLinkDown) {
			return fmt.Errorf("Write after disconnect = %v, want ErrLinkDown", err)
		}
		return nil
	})

	b.step("degradation policy fails closed and raises a critical alert", func() error {
		d := ctrl.Report(resilience.Signal{
			Fault:     resilience.NodeDisconnected,
			Active:    true,
			Component: "iface/chaos0",
			Interface: 1,
			Time:      clock.Now(),
			Message:   "injected node disconnect",
		})
		if !d.Changed || d.Action != resilience.ActionFailClosed || !d.Degraded {
			return fmt.Errorf("decision = %+v, want changed fail_closed degraded", d)
		}
		if recorder.Len() != 1 {
			return fmt.Errorf("alerts = %d, want 1", recorder.Len())
		}
		if got := recorder.Alerts()[0]; got.Severity != alert.Critical {
			return fmt.Errorf("alert severity = %s, want critical", got.Severity)
		}
		if len(actions) != 1 || actions[0] != resilience.ActionFailClosed {
			return fmt.Errorf("hook actions = %v", actions)
		}
		return nil
	})

	b.step("repeated signal is idempotent", func() error {
		d := ctrl.Report(resilience.Signal{
			Fault:     resilience.NodeDisconnected,
			Active:    true,
			Component: "iface/chaos0",
			Interface: 1,
			Time:      clock.Now(),
		})
		if d.Changed {
			return errors.New("repeated signal changed state")
		}
		if recorder.Len() != 1 {
			return fmt.Errorf("alerts = %d, want 1", recorder.Len())
		}
		return nil
	})

	b.step("reconnect restores traffic", func() error {
		link.Reconnect()
		if link.Down() {
			return errors.New("link still down after reconnect")
		}
		if _, err := link.Write([][]byte{[]byte("after")}, 0); err != nil {
			return err
		}
		got, err := readLink(link, "after")
		if err != nil {
			return err
		}
		if got != "after" {
			return fmt.Errorf("read %q, want after", got)
		}
		return nil
	})

	b.step("degradation clears and restores the link", func() error {
		d := ctrl.Report(resilience.Signal{
			Fault:     resilience.NodeDisconnected,
			Active:    false,
			Component: "iface/chaos0",
			Interface: 1,
			Time:      clock.Now(),
		})
		if !d.Changed || d.Action != resilience.ActionRestore || d.Degraded {
			return fmt.Errorf("decision = %+v, want restore healthy", d)
		}
		if ctrl.Degraded() {
			return errors.New("controller still degraded")
		}
		if recorder.Len() != 2 {
			return fmt.Errorf("alerts = %d, want 2", recorder.Len())
		}
		return nil
	})

	return b.result
}

// RunNetworkJitter reorders and delays packets with a deterministic schedule,
// verifies lossless eventual delivery, and checks throttle/restore decisions.
func RunNetworkJitter(Options) Result {
	b := &builder{result: Result{Name: "network-jitter"}}
	clock := NewClock(2_000_000_000)
	link := NewLink("chaos1", 1500, clock.Now)
	defer link.Close()
	recorder := alert.NewRecorder()
	ctrl := resilience.New(resilience.DefaultPolicy(), recorder, nil)

	const packets = 50
	delays := []time.Duration{
		30 * time.Millisecond,
		5 * time.Millisecond,
		20 * time.Millisecond,
		10 * time.Millisecond,
		0,
	}
	link.SetJitter(func(seq uint64) time.Duration {
		return delays[seq%uint64(len(delays))]
	})

	b.step("inject a deterministic jitter schedule", func() error {
		for i := 0; i < packets; i++ {
			payload := fmt.Sprintf("jitter-%02d", i)
			if _, err := link.Write([][]byte{[]byte(payload)}, 0); err != nil {
				return err
			}
		}
		return nil
	})

	b.step("all packets arrive, none are lost, and reordering is observed", func() error {
		buf := make([]byte, 64)
		for steps := 0; steps < 500 && link.Delivered() < packets; steps++ {
			clock.Advance(time.Millisecond)
			for {
				n, err := link.Read([][]byte{buf}, []int{0}, 0)
				if err != nil {
					return err
				}
				if n == 0 {
					break
				}
			}
		}
		if got := link.Delivered(); got != packets {
			return fmt.Errorf("delivered %d/%d packets", got, packets)
		}
		if got := link.Dropped(); got != 0 {
			return fmt.Errorf("dropped %d packets under bounded jitter", got)
		}
		if link.Reordered() == 0 {
			return errors.New("schedule did not reorder any packet")
		}
		if link.MaxDelay() < 30*time.Millisecond {
			return fmt.Errorf("max delay = %s, want >= 30ms", link.MaxDelay())
		}
		return nil
	})

	b.step("jitter above threshold selects throttle and warns", func() error {
		d := ctrl.Report(resilience.Signal{
			Fault:     resilience.NetworkJitter,
			Active:    true,
			Component: "iface/chaos1",
			Interface: 2,
			Time:      clock.Now(),
			Message:   fmt.Sprintf("max delay %s exceeds 20ms", link.MaxDelay()),
			Fields:    map[string]string{"max_delay_ms": fmt.Sprint(link.MaxDelay().Milliseconds())},
		})
		if d.Action != resilience.ActionThrottle || !d.Changed {
			return fmt.Errorf("decision = %+v, want throttle", d)
		}
		if got := recorder.Alerts()[0].Severity; got != alert.Warning {
			return fmt.Errorf("alert severity = %s, want warning", got)
		}
		return nil
	})

	b.step("jitter clears and the link restores", func() error {
		link.SetJitter(nil)
		if _, err := link.Write([][]byte{[]byte("steady")}, 0); err != nil {
			return err
		}
		got, err := readLink(link, "steady")
		if err != nil {
			return err
		}
		if got != "steady" {
			return fmt.Errorf("read %q, want steady", got)
		}
		d := ctrl.Report(resilience.Signal{
			Fault:     resilience.NetworkJitter,
			Active:    false,
			Component: "iface/chaos1",
			Interface: 2,
			Time:      clock.Now(),
		})
		if d.Action != resilience.ActionRestore || d.Degraded {
			return fmt.Errorf("decision = %+v, want restore healthy", d)
		}
		return nil
	})

	return b.result
}

// RunDiskFull simulates ENOSPC during trace startup, verifies the memory-only
// fallback and checks that the data path keeps running while operators are
// alerted.
func RunDiskFull(opts Options) Result {
	b := &builder{result: Result{Name: "disk-full"}}
	dir := opts.WorkDir
	remove := false
	if dir == "" {
		var err error
		dir, err = os.MkdirTemp("", "fwdstack-chaos-")
		if err != nil {
			b.step("create work directory", func() error { return err })
			return b.result
		}
		remove = true
	}
	if remove {
		defer os.RemoveAll(dir)
	}

	var storageErr error
	tr, err := trace.New(trace.Config{
		Path: filepath.Join(dir, "trace.ndjson"),
		StorageProbe: func(string) error {
			return syscall.ENOSPC
		},
		OnStorageError: func(err error) { storageErr = err },
	})
	if err != nil {
		b.step("trace degrades instead of failing startup", func() error { return err })
		return b.result
	}
	defer tr.Close()

	recorder := alert.NewRecorder()
	ctrl := resilience.New(resilience.DefaultPolicy(), recorder, nil)

	b.step("ENOSPC falls back to a memory-only trace ring", func() error {
		if !tr.Degraded() {
			return errors.New("tracer did not report degraded storage")
		}
		if !errors.Is(storageErr, syscall.ENOSPC) {
			return fmt.Errorf("storage callback = %v, want ENOSPC", storageErr)
		}
		if tr.Dir() != "" {
			return fmt.Errorf("Dir = %q, want empty", tr.Dir())
		}
		if tr.Stats().Persist {
			return errors.New("Stats.Persist is true while degraded")
		}
		return nil
	})

	b.step("degraded tracing still retains diagnostic events", func() error {
		for i := 0; i < 8; i++ {
			tr.EmitRoot(trace.LevelInfo, "chaos.disk_full.event", trace.Int("n", int64(i)))
		}
		events := tr.Snapshot()
		if len(events) == 0 {
			return errors.New("memory ring is empty")
		}
		var sawDegraded bool
		for _, ev := range events {
			if ev.Name == "trace.degraded" {
				sawDegraded = true
			}
		}
		if !sawDegraded {
			return errors.New("missing trace.degraded event")
		}
		return nil
	})

	b.step("disk fault selects memory-only and raises a critical alert", func() error {
		d := ctrl.Report(resilience.Signal{
			Fault:     resilience.DiskFull,
			Active:    true,
			Component: "trace",
			Time:      3_000_000_000,
			Message:   "injected ENOSPC",
		})
		if d.Action != resilience.ActionMemoryOnly || !d.Changed {
			return fmt.Errorf("decision = %+v, want memory_only", d)
		}
		if recorder.Len() != 1 || recorder.Alerts()[0].Severity != alert.Critical {
			return fmt.Errorf("alerts = %+v", recorder.Alerts())
		}
		return nil
	})

	b.step("data path remains usable with trace persistence disabled", func() error {
		clock := NewClock(3_000_000_000)
		link := NewLink("chaos2", 1500, clock.Now)
		defer link.Close()
		if _, err := link.Write([][]byte{[]byte("data-plane")}, 0); err != nil {
			return err
		}
		got, err := readLink(link, "data-plane")
		if err != nil {
			return err
		}
		if got != "data-plane" {
			return fmt.Errorf("read %q, want data-plane", got)
		}
		return nil
	})

	b.step("storage recovery restores the policy state", func() error {
		d := ctrl.Report(resilience.Signal{
			Fault:     resilience.DiskFull,
			Active:    false,
			Component: "trace",
			Time:      4_000_000_000,
		})
		if d.Action != resilience.ActionRestore || d.Degraded {
			return fmt.Errorf("decision = %+v, want restore healthy", d)
		}
		return nil
	})

	return b.result
}

func readLink(l *Link, want string) (string, error) {
	buf := make([]byte, len(want)+16)
	sizes := []int{0}
	n, err := l.Read([][]byte{buf}, sizes, 0)
	if err != nil {
		return "", err
	}
	if n != 1 {
		return "", fmt.Errorf("read %d packets, want 1", n)
	}
	return string(buf[:sizes[0]]), nil
}

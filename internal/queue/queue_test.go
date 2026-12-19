package queue_test

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/medivhc/fwdstack/internal/queue"
)

type stubFactory struct {
	kind string
	err  error

	mu       sync.Mutex
	calls    int
	lastCfg  queue.Config
	instance queue.Discipline
}

func (f *stubFactory) Kind() string { return f.kind }
func (f *stubFactory) New(cfg queue.Config) (queue.Discipline, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	f.lastCfg = cfg
	return f.instance, f.err
}

func (f *stubFactory) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *stubFactory) cfg() queue.Config {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastCfg
}

func TestRegistryRegisterAndNew(t *testing.T) {
	r := queue.NewRegistry()
	f := &stubFactory{kind: "  Stub  "}
	if err := r.Register(f); err != nil {
		t.Fatalf("Register: %v", err)
	}
	q, err := r.New(queue.Config{Kind: " stub ", Limit: 7})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if q != nil {
		t.Fatalf("New returned %v, want nil stub instance", q)
	}
	if got := f.callCount(); got != 1 {
		t.Fatalf("factory calls = %d, want 1", got)
	}
	gotCfg := f.cfg()
	if gotCfg.Kind != "stub" {
		t.Fatalf("factory kind = %q, want normalized %q", gotCfg.Kind, "stub")
	}
	if gotCfg.Limit != 7 {
		t.Fatalf("factory limit = %d, want 7", gotCfg.Limit)
	}
}

func TestRegistryRejectsInvalidRegistrations(t *testing.T) {
	r := queue.NewRegistry()
	if err := r.Register(nil); !errors.Is(err, queue.ErrInvalidFactory) {
		t.Fatalf("Register(nil) = %v, want ErrInvalidFactory", err)
	}
	if err := r.Register(&stubFactory{kind: "  "}); !errors.Is(err, queue.ErrInvalidFactory) {
		t.Fatalf("Register(empty kind) = %v, want ErrInvalidFactory", err)
	}
	if err := r.Register(&stubFactory{kind: "fifo"}); err != nil {
		t.Fatalf("first Register: %v", err)
	}
	if err := r.Register(&stubFactory{kind: " FIFO "}); !errors.Is(err, queue.ErrDuplicateKind) {
		t.Fatalf("duplicate Register = %v, want ErrDuplicateKind", err)
	}
}

func TestRegistryNewErrors(t *testing.T) {
	r := queue.NewRegistry()
	for _, kind := range []string{"", "   ", "missing"} {
		_, err := r.New(queue.Config{Kind: kind})
		if !errors.Is(err, queue.ErrUnknownKind) {
			t.Fatalf("New(%q) = %v, want ErrUnknownKind", kind, err)
		}
		if err != nil && kind == "missing" && !strings.Contains(err.Error(), "missing") {
			t.Fatalf("New(missing) error %q does not name the kind", err)
		}
	}
}

func TestRegistryPropagatesFactoryError(t *testing.T) {
	want := errors.New("boom")
	r := queue.NewRegistry()
	if err := r.Register(&stubFactory{kind: "bad", err: want}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.New(queue.Config{Kind: "bad"}); !errors.Is(err, want) {
		t.Fatalf("New error = %v, want %v", err, want)
	}
}

func TestRegistryConcurrentNewAndRegister(t *testing.T) {
	r := queue.NewRegistry()
	if err := r.Register(&stubFactory{kind: "fifo"}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				if _, err := r.New(queue.Config{Kind: "fifo", Limit: 1}); err != nil {
					t.Errorf("New: %v", err)
					return
				}
			}
			if i%2 == 0 {
				// Duplicate registrations must be rejected consistently.
				if err := r.Register(&stubFactory{kind: "fifo"}); !errors.Is(err, queue.ErrDuplicateKind) {
					t.Errorf("duplicate Register = %v, want ErrDuplicateKind", err)
				}
			}
		}(i)
	}
	wg.Wait()
}

var _ queue.Factory = (*stubFactory)(nil)

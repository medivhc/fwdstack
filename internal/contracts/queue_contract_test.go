package contracts_test

import (
	"errors"
	"testing"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/errs"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/fifo"
	"github.com/medivhc/fwdstack/internal/queue/tuncake"
)

// TestContractConfigQueuesFeedFIFORegistry fixes the config -> queue boundary:
// every FIFO entry accepted by config.Parse can be constructed through a
// registry with fifo.Register, preserves the configured interface/kind/limit,
// and enforces that limit at runtime.
func TestContractConfigQueuesFeedFIFORegistry(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
  - name: tun1
queues:
  - iface: 0
    kind: " FIFO "
    limit: 2
  - iface: 1
    kind: FIFO
`
	cfg, err := config.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	if len(cfg.Ifaces) != 2 || len(cfg.Queues) != 2 {
		t.Fatalf("parsed %d interfaces and %d queues, want 2 and 2", len(cfg.Ifaces), len(cfg.Queues))
	}
	if cfg.Queues[0].Iface != 0 || cfg.Queues[1].Iface != 1 {
		t.Fatalf("queue interfaces = [%d %d], want [0 1] (0-based iface indexes)",
			cfg.Queues[0].Iface, cfg.Queues[1].Iface)
	}
	if cfg.Queues[0].Kind != fifo.Kind || cfg.Queues[1].Kind != fifo.Kind {
		t.Fatalf("queue kinds = [%q %q], want normalized %q", cfg.Queues[0].Kind, cfg.Queues[1].Kind, fifo.Kind)
	}
	if cfg.Queues[0].Limit != 2 {
		t.Fatalf("explicit limit = %d, want 2", cfg.Queues[0].Limit)
	}
	if cfg.Queues[1].Limit != config.DefaultQueueLimit {
		t.Fatalf("omitted limit = %d, want config default %d", cfg.Queues[1].Limit, config.DefaultQueueLimit)
	}
	if config.DefaultQueueLimit != queue.DefaultLimit {
		t.Fatalf("config default limit %d != queue default limit %d",
			config.DefaultQueueLimit, queue.DefaultLimit)
	}

	reg := queue.NewRegistry()
	if err := fifo.Register(reg); err != nil {
		t.Fatalf("fifo.Register: %v", err)
	}

	pool := pkt.NewPool(64)
	constructed := make([]queue.Discipline, 0, len(cfg.Queues))
	for i, qc := range cfg.Queues {
		q, err := reg.New(queue.Config{Kind: qc.Kind, Limit: qc.Limit, Raw: qc.Raw, Pool: pool})
		if err != nil {
			t.Fatalf("registry New(queues[%d] = %+v): %v", i, qc, err)
		}
		constructed = append(constructed, q)
	}
	for i, q := range constructed {
		if _, ok := q.(*fifo.FIFO); !ok {
			t.Fatalf("queue %d constructed %T, want *fifo.FIFO", i, q)
		}
		if _, ok := q.(queue.BatchDequeuer); !ok {
			t.Fatalf("queue %d (%T) does not implement BatchDequeuer", i, q)
		}
	}

	// The configured limit must be the runtime bound, not just metadata: a
	// two-packet queue drops the third packet and returns it to the pool.
	q := constructed[0]
	enqueue := func(payload string) queue.Result {
		b := pool.Get()
		copy(b.B, payload)
		b.Len = len(payload)
		return q.Enqueue(b, 0)
	}
	if got := enqueue("first"); got != queue.ResultQueued {
		t.Fatalf("Enqueue first = %v, want ResultQueued", got)
	}
	if got := enqueue("second"); got != queue.ResultQueued {
		t.Fatalf("Enqueue second = %v, want ResultQueued", got)
	}
	if got := enqueue("third"); got != queue.ResultDropped {
		t.Fatalf("Enqueue third beyond configured limit = %v, want ResultDropped", got)
	}
	st := q.Stats()
	if st.Packets != 2 || st.Drops != 1 || st.BacklogPackets != 2 || st.Reason["queue_full"] != 1 {
		t.Fatalf("stats after configured-limit drop = %+v", st)
	}
	if got := pool.Outstanding(); got != 2 {
		t.Fatalf("pool outstanding after drop = %d, want 2", got)
	}
	for _, want := range []string{"first", "second"} {
		b := q.Dequeue(0)
		if b == nil {
			t.Fatalf("Dequeue returned nil, want %q", want)
		}
		if got := string(b.Bytes()); got != want {
			t.Fatalf("Dequeue payload = %q, want %q", got, want)
		}
		pool.Put(b)
	}
	if b := q.Dequeue(0); b != nil {
		t.Fatalf("drained queue returned %v, want nil", b)
	}

	for _, q := range constructed {
		if err := q.Close(); err != nil {
			t.Fatalf("Close(%T): %v", q, err)
		}
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}

// TestContractConfigAndQueueAgreeOnBoundaries pins the remaining config ->
// queue semantics that a daemon adapter relies on: default limits agree,
// negative limits are rejected by both layers, casing/whitespace normalization
// agrees, and the tuncake name accepted by config remains explicitly
// unimplemented instead of silently falling back to FIFO.
func TestContractConfigAndQueueAgreeOnBoundaries(t *testing.T) {
	if config.DefaultQueueLimit != queue.DefaultLimit {
		t.Fatalf("config default limit %d != queue default limit %d",
			config.DefaultQueueLimit, queue.DefaultLimit)
	}

	reg := queue.NewRegistry()
	if err := fifo.Register(reg); err != nil {
		t.Fatalf("fifo.Register: %v", err)
	}

	t.Run("negative limit rejected by both", func(t *testing.T) {
		_, err := config.Parse([]byte("queues:\n  - iface: 0\n    kind: fifo\n    limit: -1\n"))
		if err == nil {
			t.Fatal("config.Parse accepted negative queue limit")
		}
		if _, err := reg.New(queue.Config{Kind: fifo.Kind, Limit: -1}); !errors.Is(err, queue.ErrInvalidConfig) {
			t.Fatalf("registry New negative limit = %v, want ErrInvalidConfig", err)
		}
	})

	t.Run("kind normalization agrees", func(t *testing.T) {
		cfg, err := config.Parse([]byte("queues:\n  - iface: 0\n    kind: \"  FiFo  \"\n"))
		if err != nil {
			t.Fatalf("config.Parse: %v", err)
		}
		if cfg.Queues[0].Kind != fifo.Kind {
			t.Fatalf("config kind = %q, want %q", cfg.Queues[0].Kind, fifo.Kind)
		}
		q, err := reg.New(queue.Config{Kind: cfg.Queues[0].Kind, Limit: cfg.Queues[0].Limit})
		if err != nil {
			t.Fatalf("registry New: %v", err)
		}
		defer q.Close()
		if _, ok := q.(*fifo.FIFO); !ok {
			t.Fatalf("registry constructed %T, want *fifo.FIFO", q)
		}
	})

	t.Run("unknown kind rejected by config", func(t *testing.T) {
		if _, err := config.Parse([]byte("queues:\n  - iface: 0\n    kind: magic\n")); err == nil {
			t.Fatal("config.Parse accepted unknown queue kind")
		}
		if _, err := reg.New(queue.Config{Kind: "magic"}); !errors.Is(err, queue.ErrUnknownKind) {
			t.Fatalf("registry New unknown kind = %v, want ErrUnknownKind", err)
		}
	})

	t.Run("tuncake accepted by config but still unimplemented", func(t *testing.T) {
		cfg, err := config.Parse([]byte("queues:\n  - iface: 0\n    kind: \" TunCake \"\n"))
		if err != nil {
			t.Fatalf("config.Parse: %v", err)
		}
		if cfg.Queues[0].Kind != tuncake.Kind {
			t.Fatalf("config kind = %q, want %q", cfg.Queues[0].Kind, tuncake.Kind)
		}
		if cfg.Queues[0].Limit != config.DefaultQueueLimit {
			t.Fatalf("tuncake default limit = %d, want %d", cfg.Queues[0].Limit, config.DefaultQueueLimit)
		}
		if _, err := reg.New(queue.Config{Kind: cfg.Queues[0].Kind, Limit: cfg.Queues[0].Limit}); !errors.Is(err, queue.ErrUnknownKind) {
			t.Fatalf("fifo-only registry New(tuncake) = %v, want ErrUnknownKind", err)
		}
		if _, err := tuncake.New(queue.Config{}); !errors.Is(err, errs.ErrNotImplemented) {
			t.Fatalf("tuncake.New = %v, want ErrNotImplemented", err)
		}
	})
}

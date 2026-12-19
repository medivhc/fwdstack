package contracts_test

import (
	"errors"
	"testing"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/errs"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/fifo"
	"github.com/medivhc/fwdstack/internal/queue/shaper"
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

// TestContractConfigQueuesFeedShaperRegistry fixes the config -> shaper
// boundary: shaper is an accepted queue kind with raw rate/burst parameters,
// the registry constructs a real token-bucket queue that paces the head
// packet via NextDeadline, and invalid raw parameters are rejected by the
// runtime factory with ErrInvalidConfig instead of silently degrading to FIFO.
func TestContractConfigQueuesFeedShaperRegistry(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
  - name: tun1
  - name: tun2
queues:
  - iface: 0
    kind: " Shaper "
    limit: 4
    raw:
      rate: 8mbit
      burst: 64kb
  - iface: 1
    kind: shaper
    limit: 8
    raw:
      rate: 800
      burst: 30b
  - iface: 2
    kind: shaper
    raw:
      rate: fast
`
	cfg, err := config.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	if len(cfg.Queues) != 3 {
		t.Fatalf("parsed %d queues, want 3", len(cfg.Queues))
	}
	if cfg.Queues[0].Kind != shaper.Kind || cfg.Queues[0].Limit != 4 {
		t.Fatalf("queues[0] = %+v", cfg.Queues[0])
	}
	if cfg.Queues[0].Raw["rate"] != "8mbit" || cfg.Queues[0].Raw["burst"] != "64kb" {
		t.Fatalf("queues[0].Raw = %v", cfg.Queues[0].Raw)
	}

	reg := queue.NewRegistry()
	if err := fifo.Register(reg); err != nil {
		t.Fatalf("fifo.Register: %v", err)
	}
	if err := shaper.Register(reg); err != nil {
		t.Fatalf("shaper.Register: %v", err)
	}
	pool := pkt.NewPool(128)
	constructed := make([]queue.Discipline, 0, 2)
	for i := 0; i < 2; i++ {
		qc := cfg.Queues[i]
		q, err := reg.New(queue.Config{Kind: qc.Kind, Limit: qc.Limit, Raw: qc.Raw, Pool: pool})
		if err != nil {
			t.Fatalf("registry New(queues[%d]): %v", i, err)
		}
		if _, ok := q.(*shaper.Shaper); !ok {
			t.Fatalf("queue %d constructed %T, want *shaper.Shaper", i, q)
		}
		if _, ok := q.(queue.BatchDequeuer); !ok {
			t.Fatalf("queue %d (%T) does not implement BatchDequeuer", i, q)
		}
		constructed = append(constructed, q)
	}
	if _, err := reg.New(queue.Config{Kind: cfg.Queues[2].Kind, Raw: cfg.Queues[2].Raw}); !errors.Is(err, queue.ErrInvalidConfig) {
		t.Fatalf("registry New(invalid shaper raw) = %v, want ErrInvalidConfig", err)
	}

	// Runtime pacing: 800 bits/s with a 30-byte bucket sends one 29-byte
	// packet, then blocks the second until NextDeadline = 280 ms later.
	q := constructed[1]
	first := pool.Get()
	first.Len = 29
	second := pool.Get()
	second.Len = 29
	if got := q.Enqueue(first, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue first = %v, want ResultQueued", got)
	}
	if got := q.Enqueue(second, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue second = %v, want ResultQueued", got)
	}
	if got := q.Dequeue(0); got != first {
		t.Fatal("first packet was throttled despite full burst")
	}
	if got := q.Dequeue(0); got != nil {
		t.Fatal("second packet passed before refill")
	}
	if deadline, ok := q.NextDeadline(0); !ok || deadline != 280_000_000 {
		t.Fatalf("NextDeadline(0) = (%d, %v), want (280000000, true)", deadline, ok)
	}
	if got := q.Dequeue(280_000_000); got != second {
		t.Fatal("second packet did not pass at deadline")
	}
	pool.Put(first)
	pool.Put(second)
	if st := q.Stats(); st.Packets != 2 || st.Bytes != 58 || st.Drops != 0 || st.BacklogPackets != 0 {
		t.Fatalf("shaper stats = %+v", st)
	}
	for _, q := range constructed {
		if err := q.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}

// TestContractConfigQueuesFeedFairRegistry fixes the config -> flow-fair
// shaping queue boundary: fair is an accepted kind with rate/burst plus
// scheduling parameters, the registry constructs *shaper.Fair, DRR isolates
// flows while sharing the bucket, invalid raw parameters fail with
// ErrInvalidConfig, and Close recycles every buffered packet.
func TestContractConfigQueuesFeedFairRegistry(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
  - name: tun1
  - name: tun2
queues:
  - iface: 0
    kind: " Fair "
    limit: 4
    raw:
      rate: 100gbit
      burst: 1mb
      flows: 4
      quantum: 2
      flow_limit: 2
      ecn_threshold: 4
      flow_ecn_threshold: 2
  - iface: 1
    kind: fair
    limit: 6
    raw:
      rate: 800
      burst: 30b
      flows: 2
  - iface: 2
    kind: fair
    raw:
      rate: fast
`
	cfg, err := config.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	if len(cfg.Queues) != 3 {
		t.Fatalf("parsed %d queues, want 3", len(cfg.Queues))
	}
	if cfg.Queues[0].Kind != shaper.FairKind || cfg.Queues[0].Limit != 4 {
		t.Fatalf("queues[0] = %+v", cfg.Queues[0])
	}
	if cfg.Queues[0].Raw["quantum"] != "2" || cfg.Queues[0].Raw["flow_limit"] != "2" ||
		cfg.Queues[0].Raw["ecn_threshold"] != "4" || cfg.Queues[0].Raw["flow_ecn_threshold"] != "2" {
		t.Fatalf("queues[0].Raw = %v", cfg.Queues[0].Raw)
	}

	reg := queue.NewRegistry()
	if err := fifo.Register(reg); err != nil {
		t.Fatalf("fifo.Register: %v", err)
	}
	if err := shaper.RegisterFair(reg); err != nil {
		t.Fatalf("shaper.RegisterFair: %v", err)
	}
	pool := pkt.NewPool(128)
	constructed := make([]queue.Discipline, 0, 2)
	for i := 0; i < 2; i++ {
		qc := cfg.Queues[i]
		q, err := reg.New(queue.Config{Kind: qc.Kind, Limit: qc.Limit, Raw: qc.Raw, Pool: pool})
		if err != nil {
			t.Fatalf("registry New(queues[%d]): %v", i, err)
		}
		if _, ok := q.(*shaper.Fair); !ok {
			t.Fatalf("queue %d constructed %T, want *shaper.Fair", i, q)
		}
		if _, ok := q.(queue.BatchDequeuer); !ok {
			t.Fatalf("queue %d (%T) does not implement BatchDequeuer", i, q)
		}
		constructed = append(constructed, q)
	}
	if _, err := reg.New(queue.Config{Kind: cfg.Queues[2].Kind, Raw: cfg.Queues[2].Raw}); !errors.Is(err, queue.ErrInvalidConfig) {
		t.Fatalf("registry New(invalid fair raw) = %v, want ErrInvalidConfig", err)
	}
	if _, err := reg.New(queue.Config{
		Kind:  shaper.FairKind,
		Limit: 4,
		Raw:   map[string]string{"rate": "1000", "flow_ecn_threshold": "5"},
	}); !errors.Is(err, queue.ErrInvalidConfig) {
		t.Fatalf("registry New(fair flow_ecn_threshold above limit) = %v, want ErrInvalidConfig", err)
	}

	// DRR: with quantum 2 and 2-byte packets, flows alternate A, B, A, B.
	fair, q := constructed[0], constructed[0]
	for i, tc := range []struct {
		hash uint32
		want string
	}{
		{11, "a1"}, {11, "a2"}, {22, "b1"}, {22, "b2"},
	} {
		b := pool.Get()
		copy(b.B, tc.want)
		b.Len = len(tc.want)
		b.Meta.FlowHash = tc.hash
		if got := q.Enqueue(b, 0); got != queue.ResultQueued {
			t.Fatalf("Enqueue[%d] = %v, want ResultQueued", i, got)
		}
	}
	for _, want := range []string{"a1", "b1", "a2", "b2"} {
		b := q.Dequeue(0)
		if b == nil || string(b.Bytes()) != want {
			t.Fatalf("Dequeue = %v, want payload %q", b, want)
		}
		pool.Put(b)
	}
	if got := fair.Stats(); got.Packets != 4 || got.Bytes != 8 || got.Drops != 0 || got.BacklogPackets != 0 {
		t.Fatalf("fair DRR stats = %+v", got)
	}

	// Shared bucket pacing: second 29-byte packet waits until 280 ms.
	q = constructed[1]
	first := pool.Get()
	first.Len = 29
	first.Meta.FlowHash = 1
	second := pool.Get()
	second.Len = 29
	second.Meta.FlowHash = 2
	if q.Enqueue(first, 0) != queue.ResultQueued || q.Enqueue(second, 0) != queue.ResultQueued {
		t.Fatal("fair pacing enqueue failed")
	}
	if got := q.Dequeue(0); got != first {
		t.Fatal("first paced packet was throttled despite burst")
	}
	if got := q.Dequeue(0); got != nil {
		t.Fatal("second paced packet passed before refill")
	}
	if deadline, ok := q.NextDeadline(0); !ok || deadline != 280_000_000 {
		t.Fatalf("NextDeadline(0) = (%d, %v), want (280000000, true)", deadline, ok)
	}
	if got := q.Dequeue(280_000_000); got != second {
		t.Fatal("second paced packet did not pass at deadline")
	}
	pool.Put(first)
	pool.Put(second)
	if got := q.Stats(); got.Packets != 2 || got.Bytes != 58 || got.Drops != 0 || got.BacklogPackets != 0 {
		t.Fatalf("fair pacing stats = %+v", got)
	}

	for _, q := range constructed {
		if err := q.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}

// TestContractConfigQueuesFeedPrioRegistry fixes the config -> strict-priority
// shaping queue boundary: prio is an accepted kind with rate/burst plus band
// classification parameters, the registry constructs *shaper.Prio, band 0 is
// strictly served before lower bands while all bands share the token bucket,
// invalid raw parameters fail with ErrInvalidConfig, and Close recycles every
// buffered packet.
func TestContractConfigQueuesFeedPrioRegistry(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
  - name: tun1
  - name: tun2
queues:
  - iface: 0
    kind: " Prio "
    limit: 8
    raw:
      rate: 100gbit
      burst: 1mb
      bands: 3
      dscp: "46=0,34=1"
      default_band: 2
      ecn_threshold: 8
  - iface: 1
    kind: prio
    limit: 6
    raw:
      rate: 800
      burst: 30b
      bands: 2
      dscp: "46=0"
      default_band: 1
  - iface: 2
    kind: prio
    raw:
      rate: fast
`
	cfg, err := config.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("config.Parse: %v", err)
	}
	if len(cfg.Queues) != 3 {
		t.Fatalf("parsed %d queues, want 3", len(cfg.Queues))
	}
	if cfg.Queues[0].Kind != shaper.PrioKind || cfg.Queues[0].Limit != 8 {
		t.Fatalf("queues[0] = %+v", cfg.Queues[0])
	}
	if cfg.Queues[0].Raw["bands"] != "3" || cfg.Queues[0].Raw["dscp"] != "46=0,34=1" ||
		cfg.Queues[0].Raw["ecn_threshold"] != "8" {
		t.Fatalf("queues[0].Raw = %v", cfg.Queues[0].Raw)
	}

	reg := queue.NewRegistry()
	if err := shaper.RegisterPrio(reg); err != nil {
		t.Fatalf("shaper.RegisterPrio: %v", err)
	}
	pool := pkt.NewPool(128)
	constructed := make([]queue.Discipline, 0, 2)
	for i := 0; i < 2; i++ {
		qc := cfg.Queues[i]
		q, err := reg.New(queue.Config{Kind: qc.Kind, Limit: qc.Limit, Raw: qc.Raw, Pool: pool})
		if err != nil {
			t.Fatalf("registry New(queues[%d]): %v", i, err)
		}
		if _, ok := q.(*shaper.Prio); !ok {
			t.Fatalf("queue %d constructed %T, want *shaper.Prio", i, q)
		}
		if _, ok := q.(queue.BatchDequeuer); !ok {
			t.Fatalf("queue %d (%T) does not implement BatchDequeuer", i, q)
		}
		constructed = append(constructed, q)
	}
	if _, err := reg.New(queue.Config{Kind: cfg.Queues[2].Kind, Raw: cfg.Queues[2].Raw}); !errors.Is(err, queue.ErrInvalidConfig) {
		t.Fatalf("registry New(invalid prio raw) = %v, want ErrInvalidConfig", err)
	}

	// Strict priority: band 0 (DSCP 46) drains before band 1 (DSCP 34) and
	// the default band 2, with FIFO order preserved inside each band.
	prio, q := constructed[0], constructed[0]
	for i, tc := range []struct {
		dscp uint8
		want string
	}{
		{0, "low1"}, {34, "mid1"}, {46, "high1"},
		{0, "low2"}, {46, "high2"}, {34, "mid2"},
	} {
		b := pool.Get()
		copy(b.B, tc.want)
		b.Len = len(tc.want)
		b.Meta.DSCP = tc.dscp
		if got := q.Enqueue(b, 0); got != queue.ResultQueued {
			t.Fatalf("Enqueue[%d] = %v, want ResultQueued", i, got)
		}
	}
	batch := prio.(queue.BatchDequeuer)
	dst := make([]*pkt.Buffer, 2)
	if n := batch.DequeueBatch(dst, 5, 0); n != 2 || string(dst[0].Bytes()) != "high1" || string(dst[1].Bytes()) != "high2" {
		t.Fatalf("DequeueBatch cap=2 = %d [%v %v], want 2 [high1 high2]", n, dst[0], dst[1])
	}
	for _, b := range dst {
		pool.Put(b)
	}
	rest := make([]*pkt.Buffer, 4)
	if n := batch.DequeueBatch(rest, 10, 0); n != 4 {
		t.Fatalf("DequeueBatch remaining = %d, want 4", n)
	}
	for i, want := range []string{"mid1", "mid2", "low1", "low2"} {
		if got := string(rest[i].Bytes()); got != want {
			t.Fatalf("remaining[%d] = %q, want %q", i, got, want)
		}
		pool.Put(rest[i])
	}
	if got := prio.Stats(); got.Packets != 6 || got.Bytes != 26 || got.Drops != 0 || got.BacklogPackets != 0 {
		t.Fatalf("prio strict stats = %+v", got)
	}

	// Shared bucket pacing: the low-priority packet waits behind the
	// high-priority head until the shared bucket refills at 280 ms.
	q = constructed[1]
	high := pool.Get()
	high.Len = 29
	high.Meta.DSCP = 46
	low := pool.Get()
	low.Len = 29
	low.Meta.DSCP = 0
	if q.Enqueue(low, 0) != queue.ResultQueued || q.Enqueue(high, 0) != queue.ResultQueued {
		t.Fatal("prio pacing enqueue failed")
	}
	if got := q.Dequeue(0); got != high {
		t.Fatal("highest-priority packet was throttled despite burst")
	}
	if got := q.Dequeue(0); got != nil {
		t.Fatal("low-priority packet bypassed the empty shared bucket")
	}
	if deadline, ok := q.NextDeadline(0); !ok || deadline != 280_000_000 {
		t.Fatalf("NextDeadline(0) = (%d, %v), want (280000000, true)", deadline, ok)
	}
	if got := q.Dequeue(279_999_999); got != nil {
		t.Fatal("low-priority packet passed before refill deadline")
	}
	if got := q.Dequeue(280_000_000); got != low {
		t.Fatal("low-priority packet did not pass at deadline")
	}
	pool.Put(high)
	pool.Put(low)
	if got := q.Stats(); got.Packets != 2 || got.Bytes != 58 || got.Drops != 0 || got.BacklogPackets != 0 {
		t.Fatalf("prio pacing stats = %+v", got)
	}

	for _, q := range constructed {
		if err := q.Close(); err != nil {
			t.Fatalf("Close: %v", err)
		}
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}

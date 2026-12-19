package fifo

import (
	"errors"
	"testing"

	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
)

func newTestPacket(t *testing.T, pool *pkt.Pool, payload string) *pkt.Buffer {
	t.Helper()
	b := pool.Get()
	if b == nil {
		t.Fatal("pool.Get returned nil")
	}
	copy(b.B, payload)
	b.Off = 0
	b.Len = len(payload)
	return b
}

func payloadOf(t *testing.T, b *pkt.Buffer) string {
	t.Helper()
	if b == nil {
		t.Fatal("packet is nil")
	}
	return string(b.Bytes())
}

func TestNewDefaultAndInvalidLimit(t *testing.T) {
	q, err := New(queue.Config{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if q.limit != queue.DefaultLimit {
		t.Fatalf("zero limit = %d, want default %d", q.limit, queue.DefaultLimit)
	}
	if _, err := New(queue.Config{Limit: -1}); !errors.Is(err, queue.ErrInvalidConfig) {
		t.Fatalf("negative limit error = %v, want ErrInvalidConfig", err)
	}
}

func TestFIFOOrderAndStats(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := New(queue.Config{Limit: 3, Pool: pool})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()

	for i, payload := range []string{"aa", "bbbb", "ccc"} {
		b := newTestPacket(t, pool, payload)
		if got := q.Enqueue(b, int64(i)); got != queue.ResultQueued {
			t.Fatalf("Enqueue %q = %v, want ResultQueued", payload, got)
		}
	}

	st := q.Stats()
	if st.Packets != 3 || st.Bytes != 9 || st.Drops != 0 {
		t.Fatalf("stats after enqueue = %+v", st)
	}
	if st.BacklogPackets != 3 || st.BacklogBytes != 9 {
		t.Fatalf("backlog = %d/%d, want 3/9", st.BacklogPackets, st.BacklogBytes)
	}
	if deadline, ok := q.NextDeadline(0); ok || deadline != 0 {
		t.Fatalf("NextDeadline = (%d, %v), want (0, false)", deadline, ok)
	}

	for _, want := range []string{"aa", "bbbb", "ccc"} {
		b := q.Dequeue(10)
		if got := payloadOf(t, b); got != want {
			t.Fatalf("Dequeue = %q, want %q", got, want)
		}
		pool.Put(b)
	}
	if b := q.Dequeue(10); b != nil {
		t.Fatalf("Dequeue on empty = %v, want nil", b)
	}
	st = q.Stats()
	if st.Packets != 3 || st.Bytes != 9 || st.BacklogPackets != 0 || st.BacklogBytes != 0 {
		t.Fatalf("stats after dequeue = %+v", st)
	}
	if pool.Outstanding() != 0 {
		t.Fatalf("pool outstanding = %d, want 0", pool.Outstanding())
	}
}

func TestFIFOFullDropsNewestAndRecycles(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := New(queue.Config{Limit: 2, Pool: pool})
	if err != nil {
		t.Fatal(err)
	}
	a := newTestPacket(t, pool, "first")
	b := newTestPacket(t, pool, "second")
	c := newTestPacket(t, pool, "third")
	if q.Enqueue(a, 0) != queue.ResultQueued || q.Enqueue(b, 0) != queue.ResultQueued {
		t.Fatal("initial enqueues were not queued")
	}
	if got := q.Enqueue(c, 0); got != queue.ResultDropped {
		t.Fatalf("Enqueue full = %v, want ResultDropped", got)
	}
	// The dropped buffer is consumed and returned to the pool.
	if pool.Outstanding() != 2 {
		t.Fatalf("pool outstanding after drop = %d, want 2", pool.Outstanding())
	}
	st := q.Stats()
	if st.Packets != 2 || st.Bytes != 11 || st.Drops != 1 {
		t.Fatalf("stats after full drop = %+v", st)
	}
	if st.BacklogPackets != 2 || st.BacklogBytes != 11 {
		t.Fatalf("backlog = %d/%d, want 2/11", st.BacklogPackets, st.BacklogBytes)
	}
	if st.Reason["queue_full"] != 1 {
		t.Fatalf("Reason = %v, want queue_full=1", st.Reason)
	}
	// Returned stats map must be a copy.
	st.Reason["queue_full"] = 99
	if got := q.Stats().Reason["queue_full"]; got != 1 {
		t.Fatalf("Reason mutation leaked: %d", got)
	}

	first := q.Dequeue(0)
	if got := payloadOf(t, first); got != "first" {
		t.Fatalf("first = %q", got)
	}
	pool.Put(first)
	second := q.Dequeue(0)
	if got := payloadOf(t, second); got != "second" {
		t.Fatalf("second = %q", got)
	}
	pool.Put(second)
	if b := q.Dequeue(0); b != nil {
		t.Fatalf("drained queue returned %v", b)
	}
	if err := q.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if pool.Outstanding() != 0 {
		t.Fatalf("pool outstanding = %d, want 0", pool.Outstanding())
	}
}

func TestFIFOEnqueueNil(t *testing.T) {
	q, err := New(queue.Config{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got := q.Enqueue(nil, 0); got != queue.ResultDropped {
		t.Fatalf("Enqueue(nil) = %v, want ResultDropped", got)
	}
	st := q.Stats()
	if st.Packets != 0 || st.Drops != 1 || st.Reason["nil_buffer"] != 1 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestFIFOCloseDrainsAndRejects(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := New(queue.Config{Limit: 4, Pool: pool})
	if err != nil {
		t.Fatal(err)
	}
	if q.Enqueue(newTestPacket(t, pool, "a"), 0) != queue.ResultQueued ||
		q.Enqueue(newTestPacket(t, pool, "b"), 0) != queue.ResultQueued {
		t.Fatal("enqueues failed")
	}
	if pool.Outstanding() != 2 {
		t.Fatalf("outstanding = %d, want 2", pool.Outstanding())
	}
	if err := q.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if pool.Outstanding() != 0 {
		t.Fatalf("outstanding after Close = %d, want 0", pool.Outstanding())
	}
	if b := q.Dequeue(0); b != nil {
		t.Fatalf("Dequeue after Close = %v, want nil", b)
	}
	if err := q.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	late := newTestPacket(t, pool, "late")
	if got := q.Enqueue(late, 0); got != queue.ResultClosed {
		t.Fatalf("Enqueue after Close = %v, want ResultClosed", got)
	}
	if pool.Outstanding() != 0 {
		t.Fatalf("outstanding after rejected enqueue = %d, want 0", pool.Outstanding())
	}
	st := q.Stats()
	if st.Packets != 2 || st.Bytes != 2 || st.BacklogPackets != 0 || st.BacklogBytes != 0 {
		t.Fatalf("stats after Close = %+v", st)
	}
	if st.Drops != 1 || st.Reason["closed"] != 1 {
		t.Fatalf("closed drop stats = %+v", st)
	}
}

func TestFIFOCloseWithoutPoolResetsBuffers(t *testing.T) {
	q, err := New(queue.Config{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	b := &pkt.Buffer{B: make([]byte, 8), Off: 2, Len: 3}
	if q.Enqueue(b, 0) != queue.ResultQueued {
		t.Fatal("enqueue failed")
	}
	if err := q.Close(); err != nil {
		t.Fatal(err)
	}
	if b.Len != 0 || b.Off != 0 {
		t.Fatalf("buffer not reset: off=%d len=%d", b.Off, b.Len)
	}
}

func TestFIFODequeueBatch(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := New(queue.Config{Limit: 5, Pool: pool})
	if err != nil {
		t.Fatal(err)
	}
	for i, payload := range []string{"0", "1", "2", "3", "4"} {
		if q.Enqueue(newTestPacket(t, pool, payload), int64(i)) != queue.ResultQueued {
			t.Fatal("enqueue failed")
		}
	}

	dst := make([]*pkt.Buffer, 0, 2)
	n := q.DequeueBatch(dst, 2, 10)
	if n != 2 {
		t.Fatalf("batch n = %d, want 2", n)
	}
	batch := dst[:n]
	if got := payloadOf(t, batch[0]); got != "0" {
		t.Fatalf("dst[0] = %q, want 0", got)
	}
	if got := payloadOf(t, batch[1]); got != "1" {
		t.Fatalf("dst[1] = %q, want 1", got)
	}
	pool.Put(batch[0])
	pool.Put(batch[1])

	if n := q.DequeueBatch(dst, 0, 10); n != 0 {
		t.Fatalf("batch max=0 n = %d, want 0", n)
	}
	// Capacity of dst is 2, so only two of the three remaining packets move.
	n = q.DequeueBatch(dst, 10, 10)
	if n != 2 {
		t.Fatalf("batch n = %d, want 2", n)
	}
	batch = dst[:n]
	if payloadOf(t, batch[0]) != "2" || payloadOf(t, batch[1]) != "3" {
		t.Fatal("batch order changed")
	}
	pool.Put(batch[0])
	pool.Put(batch[1])

	full := make([]*pkt.Buffer, 3)
	n = q.DequeueBatch(full[:0], 3, 10)
	if n != 1 {
		t.Fatalf("final batch n = %d, want 1", n)
	}
	if payloadOf(t, full[0]) != "4" {
		t.Fatalf("final batch payload = %q, want 4", payloadOf(t, full[0]))
	}
	pool.Put(full[0])
	if n := q.DequeueBatch(full[:0], 3, 10); n != 0 {
		t.Fatalf("empty batch n = %d, want 0", n)
	}
	if pool.Outstanding() != 0 {
		t.Fatalf("outstanding = %d, want 0", pool.Outstanding())
	}
}

func TestFIFORegisterFactory(t *testing.T) {
	r := queue.NewRegistry()
	if err := Register(nil); err == nil {
		t.Fatal("Register(nil) succeeded")
	}
	if err := Register(r); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := Register(r); !errors.Is(err, queue.ErrDuplicateKind) {
		t.Fatalf("duplicate Register = %v, want ErrDuplicateKind", err)
	}
	pool := pkt.NewPool(64)
	q, err := r.New(queue.Config{Kind: " FIFO ", Limit: 2, Pool: pool})
	if err != nil {
		t.Fatalf("registry New: %v", err)
	}
	if _, ok := q.(*FIFO); !ok {
		t.Fatalf("registry returned %T, want *FIFO", q)
	}
	if _, ok := q.(queue.BatchDequeuer); !ok {
		t.Fatalf("%T does not implement BatchDequeuer", q)
	}
	if _, err := r.New(queue.Config{Kind: "fifo", Limit: -3}); !errors.Is(err, queue.ErrInvalidConfig) {
		t.Fatalf("registry New negative limit = %v, want ErrInvalidConfig", err)
	}
}

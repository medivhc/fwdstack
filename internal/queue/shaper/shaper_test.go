package shaper

import (
	"errors"
	"testing"

	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
)

func newTestPacket(t *testing.T, pool *pkt.Pool, size int, payload string) *pkt.Buffer {
	t.Helper()
	b := pool.Get()
	if b == nil {
		t.Fatal("pool.Get returned nil")
	}
	copy(b.B, payload)
	for i := len(payload); i < size; i++ {
		b.B[i] = byte(i)
	}
	b.Off = 0
	b.Len = size
	return b
}

func TestParseParameters(t *testing.T) {
	rates := []struct {
		in   string
		want uint64
	}{
		{"1000", 1000},
		{" 1kbit ", 1000},
		{"2 Mbps", 2_000_000},
		{"8kbps", 8000},
		{"1gbit/s", 1_000_000_000},
		{"10m", 10_000_000},
		{"64bits/s", 64},
	}
	for _, tc := range rates {
		got, err := parseRateBits(tc.in)
		if err != nil {
			t.Fatalf("parseRateBits(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("parseRateBits(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
	for _, bad := range []string{"", "0", "-5", "abc", "1.5mbit", "1001gbit", "10x"} {
		if got, err := parseRateBits(bad); err == nil {
			t.Fatalf("parseRateBits(%q) = %d, want error", bad, got)
		}
	}

	bursts := []struct {
		in   string
		want uint64
	}{
		{"1024", 1024},
		{"1kb", 1024},
		{" 2KiB ", 2 << 10},
		{"2m", 2 << 20},
		{"3b", 3},
		{"1g", 1 << 30},
	}
	for _, tc := range bursts {
		got, err := parseBurstBytes(tc.in)
		if err != nil {
			t.Fatalf("parseBurstBytes(%q): %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("parseBurstBytes(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}
	for _, bad := range []string{"", "0", "-1", "1.5kb", "2g", "10x"} {
		if got, err := parseBurstBytes(bad); err == nil {
			t.Fatalf("parseBurstBytes(%q) = %d, want error", bad, got)
		}
	}
}

func TestNewConfigValidation(t *testing.T) {
	q, err := New(queue.Config{Raw: map[string]string{"rate": "8mbit"}})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if q.rateBits != 8_000_000 {
		t.Fatalf("rateBits = %d, want 8000000", q.rateBits)
	}
	if q.maxTokens != DefaultBurst*milliBitsPerByte {
		t.Fatalf("default burst tokens = %d, want %d", q.maxTokens, DefaultBurst*milliBitsPerByte)
	}
	if q.limit != queue.DefaultLimit {
		t.Fatalf("default limit = %d, want %d", q.limit, queue.DefaultLimit)
	}

	cases := []struct {
		name string
		cfg  queue.Config
	}{
		{"negative limit", queue.Config{Limit: -1, Raw: map[string]string{"rate": "1000"}}},
		{"missing rate", queue.Config{Raw: map[string]string{}}},
		{"empty rate", queue.Config{Raw: map[string]string{"rate": "  "}}},
		{"binary rate", queue.Config{Raw: map[string]string{"rate": "1mib"}}},
		{"bad burst", queue.Config{Raw: map[string]string{"rate": "1000", "burst": "0"}}},
		{"unknown key", queue.Config{Raw: map[string]string{"rate": "1000", "delay": "1ms"}}},
		{"empty key", queue.Config{Raw: map[string]string{"": "x", "rate": "1000"}}},
		{"duplicate normalized key", queue.Config{Raw: map[string]string{"Rate": "1000", "rate": "2000"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := New(tc.cfg)
			if !errors.Is(err, queue.ErrInvalidConfig) {
				t.Fatalf("New = %v, want ErrInvalidConfig", err)
			}
		})
	}
}

func TestShaperRateLimitAndDeadline(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := New(queue.Config{
		Limit: 8,
		Pool:  pool,
		Raw:   map[string]string{"rate": "800", "burst": "30"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()

	// 800 bits/s = 100 bytes/s. A 30-byte bucket sends one 29-byte packet and
	// leaves 1 byte; the second 29-byte packet needs 28 bytes = 224 bits,
	// which takes 224/800 s = 280 ms.
	first := newTestPacket(t, pool, 29, "first")
	second := newTestPacket(t, pool, 29, "second")
	if got := q.Enqueue(first, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue first = %v", got)
	}
	if got := q.Enqueue(second, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue second = %v", got)
	}
	if got := q.Dequeue(0); got != first {
		t.Fatalf("Dequeue(0) = %v, want first packet", got)
	}
	if got := q.Dequeue(0); got != nil {
		t.Fatalf("Dequeue(0) second = %v, want nil while throttled", got)
	}
	deadline, ok := q.NextDeadline(0)
	if !ok || deadline != 280_000_000 {
		t.Fatalf("NextDeadline(0) = (%d, %v), want (280000000, true)", deadline, ok)
	}
	if got := q.Dequeue(279_999_999); got != nil {
		t.Fatalf("Dequeue before deadline = %v, want nil", got)
	}
	if got := q.Dequeue(280_000_000); got != second {
		t.Fatalf("Dequeue at deadline = %v, want second packet", got)
	}
	pool.Put(first)
	pool.Put(second)

	st := q.Stats()
	if st.Packets != 2 || st.Bytes != 58 || st.Drops != 0 {
		t.Fatalf("stats = %+v", st)
	}
	if st.BacklogPackets != 0 || st.BacklogBytes != 0 {
		t.Fatalf("backlog = %d/%d, want 0/0", st.BacklogPackets, st.BacklogBytes)
	}
	if deadline, ok := q.NextDeadline(280_000_000); ok || deadline != 0 {
		t.Fatalf("empty NextDeadline = (%d, %v), want (0, false)", deadline, ok)
	}
	if pool.Outstanding() != 0 {
		t.Fatalf("outstanding = %d, want 0", pool.Outstanding())
	}
}

func TestShaperTokenRefillCapsAtBurst(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := New(queue.Config{
		Limit: 4,
		Pool:  pool,
		Raw:   map[string]string{"rate": "8kbit", "burst": "20b"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()

	// Drain the bucket at t=0 with two 10-byte packets.
	for i := 0; i < 2; i++ {
		b := newTestPacket(t, pool, 10, "x")
		if q.Enqueue(b, 0) != queue.ResultQueued {
			t.Fatal("enqueue failed")
		}
		out := q.Dequeue(0)
		if out != b {
			t.Fatal("initial packet was throttled")
		}
		pool.Put(out)
	}
	// Idling for a long time must refill only up to the 20-byte burst.
	if deadline, ok := q.NextDeadline(60_000_000_000); ok {
		t.Fatalf("NextDeadline after idle = (%d, true), want no deadline", deadline)
	}
	late := newTestPacket(t, pool, 20, "late")
	if q.Enqueue(late, 60_000_000_000) != queue.ResultQueued {
		t.Fatal("late enqueue failed")
	}
	if got := q.Dequeue(60_000_000_000); got != late {
		t.Fatal("packet beyond burst capacity was not sent immediately")
	}
	pool.Put(late)
	// Remaining capacity is zero, so a 1-byte packet waits 8/8000 s = 1 ms.
	small := newTestPacket(t, pool, 1, "s")
	if q.Enqueue(small, 60_000_000_000) != queue.ResultQueued {
		t.Fatal("small enqueue failed")
	}
	if got := q.Dequeue(60_000_000_000); got != nil {
		t.Fatalf("small Dequeue = %v, want nil", got)
	}
	deadline, ok := q.NextDeadline(60_000_000_000)
	if !ok || deadline != 60_001_000_000 {
		t.Fatalf("small NextDeadline = (%d, %v), want (60001000000, true)", deadline, ok)
	}
	if got := q.Dequeue(60_001_000_000); got != small {
		t.Fatalf("small Dequeue at deadline = %v, want packet", got)
	}
	pool.Put(small)
}

func TestShaperDropsOversizedFullAndNil(t *testing.T) {
	pool := pkt.NewPool(128)
	q, err := New(queue.Config{
		Limit: 1,
		Pool:  pool,
		Raw:   map[string]string{"rate": "1000", "burst": "20"},
	})
	if err != nil {
		t.Fatal(err)
	}
	big := newTestPacket(t, pool, 21, "big")
	if got := q.Enqueue(big, 0); got != queue.ResultDropped {
		t.Fatalf("Enqueue oversized = %v, want ResultDropped", got)
	}
	if got := q.Enqueue(nil, 0); got != queue.ResultDropped {
		t.Fatalf("Enqueue nil = %v, want ResultDropped", got)
	}
	first := newTestPacket(t, pool, 10, "a")
	second := newTestPacket(t, pool, 10, "b")
	if got := q.Enqueue(first, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue first = %v", got)
	}
	if got := q.Enqueue(second, 0); got != queue.ResultDropped {
		t.Fatalf("Enqueue full = %v, want ResultDropped", got)
	}
	st := q.Stats()
	if st.Packets != 1 || st.Bytes != 10 || st.Drops != 3 {
		t.Fatalf("stats = %+v", st)
	}
	for _, reason := range []string{"exceeds_burst", "nil_buffer", "queue_full"} {
		if st.Reason[reason] != 1 {
			t.Fatalf("Reason[%q] = %d, want 1 (all: %v)", reason, st.Reason[reason], st.Reason)
		}
	}
	if pool.Outstanding() != 1 {
		t.Fatalf("outstanding after drops = %d, want 1", pool.Outstanding())
	}
	st.Reason["queue_full"] = 99
	if got := q.Stats().Reason["queue_full"]; got != 1 {
		t.Fatalf("Reason mutation leaked: %d", got)
	}
	out := q.Dequeue(0)
	if out != first {
		t.Fatalf("Dequeue = %v, want first", out)
	}
	pool.Put(out)
}

func TestShaperCloseDrainsBlockedPackets(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := New(queue.Config{
		Limit: 4,
		Pool:  pool,
		Raw:   map[string]string{"rate": "8", "burst": "10"},
	})
	if err != nil {
		t.Fatal(err)
	}
	a := newTestPacket(t, pool, 10, "a")
	b := newTestPacket(t, pool, 10, "b")
	if q.Enqueue(a, 0) != queue.ResultQueued || q.Enqueue(b, 0) != queue.ResultQueued {
		t.Fatal("enqueues failed")
	}
	if out := q.Dequeue(0); out != a {
		t.Fatal("first packet did not pass")
	}
	pool.Put(a)
	if out := q.Dequeue(0); out != nil {
		t.Fatal("second packet should be blocked before Close")
	}
	if pool.Outstanding() != 1 {
		t.Fatalf("outstanding before Close = %d, want 1", pool.Outstanding())
	}
	if err := q.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if pool.Outstanding() != 0 {
		t.Fatalf("outstanding after Close = %d, want 0", pool.Outstanding())
	}
	if err := q.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	st := q.Stats()
	if st.Packets != 2 || st.Bytes != 20 || st.BacklogPackets != 0 || st.BacklogBytes != 0 {
		t.Fatalf("stats after Close = %+v", st)
	}
	late := newTestPacket(t, pool, 5, "late")
	if got := q.Enqueue(late, 0); got != queue.ResultClosed {
		t.Fatalf("Enqueue after Close = %v, want ResultClosed", got)
	}
	if pool.Outstanding() != 0 {
		t.Fatalf("outstanding after rejected enqueue = %d, want 0", pool.Outstanding())
	}
	if q.Stats().Reason["closed"] != 1 {
		t.Fatalf("closed reason = %v", q.Stats().Reason)
	}
}

func TestShaperDequeueBatch(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := New(queue.Config{
		Limit: 8,
		Pool:  pool,
		Raw:   map[string]string{"rate": "8mbit", "burst": "100b"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	for i, payload := range []string{"0", "1", "2", "3", "4"} {
		if q.Enqueue(newTestPacket(t, pool, 10, payload), int64(i)) != queue.ResultQueued {
			t.Fatal("enqueue failed")
		}
	}
	dst := make([]*pkt.Buffer, 0, 2)
	n := q.DequeueBatch(dst, 2, 0)
	if n != 2 {
		t.Fatalf("batch n = %d, want 2", n)
	}
	for _, b := range dst[:n] {
		pool.Put(b)
	}
	if n := q.DequeueBatch(dst, 0, 0); n != 0 {
		t.Fatalf("batch max=0 n = %d, want 0", n)
	}
	// Only 100 bytes of burst are available; 5 packets of 10 bytes fit.
	full := make([]*pkt.Buffer, 5)
	n = q.DequeueBatch(full[:0], 5, 0)
	if n != 3 {
		t.Fatalf("second batch n = %d, want 3 remaining", n)
	}
	for _, b := range full[:n] {
		pool.Put(b)
	}
	if pool.Outstanding() != 0 {
		t.Fatalf("outstanding = %d, want 0", pool.Outstanding())
	}
}

func TestShaperRegisterFactory(t *testing.T) {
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
	q, err := r.New(queue.Config{
		Kind: " SHAPER ",
		Pool: pool,
		Raw:  map[string]string{"rate": " 1mbit ", "burst": " 64kb "},
	})
	if err != nil {
		t.Fatalf("registry New: %v", err)
	}
	if _, ok := q.(*Shaper); !ok {
		t.Fatalf("registry returned %T, want *Shaper", q)
	}
	if _, ok := q.(queue.BatchDequeuer); !ok {
		t.Fatalf("%T does not implement BatchDequeuer", q)
	}
	if _, err := r.New(queue.Config{Kind: Kind, Raw: map[string]string{"rate": "fast"}}); !errors.Is(err, queue.ErrInvalidConfig) {
		t.Fatalf("registry New invalid raw = %v, want ErrInvalidConfig", err)
	}
	_ = q.Close()
}

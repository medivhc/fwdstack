package shaper

import (
	"errors"
	"fmt"
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/testutil"
)

func newPrioPacket(t *testing.T, pool *pkt.Pool, size int, dscp uint8, payload string) *pkt.Buffer {
	t.Helper()
	b := newTestPacket(t, pool, size, payload)
	b.Meta.DSCP = dscp
	return b
}

func TestNewPrioConfigValidation(t *testing.T) {
	q, err := NewPrio(queue.Config{
		Limit: 12,
		Raw: map[string]string{
			"rate":          "8mbit",
			"burst":         "64kb",
			"bands":         "4",
			"dscp":          "46=0, 34=1, 8 = 2",
			"default_band":  "3",
			"ecn_threshold": "5",
		},
	})
	if err != nil {
		t.Fatalf("NewPrio: %v", err)
	}
	if q.limit != 12 || q.rateBits != 8_000_000 || q.maxTokens != (64<<10)*milliBitsPerByte {
		t.Fatalf("prio limits/rate = limit %d rate %d maxTokens %d", q.limit, q.rateBits, q.maxTokens)
	}
	if q.ecnThreshold != 5 {
		t.Fatalf("prio ecnThreshold = %d, want 5", q.ecnThreshold)
	}
	if len(q.bands) != 4 || q.defaultBand != 3 {
		t.Fatalf("prio bands/default = %d/%d, want 4/3", len(q.bands), q.defaultBand)
	}
	for dscp, want := range map[uint8]int{46: 0, 34: 1, 8: 2, 0: 3, 63: 3, 200: 3} {
		if got := q.bandFor(dscp); got != want {
			t.Fatalf("bandFor(%d) = %d, want %d", dscp, got, want)
		}
	}

	def, err := NewPrio(queue.Config{Raw: map[string]string{"rate": "8kbit"}})
	if err != nil {
		t.Fatalf("NewPrio defaults: %v", err)
	}
	if def.limit != queue.DefaultLimit || len(def.bands) != DefaultPrioBands || def.defaultBand != DefaultPrioBands-1 || def.ecnThreshold != 0 {
		t.Fatalf("prio defaults = limit %d bands %d default %d ecn %d", def.limit, len(def.bands), def.defaultBand, def.ecnThreshold)
	}
	if got := def.bandFor(46); got != DefaultPrioBands-1 {
		t.Fatalf("default mapping of DSCP 46 = %d, want %d", got, DefaultPrioBands-1)
	}

	custom, err := NewPrio(queue.Config{Raw: map[string]string{
		"rate":         "1000",
		"bands":        "8",
		"dscp":         "63=0,0=7",
		"default_band": "5",
	}})
	if err != nil {
		t.Fatalf("NewPrio custom: %v", err)
	}
	if len(custom.bands) != MaxPrioBands || custom.bandFor(0) != 7 || custom.bandFor(63) != 0 ||
		custom.bandFor(1) != 5 || custom.bandFor(46) != 5 {
		t.Fatalf("custom prio bands = %d, dscp map 0=%d 63=%d 1=%d 46=%d",
			len(custom.bands), custom.bandFor(0), custom.bandFor(63), custom.bandFor(1), custom.bandFor(46))
	}

	cases := []struct {
		name string
		cfg  queue.Config
	}{
		{"negative limit", queue.Config{Limit: -1, Raw: map[string]string{"rate": "1000"}}},
		{"missing rate", queue.Config{Raw: map[string]string{}}},
		{"bad rate", queue.Config{Raw: map[string]string{"rate": "fast"}}},
		{"bad burst", queue.Config{Raw: map[string]string{"rate": "1000", "burst": "0"}}},
		{"bands zero", queue.Config{Raw: map[string]string{"rate": "1000", "bands": "0"}}},
		{"bands too high", queue.Config{Raw: map[string]string{"rate": "1000", "bands": "9"}}},
		{"bands non-int", queue.Config{Raw: map[string]string{"rate": "1000", "bands": "x"}}},
		{"default_band negative", queue.Config{Raw: map[string]string{"rate": "1000", "default_band": "-1"}}},
		{"default_band too high", queue.Config{Raw: map[string]string{"rate": "1000", "bands": "2", "default_band": "2"}}},
		{"default_band non-int", queue.Config{Raw: map[string]string{"rate": "1000", "default_band": "low"}}},
		{"dscp empty", queue.Config{Raw: map[string]string{"rate": "1000", "dscp": "  "}}},
		{"dscp empty entry", queue.Config{Raw: map[string]string{"rate": "1000", "dscp": ",46=0"}}},
		{"dscp trailing comma", queue.Config{Raw: map[string]string{"rate": "1000", "dscp": "46=0,"}}},
		{"dscp missing equals", queue.Config{Raw: map[string]string{"rate": "1000", "dscp": "46"}}},
		{"dscp negative", queue.Config{Raw: map[string]string{"rate": "1000", "dscp": "-1=0"}}},
		{"dscp too high", queue.Config{Raw: map[string]string{"rate": "1000", "dscp": "64=0"}}},
		{"dscp non-int", queue.Config{Raw: map[string]string{"rate": "1000", "dscp": "ef=0"}}},
		{"dscp band negative", queue.Config{Raw: map[string]string{"rate": "1000", "dscp": "46=-1"}}},
		{"dscp band too high", queue.Config{Raw: map[string]string{"rate": "1000", "bands": "2", "dscp": "46=2"}}},
		{"dscp band non-int", queue.Config{Raw: map[string]string{"rate": "1000", "dscp": "46=high"}}},
		{"dscp duplicate", queue.Config{Raw: map[string]string{"rate": "1000", "dscp": "46=0,46=1"}}},
		{"ecn threshold negative", queue.Config{Raw: map[string]string{"rate": "1000", "ecn_threshold": "-1"}}},
		{"ecn threshold above limit", queue.Config{Limit: 4, Raw: map[string]string{"rate": "1000", "ecn_threshold": "5"}}},
		{"ecn threshold non-int", queue.Config{Raw: map[string]string{"rate": "1000", "ecn_threshold": "high"}}},
		{"unknown key", queue.Config{Raw: map[string]string{"rate": "1000", "delay": "1ms"}}},
		{"empty key", queue.Config{Raw: map[string]string{"": "x", "rate": "1000"}}},
		{"duplicate normalized key", queue.Config{Raw: map[string]string{"Rate": "1000", "rate": "2000"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := NewPrio(tc.cfg); !errors.Is(err, queue.ErrInvalidConfig) {
				t.Fatalf("NewPrio = %v, want ErrInvalidConfig", err)
			}
		})
	}
}

func TestPrioStrictPriorityAndBatch(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := NewPrio(queue.Config{
		Limit: 16,
		Pool:  pool,
		Raw: map[string]string{
			"rate":  "100gbit",
			"burst": "1mb",
			"bands": "3",
			"dscp":  "46=0,34=1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	low1 := newPrioPacket(t, pool, 4, 0, "low1")
	mid1 := newPrioPacket(t, pool, 4, 34, "mid1")
	high1 := newPrioPacket(t, pool, 4, 46, "high")
	low2 := newPrioPacket(t, pool, 4, 10, "low2")
	high2 := newPrioPacket(t, pool, 4, 46, "hig2")
	mid2 := newPrioPacket(t, pool, 4, 34, "mid2")
	for _, p := range []*pkt.Buffer{low1, mid1, high1, low2, high2, mid2} {
		if got := q.Enqueue(p, 0); got != queue.ResultQueued {
			t.Fatalf("Enqueue %q = %v", p.Bytes(), got)
		}
	}

	// Band 0 packets come first in FIFO order, then band 1, then default band 2.
	dst := make([]*pkt.Buffer, 2)
	if n := q.DequeueBatch(dst, 5, 0); n != 2 || dst[0] != high1 || dst[1] != high2 {
		t.Fatalf("DequeueBatch cap=2 = %d [%v %v], want 2 [high high2]", n, dst[0], dst[1])
	}
	rest := make([]*pkt.Buffer, 4)
	n := q.DequeueBatch(rest, 10, 0)
	if n != 4 {
		t.Fatalf("DequeueBatch remaining = %d, want 4", n)
	}
	got := append([]*pkt.Buffer{dst[0], dst[1]}, rest[:n]...)
	want := []*pkt.Buffer{high1, high2, mid1, mid2, low1, low2}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("dequeue order[%d] = %q, want %q", i, got[i].Bytes(), want[i].Bytes())
		}
	}
	if out := q.Dequeue(0); out != nil {
		t.Fatalf("Dequeue after drain = %v, want nil", out)
	}
	if deadline, ok := q.NextDeadline(0); ok || deadline != 0 {
		t.Fatalf("empty NextDeadline = (%d, %v), want (0, false)", deadline, ok)
	}
	st := q.Stats()
	if st.Packets != 6 || st.Bytes != 24 || st.Drops != 0 || st.BacklogPackets != 0 || st.BacklogBytes != 0 {
		t.Fatalf("prio stats = %+v", st)
	}
	for _, p := range want {
		pool.Put(p)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}

func TestPrioSharedBucketDeadline(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := NewPrio(queue.Config{
		Limit: 8,
		Pool:  pool,
		Raw: map[string]string{
			"rate":         "800",
			"burst":        "30",
			"bands":        "2",
			"dscp":         "46=0",
			"default_band": "1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()

	high := newPrioPacket(t, pool, 29, 46, "high")
	low := newPrioPacket(t, pool, 29, 0, "low")
	if got := q.Enqueue(low, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue low = %v", got)
	}
	if got := q.Enqueue(high, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue high = %v", got)
	}
	if got := q.Dequeue(0); got != high {
		t.Fatalf("Dequeue(0) = %v, want high-priority packet", got)
	}
	if got := q.Dequeue(0); got != nil {
		t.Fatalf("Dequeue(0) second = %v, want nil while shared bucket refills", got)
	}
	deadline, ok := q.NextDeadline(0)
	if !ok || deadline != 280_000_000 {
		t.Fatalf("NextDeadline(0) = (%d, %v), want (280000000, true)", deadline, ok)
	}
	if got := q.Dequeue(279_999_999); got != nil {
		t.Fatalf("Dequeue before deadline = %v, want nil", got)
	}
	if got := q.Dequeue(280_000_000); got != low {
		t.Fatalf("Dequeue at deadline = %v, want low packet", got)
	}
	pool.Put(high)
	pool.Put(low)
	st := q.Stats()
	if st.Packets != 2 || st.Bytes != 58 || st.Drops != 0 || st.BacklogPackets != 0 {
		t.Fatalf("prio rate stats = %+v", st)
	}
}

func TestPrioDropsFullOversizedNilAndClosed(t *testing.T) {
	pool := pkt.NewPool(128)
	q, err := NewPrio(queue.Config{
		Limit: 1,
		Pool:  pool,
		Raw: map[string]string{
			"rate":  "1000",
			"burst": "20",
			"bands": "2",
			"dscp":  "46=0",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	big := newPrioPacket(t, pool, 21, 46, "big")
	if got := q.Enqueue(big, 0); got != queue.ResultDropped {
		t.Fatalf("Enqueue oversized = %v, want ResultDropped", got)
	}
	if got := q.Enqueue(nil, 0); got != queue.ResultDropped {
		t.Fatalf("Enqueue nil = %v, want ResultDropped", got)
	}
	first := newPrioPacket(t, pool, 10, 46, "first")
	second := newPrioPacket(t, pool, 10, 0, "second")
	if got := q.Enqueue(first, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue first = %v", got)
	}
	if got := q.Enqueue(second, 0); got != queue.ResultDropped {
		t.Fatalf("Enqueue full = %v, want ResultDropped", got)
	}
	if got := pool.Outstanding(); got != 1 {
		t.Fatalf("pool outstanding after drops = %d, want 1", got)
	}
	st := q.Stats()
	if st.Packets != 1 || st.Bytes != 10 || st.Drops != 3 || st.BacklogPackets != 1 || st.BacklogBytes != 10 {
		t.Fatalf("prio drop stats = %+v", st)
	}
	for _, reason := range []string{"exceeds_burst", "nil_buffer", "queue_full"} {
		if st.Reason[reason] != 1 {
			t.Fatalf("drop reason %q = %d, want 1 (all: %v)", reason, st.Reason[reason], st.Reason)
		}
	}
	if err := q.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := q.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
	if got := q.Dequeue(0); got != nil {
		t.Fatalf("Dequeue after Close = %v, want nil", got)
	}
	if deadline, ok := q.NextDeadline(0); ok || deadline != 0 {
		t.Fatalf("NextDeadline after Close = (%d, %v), want (0, false)", deadline, ok)
	}
	if n := q.DequeueBatch(make([]*pkt.Buffer, 2), 2, 0); n != 0 {
		t.Fatalf("DequeueBatch after Close = %d, want 0", n)
	}
	late := newPrioPacket(t, pool, 10, 46, "late")
	if got := q.Enqueue(late, 0); got != queue.ResultClosed {
		t.Fatalf("Enqueue after Close = %v, want ResultClosed", got)
	}
	st = q.Stats()
	if st.Packets != 1 || st.Bytes != 10 || st.Drops != 4 || st.Reason["closed"] != 1 {
		t.Fatalf("stats after closed Enqueue = %+v", st)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after late Enqueue = %d, want 0", got)
	}
}

func TestPrioCloseDrainsAllBands(t *testing.T) {
	pool := pkt.NewPool(128)
	q, err := NewPrio(queue.Config{
		Limit: 8,
		Pool:  pool,
		Raw: map[string]string{
			"rate":  "800",
			"burst": "30",
			"bands": "3",
			"dscp":  "46=0,34=1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, dscp := range []uint8{46, 34, 0, 46, 34, 0, 46, 34} {
		b := newPrioPacket(t, pool, 29, dscp, fmt.Sprintf("p%d", i))
		if got := q.Enqueue(b, 0); got != queue.ResultQueued {
			t.Fatalf("Enqueue %d = %v", i, got)
		}
	}
	if got := pool.Outstanding(); got != 8 {
		t.Fatalf("pool outstanding before Close = %d, want 8", got)
	}
	if err := q.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
	st := q.Stats()
	if st.BacklogPackets != 0 || st.BacklogBytes != 0 {
		t.Fatalf("stats after Close = %+v", st)
	}
}

func TestPrioBandCompactionKeepsFIFO(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := NewPrio(queue.Config{
		Limit: 160,
		Pool:  pool,
		Raw: map[string]string{
			"rate":  "100gbit",
			"burst": "1mb",
			"bands": "1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	const total = 140
	want := make([]string, 0, total)
	for i := 0; i < total; i++ {
		payload := fmt.Sprintf("p%03d", i)
		want = append(want, payload)
		b := newPrioPacket(t, pool, len(payload), 0, payload)
		if got := q.Enqueue(b, 0); got != queue.ResultQueued {
			t.Fatalf("Enqueue %d = %v", i, got)
		}
	}
	for i := 0; i < total; i++ {
		b := q.Dequeue(0)
		if b == nil {
			t.Fatalf("Dequeue %d returned nil", i)
		}
		if got := string(b.Bytes()); got != want[i] {
			t.Fatalf("Dequeue %d = %q, want %q", i, got, want[i])
		}
		pool.Put(b)
	}
	if out := q.Dequeue(0); out != nil {
		t.Fatalf("Dequeue after drain = %v, want nil", out)
	}
	st := q.Stats()
	if st.Packets != total || st.BacklogPackets != 0 || st.BacklogBytes != 0 || st.Drops != 0 {
		t.Fatalf("prio compaction stats = %+v", st)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding = %d, want 0", got)
	}
}

func TestPrioRegistry(t *testing.T) {
	if err := RegisterPrio(nil); !errors.Is(err, queue.ErrInvalidFactory) {
		t.Fatalf("RegisterPrio(nil) = %v, want ErrInvalidFactory", err)
	}
	reg := queue.NewRegistry()
	if err := RegisterPrio(reg); err != nil {
		t.Fatalf("RegisterPrio: %v", err)
	}
	if err := RegisterPrio(reg); !errors.Is(err, queue.ErrDuplicateKind) {
		t.Fatalf("second RegisterPrio = %v, want ErrDuplicateKind", err)
	}
	if got := NewPrioFactory().Kind(); got != PrioKind {
		t.Fatalf("NewPrioFactory kind = %q, want %q", got, PrioKind)
	}
	pool := pkt.NewPool(64)
	q, err := reg.New(queue.Config{
		Kind:  "  PRIO ",
		Limit: 4,
		Raw:   map[string]string{"rate": "1mbit", "bands": "2", "dscp": "46=0"},
		Pool:  pool,
	})
	if err != nil {
		t.Fatalf("registry New(prio): %v", err)
	}
	if _, ok := q.(*Prio); !ok {
		t.Fatalf("registry New(prio) = %T, want *Prio", q)
	}
	if _, ok := q.(queue.BatchDequeuer); !ok {
		t.Fatalf("prio queue %T does not implement BatchDequeuer", q)
	}
	_ = q.Close()
	if _, err := reg.New(queue.Config{Kind: PrioKind, Raw: map[string]string{}}); !errors.Is(err, queue.ErrInvalidConfig) {
		t.Fatalf("registry New(prio missing rate) = %v, want ErrInvalidConfig", err)
	}
}

func newIPv4PriorityPacket(t *testing.T, dscp, ecn uint8, payload string) *pkt.Buffer {
	t.Helper()
	b := testutil.BuildIPv4UDP(
		netip.MustParseAddrPort("10.0.0.1:1234"),
		netip.MustParseAddrPort("10.0.0.2:5678"),
		[]byte(payload),
	)
	b.B[1] = dscp<<2 | ecn
	ip.UpdateChecksum(b.B, ip.Info{Version: ip.V4, IHL: 20})
	b.Meta.DSCP = dscp
	b.Meta.ECN = ecn
	return b
}

func newIPv6PriorityPacket(dscp, ecn uint8) *pkt.Buffer {
	tc := dscp<<2 | ecn
	raw := make([]byte, 40)
	raw[0] = 0x60 | tc>>4
	raw[1] = (tc & 0x0f) << 4
	raw[6] = 59 // no next header
	raw[7] = 64
	return &pkt.Buffer{B: raw, Len: len(raw), Meta: pkt.Meta{DSCP: dscp, ECN: ecn}}
}

func assertIPv4ECN(t *testing.T, b *pkt.Buffer, wantDSCP, wantECN uint8) {
	t.Helper()
	info, err := ip.Parse(b.Bytes())
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if !ip.ValidateChecksum(b.Bytes(), info) {
		t.Fatalf("IPv4 checksum invalid after ECN marking: %x", b.Bytes()[:20])
	}
	if info.DSCP != wantDSCP || info.ECN != wantECN {
		t.Fatalf("IP DSCP/ECN = %d/%d, want %d/%d", info.DSCP, info.ECN, wantDSCP, wantECN)
	}
	if b.Meta.DSCP != wantDSCP || b.Meta.ECN != wantECN {
		t.Fatalf("Meta DSCP/ECN = %d/%d, want %d/%d", b.Meta.DSCP, b.Meta.ECN, wantDSCP, wantECN)
	}
}

func TestPrioECNThresholdMarkingIPv4AndIPv6(t *testing.T) {
	q, err := NewPrio(queue.Config{
		Limit: 8,
		Raw: map[string]string{
			"rate":          "100gbit",
			"burst":         "1mb",
			"bands":         "2",
			"dscp":          "46=0",
			"ecn_threshold": "3",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Two lower-priority ECT(0) packets plus one high-priority ECT(0)
	// packet reach the shared threshold of 3. The high-priority head is
	// marked CE when dequeued while the later lower-band packets are below
	// the threshold and stay ECT(0).
	high := newIPv4PriorityPacket(t, 46, 2, "high")
	low1 := newIPv4PriorityPacket(t, 0, 2, "low1")
	low2 := newIPv4PriorityPacket(t, 0, 2, "low2")
	for _, p := range []*pkt.Buffer{low1, low2, high} {
		if got := q.Enqueue(p, 0); got != queue.ResultQueued {
			t.Fatalf("Enqueue %q = %v", p.Bytes(), got)
		}
	}
	if got := q.Dequeue(0); got != high {
		t.Fatalf("Dequeue high = %v, want high packet", got)
	}
	assertIPv4ECN(t, high, 46, 3)
	if st := q.Stats(); st.ECNMarks != 1 {
		t.Fatalf("ECNMarks after high = %d, want 1", st.ECNMarks)
	}
	if got := q.Dequeue(0); got != low1 {
		t.Fatalf("Dequeue low1 = %v, want low1", got)
	}
	assertIPv4ECN(t, low1, 0, 2)
	if got := q.Dequeue(0); got != low2 {
		t.Fatalf("Dequeue low2 = %v, want low2", got)
	}
	assertIPv4ECN(t, low2, 0, 2)
	if st := q.Stats(); st.ECNMarks != 1 || st.BacklogPackets != 0 {
		t.Fatalf("stats after below-threshold drain = %+v", st)
	}
	_ = q.Close()

	// With threshold 1 every dequeue sees congestion: ECT(0) and ECT(1)
	// become CE, while Not-ECT and already-CE packets are untouched.
	q, err = NewPrio(queue.Config{
		Limit: 8,
		Raw: map[string]string{
			"rate":          "100gbit",
			"burst":         "1mb",
			"bands":         "3",
			"dscp":          "46=0,34=1",
			"ecn_threshold": "1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	notECT := newIPv4PriorityPacket(t, 46, 0, "not-ect")
	alreadyCE := newIPv4PriorityPacket(t, 46, 3, "ce")
	ect0 := newIPv4PriorityPacket(t, 46, 2, "ect0")
	ect1 := newIPv4PriorityPacket(t, 34, 1, "ect1")
	for _, p := range []*pkt.Buffer{notECT, alreadyCE, ect0, ect1} {
		if got := q.Enqueue(p, 0); got != queue.ResultQueued {
			t.Fatalf("Enqueue = %v", got)
		}
	}
	for _, tc := range []struct {
		want *pkt.Buffer
		dscp uint8
		ecn  uint8
	}{
		{notECT, 46, 0}, {alreadyCE, 46, 3}, {ect0, 46, 3}, {ect1, 34, 3},
	} {
		got := q.Dequeue(0)
		if got != tc.want {
			t.Fatalf("Dequeue = %v, want %v", got, tc.want)
		}
		assertIPv4ECN(t, got, tc.dscp, tc.ecn)
	}
	if st := q.Stats(); st.ECNMarks != 2 || st.Packets != 4 || st.BacklogPackets != 0 {
		t.Fatalf("stats after mixed ECN drain = %+v", st)
	}
	_ = q.Close()

	// IPv6 keeps its DSCP bits while ECT(1) becomes CE; malformed packets
	// are left untouched and never counted.
	q, err = NewPrio(queue.Config{
		Limit: 4,
		Raw: map[string]string{
			"rate":          "100gbit",
			"burst":         "1mb",
			"bands":         "1",
			"ecn_threshold": "1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	v6 := newIPv6PriorityPacket(46, 1)
	bad := &pkt.Buffer{B: []byte{0x60}, Len: 1, Meta: pkt.Meta{ECN: 2}}
	if got := q.Enqueue(v6, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue IPv6 = %v", got)
	}
	if got := q.Dequeue(0); got != v6 {
		t.Fatalf("Dequeue IPv6 = %v, want v6", got)
	}
	info, err := ip.Parse(v6.Bytes())
	if err != nil {
		t.Fatalf("Parse IPv6: %v", err)
	}
	if info.DSCP != 46 || info.ECN != 3 || v6.Meta.ECN != 3 {
		t.Fatalf("IPv6 after mark = DSCP %d ECN %d meta %d, want 46/3/3", info.DSCP, info.ECN, v6.Meta.ECN)
	}
	if got := q.Enqueue(bad, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue malformed = %v", got)
	}
	if got := q.Dequeue(0); got != bad {
		t.Fatalf("Dequeue malformed = %v, want bad", got)
	}
	if bad.Meta.ECN != 2 {
		t.Fatalf("malformed packet Meta.ECN = %d, want unchanged 2", bad.Meta.ECN)
	}
	if st := q.Stats(); st.ECNMarks != 1 {
		t.Fatalf("ECNMarks after IPv6/malformed = %d, want 1", st.ECNMarks)
	}
	_ = q.Close()
}

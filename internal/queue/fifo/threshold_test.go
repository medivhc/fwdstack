package fifo

import (
	"errors"
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/testutil"
)

func fifoThresholdIPv4(t *testing.T, pool *pkt.Pool, dscp, ecn uint8, payload string) *pkt.Buffer {
	t.Helper()
	raw := testutil.BuildIPv4UDP(
		netip.MustParseAddrPort("10.0.0.1:1234"),
		netip.MustParseAddrPort("10.0.0.2:5678"),
		[]byte(payload),
	)
	raw.B[1] = dscp<<2 | ecn
	ip.UpdateChecksum(raw.B, ip.Info{Version: ip.V4, IHL: 20})
	b := pool.Get()
	if b == nil {
		t.Fatal("pool.Get returned nil")
	}
	copy(b.B, raw.B)
	b.Len = raw.Len
	b.Meta.DSCP = dscp
	b.Meta.ECN = ecn
	return b
}

func fifoThresholdIPv6(dscp, ecn uint8) *pkt.Buffer {
	tc := dscp<<2 | ecn
	raw := make([]byte, 40)
	raw[0] = 0x60 | tc>>4
	raw[1] = (tc & 0x0f) << 4
	raw[6] = 59
	raw[7] = 64
	return &pkt.Buffer{B: raw, Len: len(raw), Meta: pkt.Meta{DSCP: dscp, ECN: ecn}}
}

func assertFIFOECN(t *testing.T, b *pkt.Buffer, wantDSCP, wantECN uint8) {
	t.Helper()
	if b == nil {
		t.Fatal("packet is nil")
	}
	info, err := ip.Parse(b.Bytes())
	if err != nil {
		t.Fatalf("ip.Parse: %v", err)
	}
	if info.DSCP != wantDSCP || info.ECN != wantECN {
		t.Fatalf("DSCP/ECN = %d/%d, want %d/%d", info.DSCP, info.ECN, wantDSCP, wantECN)
	}
	if b.Meta.DSCP != wantDSCP || b.Meta.ECN != wantECN {
		t.Fatalf("Meta DSCP/ECN = %d/%d, want %d/%d", b.Meta.DSCP, b.Meta.ECN, wantDSCP, wantECN)
	}
	if info.Version == ip.V4 && !ip.ValidateChecksum(b.Bytes(), info) {
		t.Fatal("IPv4 checksum invalid after ECN marking")
	}
}

func TestNewFIFOThresholdValidation(t *testing.T) {
	q, err := New(queue.Config{
		Limit: 8,
		Raw:   map[string]string{"ecn_threshold": "2", "drop_threshold": "4"},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if q.ecnThreshold != 2 || q.dropThreshold != 4 {
		t.Fatalf("thresholds = %d/%d, want 2/4", q.ecnThreshold, q.dropThreshold)
	}
	_ = q.Close()

	q, err = New(queue.Config{Limit: 8})
	if err != nil {
		t.Fatalf("New default: %v", err)
	}
	if q.ecnThreshold != 0 || q.dropThreshold != 0 {
		t.Fatalf("default thresholds = %d/%d, want 0/0", q.ecnThreshold, q.dropThreshold)
	}
	_ = q.Close()

	q, err = New(queue.Config{
		Limit: 8,
		Raw:   map[string]string{"ecn_threshold": "8", "drop_threshold": "8"},
	})
	if err != nil {
		t.Fatalf("New at limit: %v", err)
	}
	if q.ecnThreshold != 8 || q.dropThreshold != 8 {
		t.Fatalf("limit thresholds = %d/%d, want 8/8", q.ecnThreshold, q.dropThreshold)
	}
	_ = q.Close()

	for _, tc := range []struct {
		name string
		raw  map[string]string
	}{
		{"ecn negative", map[string]string{"ecn_threshold": "-1"}},
		{"ecn above limit", map[string]string{"ecn_threshold": "9"}},
		{"ecn non-int", map[string]string{"ecn_threshold": "half"}},
		{"ecn empty", map[string]string{"ecn_threshold": "  "}},
		{"drop negative", map[string]string{"drop_threshold": "-1"}},
		{"drop above limit", map[string]string{"drop_threshold": "9"}},
		{"drop non-int", map[string]string{"drop_threshold": "half"}},
		{"drop empty", map[string]string{"drop_threshold": ""}},
		{"unknown key", map[string]string{"rate": "1000"}},
		{"empty key", map[string]string{"": "1"}},
		{"duplicate normalized", map[string]string{"Drop_Threshold": "1", "drop_threshold": "2"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New(queue.Config{Limit: 8, Raw: tc.raw}); !errors.Is(err, queue.ErrInvalidConfig) {
				t.Fatalf("New(%v) = %v, want ErrInvalidConfig", tc.raw, err)
			}
		})
	}

	reg := queue.NewRegistry()
	if err := Register(reg); err != nil {
		t.Fatalf("Register: %v", err)
	}
	d, err := reg.New(queue.Config{
		Kind:  Kind,
		Limit: 8,
		Raw:   map[string]string{"ecn_threshold": "3", "drop_threshold": "5"},
	})
	if err != nil {
		t.Fatalf("registry New: %v", err)
	}
	if got, ok := d.(*FIFO); !ok || got.ecnThreshold != 3 || got.dropThreshold != 5 {
		t.Fatalf("registry New = %T thresholds %d/%d, want *FIFO 3/5", d, got.ecnThreshold, got.dropThreshold)
	}
	_ = d.Close()
	if _, err := reg.New(queue.Config{
		Kind:  Kind,
		Limit: 8,
		Raw:   map[string]string{"drop_threshold": "9"},
	}); !errors.Is(err, queue.ErrInvalidConfig) {
		t.Fatalf("registry New(drop_threshold=9) = %v, want ErrInvalidConfig", err)
	}
}

func TestFIFOECNThresholdMarkingIPv4AndIPv6(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := New(queue.Config{
		Limit: 8,
		Pool:  pool,
		Raw:   map[string]string{"ecn_threshold": "3"},
	})
	if err != nil {
		t.Fatal(err)
	}
	a := fifoThresholdIPv4(t, pool, 10, 2, "a")
	b := fifoThresholdIPv4(t, pool, 10, 2, "b")
	c := fifoThresholdIPv4(t, pool, 46, 1, "c")
	for _, p := range []*pkt.Buffer{a, b, c} {
		if got := q.Enqueue(p, 0); got != queue.ResultQueued {
			t.Fatalf("Enqueue = %v, want ResultQueued", got)
		}
	}
	// count == 3: the head is marked CE with DSCP preserved.
	outA := q.Dequeue(0)
	assertFIFOECN(t, outA, 10, 3)
	// count == 2 and 1: below threshold, both stay ECT(0).
	outB := q.Dequeue(0)
	assertFIFOECN(t, outB, 10, 2)
	outC := q.Dequeue(0)
	assertFIFOECN(t, outC, 46, 1)
	pool.Put(outA)
	pool.Put(outB)
	pool.Put(outC)
	if st := q.Stats(); st.ECNMarks != 1 || st.Packets != 3 || st.Drops != 0 || st.BacklogPackets != 0 {
		t.Fatalf("stats = %+v, want 3 packets/1 ECN mark/0 drop", st)
	}
	_ = q.Close()
	if pool.Outstanding() != 0 {
		t.Fatalf("pool outstanding = %d, want 0", pool.Outstanding())
	}

	// Threshold 1 marks ECT(0) and ECT(1) packets, keeps Not-ECT and
	// already-CE unchanged, and rewrites IPv6 traffic-class ECN bits.
	q2, err := New(queue.Config{
		Limit: 8,
		Raw:   map[string]string{"ecn_threshold": "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	markCases := []struct {
		name        string
		p           *pkt.Buffer
		wantDSCP    uint8
		wantECN     uint8
		wantCheckV6 bool
	}{
		{"IPv4 ECT(0)", fifoThresholdIPv4(t, pkt.NewPool(64), 46, 2, "x"), 46, 3, false},
		{"IPv4 ECT(1)", fifoThresholdIPv4(t, pkt.NewPool(64), 34, 1, "y"), 34, 3, false},
		{"IPv4 Not-ECT", fifoThresholdIPv4(t, pkt.NewPool(64), 0, 0, "z"), 0, 0, false},
		{"IPv4 already CE", fifoThresholdIPv4(t, pkt.NewPool(64), 46, 3, "c"), 46, 3, false},
		{"IPv6 ECT(1)", fifoThresholdIPv6(46, 1), 46, 3, true},
	}
	for _, tc := range markCases {
		t.Run(tc.name, func(t *testing.T) {
			if got := q2.Enqueue(tc.p, 0); got != queue.ResultQueued {
				t.Fatalf("Enqueue = %v", got)
			}
			out := q2.Dequeue(0)
			if tc.wantCheckV6 {
				info, err := ip.Parse(out.Bytes())
				if err != nil {
					t.Fatalf("ip.Parse: %v", err)
				}
				if info.DSCP != tc.wantDSCP || info.ECN != tc.wantECN {
					t.Fatalf("IPv6 DSCP/ECN = %d/%d, want %d/%d", info.DSCP, info.ECN, tc.wantDSCP, tc.wantECN)
				}
				if out.B[1]&0x30 != 0x30 {
					t.Fatalf("IPv6 traffic class ECN bits = %#x, want CE", out.B[1]&0x30)
				}
				if out.Meta.ECN != tc.wantECN {
					t.Fatalf("Meta.ECN = %d, want %d", out.Meta.ECN, tc.wantECN)
				}
			} else {
				assertFIFOECN(t, out, tc.wantDSCP, tc.wantECN)
			}
		})
	}
	if st := q2.Stats(); st.ECNMarks != 3 {
		t.Fatalf("threshold-1 ECNMarks = %d, want 3", st.ECNMarks)
	}
	_ = q2.Close()

	// Default threshold 0 never marks.
	q3, err := New(queue.Config{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	p := fifoThresholdIPv4(t, pkt.NewPool(64), 46, 2, "off")
	if q3.Enqueue(p, 0) != queue.ResultQueued {
		t.Fatal("enqueue failed")
	}
	out := q3.Dequeue(0)
	assertFIFOECN(t, out, 46, 2)
	if st := q3.Stats(); st.ECNMarks != 0 {
		t.Fatalf("disabled ECNMarks = %d, want 0", st.ECNMarks)
	}
	_ = q3.Close()
}

func TestFIFOAQMDropThresholdEarlyDropAndHardLimit(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := New(queue.Config{
		Limit: 4,
		Pool:  pool,
		Raw:   map[string]string{"drop_threshold": "2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, payload := range []string{"a", "b"} {
		if got := q.Enqueue(newTestPacket(t, pool, payload), int64(i)); got != queue.ResultQueued {
			t.Fatalf("Enqueue %q = %v, want ResultQueued", payload, got)
		}
	}
	c := newTestPacket(t, pool, "c")
	if got := q.Enqueue(c, 2); got != queue.ResultAQMDropped {
		t.Fatalf("Enqueue over AQM threshold = %v, want ResultAQMDropped", got)
	}
	st := q.Stats()
	if st.Packets != 2 || st.Bytes != 2 || st.Drops != 1 ||
		st.BacklogPackets != 2 || st.BacklogBytes != 2 ||
		st.Reason["aqm_drop"] != 1 || len(st.Reason) != 1 {
		t.Fatalf("AQM stats = %+v, want 2 packets/1 aqm_drop/2 backlog", st)
	}
	if pool.Outstanding() != 2 {
		t.Fatalf("pool outstanding after AQM drop = %d, want 2", pool.Outstanding())
	}
	a := q.Dequeue(0)
	b := q.Dequeue(0)
	if a == nil || b == nil || string(a.Bytes()) != "a" || string(b.Bytes()) != "b" {
		t.Fatal("FIFO order changed after AQM drop")
	}
	pool.Put(a)
	pool.Put(b)
	if got := q.Dequeue(0); got != nil {
		t.Fatalf("Dequeue after drain = %v, want nil", got)
	}
	_ = q.Close()
	if pool.Outstanding() != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", pool.Outstanding())
	}

	// threshold == limit keeps the hard queue_full drop and reason.
	q2, err := New(queue.Config{
		Limit: 2,
		Raw:   map[string]string{"drop_threshold": "2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []*pkt.Buffer{{B: []byte{'a'}, Len: 1}, {B: []byte{'b'}, Len: 1}} {
		if got := q2.Enqueue(p, 0); got != queue.ResultQueued {
			t.Fatalf("Enqueue = %v", got)
		}
	}
	if got := q2.Enqueue(&pkt.Buffer{B: []byte{'c'}, Len: 1}, 0); got != queue.ResultDropped {
		t.Fatalf("Enqueue full at threshold==limit = %v, want ResultDropped", got)
	}
	if st := q2.Stats(); st.Reason["queue_full"] != 1 || st.Reason["aqm_drop"] != 0 {
		t.Fatalf("threshold==limit stats = %+v, want queue_full only", st)
	}
	_ = q2.Close()

	// threshold 0 retains the legacy behavior: packets queue up to limit.
	q3, err := New(queue.Config{Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if got := q3.Enqueue(&pkt.Buffer{B: []byte{byte('a' + i)}, Len: 1}, int64(i)); got != queue.ResultQueued {
			t.Fatalf("Enqueue %d = %v", i, got)
		}
	}
	if got := q3.Enqueue(&pkt.Buffer{B: []byte{'c'}, Len: 1}, 2); got != queue.ResultDropped {
		t.Fatalf("Enqueue full disabled AQM = %v, want ResultDropped", got)
	}
	if st := q3.Stats(); st.Reason["queue_full"] != 1 || st.Reason["aqm_drop"] != 0 {
		t.Fatalf("disabled AQM stats = %+v, want queue_full only", st)
	}
	_ = q3.Close()
}

func TestFIFOECNAndAQMInterplay(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := New(queue.Config{
		Limit: 4,
		Pool:  pool,
		Raw:   map[string]string{"ecn_threshold": "2", "drop_threshold": "2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	a := fifoThresholdIPv4(t, pool, 46, 2, "a")
	b := fifoThresholdIPv4(t, pool, 46, 1, "b")
	if q.Enqueue(a, 0) != queue.ResultQueued || q.Enqueue(b, 0) != queue.ResultQueued {
		t.Fatal("initial enqueues failed")
	}
	c := fifoThresholdIPv4(t, pool, 46, 2, "c")
	if got := q.Enqueue(c, 0); got != queue.ResultAQMDropped {
		t.Fatalf("Enqueue over AQM threshold = %v, want ResultAQMDropped", got)
	}
	// The dropped packet is recycled without being marked; the two queued
	// packets are marked on dequeue at count 2 and count 1 respectively.
	outA := q.Dequeue(0)
	assertFIFOECN(t, outA, 46, 3)
	outB := q.Dequeue(0)
	assertFIFOECN(t, outB, 46, 1)
	st := q.Stats()
	if st.Packets != 2 || st.Drops != 1 || st.ECNMarks != 1 ||
		st.Reason["aqm_drop"] != 1 || st.BacklogPackets != 0 {
		t.Fatalf("AQM/ECN stats = %+v, want 2 packets/1 drop/1 mark/aqm_drop=1", st)
	}
	pool.Put(outA)
	pool.Put(outB)
	_ = q.Close()
	if pool.Outstanding() != 0 {
		t.Fatalf("pool outstanding = %d, want 0", pool.Outstanding())
	}
}

func TestFIFOCloseDrainsWithoutECNMarking(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := New(queue.Config{
		Limit: 4,
		Pool:  pool,
		Raw:   map[string]string{"ecn_threshold": "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	p := fifoThresholdIPv4(t, pool, 46, 2, "close")
	if got := q.Enqueue(p, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue = %v, want ResultQueued", got)
	}
	if err := q.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Close discards the queued packet without routing it through the
	// dequeue marking path, so no mark is counted before the release resets
	// the buffer.
	st := q.Stats()
	if st.ECNMarks != 0 || st.BacklogPackets != 0 || st.BacklogBytes != 0 || st.Packets != 1 {
		t.Fatalf("stats after Close = %+v, want 1 packet/0 marks/0 backlog", st)
	}
	if pool.Outstanding() != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", pool.Outstanding())
	}
}

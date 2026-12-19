package shaper

import (
	"errors"
	"testing"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
)

func TestNewShaperECNThresholdValidation(t *testing.T) {
	q, err := New(queue.Config{
		Limit: 8,
		Raw:   map[string]string{"rate": "1000", "ecn_threshold": "4"},
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if q.ecnThreshold != 4 {
		t.Fatalf("ecnThreshold = %d, want 4", q.ecnThreshold)
	}
	_ = q.Close()

	q, err = New(queue.Config{
		Limit: 8,
		Raw:   map[string]string{"rate": "1000"},
	})
	if err != nil {
		t.Fatalf("New default: %v", err)
	}
	if q.ecnThreshold != 0 {
		t.Fatalf("default ecnThreshold = %d, want 0", q.ecnThreshold)
	}
	_ = q.Close()

	q, err = New(queue.Config{
		Limit: 8,
		Raw:   map[string]string{"rate": "1000", "ecn_threshold": "8"},
	})
	if err != nil {
		t.Fatalf("New threshold at limit: %v", err)
	}
	if q.ecnThreshold != 8 {
		t.Fatalf("ecnThreshold at limit = %d, want 8", q.ecnThreshold)
	}
	_ = q.Close()

	for _, tc := range []struct {
		name string
		raw  string
	}{
		{"negative", "-1"},
		{"above limit", "9"},
		{"non-integer", "half"},
		{"empty", "  "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := New(queue.Config{
				Limit: 8,
				Raw:   map[string]string{"rate": "1000", "ecn_threshold": tc.raw},
			})
			if !errors.Is(err, queue.ErrInvalidConfig) {
				t.Fatalf("New(ecn_threshold=%q) = %v, want ErrInvalidConfig", tc.raw, err)
			}
		})
	}

	reg := queue.NewRegistry()
	if err := Register(reg); err != nil {
		t.Fatalf("Register: %v", err)
	}
	discipline, err := reg.New(queue.Config{
		Kind:  Kind,
		Limit: 8,
		Raw:   map[string]string{"rate": "1000", "ecn_threshold": "2"},
	})
	if err != nil {
		t.Fatalf("registry New: %v", err)
	}
	if got, ok := discipline.(*Shaper); !ok || got.ecnThreshold != 2 {
		t.Fatalf("registry New = %T threshold %d, want *Shaper threshold 2", discipline, got.ecnThreshold)
	}
	_ = discipline.Close()
	if _, err := reg.New(queue.Config{
		Kind:  Kind,
		Limit: 8,
		Raw:   map[string]string{"rate": "1000", "ecn_threshold": "9"},
	}); !errors.Is(err, queue.ErrInvalidConfig) {
		t.Fatalf("registry New(ecn_threshold=9) = %v, want ErrInvalidConfig", err)
	}
}

func TestShaperECNThresholdMarkingIPv4AndIPv6(t *testing.T) {
	q, err := New(queue.Config{
		Limit: 8,
		Raw: map[string]string{
			"rate":          "100gbit",
			"burst":         "1mb",
			"ecn_threshold": "3",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Three queued packets reach the threshold of 3. The FIFO head is
	// dequeued while count == 3 and marked CE; the remaining two packets
	// fall below the threshold and keep their original ECN bits.
	a := newIPv4ECNPacket(t, 10, 2, "a")
	b := newIPv4ECNPacket(t, 10, 2, "b")
	c := newIPv4ECNPacket(t, 46, 1, "c")
	for _, p := range []*pkt.Buffer{a, b, c} {
		if got := q.Enqueue(p, 0); got != queue.ResultQueued {
			t.Fatalf("Enqueue = %v, want ResultQueued", got)
		}
	}
	for _, tc := range []struct {
		want *pkt.Buffer
		dscp uint8
		ecn  uint8
	}{
		{a, 10, 3}, {b, 10, 2}, {c, 46, 1},
	} {
		if got := q.Dequeue(0); got != tc.want {
			t.Fatalf("Dequeue = %v, want %v", got, tc.want)
		}
		assertIPv4ECN(t, tc.want, tc.dscp, tc.ecn)
	}
	if st := q.Stats(); st.ECNMarks != 1 || st.Packets != 3 || st.BacklogPackets != 0 {
		t.Fatalf("shaper threshold ECN stats = %+v, want 3 packets, 1 mark", st)
	}
	_ = q.Close()

	// Disabled threshold 0 leaves ECN bits and ECNMarks untouched.
	q, err = New(queue.Config{
		Limit: 4,
		Raw:   map[string]string{"rate": "100gbit", "burst": "1mb", "ecn_threshold": "0"},
	})
	if err != nil {
		t.Fatal(err)
	}
	plain := newIPv4ECNPacket(t, 46, 2, "plain")
	if q.Enqueue(plain, 0) != queue.ResultQueued {
		t.Fatal("Enqueue plain failed")
	}
	if got := q.Dequeue(0); got != plain {
		t.Fatalf("Dequeue plain = %v, want plain", got)
	}
	assertIPv4ECN(t, plain, 46, 2)
	if st := q.Stats(); st.ECNMarks != 0 {
		t.Fatalf("disabled ECN marks = %d, want 0", st.ECNMarks)
	}
	_ = q.Close()

	// Threshold 1 sees congestion on every dequeue: ECT(0) and ECT(1)
	// become CE while Not-ECT and already-CE packets are untouched.
	q, err = New(queue.Config{
		Limit: 8,
		Raw:   map[string]string{"rate": "100gbit", "burst": "1mb", "ecn_threshold": "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	notECT := newIPv4ECNPacket(t, 46, 0, "not-ect")
	alreadyCE := newIPv4ECNPacket(t, 46, 3, "ce")
	ect0 := newIPv4ECNPacket(t, 46, 2, "ect0")
	ect1 := newIPv4ECNPacket(t, 34, 1, "ect1")
	for _, p := range []*pkt.Buffer{notECT, alreadyCE, ect0, ect1} {
		if got := q.Enqueue(p, 0); got != queue.ResultQueued {
			t.Fatalf("Enqueue = %v, want ResultQueued", got)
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
		t.Fatalf("stats after mixed ECN drain = %+v, want 4 packets, 2 marks", st)
	}
	_ = q.Close()

	// IPv6 keeps its DSCP bits while ECT(1) becomes CE; malformed packets
	// are left untouched and never counted.
	q, err = New(queue.Config{
		Limit: 4,
		Raw:   map[string]string{"rate": "100gbit", "burst": "1mb", "ecn_threshold": "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	v6 := newIPv6ECNPacket(46, 1)
	bad := &pkt.Buffer{B: []byte{0x60}, Len: 1, Meta: pkt.Meta{ECN: 2}}
	if got := q.Enqueue(v6, 0); got != queue.ResultQueued {
		t.Fatalf("Enqueue IPv6 = %v, want ResultQueued", got)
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
		t.Fatalf("Enqueue malformed = %v, want ResultQueued", got)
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

func TestShaperECNThresholdBlockedAndDeadline(t *testing.T) {
	q, err := New(queue.Config{
		Limit: 8,
		Raw: map[string]string{
			"rate":          "800",
			"burst":         "30",
			"ecn_threshold": "1",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	// IPv4/UDP header plus one payload byte is 29 bytes. The 30-byte bucket
	// sends the first packet immediately and leaves 1 byte; the second needs
	// 28 bytes = 224 bits, which at 800 bits/s takes 280 ms.
	notECT := newIPv4ECNPacket(t, 46, 0, "x")
	ect0 := newIPv4ECNPacket(t, 46, 2, "y")
	if notECT.Len != 29 || ect0.Len != 29 {
		t.Fatalf("packet lengths = %d/%d, want 29/29", notECT.Len, ect0.Len)
	}
	if q.Enqueue(notECT, 0) != queue.ResultQueued || q.Enqueue(ect0, 0) != queue.ResultQueued {
		t.Fatal("Enqueue paced packets failed")
	}
	if got := q.Dequeue(0); got != notECT {
		t.Fatalf("Dequeue(0) = %v, want not-ECT packet", got)
	}
	assertIPv4ECN(t, notECT, 46, 0)
	if got := q.Dequeue(0); got != nil {
		t.Fatalf("blocked Dequeue(0) = %v, want nil", got)
	}
	if st := q.Stats(); st.ECNMarks != 0 {
		t.Fatalf("ECNMarks while blocked = %d, want 0", st.ECNMarks)
	}
	info, err := ip.Parse(ect0.Bytes())
	if err != nil || info.ECN != 2 || ect0.Meta.ECN != 2 {
		t.Fatalf("blocked packet changed before dequeue: info=%+v meta=%d err=%v", info, ect0.Meta.ECN, err)
	}
	if deadline, ok := q.NextDeadline(0); !ok || deadline != 280_000_000 {
		t.Fatalf("NextDeadline(0) = (%d, %v), want (280000000, true)", deadline, ok)
	}
	if got := q.Dequeue(279_999_999); got != nil {
		t.Fatalf("Dequeue 1ns before deadline = %v, want nil", got)
	}
	if got := q.Dequeue(280_000_000); got != ect0 {
		t.Fatalf("Dequeue at deadline = %v, want ECT(0) packet", got)
	}
	assertIPv4ECN(t, ect0, 46, 3)
	if st := q.Stats(); st.ECNMarks != 1 || st.Packets != 2 || st.BacklogPackets != 0 {
		t.Fatalf("shaper blocked-then-marked stats = %+v, want 2 packets, 1 mark", st)
	}
	_ = q.Close()
}

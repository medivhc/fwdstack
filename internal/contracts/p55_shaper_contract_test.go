package contracts_test

import (
	"context"
	"encoding/binary"
	"net/netip"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/forward"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/fifo"
	"github.com/medivhc/fwdstack/internal/queue/shaper"
	"github.com/medivhc/fwdstack/internal/stats"
)

// p55DeadlineQueue observes NextDeadline calls so the virtual-clock contract
// test can wait until the egress owner has armed the shaper timer before
// advancing time.
type p55DeadlineQueue struct {
	queue.Discipline
	armed   chan struct{}
	results chan queue.Result
}

func (q *p55DeadlineQueue) NextDeadline(now int64) (int64, bool) {
	deadline, ok := q.Discipline.NextDeadline(now)
	if ok {
		select {
		case q.armed <- struct{}{}:
		default:
		}
	}
	return deadline, ok
}

func (q *p55DeadlineQueue) Enqueue(b *pkt.Buffer, now int64) queue.Result {
	res := q.Discipline.Enqueue(b, now)
	select {
	case q.results <- res:
	default:
	}
	return res
}

func (q *p55DeadlineQueue) waitResult(t *testing.T, want queue.Result) {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case got := <-q.results:
			if got == want {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for queue result %v", want)
		}
	}
}

func p55PooledUDP(t *testing.T, pool *pkt.Pool, src, dst netip.AddrPort, payload []byte) *pkt.Buffer {
	t.Helper()
	l4 := make([]byte, 8+len(payload))
	binary.BigEndian.PutUint16(l4[0:2], src.Port())
	binary.BigEndian.PutUint16(l4[2:4], dst.Port())
	binary.BigEndian.PutUint16(l4[4:6], uint16(len(l4)))
	copy(l4[8:], payload)
	sum := ip.L4Checksum(src.Addr(), dst.Addr(), protoUDP, l4)
	if sum == 0 {
		sum = 0xffff
	}
	binary.BigEndian.PutUint16(l4[6:8], sum)
	raw := buildIPv4Packet(src.Addr(), dst.Addr(), protoUDP, l4).Bytes()
	buf := pool.Get()
	if buf == nil {
		t.Fatal("pkt.Pool.Get returned nil")
	}
	copy(buf.B, raw)
	buf.Len = len(raw)
	return buf
}

func p55WaitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// TestContractShaperForwardRunDeadlineDropsAndClose fixes the config ->
// queue factory -> forward.Engine.Run egress-owner boundary for the token
// bucket shaper: the first packet passes immediately, the second stays queued
// until the virtual-clock timer expires at the exact NextDeadline, a packet
// larger than the bucket is dropped by the shaper with the exceeds_burst reason
// aggregated into the stats snapshot, and shutdown releases every pooled
// buffer including a blocked one.
func TestContractShaperForwardRunDeadlineDropsAndClose(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
    mtu: 1500
    addrs: [10.0.0.1/24]
    forward: true
  - name: tun1
    mtu: 1500
    addrs: [10.0.1.1/24]
    forward: true
routes:
  - dst: 10.0.0.0/24
    iface: tun0
  - dst: 10.0.1.0/24
    iface: tun1
queues:
  - iface: 1
    kind: shaper
    limit: 8
    raw:
      rate: "800"
      burst: "35b"
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != shaper.Kind {
		t.Fatalf("parsed queues = %+v", cfg.Queues)
	}
	clk := clock.NewVirtualClock(1_000)
	pool := pkt.NewPool(65535)
	collector := stats.NewCollector()

	reg := queue.NewRegistry()
	if err := fifo.Register(reg); err != nil {
		t.Fatalf("fifo.Register: %v", err)
	}
	if err := shaper.Register(reg); err != nil {
		t.Fatalf("shaper.Register: %v", err)
	}
	qc := cfg.Queues[0]
	shaped, err := reg.New(queue.Config{Kind: qc.Kind, Limit: qc.Limit, Raw: qc.Raw, Pool: pool})
	if err != nil {
		t.Fatalf("registry New(shaper): %v", err)
	}
	q := &p55DeadlineQueue{
		Discipline: shaped,
		armed:      make(chan struct{}, 8),
		results:    make(chan queue.Result, 16),
	}

	eng, err := forward.New(cfg, forward.Dependencies{
		Clock:  clk,
		Pool:   pool,
		Routes: routes,
		Queues: reg,
		Stats:  collector,
	})
	if err != nil {
		t.Fatalf("forward.New: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close(context.Background()) })

	dev0 := &contractDevice{name: "tun0"}
	dev1 := &contractDevice{name: "tun1"}
	if err := eng.AddInterface(forward.Interface{
		ID: 0, Name: "tun0", Device: dev0, MTU: 1500,
		Addrs:   []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")},
		Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun0: %v", err)
	}
	if err := eng.AddInterface(forward.Interface{
		ID: 1, Name: "tun1", Device: dev1, MTU: 1500,
		Addrs:   []netip.Prefix{netip.MustParsePrefix("10.0.1.1/24")},
		Queue:   q,
		Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun1: %v", err)
	}

	// 31-byte packets: 20 IPv4 + 8 UDP + 3 payload. The 35-byte bucket sends
	// the first immediately and leaves 4 bytes; the second needs 27 bytes =
	// 216 bits, which at 800 bits/s takes 270 ms.
	raw1 := []byte("abc")
	raw2 := []byte("def")
	if v := eng.Ingest(0, p55PooledUDP(t, pool,
		netip.MustParseAddrPort("10.0.0.2:40000"),
		netip.MustParseAddrPort("10.0.1.2:5353"), raw1), 1_000); v != forward.VerdictForward {
		t.Fatalf("first Ingest verdict = %v, want VerdictForward", v)
	}
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes after first Ingest = %d, want 1", got)
	}
	if v := eng.Ingest(0, p55PooledUDP(t, pool,
		netip.MustParseAddrPort("10.0.0.2:40001"),
		netip.MustParseAddrPort("10.0.1.2:5354"), raw2), 1_000); v != forward.VerdictForward {
		t.Fatalf("second Ingest verdict = %v, want VerdictForward", v)
	}
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes before Run = %d, want 1", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- eng.Run(ctx) }()

	select {
	case <-q.armed:
	case <-time.After(2 * time.Second):
		t.Fatal("egress loop did not arm a shaper deadline")
	}
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes after timer armed = %d, want 1", got)
	}
	clk.Advance(269_999_999 * time.Nanosecond)
	time.Sleep(5 * time.Millisecond)
	if got := len(dev1.written()); got != 1 {
		t.Fatalf("writes 1ns before deadline = %d, want 1", got)
	}
	clk.Advance(time.Nanosecond)
	p55WaitFor(t, "second shaped packet write", func() bool { return len(dev1.written()) == 2 })

	writes := dev1.written()
	for i, want := range []struct {
		port    uint16
		payload string
	}{{5353, "abc"}, {5354, "def"}} {
		info, err := ip.Parse(writes[i])
		if err != nil {
			t.Fatalf("parse write[%d]: %v", i, err)
		}
		if info.Version != ip.V4 || info.Proto != protoUDP || info.TTL != 63 ||
			info.Dst.String() != "10.0.1.2" {
			t.Fatalf("write[%d] header = %+v", i, info)
		}
		l4 := writes[i][info.L4Off : info.L4Off+info.L4Len]
		if binary.BigEndian.Uint16(l4[2:4]) != want.port ||
			ip.L4Checksum(info.Src, info.Dst, protoUDP, l4) != 0 ||
			string(l4[8:]) != want.payload {
			t.Fatalf("write[%d] udp = port %d payload %q", i,
				binary.BigEndian.Uint16(l4[2:4]), l4[8:])
		}
	}
	if !ip.ValidateChecksum(writes[0], mustIPInfo(t, writes[0])) ||
		!ip.ValidateChecksum(writes[1], mustIPInfo(t, writes[1])) {
		t.Fatal("forwarded IPv4 checksum invalid")
	}

	// A 36-byte packet exceeds the 35-byte bucket and is consumed by the
	// shaper with the exceeds_burst reason visible in the stats snapshot.
	if v := eng.Ingest(0, p55PooledUDP(t, pool,
		netip.MustParseAddrPort("10.0.0.2:40002"),
		netip.MustParseAddrPort("10.0.1.2:5355"), []byte("0123456789ab")), clk.Now()); v != forward.VerdictForward {
		t.Fatalf("oversized Ingest verdict = %v, want VerdictForward", v)
	}
	q.waitResult(t, queue.ResultDropped)
	snap := eng.Snapshot()
	qStats := snap.Queues[1]
	if qStats.Packets != 2 || qStats.Bytes != 62 || qStats.Drops != 1 ||
		qStats.BacklogPackets != 0 || qStats.Reason["exceeds_burst"] != 1 {
		t.Fatalf("shaper snapshot = %+v, want 2 packets/62B/1 exceeds_burst/0 backlog", qStats)
	}
	if got := len(dev1.written()); got != 2 {
		t.Fatalf("writes after exceeded burst = %d, want 2", got)
	}

	// Queue one more blocked packet, then cancel Run; Engine.Close must drain
	// the blocked queue and return every pooled buffer.
	if v := eng.Ingest(0, p55PooledUDP(t, pool,
		netip.MustParseAddrPort("10.0.0.2:40003"),
		netip.MustParseAddrPort("10.0.1.2:5356"), raw1), clk.Now()); v != forward.VerdictForward {
		t.Fatalf("blocked Ingest verdict = %v, want VerdictForward", v)
	}
	q.waitResult(t, queue.ResultQueued)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not stop after cancellation")
	}
	if got := len(dev1.written()); got != 2 {
		t.Fatalf("writes after cancellation = %d, want 2", got)
	}
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	final := eng.Snapshot().Queues[1]
	if final.Packets != 3 || final.Bytes != 93 || final.Drops != 1 ||
		final.BacklogPackets != 0 || final.Reason["exceeds_burst"] != 1 {
		t.Fatalf("final shaper snapshot after Close = %+v, want 3 packets/93B/1 exceeds_burst/0 backlog", final)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}

func mustIPInfo(t *testing.T, raw []byte) ip.Info {
	t.Helper()
	info, err := ip.Parse(raw)
	if err != nil {
		t.Fatalf("ip.Parse: %v", err)
	}
	return info
}

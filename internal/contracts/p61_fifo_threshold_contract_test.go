package contracts_test

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/forward"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/fifo"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/trace"
)

type p61WriteWant struct {
	srcPort uint16
	payload string
	ttl     uint8
	dscp    uint8
	ecn     uint8
}

func p61AssertWrites(t *testing.T, writes [][]byte, want []p61WriteWant) {
	t.Helper()
	if len(writes) != len(want) {
		t.Fatalf("writes = %d, want %d", len(writes), len(want))
	}
	for i, w := range want {
		raw := writes[i]
		if len(raw) != 31 {
			t.Fatalf("write[%d] length = %d, want 31", i, len(raw))
		}
		info, err := ip.Parse(raw)
		if err != nil {
			t.Fatalf("parse write[%d]: %v", i, err)
		}
		if info.Version != ip.V4 || info.Proto != protoUDP || info.TTL != w.ttl ||
			info.Src.String() != "10.0.0.2" || info.Dst.String() != "10.0.1.2" ||
			info.DSCP != w.dscp || info.ECN != w.ecn {
			t.Fatalf("write[%d] header = %+v, want ttl=%d dscp=%d ecn=%d", i, info, w.ttl, w.dscp, w.ecn)
		}
		if !ip.ValidateChecksum(raw, info) {
			t.Fatalf("write[%d] IPv4 checksum invalid", i)
		}
		l4 := raw[info.L4Off : info.L4Off+info.L4Len]
		if binary.BigEndian.Uint16(l4[0:2]) != w.srcPort ||
			ip.L4Checksum(info.Src, info.Dst, protoUDP, l4) != 0 ||
			string(l4[8:]) != w.payload {
			t.Fatalf("write[%d] udp src=%d payload=%q, want src=%d payload=%q", i,
				binary.BigEndian.Uint16(l4[0:2]), l4[8:], w.srcPort, w.payload)
		}
	}
}

// TestContractFIFOThresholdForwardRunAndStats fixes the config -> registry ->
// forward.Engine boundary for FIFO threshold ECN marking and AQM early drops.
// config.Parse accepts ecn_threshold=2/drop_threshold=3 on a limit=4 fifo;
// the registry constructs *fifo.FIFO with BatchDequeuer. A pre-filled ECT(0)
// packet plus one forwarded ECT(0) packet drain immediately in FIFO order,
// marking only the head at queue count 2. Pre-filling to the drop threshold
// makes a subsequent Ingest return VerdictDrop and Send return ErrAQMDropped
// (not ErrEgressFull) without writing, with queue/collector/engine stats and
// forward.drop(reason=aqm) accounting each rejection once.
func TestContractFIFOThresholdForwardRunAndStats(t *testing.T) {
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
    kind: fifo
    limit: 4
    raw:
      ecn_threshold: "2"
      drop_threshold: "3"
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != fifo.Kind ||
		cfg.Queues[0].Raw["ecn_threshold"] != "2" ||
		cfg.Queues[0].Raw["drop_threshold"] != "3" {
		t.Fatalf("parsed queues = %+v", cfg.Queues)
	}
	pool := pkt.NewPool(65535)
	reg := queue.NewRegistry()
	if err := fifo.Register(reg); err != nil {
		t.Fatalf("fifo.Register: %v", err)
	}
	qc := cfg.Queues[0]
	discipline, err := reg.New(queue.Config{Kind: qc.Kind, Limit: qc.Limit, Raw: qc.Raw, Pool: pool})
	if err != nil {
		t.Fatalf("registry New(fifo): %v", err)
	}
	q, ok := discipline.(*fifo.FIFO)
	if !ok {
		t.Fatalf("registry New(fifo) = %T, want *fifo.FIFO", discipline)
	}
	if _, ok := discipline.(queue.BatchDequeuer); !ok {
		t.Fatalf("registry New(fifo) = %T does not implement BatchDequeuer", discipline)
	}
	if _, err := reg.New(queue.Config{
		Kind: fifo.Kind, Limit: 4, Pool: pool,
		Raw: map[string]string{"ecn_threshold": "5"},
	}); !errors.Is(err, queue.ErrInvalidConfig) {
		t.Fatalf("registry New(ecn_threshold=5 over limit 4) = %v, want ErrInvalidConfig", err)
	}

	tr, err := trace.New(trace.Config{Path: "-"})
	if err != nil {
		t.Fatalf("trace.New: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close() })
	collector := stats.NewCollector()
	eng, err := forward.New(cfg, forward.Dependencies{
		Pool:   pool,
		Routes: routes,
		Queues: reg,
		Stats:  collector,
		Trace:  tr,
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

	if got := q.Enqueue(p60PooledUDP(t, pool, 40000, 5353, "q01", 10, 2), 1); got != queue.ResultQueued {
		t.Fatalf("prefill Enqueue = %v, want ResultQueued", got)
	}
	if v := eng.Ingest(0, p60PooledUDP(t, pool, 40001, 5353, "p02", 46, 2), 1); v != forward.VerdictForward {
		t.Fatalf("Ingest ECN pass verdict = %v, want VerdictForward", v)
	}
	p61AssertWrites(t, dev1.written(), []p61WriteWant{
		{40000, "q01", 64, 10, 3},
		{40001, "p02", 63, 46, 2},
	})
	for name, st := range map[string]queue.Stats{
		"queue":     q.Stats(),
		"collector": collector.Snapshot().Queues[1],
		"engine":    eng.Snapshot().Queues[1],
	} {
		if st.Packets != 2 || st.Bytes != 62 || st.Drops != 0 || st.ECNMarks != 1 ||
			st.BacklogPackets != 0 || st.BacklogBytes != 0 || len(st.Reason) != 0 {
			t.Fatalf("%s stats after ECN pass = %+v, want 2 packets/62B/0 drops/1 mark/0 backlog", name, st)
		}
	}

	for i, payload := range []string{"q03", "q04", "q05"} {
		if got := q.Enqueue(p60PooledUDP(t, pool, uint16(40002+i), 5353, payload, 0, 0), 2); got != queue.ResultQueued {
			t.Fatalf("prefill AQM Enqueue[%d] = %v, want ResultQueued", i, got)
		}
	}
	if v := eng.Ingest(0, p60PooledUDP(t, pool, 40005, 5353, "drp", 0, 0), 2); v != forward.VerdictDrop {
		t.Fatalf("Ingest over AQM threshold verdict = %v, want VerdictDrop", v)
	}
	if err := eng.Send(p60PooledUDP(t, pool, 40006, 5353, "snd", 0, 0), 1); !errors.Is(err, forward.ErrAQMDropped) || errors.Is(err, forward.ErrEgressFull) {
		t.Fatalf("Send over AQM threshold = %v, want ErrAQMDropped (not ErrEgressFull)", err)
	}
	if got := len(dev1.written()); got != 2 {
		t.Fatalf("writes after AQM drops = %d, want 2", got)
	}
	post := eng.Snapshot()
	if post.Global.Drops != 2 || post.Ifaces[0].Counters.Drops != 1 || post.Ifaces[1].Counters.Drops != 1 {
		t.Fatalf("forward drops = global %d iface0 %d iface1 %d, want 2/1/1",
			post.Global.Drops, post.Ifaces[0].Counters.Drops, post.Ifaces[1].Counters.Drops)
	}
	for name, st := range map[string]queue.Stats{
		"queue":     q.Stats(),
		"collector": collector.Snapshot().Queues[1],
		"engine":    post.Queues[1],
	} {
		if st.Packets != 5 || st.Bytes != 155 || st.Drops != 2 || st.ECNMarks != 1 ||
			st.BacklogPackets != 3 || st.BacklogBytes != 93 ||
			st.Reason["aqm_drop"] != 2 || st.Reason["queue_full"] != 0 || len(st.Reason) != 1 {
			t.Fatalf("%s stats after AQM = %+v, want 5 packets/155B/2 drops/1 mark/3 backlog/aqm_drop=2", name, st)
		}
	}
	dropByIface := map[string]int{}
	for _, ev := range tr.Snapshot() {
		if ev.Name != "forward.drop" {
			continue
		}
		if fmt.Sprint(ev.KV["reason"]) != "aqm" || fmt.Sprint(ev.KV["bytes"]) != "31" {
			t.Fatalf("forward.drop kv = %+v, want reason=aqm bytes=31", ev.KV)
		}
		dropByIface[fmt.Sprint(ev.KV["ifindex"])]++
	}
	if fmt.Sprint(dropByIface) != fmt.Sprint(map[string]int{"0": 1, "1": 1}) {
		t.Fatalf("forward.drop ifindex counts = %v, want map[0:1 1:1]", dropByIface)
	}

	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}

func p61PooledUDPv6(t *testing.T, pool *pkt.Pool, srcPort, dstPort uint16, payload string, dscp, ecn uint8) *pkt.Buffer {
	t.Helper()
	raw := buildIPv6UDP(
		netip.AddrPortFrom(netip.MustParseAddr("2001:db8:1::2"), srcPort),
		netip.AddrPortFrom(netip.MustParseAddr("2001:db8:2::2"), dstPort),
		[]byte(payload),
	).Bytes()
	if len(raw) != 51 {
		t.Fatalf("IPv6/UDP packet length = %d, want 51", len(raw))
	}
	tc := dscp<<2 | ecn
	raw[0] = (raw[0] & 0xf0) | tc>>4
	raw[1] = tc<<4 | (raw[1] & 0x0f)
	b := pool.Get()
	copy(b.B, raw)
	b.Len = len(raw)
	return b
}

func p61AssertIPv6Writes(t *testing.T, writes [][]byte, want []p61WriteWant) {
	t.Helper()
	if len(writes) != len(want) {
		t.Fatalf("writes = %d, want %d", len(writes), len(want))
	}
	for i, w := range want {
		raw := writes[i]
		if len(raw) != 51 {
			t.Fatalf("write[%d] length = %d, want 51", i, len(raw))
		}
		info, err := ip.Parse(raw)
		if err != nil {
			t.Fatalf("parse write[%d]: %v", i, err)
		}
		if info.Version != ip.V6 || info.Proto != protoUDP || info.TTL != w.ttl ||
			info.Src.String() != "2001:db8:1::2" || info.Dst.String() != "2001:db8:2::2" ||
			info.DSCP != w.dscp || info.ECN != w.ecn {
			t.Fatalf("write[%d] header = %+v, want ttl=%d dscp=%d ecn=%d", i, info, w.ttl, w.dscp, w.ecn)
		}
		if got := (raw[0]&0x0f)<<2 | raw[1]>>6; got != w.dscp {
			t.Fatalf("write[%d] traffic-class DSCP = %d, want %d", i, got, w.dscp)
		}
		if got := raw[1] & 0x30; got != w.ecn<<4 {
			t.Fatalf("write[%d] traffic-class ECN bits = 0x%02x, want 0x%02x", i, got, w.ecn<<4)
		}
		l4 := raw[info.L4Off : info.L4Off+info.L4Len]
		if binary.BigEndian.Uint16(l4[0:2]) != w.srcPort ||
			binary.BigEndian.Uint16(l4[2:4]) != 5353 ||
			ip.L4Checksum(info.Src, info.Dst, protoUDP, l4) != 0 ||
			string(l4[8:]) != w.payload {
			t.Fatalf("write[%d] udp src=%d payload=%q, want src=%d payload=%q", i,
				binary.BigEndian.Uint16(l4[0:2]), l4[8:], w.srcPort, w.payload)
		}
	}
}

// TestContractFIFOThresholdIPv6ForwardAndStats fixes the config -> registry ->
// forward.Engine boundary for FIFO threshold ECN marking and AQM early drops on
// IPv6. config.Parse accepts ecn_threshold=2/drop_threshold=3 on a limit=4 fifo;
// the registry constructs *fifo.FIFO. A pre-filled IPv6 ECT(0) packet plus one
// forwarded IPv6 ECT(1) packet drain immediately in FIFO order, marking only the
// head at queue count 2 (CE in IPv6 traffic-class ECN bits, DSCP/addresses/
// ports/UDP checksum/payload preserved). Pre-filling to the drop threshold then
// makes Ingest return VerdictDrop and Send return ErrAQMDropped (not
// ErrEgressFull) without writing, with queue/collector/engine stats and
// forward.drop(reason=aqm) accounting each rejection once.
func TestContractFIFOThresholdIPv6ForwardAndStats(t *testing.T) {
	const doc = `
ifaces:
  - name: tun0
    mtu: 1500
    addrs: ["2001:db8:1::1/64"]
    forward: true
  - name: tun1
    mtu: 1500
    addrs: ["2001:db8:2::1/64"]
    forward: true
routes:
  - dst: "2001:db8:1::/64"
    iface: tun0
  - dst: "2001:db8:2::/64"
    iface: tun1
queues:
  - iface: 1
    kind: fifo
    limit: 4
    raw:
      ecn_threshold: "2"
      drop_threshold: "3"
`
	cfg, routes := contractParseConfigRoutes(t, doc)
	if len(cfg.Queues) != 1 || cfg.Queues[0].Kind != fifo.Kind ||
		cfg.Queues[0].Raw["ecn_threshold"] != "2" || cfg.Queues[0].Raw["drop_threshold"] != "3" {
		t.Fatalf("parsed queues = %+v", cfg.Queues)
	}
	pool := pkt.NewPool(65535)
	reg := queue.NewRegistry()
	if err := fifo.Register(reg); err != nil {
		t.Fatalf("fifo.Register: %v", err)
	}
	qc := cfg.Queues[0]
	discipline, err := reg.New(queue.Config{Kind: qc.Kind, Limit: qc.Limit, Raw: qc.Raw, Pool: pool})
	if err != nil {
		t.Fatalf("registry New(fifo): %v", err)
	}
	q, ok := discipline.(*fifo.FIFO)
	if !ok {
		t.Fatalf("registry New(fifo) = %T, want *fifo.FIFO", discipline)
	}
	if _, ok := discipline.(queue.BatchDequeuer); !ok {
		t.Fatalf("registry New(fifo) = %T does not implement BatchDequeuer", discipline)
	}
	if _, err := reg.New(queue.Config{Kind: fifo.Kind, Limit: 4, Pool: pool, Raw: map[string]string{"drop_threshold": "5"}}); !errors.Is(err, queue.ErrInvalidConfig) {
		t.Fatalf("registry New(drop_threshold=5 over limit 4) = %v, want ErrInvalidConfig", err)
	}

	tr, err := trace.New(trace.Config{Path: "-"})
	if err != nil {
		t.Fatalf("trace.New: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close() })
	collector := stats.NewCollector()
	eng, err := forward.New(cfg, forward.Dependencies{Pool: pool, Routes: routes, Queues: reg, Stats: collector, Trace: tr})
	if err != nil {
		t.Fatalf("forward.New: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close(context.Background()) })
	dev0 := &contractDevice{name: "tun0"}
	dev1 := &contractDevice{name: "tun1"}
	if err := eng.AddInterface(forward.Interface{ID: 0, Name: "tun0", Device: dev0, MTU: 1500, Addrs: []netip.Prefix{netip.MustParsePrefix("2001:db8:1::1/64")}, Forward: true}); err != nil {
		t.Fatalf("AddInterface tun0: %v", err)
	}
	if err := eng.AddInterface(forward.Interface{ID: 1, Name: "tun1", Device: dev1, MTU: 1500, Addrs: []netip.Prefix{netip.MustParsePrefix("2001:db8:2::1/64")}, Queue: q, Forward: true}); err != nil {
		t.Fatalf("AddInterface tun1: %v", err)
	}

	if got := q.Enqueue(p61PooledUDPv6(t, pool, 40000, 5353, "q01", 10, 2), 1); got != queue.ResultQueued {
		t.Fatalf("prefill Enqueue = %v, want ResultQueued", got)
	}
	if v := eng.Ingest(0, p61PooledUDPv6(t, pool, 40001, 5353, "p02", 46, 1), 1); v != forward.VerdictForward {
		t.Fatalf("Ingest ECN pass verdict = %v, want VerdictForward", v)
	}
	p61AssertIPv6Writes(t, dev1.written(), []p61WriteWant{
		{40000, "q01", 64, 10, 3},
		{40001, "p02", 63, 46, 1},
	})
	for name, st := range map[string]queue.Stats{
		"queue":     q.Stats(),
		"collector": collector.Snapshot().Queues[1],
		"engine":    eng.Snapshot().Queues[1],
	} {
		if st.Packets != 2 || st.Bytes != 102 || st.Drops != 0 || st.ECNMarks != 1 ||
			st.BacklogPackets != 0 || st.BacklogBytes != 0 || len(st.Reason) != 0 {
			t.Fatalf("%s stats after ECN pass = %+v, want 2 packets/102B/0 drops/1 mark/0 backlog", name, st)
		}
	}

	for i, payload := range []string{"q03", "q04", "q05"} {
		if got := q.Enqueue(p61PooledUDPv6(t, pool, uint16(40002+i), 5353, payload, 0, 0), 2); got != queue.ResultQueued {
			t.Fatalf("prefill AQM Enqueue[%d] = %v, want ResultQueued", i, got)
		}
	}
	if v := eng.Ingest(0, p61PooledUDPv6(t, pool, 40005, 5353, "drp", 0, 0), 2); v != forward.VerdictDrop {
		t.Fatalf("Ingest over AQM threshold verdict = %v, want VerdictDrop", v)
	}
	if err := eng.Send(p61PooledUDPv6(t, pool, 40006, 5353, "snd", 0, 0), 1); !errors.Is(err, forward.ErrAQMDropped) || errors.Is(err, forward.ErrEgressFull) {
		t.Fatalf("Send over AQM threshold = %v, want ErrAQMDropped (not ErrEgressFull)", err)
	}
	if got := len(dev1.written()); got != 2 {
		t.Fatalf("writes after AQM drops = %d, want 2", got)
	}
	post := eng.Snapshot()
	if post.Global.Drops != 2 || post.Ifaces[0].Counters.Drops != 1 || post.Ifaces[1].Counters.Drops != 1 {
		t.Fatalf("forward drops = global %d iface0 %d iface1 %d, want 2/1/1", post.Global.Drops, post.Ifaces[0].Counters.Drops, post.Ifaces[1].Counters.Drops)
	}
	for name, st := range map[string]queue.Stats{
		"queue":     q.Stats(),
		"collector": collector.Snapshot().Queues[1],
		"engine":    post.Queues[1],
	} {
		if st.Packets != 5 || st.Bytes != 255 || st.Drops != 2 || st.ECNMarks != 1 ||
			st.BacklogPackets != 3 || st.BacklogBytes != 153 ||
			st.Reason["aqm_drop"] != 2 || st.Reason["queue_full"] != 0 || len(st.Reason) != 1 {
			t.Fatalf("%s stats after AQM = %+v, want 5 packets/255B/2 drops/1 mark/3 backlog/aqm_drop=2", name, st)
		}
	}
	dropByIface := map[string]int{}
	for _, ev := range tr.Snapshot() {
		if ev.Name != "forward.drop" {
			continue
		}
		if fmt.Sprint(ev.KV["reason"]) != "aqm" || fmt.Sprint(ev.KV["bytes"]) != "51" {
			t.Fatalf("forward.drop kv = %+v, want reason=aqm bytes=51", ev.KV)
		}
		dropByIface[fmt.Sprint(ev.KV["ifindex"])]++
	}
	if fmt.Sprint(dropByIface) != fmt.Sprint(map[string]int{"0": 1, "1": 1}) {
		t.Fatalf("forward.drop ifindex counts = %v, want map[0:1 1:1]", dropByIface)
	}
	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}

package forward

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/queue/fifo"
	"github.com/medivhc/fwdstack/internal/route"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/testutil"
	"github.com/medivhc/fwdstack/internal/trace"
)

func pooledFIFOECNUDP(t *testing.T, pool *pkt.Pool, srcPort uint16, payload string, dscp, ecn uint8) *pkt.Buffer {
	t.Helper()
	raw := testutil.BuildIPv4UDP(
		netip.MustParseAddrPort(fmt.Sprintf("10.0.0.2:%d", srcPort)),
		netip.MustParseAddrPort("10.0.1.2:5353"),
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

func assertFIFOWriteHeader(t *testing.T, raw []byte, srcPort uint16, ttl, dscp, ecn uint8) {
	t.Helper()
	if len(raw) != 31 {
		t.Fatalf("write length = %d, want 31", len(raw))
	}
	info, err := ip.Parse(raw)
	if err != nil {
		t.Fatalf("ip.Parse: %v", err)
	}
	if info.Version != ip.V4 || info.Proto != 17 || info.TTL != ttl ||
		info.Src.String() != "10.0.0.2" || info.Dst.String() != "10.0.1.2" ||
		info.DSCP != dscp || info.ECN != ecn {
		t.Fatalf("write header = %+v, want TTL %d DSCP %d ECN %d", info, ttl, dscp, ecn)
	}
	if !ip.ValidateChecksum(raw, info) {
		t.Fatal("IPv4 checksum invalid")
	}
	l4 := raw[info.L4Off : info.L4Off+info.L4Len]
	if got := binary.BigEndian.Uint16(l4[0:2]); got != srcPort {
		t.Fatalf("UDP src port = %d, want %d", got, srcPort)
	}
}

func TestForwardFIFOAQMAndECNDirectPathAndSend(t *testing.T) {
	pool := pkt.NewPool(64)
	q, err := fifo.New(queue.Config{
		Limit: 4,
		Pool:  pool,
		Raw: map[string]string{
			"ecn_threshold":  "2",
			"drop_threshold": "3",
		},
	})
	if err != nil {
		t.Fatalf("fifo.New: %v", err)
	}
	tr, err := trace.New(trace.Config{Path: "-"})
	if err != nil {
		t.Fatalf("trace.New: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close() })
	routes := route.New()
	if err := routes.Add(route.Route{Dst: netip.MustParsePrefix("10.0.1.0/24"), IfIndex: 1}); err != nil {
		t.Fatalf("routes.Add: %v", err)
	}
	collector := stats.NewCollector()
	eng, err := New(config.Config{}, Dependencies{
		Pool:   pool,
		Routes: routes,
		Stats:  collector,
		Trace:  tr,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = eng.Close(context.Background()) })
	inDev := newMemDevice("tun0")
	outDev := newMemDevice("tun1")
	if err := eng.AddInterface(Interface{
		ID: 0, Device: inDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")}, Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun0: %v", err)
	}
	if err := eng.AddInterface(Interface{
		ID: 1, Device: outDev, Addrs: []netip.Prefix{netip.MustParsePrefix("10.0.1.1/24")}, Queue: q, Forward: true,
	}); err != nil {
		t.Fatalf("AddInterface tun1: %v", err)
	}

	// One pre-filled FIFO packet fills the shared queue to 2 when the
	// forwarded packet arrives, so the successful dequeue marks the head
	// ECT(0) packet CE while the second packet drains below threshold.
	if got := q.Enqueue(pooledFIFOECNUDP(t, pool, 40000, "q01", 10, 2), 1); got != queue.ResultQueued {
		t.Fatalf("prefill Enqueue = %v, want ResultQueued", got)
	}
	if v := eng.Ingest(0, pooledFIFOECNUDP(t, pool, 40001, "p02", 46, 2), 1); v != VerdictForward {
		t.Fatalf("Ingest verdict = %v, want VerdictForward", v)
	}
	writes := outDev.written()
	if len(writes) != 2 {
		t.Fatalf("writes after ECN FIFO pass = %d, want 2", len(writes))
	}
	// The pre-filled packet bypassed ingress forwarding, so it keeps its
	// original TTL; the forwarded packet was decremented before enqueue.
	assertFIFOWriteHeader(t, writes[0], 40000, 64, 10, 3)
	assertFIFOWriteHeader(t, writes[1], 40001, 63, 46, 2)
	snap := eng.Snapshot()
	if snap.Global.Packets != 1 || snap.Global.Drops != 0 {
		t.Fatalf("engine global after ECN pass = %+v", snap.Global)
	}
	for name, st := range map[string]queue.Stats{
		"queue":     q.Stats(),
		"collector": collector.Snapshot().Queues[1],
		"engine":    snap.Queues[1],
	} {
		if st.Packets != 2 || st.Bytes != 62 || st.Drops != 0 || st.ECNMarks != 1 ||
			st.BacklogPackets != 0 || st.BacklogBytes != 0 {
			t.Fatalf("%s stats after ECN pass = %+v, want 2 packets/62 B/0 drop/1 mark/0 backlog", name, st)
		}
	}

	// Fill the queue to the drop threshold of 3. Further forwarded packets
	// hit the AQM early-drop path without touching the output device.
	for i, payload := range []string{"q03", "q04", "q05"} {
		if got := q.Enqueue(pooledFIFOECNUDP(t, pool, uint16(40002+i), payload, 0, 0), 2); got != queue.ResultQueued {
			t.Fatalf("prefill AQM Enqueue[%d] = %v, want ResultQueued", i, got)
		}
	}
	if v := eng.Ingest(0, pooledFIFOECNUDP(t, pool, 40005, "drp", 0, 0), 2); v != VerdictDrop {
		t.Fatalf("Ingest over AQM threshold verdict = %v, want VerdictDrop", v)
	}
	if got := len(outDev.written()); got != 2 {
		t.Fatalf("writes after Ingest AQM drop = %d, want 2", got)
	}
	if err := eng.Send(pooledFIFOECNUDP(t, pool, 40006, "snd", 0, 0), 1); !errors.Is(err, ErrAQMDropped) || errors.Is(err, ErrEgressFull) {
		t.Fatalf("Send over AQM threshold = %v, want ErrAQMDropped (not ErrEgressFull)", err)
	}
	if got := len(outDev.written()); got != 2 {
		t.Fatalf("writes after Send AQM drop = %d, want 2", got)
	}
	post := eng.Snapshot()
	if post.Global.Drops != 2 || post.Ifaces[0].Counters.Drops != 1 || post.Ifaces[1].Counters.Drops != 1 {
		t.Fatalf("engine drops after AQM = global %d iface0 %d iface1 %d, want 2/1/1",
			post.Global.Drops, post.Ifaces[0].Counters.Drops, post.Ifaces[1].Counters.Drops)
	}
	for name, st := range map[string]queue.Stats{
		"queue":     q.Stats(),
		"collector": collector.Snapshot().Queues[1],
		"engine":    post.Queues[1],
	} {
		if st.Packets != 5 || st.Bytes != 155 || st.Drops != 2 || st.ECNMarks != 1 ||
			st.BacklogPackets != 3 || st.BacklogBytes != 93 ||
			st.Reason["aqm_drop"] != 2 || st.Reason["queue_full"] != 0 {
			t.Fatalf("%s stats after AQM = %+v, want 5 packets/155 B/2 drops/1 mark/3 backlog/aqm_drop=2", name, st)
		}
	}
	aqmCounts := map[string]int{}
	for _, ev := range tr.Snapshot() {
		if ev.Name != "forward.drop" {
			continue
		}
		if fmt.Sprint(ev.KV["reason"]) != "aqm" || fmt.Sprint(ev.KV["bytes"]) != "31" {
			t.Fatalf("forward.drop kv = %+v, want reason=aqm bytes=31", ev.KV)
		}
		aqmCounts[fmt.Sprint(ev.KV["ifindex"])]++
	}
	if fmt.Sprint(aqmCounts) != fmt.Sprint(map[string]int{"0": 1, "1": 1}) {
		t.Fatalf("forward.drop ifindex counts = %v, want map[0:1 1:1]", aqmCounts)
	}

	if err := eng.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := pool.Outstanding(); got != 0 {
		t.Fatalf("pool outstanding after Close = %d, want 0", got)
	}
}

package native

import (
	"context"
	"io"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/tcpterm"
)

// newBenchStack builds an engine without registering test cleanup so a
// benchmark can create and close stacks inside its own loop.
func newBenchStack(b *testing.B) (*Engine, *packetQueue) {
	b.Helper()
	clk := newFakeClock()
	cfg := DefaultConfig()
	cfg.TickInterval = time.Hour
	cfg.Now = clk.Now
	cfg.InitialRTO = time.Second
	cfg.MinRTO = 10 * time.Millisecond
	cfg.MaxRTO = 10 * time.Second
	cfg.TimeWait = 100 * time.Millisecond
	cfg.ShutdownGrace = 10 * time.Millisecond
	cfg.WindowScale = 0
	cfg.Backlog = 8
	cfg.ISN = func() uint32 { return 1000 }
	e, err := New(cfg)
	if err != nil {
		b.Fatalf("New: %v", err)
	}
	q := newPacketQueue()
	e.SetSink(q.send)
	return e, q
}

func closeBenchEngine(e *Engine) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = e.Close(ctx)
}

// BenchmarkHandshake measures a complete three-way handshake, including
// packet construction, parsing, checksum validation and state transitions.
func BenchmarkHandshake(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		cli, cliQ := newBenchStack(b)
		srv, srvQ := newBenchStack(b)
		l, err := srv.Listen(serverAddr)
		if err != nil {
			b.Fatalf("Listen: %v", err)
		}

		dialCh := make(chan error, 1)
		go func() {
			conn, err := cli.Dial(context.Background(), clientAddr, serverAddr)
			if conn != nil {
				_ = conn.Close()
			}
			dialCh <- err
		}()

		cliQ.waitPackets(b)
		deliver(b, cliQ, srv)
		srvQ.waitPackets(b)
		deliver(b, srvQ, cli)
		cliQ.waitPackets(b)
		deliver(b, cliQ, srv)
		if err := <-dialCh; err != nil {
			b.Fatalf("Dial: %v", err)
		}

		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		conn, err := l.Accept(ctx)
		cancel()
		if err != nil {
			b.Fatalf("Accept: %v", err)
		}
		_ = conn.Close()

		closeBenchEngine(cli)
		closeBenchEngine(srv)
	}
}

// BenchmarkTCPDataLoopback measures the steady-state send/receive path over an
// established connection with one MSS of payload per iteration.
func BenchmarkTCPDataLoopback(b *testing.B) {
	cli := newTestStack(b, nil)
	srv := newTestStack(b, nil)
	cc, sc, _ := establish(b, cli, srv)

	payload := make([]byte, 1460)
	got := make([]byte, len(payload))
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := cc.Write(payload); err != nil {
			b.Fatalf("Write: %v", err)
		}
		deliver(b, cli.out, srv.e)
		if _, err := io.ReadFull(sc, got); err != nil {
			b.Fatalf("ReadFull: %v", err)
		}
		deliver(b, srv.out, cli.e)
	}
}

// BenchmarkBuildTCPPacket measures outbound IPv4 segment construction.
func BenchmarkBuildTCPPacket(b *testing.B) {
	payload := make([]byte, 1460)
	b.SetBytes(int64(len(payload)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		p, err := buildTCPPacket(clientAddr, serverAddr, uint32(i), uint32(i), flagACK|flagPSH, 65535, nil, payload, uint16(i))
		if err != nil {
			b.Fatalf("buildTCPPacket: %v", err)
		}
		_ = p
	}
}

// BenchmarkTokenBucketAllow measures connection admission rate-limiting cost.
func BenchmarkTokenBucketAllow(b *testing.B) {
	var bucket tokenBucket
	bucket.configure(1_000_000, 1_000_000)
	now := int64(time.Second)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		bucket.allow(now + int64(i))
	}
}

// BenchmarkStatsSnapshot measures exporting the metrics snapshot that a
// monitoring loop scrapes.
func BenchmarkStatsSnapshot(b *testing.B) {
	e := newTestStack(b, nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = e.e.Stats()
	}
}

// BenchmarkParseSegment measures inbound segment validation and parsing,
// including checksum verification.
func BenchmarkParseSegment(b *testing.B) {
	payload := make([]byte, 1460)
	p, err := buildTCPPacket(clientAddr, serverAddr, 1, 1, flagACK|flagPSH, 65535, nil, payload, 1)
	if err != nil {
		b.Fatalf("buildTCPPacket: %v", err)
	}
	raw := p.Bytes()
	info, err := ip.Parse(raw)
	if err != nil {
		b.Fatalf("ip.Parse: %v", err)
	}
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := parseSegment(raw, info); err != nil {
			b.Fatalf("parseSegment: %v", err)
		}
	}
}

// BenchmarkEngineMatch measures the termination-plane ownership check for an
// inbound TCP tuple that hits a registered listener. It covers the local
// hostpath -> tcpterm dispatch decision without packet parsing.
func BenchmarkEngineMatch(b *testing.B) {
	st := newTestStack(b, nil)
	l, err := st.e.Listen(serverAddr)
	if err != nil {
		b.Fatalf("Listen: %v", err)
	}
	defer l.Close()
	tuple := tcpterm.Tuple{Src: clientAddr, Dst: serverAddr, Proto: protoTCP}
	if !st.e.Match(tuple) {
		b.Fatal("listener tuple did not match")
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !st.e.Match(tuple) {
			b.Fatal("listener tuple stopped matching")
		}
	}
}

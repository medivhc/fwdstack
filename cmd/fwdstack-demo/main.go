// Command fwdstack-demo terminates ICMP echo, UDP echo and TCP proxy traffic
// arriving on a TUN interface.
//
// It is the user-visible end-to-end path used by the P6 acceptance script:
//
//	ping/udp client/curl -> kernel route -> TUN -> this process
//	                     -> ICMP reply / UDP echo / native TCP -> host backend
//
// The command only configures the TUN device; assigning the host address and
// route is left to the caller (see scripts/e2e-product.sh).
package main

import (
	"context"
	"encoding/binary"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"time"

	"github.com/medivhc/fwdstack/internal/icmp"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/platform"
	"github.com/medivhc/fwdstack/internal/tcpterm"
	"github.com/medivhc/fwdstack/internal/tcpterm/native"
	"github.com/medivhc/fwdstack/internal/tunio"
	"github.com/medivhc/fwdstack/internal/udp"
)

// counters are printed on shutdown and asserted by the e2e script.
type counters struct {
	icmpReplies atomic.Uint64
	udpEchoes   atomic.Uint64
	udpDrops    atomic.Uint64
	tcpInjected atomic.Uint64
	parseErrors atomic.Uint64
}

type link struct {
	dev tunio.Device
	mu  sync.Mutex
}

func (l *link) write(raw []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	n, err := l.dev.Write([][]byte{raw}, 0)
	if err != nil {
		return err
	}
	if n != 1 {
		return io.ErrShortWrite
	}
	return nil
}

type icmpTx struct {
	link *link
	st   *counters
}

func (t *icmpTx) Send(b *pkt.Buffer) error {
	if err := t.link.write(b.Bytes()); err != nil {
		return err
	}
	t.st.icmpReplies.Add(1)
	return nil
}

type udpTx struct {
	link *link
	st   *counters
}

func (t *udpTx) Send(payload []byte, src, dst netip.AddrPort) error {
	raw, err := buildIPv4UDP(src, dst, payload)
	if err != nil {
		return err
	}
	return t.link.write(raw)
}

// buildIPv4UDP builds a complete IPv4/UDP packet with valid checksums.
func buildIPv4UDP(src, dst netip.AddrPort, payload []byte) ([]byte, error) {
	if !src.Addr().Is4() || !dst.Addr().Is4() {
		return nil, errors.New("udp tx requires IPv4 addresses")
	}
	total := 20 + 8 + len(payload)
	if total > 65535 {
		return nil, fmt.Errorf("udp payload too large: %d", len(payload))
	}
	b := make([]byte, total)
	b[0] = 0x45
	binary.BigEndian.PutUint16(b[2:4], uint16(total))
	b[8] = 64
	b[9] = 17
	s4, d4 := src.Addr().As4(), dst.Addr().As4()
	copy(b[12:16], s4[:])
	copy(b[16:20], d4[:])
	binary.BigEndian.PutUint16(b[20:22], src.Port())
	binary.BigEndian.PutUint16(b[22:24], dst.Port())
	binary.BigEndian.PutUint16(b[24:26], uint16(8+len(payload)))
	copy(b[28:], payload)
	ip.UpdateChecksum(b, ip.Info{Version: ip.V4, IHL: 20})
	sum := ip.L4Checksum(src.Addr(), dst.Addr(), 17, b[20:])
	if sum == 0 {
		sum = 0xffff // IPv4 zero means "no checksum"; use the wire alternative.
	}
	binary.BigEndian.PutUint16(b[26:28], sum)
	return b, nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "fwdstack-demo:", err)
		os.Exit(1)
	}
}

func run() error {
	tunName := flag.String("tun", "fwdst0", "TUN interface name (created if missing)")
	listen := flag.String("listen", "198.18.0.1:8080", "user-space TCP listen address")
	backend := flag.String("backend", "127.0.0.1:9000", "host TCP backend to proxy to")
	udpAddrStr := flag.String("udp", "198.18.0.1:18081", "user-space UDP echo address (empty disables)")
	enableICMP := flag.Bool("icmp", true, "answer ICMP echo requests to the TCP listen IP")
	mtu := flag.Int("mtu", 1500, "TUN MTU")
	flag.Parse()

	listenAddr, err := netip.ParseAddrPort(*listen)
	if err != nil {
		return fmt.Errorf("parse -listen: %w", err)
	}
	if !listenAddr.Addr().Is4() {
		return fmt.Errorf("-listen must be IPv4: %s", listenAddr)
	}
	stackIP := listenAddr.Addr().Unmap()

	var udpAddr netip.AddrPort
	if *udpAddrStr != "" {
		udpAddr, err = netip.ParseAddrPort(*udpAddrStr)
		if err != nil {
			return fmt.Errorf("parse -udp: %w", err)
		}
		if !udpAddr.Addr().Is4() {
			return fmt.Errorf("-udp must be IPv4: %s", udpAddr)
		}
		if udpAddr.Addr().Unmap() != stackIP {
			return fmt.Errorf("-udp address must match -listen address: %s vs %s", udpAddr.Addr(), stackIP)
		}
	}

	dev, err := tunio.Open(tunio.Config{Name: *tunName, MTU: *mtu})
	if err != nil {
		return fmt.Errorf("open TUN: %w", err)
	}
	defer dev.Close()
	name, _ := dev.Name()

	st := &counters{}
	lnk := &link{dev: dev}

	cfg := native.DefaultConfig()
	cfg.TickInterval = 50 * time.Millisecond
	cfg.TimeWait = 5 * time.Second
	engine, err := native.New(cfg)
	if err != nil {
		return fmt.Errorf("native.New: %w", err)
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = engine.Close(ctx)
	}()
	engine.SetSink(func(b *pkt.Buffer) error { return lnk.write(b.Bytes()) })

	tcpListener, err := engine.Listen(listenAddr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", listenAddr, err)
	}
	defer tcpListener.Close()

	icmpHandler := icmp.NewHandler(icmp.Config{}, &icmpTx{link: lnk, st: st})
	udpMux := udp.NewMux(udp.Config{}, &udpTx{link: lnk, st: st})
	defer udpMux.Close()

	ctx, stop := signal.NotifyContext(context.Background(), platform.ShutdownSignals()...)
	defer stop()

	var handles sync.WaitGroup
	if udpAddr.IsValid() {
		ep, err := udpMux.Bind(udpAddr)
		if err != nil {
			return fmt.Errorf("bind UDP %s: %w", udpAddr, err)
		}
		handles.Add(1)
		go func() {
			defer handles.Done()
			udpEcho(ctx, ep, st)
		}()
	}

	readErr := make(chan error, 1)
	go func() {
		readErr <- readLoop(dev, engine, icmpHandler, udpMux, stackIP, *enableICMP, st)
	}()

	acceptErr := make(chan error, 1)
	go func() { acceptErr <- acceptLoop(ctx, tcpListener, *backend, &handles) }()

	fmt.Printf("fwdstack-demo: ready tun=%s listen=%s udp=%s icmp=%t backend=%s\n",
		name, listenAddr, udpAddr, *enableICMP, *backend)

	var runErr error
	select {
	case <-ctx.Done():
		fmt.Println("fwdstack-demo: signal received, shutting down")
	case err := <-readErr:
		if err != nil && !errors.Is(err, os.ErrClosed) {
			runErr = fmt.Errorf("TUN read: %w", err)
		}
	case err := <-acceptErr:
		if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			runErr = fmt.Errorf("accept: %w", err)
		}
	}

	stop()
	_ = tcpListener.Close()
	closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = engine.Close(closeCtx)
	cancel()
	_ = udpMux.Close()
	_ = dev.Close()
	handles.Wait()

	stats := engine.Stats()
	fmt.Printf("fwdstack-demo: stats accepted=%d conns=%d injected=%d outbound=%d retransmits=%d dropped=%d icmp_replies=%d udp_echoes=%d udp_drops=%d tcp_injected=%d parse_errors=%d\n",
		stats.Accepted, stats.Conns, stats.Injected, stats.Outbound, stats.Retransmits, stats.Dropped,
		st.icmpReplies.Load(), st.udpEchoes.Load(), st.udpDrops.Load(), st.tcpInjected.Load(), st.parseErrors.Load())
	return runErr
}

func readLoop(dev tunio.Device, engine *native.Engine, icmpHandler icmp.Handler, udpMux udp.Mux, stackIP netip.Addr, enableICMP bool, st *counters) error {
	buf := make([]byte, 65535)
	bufs := [][]byte{buf}
	sizes := make([]int, 1)
	for {
		n, err := dev.Read(bufs, sizes, 0)
		if err != nil {
			return err
		}
		for i := 0; i < n; i++ {
			p := &pkt.Buffer{B: buf[:sizes[i]], Len: sizes[i]}
			info, err := ip.Parse(p.Bytes())
			if err != nil {
				st.parseErrors.Add(1)
				continue
			}
			if info.Version != ip.V4 || info.IsFrag {
				// The demo advertises a 1500-byte MTU and does not reassemble.
				continue
			}
			switch info.Proto {
			case 1: // ICMPv4
				if !enableICMP || info.Dst.Unmap() != stackIP {
					continue
				}
				if _, err := icmpHandler.Handle(p, info, time.Now().UnixNano()); err != nil {
					st.parseErrors.Add(1)
				}
			case 17: // UDP
				if _, err := udpMux.Deliver(p, info); err != nil {
					st.udpDrops.Add(1)
				}
			case 6: // TCP
				if err := engine.Inject(p); err != nil {
					continue
				}
				st.tcpInjected.Add(1)
			}
		}
	}
}

func udpEcho(ctx context.Context, ep udp.Endpoint, st *counters) {
	buf := make([]byte, 65535)
	for {
		n, src, err := ep.ReadFrom(buf)
		if err != nil {
			return
		}
		if _, err := ep.WriteTo(buf[:n], src); err != nil {
			st.udpDrops.Add(1)
			continue
		}
		st.udpEchoes.Add(1)
		select {
		case <-ctx.Done():
			return
		default:
		}
	}
}

func acceptLoop(ctx context.Context, l tcpterm.Listener, backend string, wg *sync.WaitGroup) error {
	for {
		c, err := l.Accept(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			proxy(c, backend)
		}()
	}
}

func proxy(c tcpterm.Conn, backend string) {
	remote := c.RemoteAddr()
	fmt.Printf("fwdstack-demo: accepted %s\n", remote)

	bc, err := net.DialTimeout("tcp", backend, 5*time.Second)
	if err != nil {
		log.Printf("backend %s: %v", backend, err)
		_ = c.Close()
		return
	}
	defer bc.Close()
	defer c.Close()

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, _ = io.Copy(bc, c)
		if tc, ok := bc.(*net.TCPConn); ok {
			_ = tc.CloseWrite()
		}
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(c, bc)
		_ = c.CloseWrite()
	}()
	wg.Wait()
	fmt.Printf("fwdstack-demo: closed %s\n", remote)
}

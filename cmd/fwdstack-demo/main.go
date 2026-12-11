// Command fwdstack-demo exposes a user-space TCP listener on a TUN interface
// and proxies every accepted connection to a host backend process.
//
// It is the user-visible end-to-end path used by the P2 demo:
//
//	curl -> kernel route -> TUN -> native TCP terminator -> backend (e.g. http.server)
//
// The command only configures the TUN device; assigning the host address and
// route is left to the caller (see scripts/e2e-tcp-proxy.sh).
package main

import (
	"context"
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
	"syscall"
	"time"

	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/tcpterm"
	"github.com/medivhc/fwdstack/internal/tcpterm/native"
	"github.com/medivhc/fwdstack/internal/tunio"
)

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
	mtu := flag.Int("mtu", 1500, "TUN MTU")
	flag.Parse()

	listenAddr, err := netip.ParseAddrPort(*listen)
	if err != nil {
		return fmt.Errorf("parse -listen: %w", err)
	}
	if !listenAddr.Addr().Is4() {
		return fmt.Errorf("-listen must be IPv4: %s", listenAddr)
	}

	dev, err := tunio.Open(tunio.Config{Name: *tunName, MTU: *mtu})
	if err != nil {
		return fmt.Errorf("open TUN: %w", err)
	}
	defer dev.Close()
	name, _ := dev.Name()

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

	var writeMu sync.Mutex
	engine.SetSink(func(b *pkt.Buffer) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		n, err := dev.Write([][]byte{b.Bytes()}, 0)
		if err != nil {
			return err
		}
		if n != 1 {
			return io.ErrShortWrite
		}
		return nil
	})

	l, err := engine.Listen(listenAddr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", listenAddr, err)
	}
	defer l.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	readErr := make(chan error, 1)
	go func() { readErr <- readLoop(dev, engine) }()

	var handlers sync.WaitGroup
	acceptErr := make(chan error, 1)
	go func() { acceptErr <- acceptLoop(ctx, l, *backend, &handlers) }()

	fmt.Printf("fwdstack-demo: ready tun=%s listen=%s backend=%s\n", name, listenAddr, *backend)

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
	_ = l.Close()
	closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = engine.Close(closeCtx)
	cancel()
	_ = dev.Close()
	handlers.Wait()

	stats := engine.Stats()
	fmt.Printf("fwdstack-demo: stats accepted=%d conns=%d injected=%d outbound=%d retransmits=%d dropped=%d\n",
		stats.Accepted, stats.Conns, stats.Injected, stats.Outbound, stats.Retransmits, stats.Dropped)
	return runErr
}

func readLoop(dev tunio.Device, engine *native.Engine) error {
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
			// Non-TCP, fragmented and stray packets are expected on a TUN
			// interface; the engine accounts for them and the demo keeps going.
			_ = engine.Inject(p)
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

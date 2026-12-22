package portmap

import (
	"context"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/tcpterm"
)

type duplexConn struct {
	r *io.PipeReader
	w *io.PipeWriter
}

func newDuplexPair() (*duplexConn, *duplexConn) {
	abR, abW := io.Pipe()
	baR, baW := io.Pipe()
	a := &duplexConn{r: baR, w: abW}
	b := &duplexConn{r: abR, w: baW}
	return a, b
}

func (c *duplexConn) Read(p []byte) (int, error)  { return c.r.Read(p) }
func (c *duplexConn) Write(p []byte) (int, error) { return c.w.Write(p) }
func (c *duplexConn) Close() error {
	_ = c.r.Close()
	_ = c.w.Close()
	return nil
}
func (c *duplexConn) CloseWrite() error           { return c.w.Close() }
func (c *duplexConn) CloseRead() error            { return c.r.Close() }
func (c *duplexConn) SetDeadline(time.Time) error { return nil }
func (c *duplexConn) touch()                      {}

func (c *duplexConn) SetReadDeadline(time.Time) error  { return nil }
func (c *duplexConn) SetWriteDeadline(time.Time) error { return nil }

type tpConn struct {
	*duplexConn
	local, remote netip.AddrPort
}

func (c *tpConn) LocalAddr() netip.AddrPort  { return c.local }
func (c *tpConn) RemoteAddr() netip.AddrPort { return c.remote }

type pipeTPConn struct {
	net.Conn
	local, remote netip.AddrPort
}

func (c *pipeTPConn) CloseWrite() error { return nil }
func (c *pipeTPConn) CloseRead() error  { return nil }

func (c *pipeTPConn) LocalAddr() netip.AddrPort  { return c.local }
func (c *pipeTPConn) RemoteAddr() netip.AddrPort { return c.remote }

type fakeAddr string

func (a fakeAddr) Network() string { return "tcp" }
func (a fakeAddr) String() string  { return string(a) }

type stdConn struct {
	*duplexConn
}

func (c *stdConn) LocalAddr() net.Addr  { return fakeAddr("local") }
func (c *stdConn) RemoteAddr() net.Addr { return fakeAddr("remote") }

type fakeListener struct {
	addr   netip.AddrPort
	ch     chan tcpterm.Conn
	done   chan struct{}
	once   sync.Once
	closed atomic.Bool
}

func newFakeListener(addr netip.AddrPort) *fakeListener {
	return &fakeListener{addr: addr, ch: make(chan tcpterm.Conn, 8), done: make(chan struct{})}
}

func (l *fakeListener) Accept(ctx context.Context) (tcpterm.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (l *fakeListener) Close() error {
	l.closed.Store(true)
	l.once.Do(func() { close(l.done) })
	return nil
}
func (l *fakeListener) Addr() netip.AddrPort { return l.addr }

type fakeStack struct {
	mu        sync.Mutex
	listeners map[netip.AddrPort]*fakeListener
	sink      func(*pkt.Buffer) error
}

func (s *fakeStack) Listen(addr netip.AddrPort) (tcpterm.Listener, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.listeners == nil {
		s.listeners = make(map[netip.AddrPort]*fakeListener)
	}
	if _, dup := s.listeners[addr]; dup {
		return nil, errors.New("address already in use")
	}
	l := newFakeListener(addr)
	s.listeners[addr] = l
	return l, nil
}
func (s *fakeStack) Dial(context.Context, netip.AddrPort, netip.AddrPort) (tcpterm.Conn, error) {
	return nil, errors.New("not used")
}
func (s *fakeStack) Match(tcpterm.Tuple) bool             { return false }
func (s *fakeStack) Inject(*pkt.Buffer) error             { return nil }
func (s *fakeStack) SetSink(sink func(*pkt.Buffer) error) { s.sink = sink }
func (s *fakeStack) Stats() tcpterm.Stats                 { return tcpterm.Stats{} }
func (s *fakeStack) Close(context.Context) error          { return nil }
func (s *fakeStack) listener(addr netip.AddrPort) *fakeListener {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listeners[addr]
}

type fakeDialer struct {
	mu       sync.Mutex
	calls    []string
	networks []string
	conns    chan net.Conn
	fn       func(ctx context.Context, network, addr string) (net.Conn, error)
}

func (d *fakeDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	d.mu.Lock()
	d.calls = append(d.calls, addr)
	d.networks = append(d.networks, network)
	d.mu.Unlock()
	if d.fn != nil {
		return d.fn(ctx, network, addr)
	}
	if d.conns != nil {
		select {
		case c := <-d.conns:
			return c, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, errors.New("no dial target")
}

func (d *fakeDialer) callsSnapshot() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.calls...)
}

func (d *fakeDialer) networksSnapshot() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.networks...)
}

type fakePublisher struct {
	mu         sync.Mutex
	published  []Spec
	unpub      []Spec
	failLeft   int
	failAlways bool
}

func (p *fakePublisher) Publish(ctx context.Context, spec Spec) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.failAlways || p.failLeft > 0 {
		if p.failLeft > 0 {
			p.failLeft--
		}
		return errors.New("publish failed")
	}
	p.published = append(p.published, spec)
	return nil
}
func (p *fakePublisher) Unpublish(ctx context.Context, spec Spec) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.unpub = append(p.unpub, spec)
	return nil
}

type fakeNetListener struct {
	ch     chan net.Conn
	done   chan struct{}
	once   sync.Once
	closed atomic.Bool
}

func (l *fakeNetListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}
func (l *fakeNetListener) Close() error {
	l.closed.Store(true)
	l.once.Do(func() { close(l.done) })
	return nil
}
func (l *fakeNetListener) Addr() net.Addr { return fakeAddr("remote") }

type fakeRemote struct {
	mu  sync.Mutex
	ls  map[string]*fakeNetListener
	err error
}

func (r *fakeRemote) Listen(ctx context.Context, spec Spec) (net.Listener, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.err != nil {
		return nil, r.err
	}
	l := &fakeNetListener{ch: make(chan net.Conn, 8), done: make(chan struct{})}
	if r.ls == nil {
		r.ls = make(map[string]*fakeNetListener)
	}
	r.ls[spec.ID] = l
	return l, nil
}
func (r *fakeRemote) Dial(context.Context, Spec) (net.Conn, error) {
	return nil, errors.New("not used")
}
func (r *fakeRemote) listener(id string) *fakeNetListener {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ls[id]
}

func mustAddrPort(t *testing.T, s string) netip.AddrPort {
	t.Helper()
	ap, err := netip.ParseAddrPort(s)
	if err != nil {
		t.Fatalf("ParseAddrPort(%q): %v", s, err)
	}
	return ap
}

func localSpec(t *testing.T, id, bind, target string, enabled bool) Spec {
	t.Helper()
	return Spec{
		ID:        id,
		Direction: LocalForward,
		Proto:     "tcp",
		Bind:      mustAddrPort(t, bind),
		Target:    target,
		Enabled:   enabled,
	}
}

func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestSpecValidationAndDuplicateErrors(t *testing.T) {
	base := localSpec(t, "web", "127.0.0.1:8080", "10.0.0.2:80", true)
	bad := []Spec{
		{ID: "", Direction: LocalForward, Bind: base.Bind, Target: base.Target, Enabled: true},
		{ID: "x", Direction: Direction(9), Bind: base.Bind, Target: base.Target, Enabled: true},
		{ID: "x", Direction: LocalForward, Proto: "udp", Bind: base.Bind, Target: base.Target, Enabled: true},
		{ID: "x", Direction: LocalForward, Bind: netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), 0), Target: base.Target, Enabled: true},
		{ID: "x", Direction: LocalForward, Bind: base.Bind, Target: "", Enabled: true},
		{ID: "x", Direction: LocalForward, Bind: base.Bind, Target: "unix:relative.sock", Enabled: true},
		{ID: "x", Direction: LocalForward, Bind: base.Bind, Target: "unix:/tmp/bad\x00sock", Enabled: true},
		{ID: "x", Direction: LocalForward, Bind: base.Bind, Target: "10.0.0.2:0", Enabled: true},
		{ID: "x", Direction: LocalForward, Bind: base.Bind, Target: base.Target, IdleTimeout: -time.Second, Enabled: true},
		{ID: "x", Direction: LocalForward, Bind: base.Bind, Target: base.Target, MaxConns: -1, Enabled: true},
	}
	for i, s := range bad {
		if _, err := normalizeSpec(s); !errors.Is(err, ErrInvalidSpec) {
			t.Errorf("case %d: normalizeSpec err = %v, want ErrInvalidSpec", i, err)
		}
	}
	if got, err := normalizeSpec(Spec{ID: " web ", Direction: LocalForward, Proto: " TCP ", Bind: mustAddrPort(t, "[::ffff:127.0.0.1]:8080"), Target: " 10.0.0.2:80 ", Enabled: true}); err != nil {
		t.Fatalf("normalizeSpec valid: %v", err)
	} else if got.ID != "web" || got.Proto != "tcp" || got.Target != "10.0.0.2:80" || got.Bind.Addr().Is4In6() {
		t.Fatalf("normalized spec = %+v", got)
	}
	if got, err := normalizeSpec(Spec{ID: " sock ", Direction: LocalForward, Bind: base.Bind, Target: "  unix:/tmp/fwdstack.sock ", Enabled: true}); err != nil {
		t.Fatalf("normalizeSpec unix target: %v", err)
	} else if got.ID != "sock" || got.Target != "unix:/tmp/fwdstack.sock" || got.Proto != "tcp" {
		t.Fatalf("normalized unix spec = %+v", got)
	}

	st := &fakeStack{}
	m := NewManager(config.Default(), st, &fakeDialer{}, nil)
	ctx := context.Background()
	dup := []Spec{base, base}
	if err := m.Apply(ctx, dup); !errors.Is(err, ErrInvalidSpec) || !strings.Contains(err.Error(), "duplicate id") {
		t.Fatalf("duplicate id Apply err = %v", err)
	}
	dupBind := []Spec{base, localSpec(t, "web2", "127.0.0.1:8080", "10.0.0.2:81", true)}
	if err := m.Apply(ctx, dupBind); !errors.Is(err, ErrInvalidSpec) || !strings.Contains(err.Error(), "duplicate bind") {
		t.Fatalf("duplicate bind Apply err = %v", err)
	}
	dupDisabled := []Spec{base, localSpec(t, "web2", "127.0.0.1:8080", "10.0.0.2:81", false)}
	if err := m.Apply(ctx, dupDisabled); !errors.Is(err, ErrInvalidSpec) || !strings.Contains(err.Error(), "duplicate bind") {
		t.Fatalf("duplicate bind with disabled Apply err = %v, want ErrInvalidSpec", err)
	}
	if got := m.Status(); len(got) != 0 {
		t.Fatalf("invalid Apply mutated status: %+v", got)
	}
	if err := m.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := m.Apply(ctx, nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("Apply after Close = %v, want ErrClosed", err)
	}
	if err := m.Close(ctx); err != nil {
		t.Fatalf("second Close = %v, want nil", err)
	}
}

func TestMissingDependencyReportsStatusAndError(t *testing.T) {
	ctx := context.Background()
	m := NewManager(config.Default(), nil, nil, nil)
	spec := localSpec(t, "web", "127.0.0.1:8080", "10.0.0.2:80", true)
	err := m.Apply(ctx, []Spec{spec})
	if !errors.Is(err, ErrMissingDependency) {
		t.Fatalf("local without stack err = %v, want ErrMissingDependency", err)
	}
	st := m.Status()
	if len(st) != 1 || st[0].Listening || !strings.Contains(st[0].LastError, "tcpterm stack") {
		t.Fatalf("status after missing stack = %+v", st)
	}
	remote := spec
	remote.ID = "ssh"
	remote.Direction = RemoteForward
	remote.Bind = mustAddrPort(t, "127.0.0.1:9000")
	err = m.Apply(ctx, []Spec{remote})
	if !errors.Is(err, ErrMissingDependency) || !strings.Contains(err.Error(), "RemoteTransport") {
		t.Fatalf("remote without transport err = %v, want ErrMissingDependency", err)
	}
	_ = m.Close(ctx)
}

func TestLocalForwardBidirectionalHalvesAndStatus(t *testing.T) {
	st := &fakeStack{}
	inPair, peer := newDuplexPair()
	dTarget, target := newDuplexPair()
	d := &fakeDialer{conns: make(chan net.Conn, 1)}
	d.conns <- &stdConn{duplexConn: dTarget}
	pub := &fakePublisher{}
	m := NewManager(config.Default(), st, d, pub)
	ctx := context.Background()
	spec := localSpec(t, "web", "127.0.0.1:8080", "10.0.0.2:80", true)
	if err := m.Apply(ctx, []Spec{spec}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	l := st.listener(spec.Bind)
	if l == nil {
		t.Fatal("stack did not receive Listen")
	}
	tp := &tpConn{duplexConn: inPair, local: spec.Bind, remote: mustAddrPort(t, "10.0.0.2:40000")}
	l.ch <- tp

	waitFor(t, 2*time.Second, "dial", func() bool { return len(d.callsSnapshot()) == 1 })
	if calls := d.callsSnapshot(); calls[0] != "10.0.0.2:80" {
		t.Fatalf("dial target = %q", calls[0])
	}
	waitFor(t, 2*time.Second, "status active", func() bool {
		s := m.Status()
		return len(s) == 1 && s[0].Listening && s[0].Active == 1
	})

	go func() { _, _ = peer.Write([]byte("hello-portmap")) }()
	buf := make([]byte, 32)
	_ = target.SetDeadline(time.Now().Add(2 * time.Second))
	n, err := target.Read(buf)
	if err != nil || string(buf[:n]) != "hello-portmap" {
		t.Fatalf("target read = %q, %v", buf[:n], err)
	}
	go func() { _, _ = target.Write([]byte("world")) }()
	_ = peer.SetDeadline(time.Now().Add(2 * time.Second))
	n, err = peer.Read(buf)
	if err != nil || string(buf[:n]) != "world" {
		t.Fatalf("peer read = %q, %v", buf[:n], err)
	}

	// Half-close: peer FIN must reach target as EOF, while target can still
	// send its final bytes back to peer.
	if err := peer.CloseWrite(); err != nil {
		t.Fatalf("peer CloseWrite: %v", err)
	}
	_ = target.SetDeadline(time.Now().Add(2 * time.Second))
	if n, err := target.Read(buf); n != 0 || err != io.EOF {
		t.Fatalf("target EOF = %d, %v", n, err)
	}
	go func() { _, _ = target.Write([]byte("last")) }()
	_ = peer.SetDeadline(time.Now().Add(2 * time.Second))
	n, err = peer.Read(buf)
	if err != nil || string(buf[:n]) != "last" {
		t.Fatalf("peer last read = %q, %v", buf[:n], err)
	}
	_ = target.CloseWrite()
	_ = peer.SetDeadline(time.Now().Add(2 * time.Second))
	if n, err := peer.Read(buf); n != 0 || err != io.EOF {
		t.Fatalf("peer EOF = %d, %v", n, err)
	}

	waitFor(t, 2*time.Second, "status inactive", func() bool {
		s := m.Status()
		return len(s) == 1 && s[0].Active == 0
	})
	stats := m.Stats()
	if stats.Accepts != 1 || stats.Dialed != 1 || stats.Active != 0 || stats.Bytes < uint64(len("hello-portmapworldlast")) || stats.Errors != 0 || stats.Rejected != 0 {
		t.Fatalf("Stats = %+v", stats)
	}

	if err := m.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !l.closed.Load() {
		t.Fatal("Close did not close stack listener")
	}
	if len(pub.unpub) != 1 || pub.unpub[0].ID != "web" {
		t.Fatalf("Unpublish calls = %+v", pub.unpub)
	}
	s := m.Status()
	if len(s) != 1 || s[0].Listening {
		t.Fatalf("Status after Close = %+v", s)
	}
}

func TestMaxConnsRejectsWithoutDialing(t *testing.T) {
	st := &fakeStack{}
	p1In, p1Peer := newDuplexPair()
	defer p1Peer.Close()
	p2In, p2Peer := newDuplexPair()
	defer p2Peer.Close()
	d1, d1Target := newDuplexPair()
	defer d1Target.Close()
	d := &fakeDialer{conns: make(chan net.Conn, 1)}
	d.conns <- &stdConn{duplexConn: d1}
	m := NewManager(config.Default(), st, d, nil)
	ctx := context.Background()
	spec := localSpec(t, "web", "127.0.0.1:8080", "10.0.0.2:80", true)
	spec.MaxConns = 1
	if err := m.Apply(ctx, []Spec{spec}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	l := st.listener(spec.Bind)
	l.ch <- &tpConn{duplexConn: p1In, local: spec.Bind, remote: mustAddrPort(t, "10.0.0.2:40000")}
	waitFor(t, 2*time.Second, "first dial", func() bool { return len(d.callsSnapshot()) == 1 })
	l.ch <- &tpConn{duplexConn: p2In, local: spec.Bind, remote: mustAddrPort(t, "10.0.0.2:40001")}
	waitFor(t, 2*time.Second, "rejection", func() bool { return m.Stats().Rejected == 1 })
	stats := m.Stats()
	if stats.Accepts != 2 || stats.Dialed != 1 || stats.Rejected != 1 || stats.Active != 1 {
		t.Fatalf("Stats = %+v", stats)
	}
	// The rejected connection must have been closed.
	_ = p2Peer.SetDeadline(time.Now().Add(time.Second))
	if _, err := p2Peer.Read(make([]byte, 1)); err == nil {
		t.Fatal("rejected connection stayed open")
	}
	if calls := d.callsSnapshot(); len(calls) != 1 {
		t.Fatalf("dial calls = %v, want only one", calls)
	}
	_ = p1Peer.Close()
	_ = d1Target.Close()
	waitFor(t, 2*time.Second, "first connector closed", func() bool { return m.Stats().Active == 0 })
	_ = m.Close(ctx)
}

func TestDialFailureAndLastError(t *testing.T) {
	st := &fakeStack{}
	inPair, peer := newDuplexPair()
	defer peer.Close()
	d := &fakeDialer{fn: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("connection refused")
	}}
	m := NewManager(config.Default(), st, d, nil)
	ctx := context.Background()
	spec := localSpec(t, "web", "127.0.0.1:8080", "10.0.0.2:80", true)
	if err := m.Apply(ctx, []Spec{spec}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	st.listener(spec.Bind).ch <- &tpConn{duplexConn: inPair, local: spec.Bind, remote: mustAddrPort(t, "10.0.0.2:40000")}
	waitFor(t, 2*time.Second, "dial error", func() bool { return m.Stats().Errors == 1 })
	stats := m.Stats()
	if stats.Accepts != 1 || stats.Dialed != 0 || stats.Active != 0 {
		t.Fatalf("Stats = %+v", stats)
	}
	stt := m.Status()
	if len(stt) != 1 || !strings.Contains(stt[0].LastError, "connection refused") {
		t.Fatalf("Status = %+v", stt)
	}
	_ = peer.SetDeadline(time.Now().Add(time.Second))
	if _, err := peer.Read(make([]byte, 1)); err == nil {
		t.Fatal("inbound connection stayed open after dial failure")
	}
	_ = m.Close(ctx)
}

func TestPublishRetryFailureReconcileAndUpdate(t *testing.T) {
	st := &fakeStack{}
	d := &fakeDialer{fn: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("not dialed")
	}}
	pub := &fakePublisher{failLeft: 2}
	m := NewManager(config.Default(), st, d, pub)
	ctx := context.Background()
	spec := localSpec(t, "web", "127.0.0.1:8080", "10.0.0.2:80", true)
	if err := m.Apply(ctx, []Spec{spec}); err != nil {
		t.Fatalf("Apply with retry: %v", err)
	}
	if len(pub.published) != 1 || pub.published[0].ID != "web" {
		t.Fatalf("published = %+v", pub.published)
	}
	l1 := st.listener(spec.Bind)
	if l1 == nil {
		t.Fatal("listen not called")
	}

	// Same spec is a no-op: no extra publish and same listener.
	if err := m.Apply(ctx, []Spec{spec}); err != nil {
		t.Fatalf("idempotent Apply: %v", err)
	}
	if len(pub.published) != 1 || st.listener(spec.Bind) != l1 {
		t.Fatalf("idempotent Apply changed state: published=%d", len(pub.published))
	}

	// Target change on the same bind updates in place and republishes.
	updated := spec
	updated.Target = "10.0.0.3:81"
	if err := m.Apply(ctx, []Spec{updated}); err != nil {
		t.Fatalf("update Apply: %v", err)
	}
	if st.listener(spec.Bind) != l1 || l1.closed.Load() {
		t.Fatal("in-place update replaced listener")
	}
	if len(pub.published) != 2 || pub.published[1].Target != "10.0.0.3:81" {
		t.Fatalf("published after update = %+v", pub.published)
	}
	if got := m.Status()[0].Spec.Target; got != "10.0.0.3:81" {
		t.Fatalf("status target = %q", got)
	}

	// Disabling stops and unpublishes but keeps a status row.
	disabled := updated
	disabled.Enabled = false
	if err := m.Apply(ctx, []Spec{disabled}); err != nil {
		t.Fatalf("disable Apply: %v", err)
	}
	if !l1.closed.Load() {
		t.Fatal("disable did not close listener")
	}
	if len(pub.unpub) != 1 || pub.unpub[0].ID != "web" {
		t.Fatalf("unpublish after disable = %+v", pub.unpub)
	}
	stt := m.Status()
	if len(stt) != 1 || stt[0].Listening || stt[0].Spec.Enabled {
		t.Fatalf("status after disable = %+v", stt)
	}

	// Re-enabling with a new bind creates a new listener; removing drops it.
	rebind := disabled
	rebind.Enabled = true
	rebind.Bind = mustAddrPort(t, "127.0.0.1:8081")
	if err := m.Apply(ctx, []Spec{rebind}); err != nil {
		t.Fatalf("re-enable Apply: %v", err)
	}
	l2 := st.listener(rebind.Bind)
	if l2 == nil || l2.closed.Load() {
		t.Fatal("re-enabled bind not listening")
	}
	if err := m.Apply(ctx, nil); err != nil {
		t.Fatalf("remove Apply: %v", err)
	}
	if !l2.closed.Load() || len(m.Status()) != 0 {
		t.Fatalf("remove left listener/status: closed=%v status=%+v", l2.closed.Load(), m.Status())
	}

	// Permanent publish failure records LastError and leaves no listener.
	pub.FailAlwaysForTest()
	failSpec := localSpec(t, "badpub", "127.0.0.1:8090", "10.0.0.2:80", true)
	if err := m.Apply(ctx, []Spec{failSpec}); err == nil || !strings.Contains(err.Error(), "publish failed") {
		t.Fatalf("Apply permanent publish failure = %v", err)
	}
	if l := st.listener(failSpec.Bind); l != nil && !l.closed.Load() {
		t.Fatal("failed publish left listener open")
	}
	stt = m.Status()
	if len(stt) != 1 || stt[0].Listening || !strings.Contains(stt[0].LastError, "publish failed") {
		t.Fatalf("status after publish failure = %+v", stt)
	}
	_ = m.Close(ctx)
}

func (p *fakePublisher) FailAlwaysForTest() {
	p.mu.Lock()
	p.failAlways = true
	p.mu.Unlock()
}

func TestUnexpectedAcceptFailureMarksNotListening(t *testing.T) {
	st := &fakeStack{}
	m := NewManager(config.Default(), st, &fakeDialer{}, nil)
	ctx := context.Background()
	spec := localSpec(t, "web", "127.0.0.1:8080", "10.0.0.2:80", true)
	if err := m.Apply(ctx, []Spec{spec}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	l := st.listener(spec.Bind)
	// Closing the listener behind the manager's back simulates an unexpected
	// permanent Accept error while the mapping is still nominally active.
	_ = l.Close()
	waitFor(t, 2*time.Second, "accept failure", func() bool { return m.Stats().Errors == 1 })
	stt := m.Status()
	if len(stt) != 1 || stt[0].Listening || !strings.Contains(stt[0].LastError, "closed") {
		t.Fatalf("Status after fatal accept error = %+v", stt)
	}
	if err := m.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := m.Stats().Errors; got != 1 {
		t.Fatalf("Close after failed accept incremented Errors to %d, want 1", got)
	}
}

func TestRemoteForwardUsesTransportAndDialer(t *testing.T) {
	rIn, peer := newDuplexPair()
	dTarget, target := newDuplexPair()
	rt := &fakeRemote{}
	d := &fakeDialer{conns: make(chan net.Conn, 1)}
	d.conns <- &stdConn{duplexConn: dTarget}
	m := NewManager(config.Default(), nil, d, nil, rt)
	ctx := context.Background()
	spec := Spec{
		ID:        "ssh",
		Direction: RemoteForward,
		Proto:     "tcp",
		Bind:      mustAddrPort(t, "0.0.0.0:9000"),
		Target:    "127.0.0.1:22",
		Enabled:   true,
	}
	if err := m.Apply(ctx, []Spec{spec}); err != nil {
		t.Fatalf("Apply remote: %v", err)
	}
	l := rt.listener("ssh")
	if l == nil {
		t.Fatal("RemoteTransport.Listen not called")
	}
	l.ch <- &stdConn{duplexConn: rIn}
	waitFor(t, 2*time.Second, "remote dial", func() bool { return len(d.callsSnapshot()) == 1 })
	go func() { _, _ = peer.Write([]byte("remote-ok")) }()
	buf := make([]byte, 16)
	_ = target.SetDeadline(time.Now().Add(2 * time.Second))
	n, err := target.Read(buf)
	if err != nil || string(buf[:n]) != "remote-ok" {
		t.Fatalf("remote target read = %q, %v", buf[:n], err)
	}
	_ = peer.CloseWrite()
	_ = target.SetDeadline(time.Now().Add(2 * time.Second))
	if n, err := target.Read(buf); n != 0 || err != io.EOF {
		t.Fatalf("remote EOF = %d, %v", n, err)
	}
	_ = target.CloseWrite()
	waitFor(t, 2*time.Second, "remote connector closed", func() bool { return m.Stats().Active == 0 })
	_ = m.Close(ctx)
	if !l.closed.Load() {
		t.Fatal("Close did not close remote listener")
	}
}

func TestIdleTimeoutClosesActiveRelay(t *testing.T) {
	st := &fakeStack{}
	a, b := net.Pipe()
	da, db := net.Pipe()
	d := &fakeDialer{fn: func(context.Context, string, string) (net.Conn, error) { return da, nil }}
	m := NewManager(config.Default(), st, d, nil)
	ctx := context.Background()
	spec := localSpec(t, "web", "127.0.0.1:8080", "10.0.0.2:80", true)
	spec.IdleTimeout = 30 * time.Millisecond
	if err := m.Apply(ctx, []Spec{spec}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	st.listener(spec.Bind).ch <- &pipeTPConn{Conn: a, local: spec.Bind, remote: mustAddrPort(t, "10.0.0.2:40000")}
	waitFor(t, 2*time.Second, "active before idle", func() bool { return m.Stats().Active == 1 })
	waitFor(t, 2*time.Second, "idle close", func() bool { return m.Stats().Active == 0 })
	if got := m.Stats().Errors; got == 0 {
		t.Fatalf("idle timeout Errors = %d, want > 0", got)
	}
	// Both sides must be closed.
	_ = b.SetDeadline(time.Now().Add(time.Second))
	if _, err := b.Read(make([]byte, 1)); err == nil {
		t.Fatal("inbound pipe stayed open after idle timeout")
	}
	_ = db.SetDeadline(time.Now().Add(time.Second))
	if _, err := db.Read(make([]byte, 1)); err == nil {
		t.Fatal("target pipe stayed open after idle timeout")
	}
	_ = m.Close(ctx)
}

func TestCloseDeadlineForcesActiveConnectionAndReturnsError(t *testing.T) {
	st := &fakeStack{}
	inPair, peer := newDuplexPair()
	defer peer.Close()
	dTarget, _ := newDuplexPair()
	d := &fakeDialer{conns: make(chan net.Conn, 1)}
	d.conns <- &stdConn{duplexConn: dTarget}
	m := NewManager(config.Default(), st, d, nil)
	spec := localSpec(t, "web", "127.0.0.1:8080", "10.0.0.2:80", true)
	if err := m.Apply(context.Background(), []Spec{spec}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	st.listener(spec.Bind).ch <- &tpConn{duplexConn: inPair, local: spec.Bind, remote: mustAddrPort(t, "10.0.0.2:40000")}
	waitFor(t, 2*time.Second, "active", func() bool { return m.Stats().Active == 1 })
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	err := m.Close(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Close with short deadline = %v, want DeadlineExceeded", err)
	}
	waitFor(t, 2*time.Second, "forced close", func() bool { return m.Stats().Active == 0 })
	if got := m.Stats().Errors; got == 0 {
		t.Fatalf("forced close Errors = %d, want > 0", got)
	}
}

func TestApplyCanceledPublishContext(t *testing.T) {
	st := &fakeStack{}
	pub := &blockingPublisher{}
	m := NewManager(config.Default(), st, &fakeDialer{}, pub)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	spec := localSpec(t, "web", "127.0.0.1:8080", "10.0.0.2:80", true)
	err := m.Apply(ctx, []Spec{spec})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Apply canceled publish = %v, want DeadlineExceeded", err)
	}
	if l := st.listener(spec.Bind); l == nil || !l.closed.Load() {
		t.Fatal("canceled publish left the listener open")
	}
	_ = m.Close(context.Background())
}

type blockingPublisher struct{}

func (blockingPublisher) Publish(ctx context.Context, spec Spec) error {
	<-ctx.Done()
	return ctx.Err()
}
func (blockingPublisher) Unpublish(context.Context, Spec) error { return nil }

func TestUnixTargetUsesUnixDialNetwork(t *testing.T) {
	st := &fakeStack{}
	inPair, peer := newDuplexPair()
	dTarget, target := newDuplexPair()
	d := &fakeDialer{conns: make(chan net.Conn, 1)}
	d.conns <- &stdConn{duplexConn: dTarget}
	m := NewManager(config.Default(), st, d, nil)
	ctx := context.Background()
	spec := localSpec(t, "sock", "127.0.0.1:8080", "unix:/tmp/fwdstack-local.sock", true)
	if err := m.Apply(ctx, []Spec{spec}); err != nil {
		t.Fatalf("Apply: %v", err)
	}
	l := st.listener(spec.Bind)
	if l == nil {
		t.Fatal("stack did not receive Listen")
	}
	l.ch <- &tpConn{duplexConn: inPair, local: spec.Bind, remote: mustAddrPort(t, "10.0.0.2:40000")}

	waitFor(t, 2*time.Second, "unix dial", func() bool { return len(d.callsSnapshot()) == 1 })
	if calls := d.callsSnapshot(); calls[0] != "/tmp/fwdstack-local.sock" {
		t.Fatalf("dial address = %q, want unix socket path", calls[0])
	}
	if nets := d.networksSnapshot(); len(nets) != 1 || nets[0] != "unix" {
		t.Fatalf("dial networks = %v, want [unix]", nets)
	}
	go func() { _, _ = peer.Write([]byte("via-unix")) }()
	buf := make([]byte, 32)
	_ = target.SetDeadline(time.Now().Add(2 * time.Second))
	n, err := target.Read(buf)
	if err != nil || string(buf[:n]) != "via-unix" {
		t.Fatalf("unix target read = %q, %v", buf[:n], err)
	}
	_ = peer.Close()
	_ = target.Close()
	waitFor(t, 2*time.Second, "relay drain", func() bool { return m.Stats().Active == 0 })
	if err := m.Close(ctx); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

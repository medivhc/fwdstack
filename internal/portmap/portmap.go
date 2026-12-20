// Package portmap implements -L/-R TCP port mappings and their lifecycle.
package portmap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/tcpterm"
)

// Direction selects local (-L) or remote (-R) forwarding.
type Direction uint8

const (
	LocalForward  Direction = iota // -L
	RemoteForward                  // -R
)

// Spec is one declarative port mapping.
type Spec struct {
	ID          string
	Direction   Direction
	Proto       string // "tcp"
	Bind        netip.AddrPort
	Target      string
	IdleTimeout time.Duration
	MaxConns    int
	Enabled     bool
}

// Status reports the runtime state of a Spec.
type Status struct {
	Spec      Spec
	Listening bool
	Active    int
	LastError string
}

// Stats aggregates counters across all mappings owned by a Manager.
type Stats struct {
	Accepts  uint64
	Dialed   uint64
	Active   int64
	Bytes    uint64
	Errors   uint64
	Rejected uint64
}

// Manager reconciles the desired set of port mappings.
type Manager interface {
	Apply(ctx context.Context, specs []Spec) error
	Status() []Status
	Stats() Stats
	Close(ctx context.Context) error
}

// Dialer opens outbound connections to mapping targets.
type Dialer interface {
	DialContext(ctx context.Context, network, addr string) (net.Conn, error)
}

// Publisher publishes mappings to the nexus network.
type Publisher interface {
	Publish(ctx context.Context, spec Spec) error
	Unpublish(ctx context.Context, spec Spec) error
}

// RemoteTransport is implemented by the nexus adapter for -R mappings.
type RemoteTransport interface {
	Listen(ctx context.Context, spec Spec) (net.Listener, error)
	Dial(ctx context.Context, spec Spec) (net.Conn, error)
}

var (
	// ErrInvalidSpec reports a malformed mapping specification.
	ErrInvalidSpec = errors.New("portmap: invalid spec")
	// ErrMissingDependency reports a mapping that needs a collaborator that
	// was not supplied to NewManager.
	ErrMissingDependency = errors.New("portmap: missing dependency")
	// ErrClosed reports use of a manager after Close.
	ErrClosed = errors.New("portmap: closed")
)

const (
	defaultIdleTimeout = 5 * time.Minute
	defaultDialTimeout = 10 * time.Second
	publishAttempts    = 3
	publishRetryDelay  = 10 * time.Millisecond
	copyBufferSize     = 32 << 10
)

// manager is the default port mapping manager.
type manager struct {
	cfg config.Config
	st  tcpterm.Stack
	d   Dialer
	pub Publisher
	rt  RemoteTransport

	applyMu sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc

	mu     sync.RWMutex
	states map[string]*mapping
	closed bool
	wg     sync.WaitGroup // accept-loop goroutines (one per active mapping)

	counter struct {
		accepts  atomic.Uint64
		dialed   atomic.Uint64
		active   atomic.Int64
		bytes    atomic.Uint64
		errors   atomic.Uint64
		rejected atomic.Uint64
	}
}

// NewManager returns a port mapping manager. An optional RemoteTransport is
// required only for enabled -R mappings; omitting it leaves -R unavailable
// with an explicit ErrMissingDependency error.
func NewManager(cfg config.Config, st tcpterm.Stack, d Dialer, pub Publisher, rt ...RemoteTransport) Manager {
	if d == nil {
		d = &net.Dialer{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &manager{
		cfg:    cfg,
		st:     st,
		d:      d,
		pub:    pub,
		ctx:    ctx,
		cancel: cancel,
		states: make(map[string]*mapping),
	}
	if len(rt) > 0 {
		m.rt = rt[0]
	}
	return m
}

type mapping struct {
	mgr *manager
	id  string

	mu       sync.RWMutex
	spec     Spec
	listener acceptListener
	lastErr  string
	conns    map[halfConn]struct{}
	stopped  bool

	listening atomic.Bool
	active    atomic.Int64
	cancel    context.CancelFunc
	done      chan struct{}
	wg        sync.WaitGroup // relay goroutines for accepted connections
}

func (mp *mapping) currentSpec() Spec {
	mp.mu.RLock()
	s := mp.spec
	mp.mu.RUnlock()
	return s
}

func (mp *mapping) setSpec(s Spec, clearErr bool) {
	mp.mu.Lock()
	mp.spec = s
	if clearErr {
		mp.lastErr = ""
	}
	mp.mu.Unlock()
}

func (mp *mapping) setLastErr(err error) {
	if err == nil {
		return
	}
	mp.mu.Lock()
	mp.lastErr = err.Error()
	mp.mu.Unlock()
}

func (mp *mapping) status() Status {
	mp.mu.RLock()
	spec := mp.spec
	lastErr := mp.lastErr
	mp.mu.RUnlock()
	return Status{
		Spec:      spec,
		Listening: mp.listening.Load(),
		Active:    int(mp.active.Load()),
		LastError: lastErr,
	}
}

// acceptListener unifies tcpterm.Listener and net.Listener behind a
// context-aware Accept that returns halfConn.
type acceptListener interface {
	Accept(ctx context.Context) (halfConn, error)
	Close() error
}

type halfConn interface {
	io.Reader
	io.Writer
	Close() error
	CloseWrite() error
	CloseRead() error
	SetDeadline(time.Time) error
}

type localListener struct{ l tcpterm.Listener }

func (l localListener) Accept(ctx context.Context) (halfConn, error) {
	c, err := l.l.Accept(ctx)
	if err != nil {
		return nil, err
	}
	return c, nil
}
func (l localListener) Close() error { return l.l.Close() }

type netConnAdapter struct{ net.Conn }

func (c netConnAdapter) CloseWrite() error {
	if hc, ok := c.Conn.(interface{ CloseWrite() error }); ok {
		return hc.CloseWrite()
	}
	return c.Conn.Close()
}

func (c netConnAdapter) CloseRead() error {
	if hc, ok := c.Conn.(interface{ CloseRead() error }); ok {
		return hc.CloseRead()
	}
	return nil
}

type netListener struct {
	l   net.Listener
	ctx context.Context
}

func (l netListener) Accept(ctx context.Context) (halfConn, error) {
	type result struct {
		c   net.Conn
		err error
	}
	ch := make(chan result, 1)
	go func() {
		c, err := l.l.Accept()
		ch <- result{c: c, err: err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			return nil, r.err
		}
		return netConnAdapter{Conn: r.c}, nil
	case <-ctx.Done():
		_ = l.l.Close()
		return nil, ctx.Err()
	}
}
func (l netListener) Close() error { return l.l.Close() }

func normalizeSpec(s Spec) (Spec, error) {
	s.ID = strings.TrimSpace(s.ID)
	if s.ID == "" {
		return Spec{}, fmt.Errorf("%w: id must not be empty", ErrInvalidSpec)
	}
	switch s.Direction {
	case LocalForward, RemoteForward:
	default:
		return Spec{}, fmt.Errorf("%w: %s: unsupported direction %d", ErrInvalidSpec, s.ID, s.Direction)
	}
	s.Proto = strings.ToLower(strings.TrimSpace(s.Proto))
	if s.Proto == "" {
		s.Proto = "tcp"
	}
	if s.Proto != "tcp" {
		return Spec{}, fmt.Errorf("%w: %s: unsupported protocol %q", ErrInvalidSpec, s.ID, s.Proto)
	}
	if !s.Bind.IsValid() || s.Bind.Port() == 0 {
		return Spec{}, fmt.Errorf("%w: %s: invalid bind address %q", ErrInvalidSpec, s.ID, s.Bind.String())
	}
	s.Bind = netip.AddrPortFrom(s.Bind.Addr().Unmap(), s.Bind.Port())
	s.Target = strings.TrimSpace(s.Target)
	if err := validateTarget(s.Target); err != nil {
		return Spec{}, fmt.Errorf("%w: %s: %v", ErrInvalidSpec, s.ID, err)
	}
	if s.IdleTimeout < 0 {
		return Spec{}, fmt.Errorf("%w: %s: idle_timeout must be >= 0", ErrInvalidSpec, s.ID)
	}
	if s.MaxConns < 0 {
		return Spec{}, fmt.Errorf("%w: %s: max_conns must be >= 0", ErrInvalidSpec, s.ID)
	}
	return s, nil
}

func validateTarget(target string) error {
	if target == "" {
		return errors.New("target must not be empty")
	}
	lower := strings.ToLower(target)
	if strings.HasPrefix(lower, "unix:") {
		return fmt.Errorf("unsupported target %q (only host:port is supported)", target)
	}
	host, portStr, err := net.SplitHostPort(target)
	if err != nil {
		return fmt.Errorf("invalid target %q: %v", target, err)
	}
	if host == "" {
		return fmt.Errorf("invalid target %q: host must not be empty", target)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("invalid target %q: port must be 1..65535", target)
	}
	return nil
}

// Apply reconciles active listeners with specs.
func (m *manager) Apply(ctx context.Context, specs []Spec) error {
	if ctx == nil {
		ctx = context.Background()
	}
	m.applyMu.Lock()
	defer m.applyMu.Unlock()

	m.mu.RLock()
	closed := m.closed
	m.mu.RUnlock()
	if closed {
		return ErrClosed
	}

	desired := make(map[string]Spec, len(specs))
	binds := make(map[string]string, len(specs))
	var errs []error
	for _, raw := range specs {
		s, err := normalizeSpec(raw)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if _, dup := desired[s.ID]; dup {
			errs = append(errs, fmt.Errorf("%w: duplicate id %q", ErrInvalidSpec, s.ID))
			continue
		}
		key := fmt.Sprintf("%d/%s", s.Direction, s.Bind)
		if prev, dup := binds[key]; dup {
			errs = append(errs, fmt.Errorf("%w: %s: duplicate bind %s (also %q)", ErrInvalidSpec, s.ID, s.Bind, prev))
			continue
		}
		binds[key] = s.ID
		desired[s.ID] = s
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}

	m.mu.RLock()
	current := make(map[string]*mapping, len(m.states))
	for id, mp := range m.states {
		current[id] = mp
	}
	m.mu.RUnlock()

	// Remove mappings no longer present in the desired set.
	for id, mp := range current {
		if _, ok := desired[id]; ok {
			continue
		}
		if err := m.stopMapping(ctx, mp, true); err != nil {
			errs = append(errs, fmt.Errorf("portmap %s: %w", id, err))
		}
		m.mu.Lock()
		if m.states[id] == mp {
			delete(m.states, id)
		}
		m.mu.Unlock()
	}

	for id, want := range desired {
		mp := current[id]
		if mp != nil && mp.listening.Load() {
			old := mp.currentSpec()
			if old == want {
				continue
			}
			if old.Direction == want.Direction && old.Bind == want.Bind && want.Enabled {
				// Same listener endpoint: update the spec in place so existing
				// connections are not interrupted.
				if err := m.publish(ctx, want); err != nil {
					mp.setLastErr(err)
					errs = append(errs, fmt.Errorf("portmap %s: %w", id, err))
					continue
				}
				mp.setSpec(want, true)
				continue
			}
			if want.Enabled {
				next, err := m.startMapping(ctx, want)
				if err != nil {
					mp.setLastErr(err)
					errs = append(errs, fmt.Errorf("portmap %s: %w", id, err))
					continue
				}
				if oldErr := m.stopMapping(ctx, mp, true); oldErr != nil {
					errs = append(errs, fmt.Errorf("portmap %s: %w", id, oldErr))
				}
				m.mu.Lock()
				m.states[id] = next
				m.mu.Unlock()
				continue
			}
			// Desired mapping is disabled: stop the listener and keep a
			// non-listening status entry.
			if err := m.stopMapping(ctx, mp, true); err != nil {
				errs = append(errs, fmt.Errorf("portmap %s: %w", id, err))
			}
			mp.setSpec(want, false)
			continue
		}

		if !want.Enabled {
			if mp == nil {
				mp = &mapping{mgr: m, id: id, spec: want}
			} else {
				mp.setSpec(want, true)
				mp.setLastErr(nil)
			}
			m.mu.Lock()
			m.states[id] = mp
			m.mu.Unlock()
			continue
		}

		next, err := m.startMapping(ctx, want)
		if err != nil {
			state := mp
			if state == nil {
				state = &mapping{mgr: m, id: id, spec: want}
			}
			state.setSpec(want, false)
			state.setLastErr(err)
			m.mu.Lock()
			m.states[id] = state
			m.mu.Unlock()
			errs = append(errs, fmt.Errorf("portmap %s: %w", id, err))
			continue
		}
		m.mu.Lock()
		m.states[id] = next
		m.mu.Unlock()
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

func (m *manager) startMapping(ctx context.Context, spec Spec) (*mapping, error) {
	mctx, cancel := context.WithCancel(m.ctx)
	mp := &mapping{
		mgr:    m,
		id:     spec.ID,
		spec:   spec,
		conns:  make(map[halfConn]struct{}),
		cancel: cancel,
		done:   make(chan struct{}),
	}

	var l acceptListener
	switch spec.Direction {
	case LocalForward:
		if m.st == nil {
			cancel()
			return nil, fmt.Errorf("%w: local mapping requires a tcpterm stack", ErrMissingDependency)
		}
		tl, err := m.st.Listen(spec.Bind)
		if err != nil {
			cancel()
			return nil, fmt.Errorf("listen %s: %w", spec.Bind, err)
		}
		l = localListener{l: tl}
	case RemoteForward:
		if m.rt == nil {
			cancel()
			return nil, fmt.Errorf("%w: remote mapping requires a RemoteTransport", ErrMissingDependency)
		}
		rl, err := m.rt.Listen(mctx, spec)
		if err != nil {
			cancel()
			return nil, fmt.Errorf("remote listen %s: %w", spec.Bind, err)
		}
		l = netListener{l: rl, ctx: mctx}
	default:
		cancel()
		return nil, fmt.Errorf("%w: unsupported direction %d", ErrInvalidSpec, spec.Direction)
	}

	if err := m.publish(ctx, spec); err != nil {
		_ = l.Close()
		cancel()
		return nil, err
	}

	mp.listener = l
	mp.listening.Store(true)
	m.wg.Add(1)
	go mp.acceptLoop(mctx)
	return mp, nil
}

func (m *manager) publish(ctx context.Context, spec Spec) error {
	if m.pub == nil {
		return nil
	}
	var last error
	for i := 0; i < publishAttempts; i++ {
		if err := m.pub.Publish(ctx, spec); err == nil {
			return nil
		} else {
			last = err
		}
		if i+1 < publishAttempts {
			t := time.NewTimer(publishRetryDelay)
			select {
			case <-ctx.Done():
				t.Stop()
				return ctx.Err()
			case <-t.C:
			}
		}
	}
	return fmt.Errorf("publish: %w", last)
}

func (m *manager) unpublish(ctx context.Context, spec Spec) error {
	if m.pub == nil {
		return nil
	}
	return m.pub.Unpublish(ctx, spec)
}

func (mp *mapping) acceptLoop(ctx context.Context) {
	defer mp.mgr.wg.Done()
	defer close(mp.done)
	for {
		c, err := mp.listener.Accept(ctx)
		if err != nil {
			if ctx.Err() != nil || mp.listening.Load() == false {
				return
			}
			mp.setLastErr(err)
			mp.mgr.counter.errors.Add(1)
			if ne, ok := err.(net.Error); ok && ne.Timeout() {
				continue
			}
			mp.listening.Store(false)
			return
		}
		mp.mgr.counter.accepts.Add(1)
		spec := mp.currentSpec()
		if !mp.listening.Load() {
			_ = c.Close()
			mp.mgr.counter.rejected.Add(1)
			continue
		}
		if spec.MaxConns > 0 && mp.active.Load() >= int64(spec.MaxConns) {
			_ = c.Close()
			mp.mgr.counter.rejected.Add(1)
			continue
		}
		mp.active.Add(1)
		mp.mgr.counter.active.Add(1)
		mp.wg.Add(1)
		go func(c halfConn) {
			defer mp.wg.Done()
			defer mp.active.Add(-1)
			defer mp.mgr.counter.active.Add(-1)
			mp.handle(ctx, c)
		}(c)
	}
}

func (mp *mapping) track(conns ...halfConn) bool {
	mp.mu.Lock()
	defer mp.mu.Unlock()
	if mp.stopped {
		return false
	}
	for _, c := range conns {
		mp.conns[c] = struct{}{}
	}
	return true
}

func (mp *mapping) untrack(conns ...halfConn) {
	mp.mu.Lock()
	for _, c := range conns {
		delete(mp.conns, c)
	}
	mp.mu.Unlock()
}

func (mp *mapping) closeConns() {
	mp.mu.Lock()
	conns := make([]halfConn, 0, len(mp.conns))
	for c := range mp.conns {
		conns = append(conns, c)
	}
	mp.mu.Unlock()
	for _, c := range conns {
		_ = c.Close()
	}
}

func (mp *mapping) handle(ctx context.Context, in halfConn) {
	spec := mp.currentSpec()
	if !mp.track(in) {
		_ = in.Close()
		return
	}
	defer mp.untrack(in)

	dialCtx, cancel := context.WithTimeout(ctx, defaultDialTimeout)
	out, err := mp.mgr.d.DialContext(dialCtx, "tcp", spec.Target)
	cancel()
	if err != nil {
		mp.mgr.counter.errors.Add(1)
		mp.setLastErr(err)
		_ = in.Close()
		return
	}
	mp.mgr.counter.dialed.Add(1)
	remote := netConnAdapter{Conn: out}
	if !mp.track(remote) {
		_ = out.Close()
		_ = in.Close()
		return
	}
	defer mp.untrack(remote)

	idle := spec.IdleTimeout
	if idle <= 0 {
		idle = defaultIdleTimeout
	}
	n, rerr := relay(in, remote, idle)
	if n > 0 {
		mp.mgr.counter.bytes.Add(uint64(n))
	}
	if rerr != nil && ctx.Err() == nil && !errors.Is(rerr, net.ErrClosed) {
		mp.mgr.counter.errors.Add(1)
		mp.setLastErr(rerr)
	}
}

type idleHalf struct {
	c       halfConn
	timeout time.Duration
	mu      sync.Mutex
}

func (c *idleHalf) touch() {
	if c.timeout <= 0 {
		return
	}
	c.mu.Lock()
	_ = c.c.SetDeadline(time.Now().Add(c.timeout))
	c.mu.Unlock()
}

func (c *idleHalf) Read(p []byte) (int, error) {
	c.touch()
	n, err := c.c.Read(p)
	if n > 0 {
		c.touch()
	}
	return n, err
}

func (c *idleHalf) Write(p []byte) (int, error) {
	c.touch()
	n, err := c.c.Write(p)
	if n > 0 {
		c.touch()
	}
	return n, err
}

var relayBufPool = sync.Pool{New: func() any {
	b := make([]byte, copyBufferSize)
	return &b
}}

// relay copies bytes in both directions until both sides finish or the idle
// deadline expires, propagating half-close (FIN) instead of closing the whole
// connection on the first EOF.
func relay(a, b halfConn, idle time.Duration) (int64, error) {
	aw := &idleHalf{c: a, timeout: idle}
	bw := &idleHalf{c: b, timeout: idle}
	type result struct {
		n   int64
		err error
	}
	ch := make(chan result, 2)
	copyOne := func(dst io.Writer, src io.Reader, dstRaw, srcRaw halfConn) {
		bufp := relayBufPool.Get().(*[]byte)
		n, err := io.CopyBuffer(dst, src, *bufp)
		relayBufPool.Put(bufp)
		if err == nil {
			_ = dstRaw.CloseWrite()
			_ = srcRaw.CloseRead()
		}
		ch <- result{n: n, err: err}
	}
	go copyOne(bw, aw, b, a)
	go copyOne(aw, bw, a, b)

	r1 := <-ch
	if r1.err != nil {
		// An error (including idle timeout) must tear down both directions
		// so the other io.Copy cannot block forever.
		_ = a.Close()
		_ = b.Close()
	}
	r2 := <-ch
	_ = a.Close()
	_ = b.Close()
	total := r1.n + r2.n
	err := r1.err
	if err == nil {
		err = r2.err
	}
	return total, err
}

func (m *manager) stopMapping(ctx context.Context, mp *mapping, unpublish bool) error {
	if mp == nil {
		return nil
	}
	mp.mu.Lock()
	if mp.stopped {
		mp.mu.Unlock()
		return nil
	}
	mp.stopped = true
	l := mp.listener
	spec := mp.spec
	mp.mu.Unlock()
	wasListening := mp.listening.Swap(false)

	var errs []error
	if unpublish && wasListening {
		if err := m.unpublish(ctx, spec); err != nil {
			errs = append(errs, err)
		}
	}
	if mp.cancel != nil {
		mp.cancel()
	}
	if l != nil {
		if err := l.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			errs = append(errs, err)
		}
		if mp.done != nil {
			select {
			case <-mp.done:
			case <-ctx.Done():
				mp.closeConns()
				errs = append(errs, ctx.Err())
			}
		}
	}
	mp.closeConns()
	waitCh := make(chan struct{})
	go func() {
		mp.wg.Wait()
		close(waitCh)
	}()
	select {
	case <-waitCh:
	case <-ctx.Done():
		m.counter.errors.Add(1)
		mp.closeConns()
		errs = append(errs, ctx.Err())
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

// Status returns the current mapping status ordered by mapping id.
func (m *manager) Status() []Status {
	m.mu.RLock()
	states := make([]*mapping, 0, len(m.states))
	for _, mp := range m.states {
		states = append(states, mp)
	}
	m.mu.RUnlock()

	out := make([]Status, 0, len(states))
	for _, mp := range states {
		out = append(out, mp.status())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Spec.ID < out[j].Spec.ID })
	return out
}

// Stats returns aggregate port-mapping counters.
func (m *manager) Stats() Stats {
	return Stats{
		Accepts:  m.counter.accepts.Load(),
		Dialed:   m.counter.dialed.Load(),
		Active:   m.counter.active.Load(),
		Bytes:    m.counter.bytes.Load(),
		Errors:   m.counter.errors.Load(),
		Rejected: m.counter.rejected.Load(),
	}
}

// Close stops all listeners, drains active connections until ctx expires, then
// force-closes whatever remains. Close is idempotent.
func (m *manager) Close(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	m.applyMu.Lock()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		m.applyMu.Unlock()
		return nil
	}
	m.closed = true
	states := make([]*mapping, 0, len(m.states))
	for _, mp := range m.states {
		states = append(states, mp)
	}
	m.mu.Unlock()
	m.applyMu.Unlock()

	m.cancel()

	var errs []error
	for _, mp := range states {
		mp.listening.Store(false)
		mp.mu.Lock()
		wasActive := mp.listener != nil && !mp.stopped
		mp.stopped = true
		l := mp.listener
		spec := mp.spec
		mp.mu.Unlock()
		if !wasActive && l == nil {
			continue
		}
		if wasActive {
			if err := m.unpublish(ctx, spec); err != nil {
				errs = append(errs, err)
			}
		}
		if mp.cancel != nil {
			mp.cancel()
		}
		if l != nil {
			if err := l.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
				errs = append(errs, err)
			}
			if mp.done != nil {
				select {
				case <-mp.done:
				case <-ctx.Done():
					mp.closeConns()
					errs = append(errs, ctx.Err())
				}
			}
		}
	}

	// Drain active connections; force close if the caller's deadline expires.
	for _, mp := range states {
		waitCh := make(chan struct{})
		go func(mp *mapping) {
			mp.wg.Wait()
			close(waitCh)
		}(mp)
		select {
		case <-waitCh:
		case <-ctx.Done():
			m.counter.errors.Add(1)
			mp.closeConns()
			select {
			case <-waitCh:
			case <-time.After(time.Second):
			}
			errs = append(errs, ctx.Err())
		}
	}

	select {
	case <-func() chan struct{} {
		ch := make(chan struct{})
		go func() { m.wg.Wait(); close(ch) }()
		return ch
	}():
	case <-ctx.Done():
		m.counter.errors.Add(1)
		errs = append(errs, ctx.Err())
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	return nil
}

// Package forward assembles the packet pipeline, interface lifecycle and
// egress scheduling.
package forward

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/medivhc/fwdstack/internal/clock"
	"github.com/medivhc/fwdstack/internal/config"
	"github.com/medivhc/fwdstack/internal/conntrack"
	"github.com/medivhc/fwdstack/internal/hostpath"
	"github.com/medivhc/fwdstack/internal/icmp"
	"github.com/medivhc/fwdstack/internal/ip"
	"github.com/medivhc/fwdstack/internal/nat"
	"github.com/medivhc/fwdstack/internal/pkt"
	"github.com/medivhc/fwdstack/internal/queue"
	"github.com/medivhc/fwdstack/internal/route"
	"github.com/medivhc/fwdstack/internal/stats"
	"github.com/medivhc/fwdstack/internal/tcpterm"
	"github.com/medivhc/fwdstack/internal/trace"
	"github.com/medivhc/fwdstack/internal/tunio"
	"github.com/medivhc/fwdstack/internal/udp"
)

// Verdict describes who owns the buffer when Ingest returns.
type Verdict uint8

const (
	VerdictDrop       Verdict = iota // buffer returned to the pool
	VerdictLocal                     // handed to a local handler
	VerdictForward                   // handed to the egress path
	VerdictTerminated                // handed to tcpterm
)

// DropReason classifies packet drops.
type DropReason uint8

const (
	DropMalformed DropReason = iota
	DropChecksum
	DropNoRoute
	DropTTL
	DropFragTimeout
	DropCTInvalid
	DropCTLimit
	DropNATExhausted
	DropQueueFull
	DropAQM
	DropHostpathFull
	DropTCPTermFull
	DropPolicy
)

// String returns a stable name for diagnostics and tests.
func (r DropReason) String() string {
	switch r {
	case DropMalformed:
		return "malformed"
	case DropChecksum:
		return "checksum"
	case DropNoRoute:
		return "no_route"
	case DropTTL:
		return "ttl"
	case DropFragTimeout:
		return "frag_timeout"
	case DropCTInvalid:
		return "ct_invalid"
	case DropCTLimit:
		return "ct_limit"
	case DropNATExhausted:
		return "nat_exhausted"
	case DropQueueFull:
		return "queue_full"
	case DropAQM:
		return "aqm"
	case DropHostpathFull:
		return "hostpath_full"
	case DropTCPTermFull:
		return "tcpterm_full"
	case DropPolicy:
		return "policy"
	default:
		return "unknown"
	}
}

var (
	// ErrInvalidInterface reports a nil device or otherwise unusable link.
	ErrInvalidInterface = errors.New("forward: invalid interface")
	// ErrDuplicateInterface reports an interface id already registered.
	ErrDuplicateInterface = errors.New("forward: duplicate interface")
	// ErrClosed reports use of an engine after Close.
	ErrClosed = errors.New("forward: closed")
	// ErrAlreadyRunning reports a concurrent Run call.
	ErrAlreadyRunning = errors.New("forward: already running")
	// ErrNoRoute reports that a locally generated packet has no route.
	ErrNoRoute = errors.New("forward: no route")
	// ErrEgressFull reports a full per-interface egress channel or a queue
	// rejection at the hard limit.
	ErrEgressFull = errors.New("forward: egress queue full")
	// ErrAQMDropped reports an egress queue early drop at a configured AQM
	// threshold.
	ErrAQMDropped = errors.New("forward: AQM drop")
)

// Interface is one configured link.
type Interface struct {
	ID      int
	Name    string
	Device  tunio.Device
	MTU     int
	Addrs   []netip.Prefix
	Queue   queue.Discipline // nil means direct write
	Forward bool

	// egressCh is created by forward. All egress producers post here; only
	// the egress owner consumes it and calls Queue.
	egressCh chan *pkt.Buffer
}

// Dependencies are the collaborators injected into the engine.
type Dependencies struct {
	Clock       clock.Clock
	Pool        *pkt.Pool
	Conntrack   conntrack.Table
	NAT         *nat.NAT
	Routes      route.Table
	HostPath    hostpath.Table
	ICMP        icmp.Handler
	UDP         udp.Mux
	TCPTerm     tcpterm.Stack
	Queues      queue.Registry
	Stats       *stats.Collector
	Trace       *trace.Tracer
	Reassembler ip.Reassembler
}

// Engine is the assembled forwarding data plane.
type Engine struct {
	cfg  config.Config
	deps Dependencies

	pool  *pkt.Pool
	clk   clock.Clock
	reasm ip.Reassembler
	trace *trace.Tracer

	mu     sync.RWMutex
	ifaces map[int]*Interface

	// runMu serialises Ingest's handoff to the egress owner with Run/Close
	// lifecycle changes. The read lock is held only for the non-blocking send.
	runMu     sync.RWMutex
	running   bool
	runCancel context.CancelFunc
	runDone   chan struct{}
	wg        sync.WaitGroup

	closed bool
}

const (
	egressChannelSize = 128
	localTTL          = 64
)

// New assembles an engine from configuration and dependencies.
func New(cfg config.Config, deps Dependencies) (*Engine, error) {
	clk := deps.Clock
	if clk == nil {
		clk = clock.NewSystemClock()
	}
	pool := deps.Pool
	if pool == nil {
		pool = pkt.NewPool(65535)
	}
	if deps.Routes == nil {
		deps.Routes = route.New()
	}
	if deps.HostPath == nil {
		deps.HostPath = hostpath.New()
	}
	if deps.Stats == nil {
		deps.Stats = stats.NewCollector()
	}
	if deps.Reassembler == nil {
		deps.Reassembler = ip.NewReassemblerWithPool(pool)
	}
	if deps.Conntrack != nil {
		deps.Stats.SetConntrack(deps.Conntrack)
	}
	if deps.NAT != nil {
		deps.Stats.SetNAT(deps.NAT)
	}
	if deps.TCPTerm != nil {
		deps.Stats.SetTCPTerm(deps.TCPTerm)
	}
	e := &Engine{
		cfg:    cfg,
		deps:   deps,
		pool:   pool,
		clk:    clk,
		reasm:  deps.Reassembler,
		trace:  deps.Trace,
		ifaces: make(map[int]*Interface),
	}
	return e, nil
}

// Run starts the per-interface readers, workers and egress owners and blocks
// until ctx is cancelled or Close is called. Read errors on one interface are
// isolated to that interface; EOF simply retires its reader. Run is single-use.
func (e *Engine) Run(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	e.runMu.Lock()
	if e.closed {
		e.runMu.Unlock()
		return ErrClosed
	}
	if e.running {
		e.runMu.Unlock()
		return ErrAlreadyRunning
	}
	runCtx, cancel := context.WithCancel(ctx)
	e.running = true
	e.runCancel = cancel
	e.runDone = make(chan struct{})
	done := e.runDone
	e.runMu.Unlock()

	e.mu.RLock()
	ifaces := make([]*Interface, 0, len(e.ifaces))
	for _, iface := range e.ifaces {
		ifaces = append(ifaces, iface)
	}
	e.mu.RUnlock()

	for _, iface := range ifaces {
		if iface.Device == nil {
			continue
		}
		e.wg.Add(2)
		go e.egressLoop(runCtx, iface)
		go e.readLoop(runCtx, iface)
	}

	<-runCtx.Done()

	e.runMu.Lock()
	e.running = false
	cancel()
	e.runMu.Unlock()

	e.wg.Wait()
	close(done)
	return nil
}

// Ingest is the single data-plane entry point for a packet arriving on
// ifIndex. It always consumes b, including on drop.
func (e *Engine) Ingest(ifIndex int, b *pkt.Buffer, now int64) Verdict {
	if e == nil || b == nil {
		if e != nil {
			e.release(b)
		}
		return VerdictDrop
	}
	if now == 0 {
		now = e.clk.Now()
	}

	e.mu.RLock()
	iface := e.ifaces[ifIndex]
	e.mu.RUnlock()
	if iface == nil {
		e.recordDrop(ifIndex, 0, DropPolicy)
		e.release(b)
		return VerdictDrop
	}

	if b.Meta.IfIndex == 0 && ifIndex != 0 {
		b.Meta.IfIndex = ifIndex
	}
	if b.Meta.IngressTS == 0 {
		b.Meta.IngressTS = now
	}

	info, err := ip.Parse(b.Bytes())
	if err != nil {
		e.recordDrop(ifIndex, b.Len, DropMalformed)
		e.release(b)
		return VerdictDrop
	}
	if info.Version == ip.V4 && !ip.ValidateChecksum(b.Bytes(), info) {
		e.recordDrop(ifIndex, b.Len, DropChecksum)
		e.release(b)
		return VerdictDrop
	}
	e.deps.Stats.AddGlobal(stats.Counters{Packets: 1, Bytes: uint64(b.Len)})
	e.deps.Stats.AddIface(ifIndex, stats.Counters{Packets: 1, Bytes: uint64(b.Len)})

	// IPv4/IPv6 fragments must be reassembled before any L4 inspection. The
	// reassembler consumes the fragment buffer and returns a newly owned
	// buffer only when the datagram is complete; an incomplete datagram is
	// buffered rather than dropped.
	if info.IsFrag {
		out, complete, rerr := e.reasm.Feed(info, b, now)
		if rerr != nil {
			e.recordDrop(ifIndex, 0, DropMalformed)
			return VerdictDrop
		}
		if !complete || out == nil {
			return VerdictDrop
		}
		b = out
		info, err = ip.Parse(b.Bytes())
		if err != nil {
			e.recordDrop(ifIndex, b.Len, DropMalformed)
			e.release(b)
			return VerdictDrop
		}
	}
	// Annotate the forwarding flow and traffic class for egress schedulers.
	b.Meta.FlowHash = flowHash(info, b.Bytes())
	b.Meta.DSCP = info.DSCP
	b.Meta.ECN = info.ECN

	// Local TCP termination is checked before conntrack so the gVisor/native
	// stack and conntrack never track the same flow.
	if info.Proto == 6 && e.deps.TCPTerm != nil && e.deps.HostPath != nil {
		if tuple, ok := transportTuple(info, b.Bytes()); ok && e.deps.HostPath.MatchTCP(hostTuple(info, tuple)) {
			if err := e.deps.TCPTerm.Inject(b); err != nil {
				e.recordDrop(ifIndex, b.Len, DropTCPTermFull)
				e.release(b)
				return VerdictDrop
			}
			e.release(b)
			return VerdictTerminated
		}
	}

	// Local UDP endpoint delivery. A false return means no endpoint is bound
	// and the packet continues through the forwarding path.
	if info.Proto == 17 && !info.IsFrag && e.deps.UDP != nil {
		handled, derr := e.deps.UDP.Deliver(b, info)
		if handled {
			e.release(b)
			if derr != nil {
				e.recordDrop(ifIndex, 0, DropMalformed)
				return VerdictDrop
			}
			return VerdictLocal
		}
	}

	// Locally destined ICMP echo/error handling.
	if e.deps.ICMP != nil && (info.Proto == 1 || info.Proto == 58) && e.isLocalAddr(info.Dst) {
		if _, err := e.deps.ICMP.Handle(b, info, now); err != nil {
			e.recordDrop(ifIndex, b.Len, DropMalformed)
			e.release(b)
			return VerdictDrop
		}
		e.release(b)
		return VerdictLocal
	}

	// Forwarding requires the ingress interface to allow forwarding so a
	// management-only link cannot silently relay packets.
	if !iface.Forward {
		e.recordDrop(ifIndex, b.Len, DropPolicy)
		e.release(b)
		return VerdictDrop
	}

	return e.forwardPacket(ifIndex, b, &info, now)
}

func (e *Engine) forwardPacket(ifIndex int, b *pkt.Buffer, info *ip.Info, now int64) Verdict {
	// Optional connection tracking. NAT is applied below only when a table and
	// translator are both configured, so the engine remains usable as a pure
	// IPv4/IPv6 forwarder for minimal deployments.
	var entry *conntrack.Entry
	if e.deps.Conntrack != nil {
		tp, ok := transportTuple(*info, b.Bytes())
		if ok {
			entry, _ = e.deps.Conntrack.Lookup(tp)
			if entry == nil {
				entry = &conntrack.Entry{
					Orig:     tp,
					Reply:    tp.Reverse(),
					KeyOrig:  tp,
					KeyReply: tp.Reverse(),
					Proto:    info.Proto,
					State:    conntrack.StateNew,
					LastSeen: now,
				}
				if err := e.deps.Conntrack.Create(entry, now); err != nil {
					e.recordDrop(ifIndex, b.Len, DropCTLimit)
					e.release(b)
					return VerdictDrop
				}
			}
			if e.deps.Conntrack.Update(entry, conntrack.DirOrig, l4Info(*info, b.Bytes()), now) == conntrack.DropInvalid {
				e.recordDrop(ifIndex, b.Len, DropCTInvalid)
				e.release(b)
				return VerdictDrop
			}
		}
	}
	if entry != nil && e.deps.NAT != nil {
		if err := nat.RewriteForward(entry, b, info); err != nil {
			e.recordDrop(ifIndex, b.Len, DropNATExhausted)
			e.release(b)
			return VerdictDrop
		}
	}

	if info.TTL <= 1 {
		e.recordDrop(ifIndex, b.Len, DropTTL)
		e.release(b)
		return VerdictDrop
	}
	rt, ok := e.deps.Routes.Lookup(info.Dst)
	if !ok {
		e.recordDrop(ifIndex, b.Len, DropNoRoute)
		e.release(b)
		return VerdictDrop
	}
	target := e.lookupInterface(rt.IfIndex)
	if target == nil || target.Device == nil {
		e.recordDrop(ifIndex, b.Len, DropNoRoute)
		e.release(b)
		return VerdictDrop
	}
	// Preserve the main worker's packet order: all egress for an interface
	// goes through its owner. Decrement TTL before handoff so a queue never
	// forwards a packet with a stale header.
	ip.SetTTL(b.Bytes(), info, info.TTL-1)

	if err := e.emitEgress(ifIndex, target, b, now); err != nil {
		// emitEgress owns recording the egress drop and consuming b.
		return VerdictDrop
	}
	return VerdictForward
}

// emitEgress hands b to the egress owner when Run is active, or writes it
// synchronously for library/test callers that invoke Ingest directly. It always
// consumes b on success and on error.
func (e *Engine) emitEgress(inIf int, iface *Interface, b *pkt.Buffer, now int64) error {
	e.runMu.RLock()
	running := e.running
	if running && iface.egressCh != nil {
		select {
		case iface.egressCh <- b:
			e.runMu.RUnlock()
			return nil
		default:
			e.runMu.RUnlock()
			e.recordDrop(inIf, b.Len, DropQueueFull)
			e.release(b)
			return ErrEgressFull
		}
	}
	e.runMu.RUnlock()

	if iface.Queue != nil {
		size := b.Len
		res := iface.Queue.Enqueue(b, now)
		if res != queue.ResultQueued {
			e.recordQueueDrop(inIf, size, res)
			if res == queue.ResultAQMDropped {
				return ErrAQMDropped
			}
			return ErrEgressFull
		}
		for {
			out := iface.Queue.Dequeue(now)
			if out == nil {
				break
			}
			size := out.Len
			if err := e.writeAndRelease(iface, out); err != nil {
				e.recordDrop(inIf, size, DropQueueFull)
				return err
			}
		}
		return nil
	}
	if err := e.writeAndRelease(iface, b); err != nil {
		e.recordDrop(inIf, b.Len, DropQueueFull)
		return err
	}
	return nil
}

func (e *Engine) writeAndRelease(iface *Interface, b *pkt.Buffer) error {
	if b == nil {
		return nil
	}
	writeErr := e.writePacket(iface, b)
	e.release(b)
	return writeErr
}

func (e *Engine) writePacket(iface *Interface, b *pkt.Buffer) error {
	if iface == nil || iface.Device == nil {
		return ErrNoRoute
	}
	n, err := iface.Device.Write([][]byte{b.Bytes()}, 0)
	if err != nil {
		return err
	}
	if n != 1 {
		return io.ErrShortWrite
	}
	return nil
}

func (e *Engine) egressLoop(ctx context.Context, iface *Interface) {
	defer e.wg.Done()
	var timer clock.Timer
	armTimer := func(deadline int64) <-chan struct{} {
		if timer == nil {
			timer = e.clk.NewTimer(deadline)
		} else {
			timer.Reset(deadline)
		}
		return timer.C()
	}
	stopTimer := func() {
		if timer != nil {
			timer.Stop()
			timer = nil
		}
	}
	defer stopTimer()

	for {
		// Drain every packet the queue can send at the current instant. A
		// shaping queue stops returning packets once its tokens run out.
		if iface.Queue != nil {
			now := e.clk.Now()
			for {
				out := iface.Queue.Dequeue(now)
				if out == nil {
					break
				}
				_ = e.writeAndRelease(iface, out)
			}
		}

		var deadlineC <-chan struct{}
		if iface.Queue != nil {
			if deadline, ok := iface.Queue.NextDeadline(e.clk.Now()); ok {
				deadlineC = armTimer(deadline)
			} else {
				stopTimer()
			}
		} else {
			stopTimer()
		}

		select {
		case b := <-iface.egressCh:
			if b == nil {
				continue
			}
			if iface.Queue != nil {
				// Enqueue consumes b on every result, including drops.
				size := b.Len
				e.recordQueueDrop(iface.ID, size, iface.Queue.Enqueue(b, e.clk.Now()))
			} else {
				_ = e.writeAndRelease(iface, b)
			}
		case <-deadlineC:
			// The queue deadline expired; loop to dequeue due packets and
			// re-arm the timer for the next head packet.
		case <-ctx.Done():
			stopTimer()
			// Drain packets already handed to the owner so shutdown does not
			// leak buffers or silently drop forwarded packets.
			for {
				select {
				case b := <-iface.egressCh:
					if b == nil {
						continue
					}
					if iface.Queue != nil {
						size := b.Len
						res := iface.Queue.Enqueue(b, e.clk.Now())
						if res == queue.ResultQueued {
							for {
								out := iface.Queue.Dequeue(e.clk.Now())
								if out == nil {
									break
								}
								_ = e.writeAndRelease(iface, out)
							}
						} else {
							e.recordQueueDrop(iface.ID, size, res)
						}
					} else {
						_ = e.writeAndRelease(iface, b)
					}
				default:
					if iface.Queue != nil {
						for {
							out := iface.Queue.Dequeue(e.clk.Now())
							if out == nil {
								break
							}
							_ = e.writeAndRelease(iface, out)
						}
					}
					return
				}
			}
		}
	}
}

func (e *Engine) readLoop(ctx context.Context, iface *Interface) {
	defer e.wg.Done()
	if iface.Device == nil {
		return
	}
	batchSize := iface.Device.BatchSize()
	if batchSize <= 0 {
		batchSize = 1
	}
	if batchSize > 32 {
		batchSize = 32
	}
	bufs := make([][]byte, batchSize)
	for i := range bufs {
		bufs[i] = make([]byte, 65535)
	}
	sizes := make([]int, batchSize)
	for {
		if ctx.Err() != nil {
			return
		}
		n, err := iface.Device.Read(bufs, sizes, 0)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(10 * time.Millisecond):
			}
			continue
		}
		if n == 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Millisecond):
			}
			continue
		}
		now := e.clk.Now()
		for i := 0; i < n && i < len(sizes); i++ {
			sz := sizes[i]
			if sz <= 0 {
				continue
			}
			if sz > len(bufs[i]) {
				sz = len(bufs[i])
			}
			b := e.pool.Get()
			if b == nil {
				continue
			}
			if cap(b.B) < sz {
				b.B = make([]byte, sz)
			} else {
				b.B = b.B[:sz]
			}
			copy(b.B[:sz], bufs[i][:sz])
			b.Len = sz
			b.Meta.IfIndex = iface.ID
			b.Meta.IngressTS = now
			e.Ingest(iface.ID, b, now)
		}
	}
}

// Send hands a complete locally generated IP packet to egress. The engine
// consumes b.
func (e *Engine) Send(b *pkt.Buffer, now int64) error {
	if e == nil || b == nil {
		return fmt.Errorf("%w: nil packet", ErrInvalidInterface)
	}
	if now == 0 {
		now = e.clk.Now()
	}
	info, err := ip.Parse(b.Bytes())
	if err != nil {
		e.release(b)
		return err
	}
	if info.Version == ip.V4 && !ip.ValidateChecksum(b.Bytes(), info) {
		e.release(b)
		return ip.ErrMalformed
	}
	b.Meta.FlowHash = flowHash(info, b.Bytes())
	b.Meta.DSCP = info.DSCP
	b.Meta.ECN = info.ECN
	rt, ok := e.deps.Routes.Lookup(info.Dst)
	if !ok {
		e.release(b)
		return ErrNoRoute
	}
	target := e.lookupInterface(rt.IfIndex)
	if target == nil || target.Device == nil {
		e.release(b)
		return ErrNoRoute
	}
	if err := e.emitEgress(rt.IfIndex, target, b, now); err != nil {
		return err
	}
	return nil
}

// SendUDP builds and routes a complete IP/UDP packet from src to dst. It is
// used by local UDP endpoints (for example an echo responder) to inject their
// replies into the same route/queue path as forwarded traffic.
func (e *Engine) SendUDP(src, dst netip.AddrPort, payload []byte) error {
	raw, err := buildUDPPacket(src, dst, payload)
	if err != nil {
		return err
	}
	b := e.pool.Get()
	if b == nil {
		return errors.New("forward: no packet buffer available")
	}
	if cap(b.B) < len(raw) {
		b.B = make([]byte, len(raw))
	} else {
		b.B = b.B[:len(raw)]
	}
	copy(b.B, raw)
	b.Len = len(raw)
	return e.Send(b, e.clk.Now())
}

func buildUDPPacket(src, dst netip.AddrPort, payload []byte) ([]byte, error) {
	if !src.IsValid() || !dst.IsValid() || src.Port() == 0 || dst.Port() == 0 {
		return nil, udp.ErrInvalidAddr
	}
	src = netip.AddrPortFrom(src.Addr().Unmap(), src.Port())
	dst = netip.AddrPortFrom(dst.Addr().Unmap(), dst.Port())
	if src.Addr().Is4() != dst.Addr().Is4() {
		return nil, errors.New("forward: UDP source/destination address family mismatch")
	}
	udpLen := 8 + len(payload)
	if src.Addr().Is4() {
		total := 20 + udpLen
		if total > 65535 {
			return nil, fmt.Errorf("forward: UDP packet too large: %d", total)
		}
		raw := make([]byte, total)
		raw[0] = 0x45
		raw[2], raw[3] = byte(total>>8), byte(total)
		raw[8] = localTTL
		raw[9] = 17
		s4, d4 := src.Addr().As4(), dst.Addr().As4()
		copy(raw[12:16], s4[:])
		copy(raw[16:20], d4[:])
		ip.UpdateChecksum(raw, ip.Info{Version: ip.V4, IHL: 20})
		writeUDP(raw[20:], src.Port(), dst.Port(), payload)
		sum := ip.L4Checksum(src.Addr(), dst.Addr(), 17, raw[20:])
		if sum == 0 {
			sum = 0xffff
		}
		raw[26], raw[27] = byte(sum>>8), byte(sum)
		return raw, nil
	}
	total := 40 + udpLen
	if udpLen > 65535 {
		return nil, fmt.Errorf("forward: UDP packet too large: %d", udpLen)
	}
	raw := make([]byte, total)
	raw[0] = 0x60
	raw[4], raw[5] = byte(udpLen>>8), byte(udpLen)
	raw[6] = 17
	raw[7] = localTTL
	s16, d16 := src.Addr().As16(), dst.Addr().As16()
	copy(raw[8:24], s16[:])
	copy(raw[24:40], d16[:])
	writeUDP(raw[40:], src.Port(), dst.Port(), payload)
	sum := ip.L4Checksum(src.Addr(), dst.Addr(), 17, raw[40:])
	if sum == 0 {
		sum = 0xffff
	}
	raw[46], raw[47] = byte(sum>>8), byte(sum)
	return raw, nil
}

func writeUDP(l4 []byte, sp, dp uint16, payload []byte) {
	l4[0], l4[1] = byte(sp>>8), byte(sp)
	l4[2], l4[3] = byte(dp>>8), byte(dp)
	udpLen := 8 + len(payload)
	l4[4], l4[5] = byte(udpLen>>8), byte(udpLen)
	copy(l4[8:], payload)
}

// AddInterface registers a link.
func (e *Engine) AddInterface(iface Interface) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return ErrClosed
	}
	if iface.Device == nil {
		return ErrInvalidInterface
	}
	if _, exists := e.ifaces[iface.ID]; exists {
		return ErrDuplicateInterface
	}
	if iface.MTU <= 0 {
		if mtu, err := iface.Device.MTU(); err == nil && mtu > 0 {
			iface.MTU = mtu
		} else {
			iface.MTU = config.DefaultMTU
		}
	}
	if iface.Name == "" {
		if name, err := iface.Device.Name(); err == nil {
			iface.Name = name
		}
	}
	iface.egressCh = make(chan *pkt.Buffer, egressChannelSize)
	// Normalise local address prefixes and register them with hostpath.
	if len(iface.Addrs) > 0 {
		addrs := make([]netip.Prefix, 0, len(iface.Addrs))
		for _, p := range iface.Addrs {
			normalized, ok := normalizePrefix(p)
			if !ok {
				continue
			}
			addrs = append(addrs, normalized)
			if e.deps.HostPath != nil {
				e.deps.HostPath.AddAddr(normalized)
			}
		}
		iface.Addrs = addrs
	}
	stored := iface
	e.ifaces[iface.ID] = &stored
	if iface.Queue != nil {
		e.deps.Stats.SetQueue(iface.ID, iface.Queue)
	}
	return nil
}

// RemoveInterface unregisters a link.
func (e *Engine) RemoveInterface(id int) error {
	e.mu.Lock()
	iface, ok := e.ifaces[id]
	if !ok {
		e.mu.Unlock()
		return nil
	}
	e.runMu.RLock()
	running := e.running
	e.runMu.RUnlock()
	if running {
		e.mu.Unlock()
		return errors.New("forward: cannot remove interface while running")
	}
	delete(e.ifaces, id)
	e.mu.Unlock()

	for _, p := range iface.Addrs {
		if e.deps.HostPath != nil {
			e.deps.HostPath.RemoveAddr(p)
		}
	}
	e.deps.Stats.RemoveIface(id)
	e.deps.Stats.RemoveQueue(id)
	if iface.Queue != nil {
		_ = iface.Queue.Close()
	}
	return nil
}

// Snapshot returns the current statistics.
func (e *Engine) Snapshot() stats.Snapshot {
	if e == nil || e.deps.Stats == nil {
		return stats.Snapshot{}
	}
	return e.deps.Stats.Snapshot()
}

// Close shuts the engine down, cancels a running Run, drains egress channels,
// and closes per-interface queues. It does not close the TUN devices; the
// lifecycle owner owns those.
func (e *Engine) Close(ctx context.Context) error {
	if e == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	e.runMu.Lock()
	if e.closed {
		e.runMu.Unlock()
		return nil
	}
	cancel := e.runCancel
	done := e.runDone
	e.runMu.Unlock()

	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	e.runMu.Lock()
	e.closed = true
	e.runMu.Unlock()

	e.mu.Lock()
	ifaces := make([]*Interface, 0, len(e.ifaces))
	for _, iface := range e.ifaces {
		ifaces = append(ifaces, iface)
	}
	e.ifaces = make(map[int]*Interface)
	e.mu.Unlock()

	for _, iface := range ifaces {
		if iface.Queue != nil {
			_ = iface.Queue.Close()
		}
	}
	return nil
}

func normalizePrefix(p netip.Prefix) (netip.Prefix, bool) {
	if !p.IsValid() {
		return netip.Prefix{}, false
	}
	if p.Addr().Is4In6() && p.Bits() >= 96 {
		p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
	}
	return p.Masked(), true
}

func (e *Engine) lookupInterface(id int) *Interface {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.ifaces[id]
}

func (e *Engine) isLocalAddr(dst netip.Addr) bool {
	if !dst.IsValid() {
		return false
	}
	dst = dst.Unmap()
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, iface := range e.ifaces {
		for _, p := range iface.Addrs {
			if p.Contains(dst) {
				return true
			}
		}
	}
	return false
}

// recordQueueDrop records a per-interface queue rejection. AQM threshold
// drops are distinguished from hard-limit drops so forward.drop carries the
// stable "aqm" reason instead of "queue_full".
func (e *Engine) recordQueueDrop(ifIndex, size int, res queue.Result) {
	if res == queue.ResultQueued {
		return
	}
	reason := DropQueueFull
	if res == queue.ResultAQMDropped {
		reason = DropAQM
	}
	e.recordDrop(ifIndex, size, reason)
}

func (e *Engine) recordDrop(ifIndex int, size int, reason DropReason) {
	if e.deps.Stats == nil {
		return
	}
	e.deps.Stats.AddGlobal(stats.Counters{Drops: 1})
	e.deps.Stats.AddIface(ifIndex, stats.Counters{Drops: 1})
	if e.trace != nil {
		e.trace.EmitRoot(trace.LevelDebug, "forward.drop",
			trace.Str("reason", reason.String()),
			trace.Int("ifindex", int64(ifIndex)),
			trace.Int("bytes", int64(size)),
		)
	}
}

func (e *Engine) release(b *pkt.Buffer) {
	if b == nil || e == nil || e.pool == nil {
		return
	}
	e.pool.Put(b)
}

// flowHash computes a stable, allocation-free 32-bit FNV-1a hash of the IP
// 5-tuple (addresses, protocol, and L4 ports or ICMP type/code/identifier)
// used by flow-aware egress schedulers. A zero result is mapped to 1 so zero
// remains reserved for unannotated packets.
func flowHash(info ip.Info, raw []byte) uint32 {
	const (
		offset32 = 2166136261
		prime32  = 16777619
	)
	h := uint32(offset32)
	mixByte := func(c byte) {
		h ^= uint32(c)
		h *= prime32
	}
	mixAddr := func(a netip.Addr) {
		a = a.Unmap()
		if a.Is4() {
			v := a.As4()
			for _, c := range v {
				mixByte(c)
			}
			return
		}
		v := a.As16()
		for _, c := range v {
			mixByte(c)
		}
	}
	mixAddr(info.Src)
	mixAddr(info.Dst)
	mixByte(info.Proto)
	if info.L4Off >= 0 && info.L4Len >= 0 && info.L4Off <= len(raw) && info.L4Len <= len(raw)-info.L4Off {
		l4 := raw[info.L4Off : info.L4Off+info.L4Len]
		switch info.Proto {
		case 6, 17: // TCP/UDP: source and destination ports.
			if len(l4) >= 4 {
				for _, c := range l4[:4] {
					mixByte(c)
				}
			}
		case 1, 58: // ICMP/ICMPv6: type, code and echo identifier.
			if len(l4) >= 2 {
				mixByte(l4[0])
				mixByte(l4[1])
			}
			if len(l4) >= 6 {
				mixByte(l4[4])
				mixByte(l4[5])
			}
		}
	}
	if h == 0 {
		h = 1
	}
	return h
}

func transportTuple(info ip.Info, raw []byte) (conntrack.Tuple, bool) {
	if info.L4Off < 0 || info.L4Len < 0 || info.L4Off > len(raw) || info.L4Len > len(raw)-info.L4Off {
		return conntrack.Tuple{}, false
	}
	l4 := raw[info.L4Off : info.L4Off+info.L4Len]
	var sp, dp uint16
	switch info.Proto {
	case 6, 17:
		if len(l4) < 4 {
			return conntrack.Tuple{}, false
		}
		sp = uint16(l4[0])<<8 | uint16(l4[1])
		dp = uint16(l4[2])<<8 | uint16(l4[3])
	case 1, 58:
		// ICMP has no ports; tuple identity uses addresses and protocol.
	default:
		// Unknown protocols still track on addresses/protocol.
	}
	return conntrack.Tuple{
		Src:   info.Src.Unmap(),
		Dst:   info.Dst.Unmap(),
		SPort: sp,
		DPort: dp,
		Proto: info.Proto,
	}, true
}

func hostTuple(info ip.Info, tp conntrack.Tuple) hostpath.Tuple {
	return hostpath.Tuple{
		Src:   netip.AddrPortFrom(info.Src.Unmap(), tp.SPort),
		Dst:   netip.AddrPortFrom(info.Dst.Unmap(), tp.DPort),
		Proto: info.Proto,
	}
}

func l4Info(info ip.Info, raw []byte) conntrack.L4Info {
	var out conntrack.L4Info
	if info.L4Off < 0 || info.L4Off > len(raw) || info.L4Len <= 0 || info.L4Off+info.L4Len > len(raw) {
		return out
	}
	l4 := raw[info.L4Off : info.L4Off+info.L4Len]
	switch info.Proto {
	case 6:
		if len(l4) >= 14 {
			out.TCPFlags = l4[13]
		}
		if len(l4) >= 16 {
			out.Window = uint16(l4[14])<<8 | uint16(l4[15])
		}
		if len(l4) >= 8 {
			out.Seq = uint32(l4[4])<<24 | uint32(l4[5])<<16 | uint32(l4[6])<<8 | uint32(l4[7])
		}
		if len(l4) >= 12 {
			out.Ack = uint32(l4[8])<<24 | uint32(l4[9])<<16 | uint32(l4[10])<<8 | uint32(l4[11])
		}
	case 1, 58:
		if len(l4) >= 4 {
			out.ICMPType = l4[0]
			out.ICMPCode = l4[1]
		}
	case 17:
		// UDP has no flags; timestamps and counters are still updated.
	}
	return out
}

// Package pkt defines the packet buffer, pool and per-packet metadata shared
// by the forwarding pipeline.
package pkt

import (
	"sync"
	"sync/atomic"
)

// Direction marks whether a packet came from or goes to a link.
type Direction uint8

const (
	DirIngress Direction = iota
	DirEgress
)

// Origin records where a packet entered the stack.
type Origin uint8

const (
	OriginForwarded Origin = iota
	OriginLocal
	OriginTerminated
)

// Meta carries per-packet annotations. It does not own the packet body.
type Meta struct {
	IfIndex   int
	FlowHash  uint32
	Mark      uint32
	DSCP      uint8
	ECN       uint8
	Direction Direction
	Origin    Origin
	IngressTS int64
}

// Buffer is a single-owner packet buffer with headroom. The packet body is
// B[Off : Off+Len].
type Buffer struct {
	B    []byte
	Off  int
	Len  int
	Meta Meta

	next *Buffer // intrusive queue node; used only by queue/flowset
}

// Bytes returns the packet body.
func (b *Buffer) Bytes() []byte { return b.B[b.Off : b.Off+b.Len] }

// WriteArea returns the writable tail of the backing storage.
func (b *Buffer) WriteArea() []byte { return b.B[b.Off:] }

// Cap returns the number of bytes available after Off.
func (b *Buffer) Cap() int { return cap(b.B) - b.Off }

// Reset clears the buffer for reuse.
func (b *Buffer) Reset() {
	b.Off = 0
	b.Len = 0
	b.Meta = Meta{}
	b.next = nil
}

// Clone copies the packet body and metadata. The caller owns the result and
// must return it to pool.
func (b *Buffer) Clone(pool *Pool) *Buffer {
	if b == nil {
		return nil
	}
	var out *Buffer
	if pool != nil {
		out = pool.Get()
	} else {
		out = &Buffer{}
	}
	if cap(out.B) < b.Len {
		out.B = make([]byte, b.Len)
	} else {
		out.B = out.B[:b.Len]
	}
	out.Off = 0
	out.Len = b.Len
	out.Meta = b.Meta
	copy(out.B[:out.Len], b.Bytes())
	return out
}

// Pool recycles buffers by size class. The zero value is not usable; call
// NewPool.
type Pool struct {
	maxPacket int
	free      sync.Pool
	out       atomic.Int64
}

// NewPool returns a pool that can hold packets up to maxPacket bytes.
func NewPool(maxPacket int) *Pool {
	if maxPacket <= 0 {
		maxPacket = 65535
	}
	p := &Pool{maxPacket: maxPacket}
	p.free.New = func() any {
		return make([]byte, maxPacket)
	}
	return p
}

// Get returns a buffer from the pool.
func (p *Pool) Get() *Buffer {
	if p == nil {
		return nil
	}
	buf, _ := p.free.Get().([]byte)
	if cap(buf) < p.maxPacket {
		buf = make([]byte, p.maxPacket)
	} else {
		buf = buf[:p.maxPacket]
	}
	p.out.Add(1)
	return &Buffer{B: buf}
}

// Put returns a buffer to the pool.
func (p *Pool) Put(b *Buffer) {
	if p == nil || b == nil {
		return
	}
	b.Reset()
	if cap(b.B) < p.maxPacket {
		b.B = make([]byte, p.maxPacket)
	} else {
		b.B = b.B[:p.maxPacket]
	}
	for {
		n := p.out.Load()
		if n <= 0 {
			break
		}
		if p.out.CompareAndSwap(n, n-1) {
			break
		}
	}
	p.free.Put(b.B)
}

// Outstanding reports the number of buffers not yet returned.
func (p *Pool) Outstanding() int64 {
	if p == nil {
		return 0
	}
	return p.out.Load()
}

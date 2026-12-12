package tundev

import (
	"errors"
	"io"
	"testing"
)

type fakeBackend struct {
	in       [][]byte
	out      [][]byte
	mtu      int
	name     string
	closed   bool
	closeErr error
}

func (b *fakeBackend) ReadPacket(dst []byte) (int, error) {
	if b.closed {
		return 0, io.EOF
	}
	if len(b.in) == 0 {
		return 0, nil
	}
	p := b.in[0]
	b.in = b.in[1:]
	if len(p) > len(dst) {
		return 0, io.ErrShortBuffer
	}
	copy(dst, p)
	return len(p), nil
}

func (b *fakeBackend) WritePacket(pkt []byte) error {
	if b.closed {
		return io.EOF
	}
	b.out = append(b.out, append([]byte(nil), pkt...))
	return nil
}

func (b *fakeBackend) MTU() (int, error)     { return b.mtu, nil }
func (b *fakeBackend) Name() (string, error) { return b.name, nil }
func (b *fakeBackend) Close() error {
	if b.closed {
		return nil
	}
	b.closed = true
	return b.closeErr
}

func TestPacketDeviceReadOffsetAndShortBuffer(t *testing.T) {
	backend := &fakeBackend{in: [][]byte{[]byte("packet")}, mtu: 1400, name: "shared0"}
	dev := New(backend, Options{MaxPacket: 64})

	buf := make([]byte, 32)
	sizes := make([]int, 1)
	n, err := dev.Read([][]byte{buf}, sizes, 4)
	if err != nil || n != 1 || string(buf[4:4+sizes[0]]) != "packet" {
		t.Fatalf("Read = %d, %v, sizes=%v, buf=%q", n, err, sizes, buf)
	}

	backend.in = append(backend.in, []byte("too-large-for-buffer"))
	if _, err := dev.Read([][]byte{make([]byte, 4)}, make([]int, 1), 0); !errors.Is(err, io.ErrShortBuffer) {
		t.Fatalf("short buffer error = %v, want io.ErrShortBuffer", err)
	}

	if _, err := dev.Read(nil, nil, 0); err != nil {
		t.Fatalf("empty batch = %v", err)
	}
	if _, err := dev.Read([][]byte{buf}, nil, 0); !errors.Is(err, ErrBadBuffer) {
		t.Fatalf("short sizes = %v, want ErrBadBuffer", err)
	}
	if _, err := dev.Read([][]byte{buf}, []int{0}, len(buf)+1); !errors.Is(err, ErrBadBuffer) {
		t.Fatalf("bad offset = %v, want ErrBadBuffer", err)
	}
}

func TestPacketDeviceWriteAndEvents(t *testing.T) {
	backend := &fakeBackend{mtu: 1500, name: "shared0"}
	dev := New(backend, Options{EmitUp: true, EventBuffer: 4})
	if got := <-dev.Events(); got != EventUp {
		t.Fatalf("first event = %v, want EventUp", got)
	}

	bufs := [][]byte{[]byte("aa"), []byte("bb")}
	n, err := dev.Write(bufs, 1)
	if err != nil || n != 2 {
		t.Fatalf("Write = %d, %v", n, err)
	}
	if len(backend.out) != 2 || string(backend.out[0]) != "a" || string(backend.out[1]) != "b" {
		t.Fatalf("outbound = %q", backend.out)
	}
	if _, err := dev.Write([][]byte{[]byte("x")}, 2); !errors.Is(err, ErrBadBuffer) {
		t.Fatalf("bad write offset = %v, want ErrBadBuffer", err)
	}

	dev.Emit(EventMTUUpdate)
	if got := <-dev.Events(); got != EventMTUUpdate {
		t.Fatalf("event = %v, want EventMTUUpdate", got)
	}

	if err := dev.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if !backend.closed {
		t.Fatal("backend not closed")
	}
	if got := <-dev.Events(); got != EventDown {
		t.Fatalf("close event = %v, want EventDown", got)
	}
	if _, ok := <-dev.Events(); ok {
		t.Fatal("event channel still open after Close")
	}
	if err := dev.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := dev.Write([][]byte{[]byte("x")}, 0); err == nil {
		t.Fatal("Write after Close = nil, want error")
	}
}

func TestPacketDeviceNoPacketIsNotAnEmptyFrame(t *testing.T) {
	dev := New(&fakeBackend{}, Options{})
	defer dev.Close()
	if _, err := dev.Read([][]byte{make([]byte, 8)}, make([]int, 1), 0); !errors.Is(err, io.ErrNoProgress) {
		t.Fatalf("Read with no packet = %v, want io.ErrNoProgress", err)
	}
}

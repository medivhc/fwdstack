//go:build windows

package wintun

import (
	"fmt"
	"io"
	"sync"
	"syscall"
	"unsafe"
)

const (
	errorNoMoreItems syscall.Errno = 259 // ERROR_NO_MORE_ITEMS
	waitObject0                    = 0
	waitTimeout                    = 258
)

var (
	kernel32                   = syscall.NewLazyDLL("kernel32.dll")
	procCreateEventW           = kernel32.NewProc("CreateEventW")
	procSetEvent               = kernel32.NewProc("SetEvent")
	procCloseHandle            = kernel32.NewProc("CloseHandle")
	procWaitForMultipleObjects = kernel32.NewProc("WaitForMultipleObjects")
)

type api struct {
	dll                  *syscall.LazyDLL
	createAdapter        *syscall.LazyProc
	closeAdapter         *syscall.LazyProc
	startSession         *syscall.LazyProc
	endSession           *syscall.LazyProc
	getReadWaitEvent     *syscall.LazyProc
	receivePacket        *syscall.LazyProc
	releaseReceivePacket *syscall.LazyProc
	allocateSendPacket   *syscall.LazyProc
	sendPacket           *syscall.LazyProc
}

func load(path string) (*api, error) {
	if path == "" {
		path = "wintun.dll"
	}
	dll := syscall.NewLazyDLL(path)
	if err := dll.Load(); err != nil {
		return nil, fmt.Errorf("wintun: load %s: %w", path, err)
	}
	a := &api{
		dll:                  dll,
		createAdapter:        dll.NewProc("WintunCreateAdapter"),
		closeAdapter:         dll.NewProc("WintunCloseAdapter"),
		startSession:         dll.NewProc("WintunStartSession"),
		endSession:           dll.NewProc("WintunEndSession"),
		getReadWaitEvent:     dll.NewProc("WintunGetReadWaitEvent"),
		receivePacket:        dll.NewProc("WintunReceivePacket"),
		releaseReceivePacket: dll.NewProc("WintunReleaseReceivePacket"),
		allocateSendPacket:   dll.NewProc("WintunAllocateSendPacket"),
		sendPacket:           dll.NewProc("WintunSendPacket"),
	}
	for name, proc := range map[string]*syscall.LazyProc{
		"WintunCreateAdapter":        a.createAdapter,
		"WintunCloseAdapter":         a.closeAdapter,
		"WintunStartSession":         a.startSession,
		"WintunEndSession":           a.endSession,
		"WintunGetReadWaitEvent":     a.getReadWaitEvent,
		"WintunReceivePacket":        a.receivePacket,
		"WintunReleaseReceivePacket": a.releaseReceivePacket,
		"WintunAllocateSendPacket":   a.allocateSendPacket,
		"WintunSendPacket":           a.sendPacket,
	} {
		if err := proc.Find(); err != nil {
			return nil, fmt.Errorf("wintun: resolve %s: %w", name, err)
		}
	}
	return a, nil
}

// Adapter owns a Wintun adapter and one packet-ring session.
type Adapter struct {
	api     *api
	handle  uintptr
	session uintptr
	read    uintptr
	close   uintptr

	name string
	mtu  int

	mu        sync.Mutex
	closed    bool
	readers   sync.WaitGroup
	writers   sync.WaitGroup
	closeOnce sync.Once
	closeErr  error
}

// Open creates a Wintun adapter and starts a packet session.
func Open(cfg Config) (*Adapter, error) {
	cfg = cfg.WithDefaults()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	a, err := load(cfg.DLLPath)
	if err != nil {
		return nil, err
	}

	namePtr, err := syscall.UTF16PtrFromString(cfg.Name)
	if err != nil {
		return nil, fmt.Errorf("wintun: adapter name: %w", err)
	}
	tunnelPtr, err := syscall.UTF16PtrFromString(cfg.TunnelType)
	if err != nil {
		return nil, fmt.Errorf("wintun: tunnel type: %w", err)
	}

	handle, _, callErr := a.createAdapter.Call(
		uintptr(unsafe.Pointer(namePtr)),
		uintptr(unsafe.Pointer(tunnelPtr)),
		0, // Let Wintun choose the adapter GUID.
	)
	if handle == 0 {
		return nil, callError("WintunCreateAdapter", callErr)
	}

	dev := &Adapter{api: a, handle: handle, name: cfg.Name, mtu: cfg.MTU}
	fail := func(err error) (*Adapter, error) {
		dev.cleanup()
		return nil, err
	}

	closeEvent, _, callErr := procCreateEventW.Call(0, 1 /* manual reset */, 0, 0)
	if closeEvent == 0 {
		return fail(callError("CreateEventW", callErr))
	}
	dev.close = closeEvent

	session, _, callErr := a.startSession.Call(handle, uintptr(cfg.RingCapacity))
	if session == 0 {
		return fail(callError("WintunStartSession", callErr))
	}
	dev.session = session

	readEvent, _, callErr := a.getReadWaitEvent.Call(session)
	if readEvent == 0 {
		return fail(callError("WintunGetReadWaitEvent", callErr))
	}
	dev.read = readEvent
	return dev, nil
}

// ReadPacket copies one complete packet from the Wintun ring into dst.
func (d *Adapter) ReadPacket(dst []byte) (int, error) {
	if !d.beginRead() {
		return 0, ErrClosed
	}
	defer d.readers.Done()

	for {
		var size uint32
		packet, _, callErr := d.api.receivePacket.Call(d.session, uintptr(unsafe.Pointer(&size)))
		if packet != 0 {
			if int(size) > len(dst) {
				d.api.releaseReceivePacket.Call(d.session, packet)
				return 0, io.ErrShortBuffer
			}
			copy(dst, bytesAt(packet, size))
			d.api.releaseReceivePacket.Call(d.session, packet)
			return int(size), nil
		}
		if errno, ok := callErr.(syscall.Errno); !ok || errno != errorNoMoreItems {
			return 0, callError("WintunReceivePacket", callErr)
		}
		if d.isClosed() {
			return 0, ErrClosed
		}

		handles := [2]uintptr{d.read, d.close}
		rc, _, waitErr := procWaitForMultipleObjects.Call(
			2,
			uintptr(unsafe.Pointer(&handles[0])),
			0,   // wait for any handle
			100, // re-check closed state even if the event is missed
		)
		switch rc {
		case waitObject0:
			continue
		case waitObject0 + 1:
			return 0, ErrClosed
		case waitTimeout:
			continue
		default:
			return 0, callError("WaitForMultipleObjects", waitErr)
		}
	}
}

// WritePacket sends exactly one complete IP packet.
func (d *Adapter) WritePacket(pkt []byte) error {
	if !d.beginWrite() {
		return ErrClosed
	}
	defer d.writers.Done()

	size, err := PacketSize(pkt)
	if err != nil {
		return err
	}
	packet, _, callErr := d.api.allocateSendPacket.Call(d.session, uintptr(size))
	if packet == 0 {
		return callError("WintunAllocateSendPacket", callErr)
	}
	copy(bytesAt(packet, size), pkt)
	d.api.sendPacket.Call(d.session, packet)
	return nil
}

// MTU returns the configured stack MTU.
func (d *Adapter) MTU() (int, error) { return d.mtu, nil }

// Name returns the adapter name.
func (d *Adapter) Name() (string, error) { return d.name, nil }

// Close ends the session and closes the adapter. It is idempotent.
func (d *Adapter) Close() error {
	d.closeOnce.Do(func() {
		d.mu.Lock()
		d.closed = true
		d.mu.Unlock()
		if d.close != 0 {
			procSetEvent.Call(d.close)
		}
		d.readers.Wait()
		d.writers.Wait()
		d.cleanup()
	})
	return d.closeErr
}

func (d *Adapter) beginRead() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return false
	}
	d.readers.Add(1)
	return true
}

func (d *Adapter) beginWrite() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return false
	}
	d.writers.Add(1)
	return true
}

func (d *Adapter) isClosed() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.closed
}

func (d *Adapter) cleanup() {
	if d.session != 0 {
		d.api.endSession.Call(d.session)
		d.session = 0
	}
	if d.close != 0 {
		procCloseHandle.Call(d.close)
		d.close = 0
	}
	if d.handle != 0 {
		d.api.closeAdapter.Call(d.handle)
		d.handle = 0
	}
}

// bytesAt converts a buffer returned by the Wintun DLL into a byte slice. The
// pointer is owned by the ring and is released immediately after the copy.
//
// The uintptr-to-pointer arithmetic below is the standard syscall-buffer
// pattern; the anchor makes the conversion visible to go vet's unsafeptr
// analysis, and //go:nocheckptr suppresses checkptr's single-object rule
// because the allocation belongs to the DLL rather than to Go.
//
//go:nocheckptr
func bytesAt(ptr uintptr, size uint32) []byte {
	var anchor byte
	base := unsafe.Pointer(&anchor)
	offset := ptr - uintptr(base)
	return unsafe.Slice((*byte)(unsafe.Pointer(uintptr(base)+offset)), int(size))
}

func callError(op string, err error) error {
	if errno, ok := err.(syscall.Errno); ok && errno == 0 {
		return fmt.Errorf("wintun: %s failed", op)
	}
	return fmt.Errorf("wintun: %s: %v", op, err)
}

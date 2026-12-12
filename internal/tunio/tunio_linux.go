//go:build linux && !android

package tunio

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

const (
	ifNameSize       = 16
	ifReqSize        = 40
	virtioNetHdrSize = 10
	maxTUNPacket     = 65535
)

var errBadBuffer = errors.New("tunio: invalid buffer arguments")

// ifreq mirrors the Linux struct ifreq layout used by the TUN ioctls.
type ifreqFlags struct {
	Name  [ifNameSize]byte
	Flags uint16
	_     [ifReqSize - ifNameSize - 2]byte
}

type ifreqInt struct {
	Name  [ifNameSize]byte
	Value int32
	_     [ifReqSize - ifNameSize - 4]byte
}

type device struct {
	file    *os.File
	name    string
	vnetHdr bool
	mtu     atomic.Int64

	events chan Event
	done   chan struct{}
	wg     sync.WaitGroup

	readMu  sync.Mutex
	readBuf []byte

	closeOnce sync.Once
	closeErr  error
}

func openDevice(cfg Config) (Device, error) {
	if cfg.MultiQueue {
		return nil, errors.New("tunio: multi-queue TUN is not supported in the MVP")
	}
	if len(cfg.Name) >= ifNameSize {
		return nil, fmt.Errorf("tunio: interface name %q is too long", cfg.Name)
	}
	if cfg.MTU < 0 {
		return nil, fmt.Errorf("tunio: invalid MTU %d", cfg.MTU)
	}

	fd, err := syscall.Open("/dev/net/tun", syscall.O_RDWR|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, fmt.Errorf("tunio: open /dev/net/tun: %w", err)
	}
	fail := func(err error) (Device, error) {
		_ = syscall.Close(fd)
		return nil, err
	}

	var req ifreqFlags
	copy(req.Name[:], cfg.Name)
	flags := uint16(syscall.IFF_TUN | syscall.IFF_NO_PI)
	if cfg.VnetHdr {
		flags |= syscall.IFF_VNET_HDR
	}
	req.Flags = flags
	if err := ioctl(fd, syscall.TUNSETIFF, unsafe.Pointer(&req)); err != nil {
		return fail(fmt.Errorf("tunio: TUNSETIFF: %w", err))
	}
	name := cString(req.Name[:])
	if name == "" {
		return fail(errors.New("tunio: kernel returned an empty interface name"))
	}

	if cfg.VnetHdr {
		hdr := int32(virtioNetHdrSize)
		if err := ioctl(fd, syscall.TUNSETVNETHDRSZ, unsafe.Pointer(&hdr)); err != nil {
			return fail(fmt.Errorf("tunio: TUNSETVNETHDRSZ: %w", err))
		}
	}
	if cfg.MTU > 0 {
		if err := setInterfaceMTU(name, cfg.MTU); err != nil {
			return fail(err)
		}
	}

	file := os.NewFile(uintptr(fd), name)
	if file == nil {
		return fail(errors.New("tunio: could not wrap TUN file descriptor"))
	}
	dev := newDevice(file, name, cfg.VnetHdr, cfg.MTU)
	return dev, nil
}

func openFromFD(fd int, name string) (Device, error) {
	if fd < 0 {
		return nil, fmt.Errorf("tunio: invalid file descriptor %d", fd)
	}
	if len(name) >= ifNameSize {
		return nil, fmt.Errorf("tunio: interface name %q is too long", name)
	}
	if err := syscall.SetNonblock(fd, true); err != nil {
		return nil, fmt.Errorf("tunio: set nonblock: %w", err)
	}
	if name == "" {
		var req ifreqFlags
		if err := ioctl(fd, syscall.TUNGETIFF, unsafe.Pointer(&req)); err != nil {
			return nil, fmt.Errorf("tunio: TUNGETIFF: %w", err)
		}
		name = cString(req.Name[:])
	}
	if name == "" {
		name = fmt.Sprintf("tunfd%d", fd)
	}

	vnetHdr := queryVnetHdr(fd)
	file := os.NewFile(uintptr(fd), name)
	if file == nil {
		return nil, errors.New("tunio: could not wrap TUN file descriptor")
	}
	return newDevice(file, name, vnetHdr, 0), nil
}

func newDevice(file *os.File, name string, vnetHdr bool, mtu int) *device {
	d := &device{
		file:    file,
		name:    name,
		vnetHdr: vnetHdr,
		events:  make(chan Event, 8),
		done:    make(chan struct{}),
	}
	if mtu > 0 {
		d.mtu.Store(int64(mtu))
	}
	if vnetHdr {
		d.readBuf = make([]byte, maxTUNPacket+virtioNetHdrSize)
	}
	d.startWatcher()
	return d
}

func (d *device) Read(bufs [][]byte, sizes []int, offset int) (int, error) {
	if len(bufs) == 0 {
		return 0, nil
	}
	if len(sizes) < len(bufs) || offset < 0 || offset > len(bufs[0]) {
		return 0, errBadBuffer
	}
	if !d.vnetHdr {
		n, err := d.file.Read(bufs[0][offset:])
		if err != nil {
			return 0, err
		}
		if n == 0 {
			return 0, io.ErrNoProgress
		}
		sizes[0] = n
		return 1, nil
	}

	d.readMu.Lock()
	defer d.readMu.Unlock()
	n, err := d.file.Read(d.readBuf)
	if err != nil {
		return 0, err
	}
	if n < virtioNetHdrSize {
		return 0, fmt.Errorf("tunio: short virtio-net header (%d bytes)", n)
	}
	payload := d.readBuf[virtioNetHdrSize:n]
	if len(payload) > len(bufs[0])-offset {
		return 0, io.ErrShortBuffer
	}
	copy(bufs[0][offset:], payload)
	sizes[0] = len(payload)
	return 1, nil
}

func (d *device) Write(bufs [][]byte, offset int) (int, error) {
	for i, buf := range bufs {
		if offset < 0 || offset > len(buf) {
			return i, errBadBuffer
		}
		packet := buf[offset:]
		if d.vnetHdr {
			framed := make([]byte, virtioNetHdrSize+len(packet))
			copy(framed[virtioNetHdrSize:], packet)
			packet = framed
		}
		if len(packet) == 0 {
			continue
		}
		if err := writeAll(d.file, packet); err != nil {
			return i, err
		}
	}
	return len(bufs), nil
}

func (d *device) MTU() (int, error) {
	if mtu := d.mtu.Load(); mtu > 0 {
		return int(mtu), nil
	}
	iface, err := net.InterfaceByName(d.name)
	if err != nil {
		return 0, fmt.Errorf("tunio: interface %s: %w", d.name, err)
	}
	d.mtu.Store(int64(iface.MTU))
	return iface.MTU, nil
}

func (d *device) Name() (string, error) { return d.name, nil }

func (d *device) Events() <-chan Event { return d.events }

func (d *device) BatchSize() int { return 1 }

func (d *device) Close() error {
	d.closeOnce.Do(func() {
		close(d.done)
		d.wg.Wait()
		close(d.events)
		d.closeErr = d.file.Close()
	})
	return d.closeErr
}

func (d *device) startWatcher() {
	if d.name == "" {
		return
	}
	d.wg.Add(1)
	go func() {
		defer d.wg.Done()

		known := false
		lastUp := false
		lastMTU := 0
		check := func() {
			iface, err := net.InterfaceByName(d.name)
			if err != nil {
				if known && lastUp {
					lastUp = false
					d.emit(EventDown)
				}
				return
			}
			up := iface.Flags&net.FlagUp != 0
			mtu := iface.MTU
			if mtu > 0 {
				d.mtu.Store(int64(mtu))
			}
			if !known {
				known = true
				lastUp = up
				lastMTU = mtu
				if up {
					d.emit(EventUp)
				}
				return
			}
			if up != lastUp {
				lastUp = up
				if up {
					d.emit(EventUp)
				} else {
					d.emit(EventDown)
				}
			}
			if mtu != lastMTU {
				lastMTU = mtu
				d.emit(EventMTUUpdate)
			}
		}

		check()
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-d.done:
				return
			case <-ticker.C:
				check()
			}
		}
	}()
}

func (d *device) emit(ev Event) {
	select {
	case d.events <- ev:
	default:
	}
}

func ioctl(fd int, request uintptr, arg unsafe.Pointer) error {
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), request, uintptr(arg))
	if errno != 0 {
		return errno
	}
	return nil
}

func queryVnetHdr(fd int) bool {
	var size int32
	if err := ioctl(fd, syscall.TUNGETVNETHDRSZ, unsafe.Pointer(&size)); err != nil {
		return false
	}
	return size > 0
}

func setInterfaceMTU(name string, mtu int) error {
	sock, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_DGRAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		return fmt.Errorf("tunio: socket for MTU: %w", err)
	}
	defer syscall.Close(sock)
	req := ifreqInt{Value: int32(mtu)}
	copy(req.Name[:], name)
	if err := ioctl(sock, syscall.SIOCSIFMTU, unsafe.Pointer(&req)); err != nil {
		return fmt.Errorf("tunio: SIOCSIFMTU: %w", err)
	}
	return nil
}

func cString(b []byte) string {
	for i, c := range b {
		if c == 0 {
			return string(b[:i])
		}
	}
	return string(b)
}

func writeAll(f *os.File, p []byte) error {
	for len(p) > 0 {
		n, err := f.Write(p)
		if n > 0 {
			p = p[n:]
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

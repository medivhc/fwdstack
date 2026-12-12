//go:build linux || android

package tundev

import (
	"fmt"
	"io"
	"os"
	"sync"
	"syscall"
)

// FD is the shared fd-backed backend used by Linux FromFD and Android
// VpnService. VpnService replaces the fd when the VPN is re-established, so
// ReplaceFD swaps the descriptor without changing the Device identity, event
// channel or the forwarding loops that hold it.
type FD struct {
	mu     sync.RWMutex
	file   *os.File
	name   string
	mtu    int
	closed bool
}

var _ Backend = (*FD)(nil)

// NewFD wraps an existing packet-oriented TUN fd.
func NewFD(fd int, name string, mtu int) (*FD, error) {
	if fd < 0 {
		return nil, fmt.Errorf("tunio: invalid file descriptor %d", fd)
	}
	if mtu <= 0 {
		mtu = 1500
	}
	if err := setNonblock(fd); err != nil {
		return nil, err
	}
	if name == "" {
		name = fmt.Sprintf("vpnfd%d", fd)
	}
	file := os.NewFile(uintptr(fd), name)
	if file == nil {
		return nil, fmt.Errorf("tunio: could not wrap file descriptor %d", fd)
	}
	return &FD{file: file, name: name, mtu: mtu}, nil
}

func setNonblock(fd int) error {
	if err := syscall.SetNonblock(fd, true); err != nil {
		return fmt.Errorf("tunio: set nonblock fd %d: %w", fd, err)
	}
	return nil
}

// ReadPacket reads one complete IP packet.
func (d *FD) ReadPacket(dst []byte) (int, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed {
		return 0, os.ErrClosed
	}
	n, err := d.file.Read(dst)
	if err != nil {
		return 0, err
	}
	if n == 0 {
		return 0, io.ErrNoProgress
	}
	return n, nil
}

// WritePacket writes one complete IP packet.
func (d *FD) WritePacket(pkt []byte) error {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.closed {
		return os.ErrClosed
	}
	return writeAll(d.file, pkt)
}

// MTU returns the MTU supplied when the device was opened (VpnService owns the
// real interface MTU; the configured value is the stack's supported MTU).
func (d *FD) MTU() (int, error) { return d.mtu, nil }

// Name returns the stable logical name; unlike the fd it survives ReplaceFD.
func (d *FD) Name() (string, error) { return d.name, nil }

// ReplaceFD swaps the underlying descriptor, for example after Android
// VpnService.establish returns a new fd. The old fd is closed after the swap.
func (d *FD) ReplaceFD(fd int) error {
	if fd < 0 {
		return fmt.Errorf("tunio: invalid file descriptor %d", fd)
	}
	if err := setNonblock(fd); err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), d.name)
	if file == nil {
		return fmt.Errorf("tunio: could not wrap file descriptor %d", fd)
	}

	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		_ = file.Close()
		return os.ErrClosed
	}
	old := d.file
	d.file = file
	d.mu.Unlock()
	if old != nil {
		return old.Close()
	}
	return nil
}

// Close closes the current descriptor exactly once.
func (d *FD) Close() error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil
	}
	d.closed = true
	file := d.file
	d.mu.Unlock()
	if file == nil {
		return nil
	}
	return file.Close()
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

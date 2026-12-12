//go:build linux || android

package tundev

import (
	"errors"
	"fmt"
	"io"
	"syscall"
	"testing"
)

// TestContractAndroidVpnFDReplaceThroughSharedWrapper fixes the Android
// VpnService lifecycle contract at the shared wrapper boundary: replacing the
// fd after VpnService.establish must keep the Device identity, name, MTU and
// event channel stable, while the old descriptor is closed. Forwarding loops
// hold the PacketDevice, not the raw fd, so this must work without rebuilding
// the device.
func TestContractAndroidVpnFDReplaceThroughSharedWrapper(t *testing.T) {
	oldFD, oldPeer := socketpair(t)
	fdDev, err := NewFD(oldFD, "vpn0", 1420)
	if err != nil {
		t.Fatalf("NewFD: %v", err)
	}
	dev := New(fdDev, Options{EmitUp: true})
	events := dev.Events()
	if got := <-events; got != EventUp {
		t.Fatalf("initial event = %v, want EventUp", got)
	}
	if got := dev.BatchSize(); got != 1 {
		t.Fatalf("BatchSize = %d, want 1", got)
	}

	newFD, newPeer := socketpair(t)
	if err := fdDev.ReplaceFD(newFD); err != nil {
		t.Fatalf("ReplaceFD: %v", err)
	}

	if got := dev.Events(); got != events {
		t.Fatal("ReplaceFD replaced the event channel; forwarding loops lost link events")
	}
	if name, err := dev.Name(); err != nil || name != "vpn0" {
		t.Fatalf("Name after replace = %q, %v; want vpn0", name, err)
	}
	if mtu, err := dev.MTU(); err != nil || mtu != 1420 {
		t.Fatalf("MTU after replace = %d, %v; want 1420", mtu, err)
	}

	if _, err := syscall.Write(newPeer, []byte("after-rebuild")); err != nil {
		t.Fatalf("write new peer: %v", err)
	}
	buf := make([]byte, 64)
	sizes := make([]int, 1)
	n, err := dev.Read([][]byte{buf}, sizes, 3)
	if err != nil || n != 1 || string(buf[3:3+sizes[0]]) != "after-rebuild" {
		t.Fatalf("Read after replace = %d, %v, sizes=%v, buf=%q", n, err, sizes, buf)
	}
	if _, err := dev.Write([][]byte{[]byte("egress")}, 0); err != nil {
		t.Fatalf("Write after replace: %v", err)
	}
	out := make([]byte, 16)
	n, err = syscall.Read(newPeer, out)
	if err != nil || string(out[:n]) != "egress" {
		t.Fatalf("peer read after replace = %d, %v, %q", n, err, out[:n])
	}

	// The old VpnService fd must be closed, otherwise a rebuild leaks the
	// previous tunnel descriptor and its queued packets.
	readBuf := make([]byte, 1)
	if n, err := syscall.Read(oldPeer, readBuf); n != 0 || err != nil {
		t.Fatalf("old peer after replace = %d, %v; want 0, EOF", n, err)
	}
	_ = syscall.Close(oldPeer)
	defer syscall.Close(newPeer)

	if err := dev.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := <-events; got != EventDown {
		t.Fatalf("close event = %v, want EventDown", got)
	}
	if _, ok := <-events; ok {
		t.Fatal("event channel still open after Close")
	}

	// ReplaceFD after Close must fail and close the spare fd rather than
	// resurrecting the device.
	spare, sparePeer := socketpair(t)
	defer syscall.Close(sparePeer)
	if err := fdDev.ReplaceFD(spare); err == nil {
		t.Fatal("ReplaceFD after Close = nil, want error")
	}
}

// TestContractAndroidVpnFDOversizedPacketIsRejectedWithoutLosingSync verifies
// that a packet larger than the caller's buffer yields io.ErrShortBuffer,
// leaves sizes untouched, and does not poison the next read. Android callers
// often reuse a small L3 buffer across the VPN fd; a truncated IP packet must
// never be reported as a valid frame.
func TestContractAndroidVpnFDOversizedPacketIsRejectedWithoutLosingSync(t *testing.T) {
	fd, peer := socketpair(t)
	defer syscall.Close(peer)
	fdDev, err := NewFD(fd, "vpn0", 1420)
	if err != nil {
		t.Fatalf("NewFD: %v", err)
	}
	dev := New(fdDev, Options{})
	defer dev.Close()

	if _, err := syscall.Write(peer, make([]byte, 64)); err != nil {
		t.Fatalf("write oversized packet: %v", err)
	}
	buf := make([]byte, 8)
	sizes := []int{-1}
	n, err := dev.Read([][]byte{buf}, sizes, 0)
	if n != 0 || !errors.Is(err, io.ErrShortBuffer) {
		t.Fatalf("oversized Read = %d, %v; want 0, io.ErrShortBuffer", n, err)
	}
	if sizes[0] != -1 {
		t.Fatalf("sizes changed on rejected packet: %v", sizes)
	}

	if _, err := syscall.Write(peer, []byte("next")); err != nil {
		t.Fatalf("write next packet: %v", err)
	}
	n, err = dev.Read([][]byte{buf}, sizes, 0)
	if err != nil || n != 1 || sizes[0] != 4 || string(buf[:sizes[0]]) != "next" {
		t.Fatalf("Read after rejected packet = %d, %v, sizes=%v, buf=%q", n, err, sizes, buf)
	}
}

// TestContractAndroidVpnFDDefaultsAndRejectedReplaceKeepCurrent pins the
// VpnService fd defaults and the failed-replacement path: an empty name and a
// zero MTU fall back to vpnfd<fd>/1500, and ReplaceFD with an invalid
// descriptor must return an error without detaching or closing the descriptor
// the live tunnel is still reading.
func TestContractAndroidVpnFDDefaultsAndRejectedReplaceKeepCurrent(t *testing.T) {
	fd, peer := socketpair(t)
	defer syscall.Close(peer)
	fdDev, err := NewFD(fd, "", 0)
	if err != nil {
		t.Fatalf("NewFD: %v", err)
	}
	if name, err := fdDev.Name(); err != nil || name != fmt.Sprintf("vpnfd%d", fd) {
		t.Fatalf("default Name = %q, %v; want vpnfd%d", name, err, fd)
	}
	if mtu, err := fdDev.MTU(); err != nil || mtu != 1500 {
		t.Fatalf("default MTU = %d, %v; want 1500", mtu, err)
	}

	dev := New(fdDev, Options{})
	defer dev.Close()

	if err := fdDev.ReplaceFD(-1); err == nil {
		t.Fatal("ReplaceFD(-1) = nil, want invalid descriptor error")
	}

	if _, err := syscall.Write(peer, []byte("still-current")); err != nil {
		t.Fatalf("write peer: %v", err)
	}
	buf := make([]byte, 32)
	sizes := make([]int, 1)
	n, err := dev.Read([][]byte{buf}, sizes, 0)
	if err != nil || n != 1 || string(buf[:sizes[0]]) != "still-current" {
		t.Fatalf("Read after rejected ReplaceFD = %d, %v, sizes=%v, buf=%q", n, err, sizes, buf)
	}
}

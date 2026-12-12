//go:build android

package tunio

import (
	"strings"
	"syscall"
	"testing"
)

func androidSocketpair(t *testing.T) (int, int) {
	t.Helper()
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatalf("Socketpair: %v", err)
	}
	return pair[0], pair[1]
}

// TestContractAndroidOpenRequiresVpnService fixes the platform entry-point
// contract: Android cannot create a TUN interface directly, and FromFD is only
// a compatibility wrapper around FromVpnService.
func TestContractAndroidOpenRequiresVpnService(t *testing.T) {
	if _, err := Open(Config{}); err == nil || !strings.Contains(err.Error(), "FromVpnService") {
		t.Fatalf("Open on Android = %v, want an error pointing at FromVpnService", err)
	}
	if _, err := FromFD(-1, "vpn0"); err == nil {
		t.Fatal("FromFD(-1) = nil, want invalid descriptor error")
	}
}

// TestContractAndroidValidationDoesNotConsumeFD verifies that option
// validation happens before the fd is wrapped. A rejected config must leave
// the VpnService descriptor owned by the app instead of taking it over and
// closing it on an error path.
func TestContractAndroidValidationDoesNotConsumeFD(t *testing.T) {
	fd, peer := androidSocketpair(t)
	defer syscall.Close(peer)
	defer syscall.Close(fd)

	bad := []Config{
		{MultiQueue: true},
		{VnetHdr: true},
		{MTU: -1},
	}
	for _, cfg := range bad {
		if _, err := FromVpnService(fd, cfg); err == nil {
			t.Fatalf("FromVpnService(%+v) = nil, want validation error", cfg)
		}
	}

	// The descriptor must still be usable and blocking (validation must not
	// have called setNonblock or wrapped it into an os.File).
	if _, err := syscall.Write(peer, []byte("still-ours")); err != nil {
		t.Fatalf("write peer after rejected configs: %v", err)
	}
	buf := make([]byte, 32)
	n, err := syscall.Read(fd, buf)
	if err != nil || string(buf[:n]) != "still-ours" {
		t.Fatalf("fd read after rejected configs = %d, %v, %q", n, err, buf[:n])
	}
}

// TestContractAndroidFromVpnServiceReplaceKeepsDevice fixes the VpnService
// lifecycle through the public tunio entry point: rebuilding the tunnel swaps
// the fd but preserves the Device, name, MTU and event channel, and closes the
// old descriptor.
func TestContractAndroidFromVpnServiceReplaceKeepsDevice(t *testing.T) {
	oldFD, oldPeer := androidSocketpair(t)
	dev, err := FromVpnService(oldFD, Config{Name: "vpn0", MTU: 1420})
	if err != nil {
		_ = syscall.Close(oldPeer)
		t.Fatalf("FromVpnService: %v", err)
	}
	defer dev.Close()

	vpn, ok := dev.(*VpnDevice)
	if !ok {
		t.Fatalf("FromVpnService returned %T, want *VpnDevice", dev)
	}
	events := dev.Events()
	if got := <-events; got != EventUp {
		t.Fatalf("initial event = %v, want EventUp", got)
	}
	if got := dev.BatchSize(); got != 1 {
		t.Fatalf("BatchSize = %d, want 1", got)
	}

	newFD, newPeer := androidSocketpair(t)
	defer syscall.Close(newPeer)
	if err := vpn.ReplaceFD(newFD); err != nil {
		t.Fatalf("ReplaceFD: %v", err)
	}
	if got := dev.Events(); got != events {
		t.Fatal("ReplaceFD replaced the event channel")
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
	n, err := dev.Read([][]byte{buf}, sizes, 2)
	if err != nil || n != 1 || string(buf[2:2+sizes[0]]) != "after-rebuild" {
		t.Fatalf("Read after replace = %d, %v, sizes=%v, buf=%q", n, err, sizes, buf)
	}

	readBuf := make([]byte, 1)
	if n, err := syscall.Read(oldPeer, readBuf); n != 0 || err != nil {
		t.Fatalf("old peer after replace = %d, %v; want 0, EOF", n, err)
	}
	_ = syscall.Close(oldPeer)

	if err := dev.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := <-dev.Events(); got != EventDown {
		t.Fatalf("close event = %v, want EventDown", got)
	}
}

// TestContractAndroidFromFDFallbackUsesVpnDevice fixes the compatibility fd
// path documented in PLATFORMS.md: FromFD on Android is a thin wrapper over
// FromVpnService, so it must return a *VpnDevice with the caller's name and the
// default MTU, and packets must flow through the raw VpnService descriptor.
func TestContractAndroidFromFDFallbackUsesVpnDevice(t *testing.T) {
	fd, peer := androidSocketpair(t)
	defer syscall.Close(peer)
	dev, err := FromFD(fd, "fd0")
	if err != nil {
		t.Fatalf("FromFD: %v", err)
	}
	defer dev.Close()

	if _, ok := dev.(*VpnDevice); !ok {
		t.Fatalf("FromFD returned %T, want *VpnDevice", dev)
	}
	if name, err := dev.Name(); err != nil || name != "fd0" {
		t.Fatalf("Name = %q, %v; want fd0", name, err)
	}
	if mtu, err := dev.MTU(); err != nil || mtu != defaultAndroidMTU {
		t.Fatalf("MTU = %d, %v; want %d", mtu, err, defaultAndroidMTU)
	}
	if got := <-dev.Events(); got != EventUp {
		t.Fatalf("initial event = %v, want EventUp", got)
	}

	if _, err := syscall.Write(peer, []byte("fd-path")); err != nil {
		t.Fatalf("write peer: %v", err)
	}
	buf := make([]byte, 32)
	sizes := make([]int, 1)
	n, err := dev.Read([][]byte{buf}, sizes, 0)
	if err != nil || n != 1 || string(buf[:sizes[0]]) != "fd-path" {
		t.Fatalf("Read = %d, %v, sizes=%v, buf=%q", n, err, sizes, buf)
	}
}

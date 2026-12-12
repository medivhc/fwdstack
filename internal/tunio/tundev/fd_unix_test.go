//go:build linux || android

package tundev

import (
	"syscall"
	"testing"
)

func socketpair(t *testing.T) (int, int) {
	t.Helper()
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatalf("Socketpair: %v", err)
	}
	return pair[0], pair[1]
}

func readPacket(t *testing.T, dev *FD) string {
	t.Helper()
	buf := make([]byte, 64)
	n, err := dev.ReadPacket(buf)
	if err != nil {
		t.Fatalf("ReadPacket: %v", err)
	}
	return string(buf[:n])
}

func TestFDReadWrite(t *testing.T) {
	fd, peer := socketpair(t)
	defer syscall.Close(peer)
	dev, err := NewFD(fd, "vpn0", 1420)
	if err != nil {
		t.Fatalf("NewFD: %v", err)
	}
	defer dev.Close()

	if name, _ := dev.Name(); name != "vpn0" {
		t.Fatalf("Name = %q", name)
	}
	if mtu, _ := dev.MTU(); mtu != 1420 {
		t.Fatalf("MTU = %d", mtu)
	}

	if _, err := syscall.Write(peer, []byte("inbound")); err != nil {
		t.Fatal(err)
	}
	if got := readPacket(t, dev); got != "inbound" {
		t.Fatalf("read = %q", got)
	}
	if err := dev.WritePacket([]byte("outbound")); err != nil {
		t.Fatal(err)
	}
	out := make([]byte, 32)
	n, err := syscall.Read(peer, out)
	if err != nil || string(out[:n]) != "outbound" {
		t.Fatalf("peer read = %d, %v, %q", n, err, out[:n])
	}
}

func TestFDReplaceKeepsIdentityAndClosesOldDescriptor(t *testing.T) {
	oldFD, oldPeer := socketpair(t)
	dev, err := NewFD(oldFD, "vpn0", 1500)
	if err != nil {
		t.Fatalf("NewFD: %v", err)
	}
	defer dev.Close()

	newFD, newPeer := socketpair(t)
	defer syscall.Close(newPeer)
	if err := dev.ReplaceFD(newFD); err != nil {
		t.Fatalf("ReplaceFD: %v", err)
	}

	if _, err := syscall.Write(newPeer, []byte("after-rebuild")); err != nil {
		t.Fatal(err)
	}
	if got := readPacket(t, dev); got != "after-rebuild" {
		t.Fatalf("read after replace = %q", got)
	}
	if name, _ := dev.Name(); name != "vpn0" {
		t.Fatalf("Name after replace = %q", name)
	}

	// The old descriptor must be closed: reading from the old peer sees EOF
	// instead of leaving a stale VpnService fd open across a rebuild.
	buf := make([]byte, 1)
	n, err := syscall.Read(oldPeer, buf)
	if err != nil || n != 0 {
		t.Fatalf("old peer read = %d, %v, want 0 (EOF)", n, err)
	}
	_ = syscall.Close(oldPeer)
}

func TestFDCloseIsIdempotent(t *testing.T) {
	fd, peer := socketpair(t)
	defer syscall.Close(peer)
	dev, err := NewFD(fd, "", 1500)
	if err != nil {
		t.Fatalf("NewFD: %v", err)
	}
	if err := dev.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := dev.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := dev.ReadPacket(make([]byte, 8)); err == nil {
		t.Fatal("ReadPacket after Close = nil, want error")
	}
	if err := dev.ReplaceFD(peer); err == nil {
		t.Fatal("ReplaceFD after Close = nil, want error")
	}
}

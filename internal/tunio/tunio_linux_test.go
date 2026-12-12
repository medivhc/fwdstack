//go:build linux && !android

package tunio

import (
	"os"
	"strings"
	"syscall"
	"testing"
)

func TestOpenRejectsInvalidConfig(t *testing.T) {
	if _, err := Open(Config{MultiQueue: true}); err == nil {
		t.Fatal("MultiQueue was accepted")
	}
	if _, err := Open(Config{Name: strings.Repeat("x", ifNameSize)}); err == nil {
		t.Fatal("oversized interface name was accepted")
	}
	if _, err := Open(Config{MTU: -1}); err == nil {
		t.Fatal("negative MTU was accepted")
	}
	if _, err := FromFD(-1, "tun0"); err == nil {
		t.Fatal("negative fd was accepted")
	}
}

func TestOpenTUN(t *testing.T) {
	if _, err := os.Stat("/dev/net/tun"); err != nil {
		t.Skipf("/dev/net/tun unavailable: %v", err)
	}
	if os.Geteuid() != 0 {
		t.Skip("TUN open requires root in this environment")
	}

	dev, err := Open(Config{MTU: 1400})
	if err != nil {
		t.Skipf("TUN unavailable: %v", err)
	}
	defer func() {
		if err := dev.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
		if err := dev.Close(); err != nil {
			t.Errorf("second Close: %v", err)
		}
	}()

	name, err := dev.Name()
	if err != nil || name == "" {
		t.Fatalf("Name = %q, %v", name, err)
	}
	mtu, err := dev.MTU()
	if err != nil || mtu <= 0 {
		t.Fatalf("MTU = %d, %v", mtu, err)
	}
	if dev.BatchSize() != 1 {
		t.Fatalf("BatchSize = %d, want 1", dev.BatchSize())
	}
	if dev.Events() == nil {
		t.Fatal("Events returned nil")
	}
}

func TestOpenTUNVnetHdr(t *testing.T) {
	if _, err := os.Stat("/dev/net/tun"); err != nil {
		t.Skipf("/dev/net/tun unavailable: %v", err)
	}
	if os.Geteuid() != 0 {
		t.Skip("TUN open requires root in this environment")
	}
	dev, err := Open(Config{VnetHdr: true})
	if err != nil {
		t.Skipf("virtio-net header unsupported: %v", err)
	}
	defer dev.Close()
	if dev.BatchSize() != 1 {
		t.Fatalf("BatchSize = %d, want 1", dev.BatchSize())
	}
}

func TestFromFDReadWrite(t *testing.T) {
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(pair[1])
	dev, err := FromFD(pair[0], "test0")
	if err != nil {
		t.Fatalf("FromFD: %v", err)
	}
	defer dev.Close()
	if name, _ := dev.Name(); name != "test0" {
		t.Fatalf("Name = %q", name)
	}

	if _, err := syscall.Write(pair[1], []byte("inbound")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 32)
	sizes := make([]int, 1)
	n, err := dev.Read([][]byte{buf}, sizes, 0)
	if err != nil || n != 1 || string(buf[:sizes[0]]) != "inbound" {
		t.Fatalf("Read = %d, %v, %q", n, err, buf)
	}

	if _, err := dev.Write([][]byte{[]byte("outbound")}, 0); err != nil {
		t.Fatal(err)
	}
	out := make([]byte, 32)
	n, err = syscall.Read(pair[1], out)
	if err != nil || string(out[:n]) != "outbound" {
		t.Fatalf("peer read = %d, %v, %q", n, err, out[:n])
	}
}

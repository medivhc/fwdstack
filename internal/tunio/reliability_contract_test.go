//go:build linux && !android

package tunio

// Reliability contract tests for the link device boundary.
//
// These complement the TCP termination tests: when the peer side of a TUN-like
// fd disappears, Read must surface a terminal error instead of an empty packet,
// and Write must report the broken link instead of silently dropping data.
// Buffer-shape violations are also part of the contract because a malformed
// batch must never panic or be treated as a valid zero-length frame.

import (
	"errors"
	"io"
	"syscall"
	"testing"
)

func newSocketpairDevice(t *testing.T) (Device, int) {
	t.Helper()
	pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatalf("Socketpair: %v", err)
	}
	dev, err := FromFD(pair[0], "contract0")
	if err != nil {
		_ = syscall.Close(pair[0])
		_ = syscall.Close(pair[1])
		t.Fatalf("FromFD: %v", err)
	}
	return dev, pair[1]
}

func TestContractDevicePeerDisconnect(t *testing.T) {
	dev, peer := newSocketpairDevice(t)
	defer dev.Close()

	// Closing the peer simulates the link disappearing. Read must report EOF,
	// not a zero-length packet that the forwarding loop could mistake for an
	// empty frame.
	if err := syscall.Close(peer); err != nil {
		t.Fatalf("close peer: %v", err)
	}
	sizes := make([]int, 1)
	n, err := dev.Read([][]byte{make([]byte, 64)}, sizes, 0)
	if n != 0 || !errors.Is(err, io.EOF) {
		t.Fatalf("Read after peer disconnect = %d, %v, want 0, io.EOF", n, err)
	}

	// Writes must fail once the peer is gone; the caller needs a signal to
	// stop the egress loop rather than assume delivery succeeded.
	if _, err := dev.Write([][]byte{[]byte("packet")}, 0); err == nil {
		t.Fatal("Write after peer disconnect = nil, want error")
	}
}

func TestContractDeviceRejectsInvalidBuffers(t *testing.T) {
	dev, peer := newSocketpairDevice(t)
	defer dev.Close()
	defer syscall.Close(peer)

	buf := make([]byte, 16)
	if _, err := dev.Read([][]byte{buf}, nil, 0); !errors.Is(err, errBadBuffer) {
		t.Fatalf("Read with short sizes = %v, want errBadBuffer", err)
	}
	if _, err := dev.Read([][]byte{buf}, []int{0}, len(buf)+1); !errors.Is(err, errBadBuffer) {
		t.Fatalf("Read with out-of-range offset = %v, want errBadBuffer", err)
	}
	if _, err := dev.Write([][]byte{buf}, len(buf)+1); !errors.Is(err, errBadBuffer) {
		t.Fatalf("Write with out-of-range offset = %v, want errBadBuffer", err)
	}
}

func TestContractDeviceClosed(t *testing.T) {
	dev, peer := newSocketpairDevice(t)
	defer syscall.Close(peer)
	if err := dev.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := dev.Read([][]byte{make([]byte, 16)}, make([]int, 1), 0); err == nil {
		t.Fatal("Read after Close = nil, want error")
	}
	if _, err := dev.Write([][]byte{[]byte("packet")}, 0); err == nil {
		t.Fatal("Write after Close = nil, want error")
	}
}

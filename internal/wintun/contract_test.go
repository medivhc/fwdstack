package wintun

import (
	"errors"
	"strings"
	"testing"

	"github.com/medivhc/fwdstack/internal/tunio/tundev"
)

// TestContractWintunPacketAndRingBoundaries fixes the Wintun adapter contract
// that the shared tunio/tundev wrapper relies on: the adapter carries exactly
// one IP packet per send/receive, uses the same 65535-byte packet ceiling as the
// generic L3 device, and rejects ring/MTU/name values that the DLL would
// otherwise discover only at Open time.
func TestContractWintunPacketAndRingBoundaries(t *testing.T) {
	if MaxPacketSize != tundev.DefaultMaxPacket {
		t.Fatalf("MaxPacketSize = %d, want shared tundev limit %d", MaxPacketSize, tundev.DefaultMaxPacket)
	}
	if DefaultMTU < MinMTU || DefaultMTU > MaxMTU {
		t.Fatalf("DefaultMTU %d outside %d..%d", DefaultMTU, MinMTU, MaxMTU)
	}
	if DefaultRingCapacity < MinRingCapacity || DefaultRingCapacity > MaxRingCapacity {
		t.Fatalf("DefaultRingCapacity %#x outside %#x..%#x", DefaultRingCapacity, MinRingCapacity, MaxRingCapacity)
	}

	packetCases := []struct {
		name    string
		size    int
		wantErr error
	}{
		{name: "empty", size: 0, wantErr: ErrEmptyPacket},
		{name: "single-byte", size: 1},
		{name: "max-packet", size: MaxPacketSize},
		{name: "over-max-packet", size: MaxPacketSize + 1, wantErr: ErrPacketTooLarge},
	}
	for _, tc := range packetCases {
		got, err := PacketSize(make([]byte, tc.size))
		if tc.wantErr != nil {
			if !errors.Is(err, tc.wantErr) {
				t.Errorf("%s: PacketSize error = %v, want %v", tc.name, err, tc.wantErr)
			}
			continue
		}
		if err != nil || got != uint32(tc.size) {
			t.Errorf("%s: PacketSize = %d, %v; want %d, nil", tc.name, got, err, tc.size)
		}
	}

	// Wintun validates the adapter name before it touches wintun.dll. Keep the
	// boundary at 128 bytes so Open can fail deterministically on a machine
	// without the DLL or Administrator privileges.
	maxName := Config{Name: strings.Repeat("x", 128), MTU: MinMTU, RingCapacity: MinRingCapacity}
	if err := maxName.Validate(); err != nil {
		t.Fatalf("128-byte adapter name rejected: %v", err)
	}
	tooLong := maxName
	tooLong.Name += "x"
	if err := tooLong.Validate(); err == nil {
		t.Fatal("129-byte adapter name accepted")
	}

	ringCases := []struct {
		capacity uint32
		ok       bool
	}{
		{capacity: MinRingCapacity, ok: true},
		{capacity: DefaultRingCapacity, ok: true},
		{capacity: MaxRingCapacity, ok: true},
		{capacity: MinRingCapacity - 1},
		{capacity: MaxRingCapacity + 1},
		{capacity: 0x30000}, // not a power of two
	}
	for _, tc := range ringCases {
		err := ValidateRingCapacity(tc.capacity)
		if tc.ok && err != nil {
			t.Errorf("ring capacity %#x rejected: %v", tc.capacity, err)
		}
		if !tc.ok && err == nil {
			t.Errorf("ring capacity %#x accepted", tc.capacity)
		}
	}
}

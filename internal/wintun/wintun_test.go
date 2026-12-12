package wintun

import (
	"errors"
	"testing"
)

func TestConfigDefaultsAndValidation(t *testing.T) {
	cfg := Config{}.WithDefaults()
	if cfg.Name != "fwdst0" || cfg.TunnelType != DefaultTunnelType {
		t.Fatalf("defaults = %+v", cfg)
	}
	if cfg.MTU != DefaultMTU || cfg.RingCapacity != DefaultRingCapacity {
		t.Fatalf("defaults = %+v", cfg)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config rejected: %v", err)
	}

	bad := []Config{
		{MTU: MinMTU - 1},
		{MTU: MaxMTU + 1},
		{RingCapacity: MinRingCapacity - 1},
		{RingCapacity: MaxRingCapacity * 2},
		{RingCapacity: 0x30000}, // not a power of two
	}
	for _, c := range bad {
		if err := c.Validate(); err == nil {
			t.Errorf("config %+v was accepted", c)
		}
	}
}

func TestValidateRingCapacity(t *testing.T) {
	good := []uint32{MinRingCapacity, 0x40000, DefaultRingCapacity, MaxRingCapacity}
	for _, c := range good {
		if err := ValidateRingCapacity(c); err != nil {
			t.Errorf("capacity %#x rejected: %v", c, err)
		}
	}
	bad := []uint32{0, MinRingCapacity - 1, 0x30000, MaxRingCapacity + 1}
	for _, c := range bad {
		if err := ValidateRingCapacity(c); err == nil {
			t.Errorf("capacity %#x accepted", c)
		}
	}
}

func TestPacketSize(t *testing.T) {
	if _, err := PacketSize(nil); !errors.Is(err, ErrEmptyPacket) {
		t.Fatalf("empty packet = %v, want ErrEmptyPacket", err)
	}
	if _, err := PacketSize(make([]byte, MaxPacketSize+1)); !errors.Is(err, ErrPacketTooLarge) {
		t.Fatalf("oversized packet = %v, want ErrPacketTooLarge", err)
	}
	n, err := PacketSize(make([]byte, 1500))
	if err != nil || n != 1500 {
		t.Fatalf("PacketSize(1500) = %d, %v", n, err)
	}
}

package main

import (
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/ip"
)

func TestBuildUDP(t *testing.T) {
	payload := []byte("fwdstack-demo-udp")
	for _, tc := range []struct {
		name string
		src  netip.AddrPort
		dst  netip.AddrPort
	}{
		{"ipv4", netip.MustParseAddrPort("198.18.0.1:18081"), netip.MustParseAddrPort("198.18.0.2:54321")},
		{"ipv6", netip.MustParseAddrPort("[fd00:198:18::1]:18081"), netip.MustParseAddrPort("[fd00:198:18::2]:54321")},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			raw, err := buildUDP(tc.src, tc.dst, payload)
			if err != nil {
				t.Fatalf("buildUDP: %v", err)
			}
			info, err := ip.Parse(raw)
			if err != nil {
				t.Fatalf("ip.Parse: %v", err)
			}
			if info.Src != tc.src.Addr() || info.Dst != tc.dst.Addr() {
				t.Fatalf("tuple = %v -> %v, want %v -> %v", info.Src, info.Dst, tc.src.Addr(), tc.dst.Addr())
			}
			if info.Proto != 17 || info.IsFrag {
				t.Fatalf("proto/fragment = %d/%t, want 17/false", info.Proto, info.IsFrag)
			}
			if !ip.ValidateChecksum(raw, info) {
				t.Fatal("IP header checksum is invalid")
			}
			l4 := raw[info.L4Off : info.L4Off+info.L4Len]
			if got := ip.L4Checksum(info.Src, info.Dst, 17, l4); got != 0 {
				t.Fatalf("UDP checksum verification = %#x, want 0", got)
			}
			if len(l4) != 8+len(payload) || string(l4[8:]) != string(payload) {
				t.Fatalf("UDP payload = %q, want %q", l4[8:], payload)
			}
		})
	}
}

func TestBuildUDPRejectsBadInput(t *testing.T) {
	payload := []byte("x")
	for _, tc := range []struct {
		name string
		src  netip.AddrPort
		dst  netip.AddrPort
	}{
		{"mixed-family", netip.MustParseAddrPort("198.18.0.1:1"), netip.MustParseAddrPort("[fd00::2]:2")},
		{"zero-port", netip.MustParseAddrPort("198.18.0.1:0"), netip.MustParseAddrPort("198.18.0.2:2")},
		{"invalid", netip.AddrPort{}, netip.MustParseAddrPort("198.18.0.2:2")},
	} {
		if _, err := buildUDP(tc.src, tc.dst, payload); err == nil {
			t.Errorf("%s: buildUDP accepted invalid input", tc.name)
		}
	}
}

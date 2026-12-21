package nat

import (
	"net/netip"
	"testing"

	"github.com/medivhc/fwdstack/internal/clock"
)

func TestSNATWildcardInterfaceMatchesEveryEgress(t *testing.T) {
	n := New(Config{
		Enabled: true,
		SNAT: []SNATRule{{
			OutIf:  AnyInterface,
			Source: netip.MustParsePrefix("10.0.0.0/24"),
			To:     a("203.0.113.1"),
		}},
		PortMin: 40000,
		PortMax: 40010,
	}, clock.NewVirtualClock(1))

	for _, outIf := range []int{0, 1, 2} {
		e := newTestEntry(origTuple("10.0.0.2", "198.51.100.2", uint16(40000+outIf), 53, 17))
		if err := n.ApplySNAT(e, outIf); err != nil {
			t.Fatalf("ApplySNAT(outIf=%d): %v", outIf, err)
		}
		if !e.NAT.SrcSet || e.NAT.SrcXlate.Addr() != a("203.0.113.1") {
			t.Fatalf("outIf=%d NAT = %+v, want SNAT to 203.0.113.1", outIf, e.NAT)
		}
	}
	if st := n.Stats(); st.SNATAllocs != 3 || st.SNATFailures != 0 {
		t.Fatalf("Stats = %+v, want 3 allocations", st)
	}
}

func TestDNATWildcardInterfaceMatchesEveryIngress(t *testing.T) {
	n := New(Config{
		Enabled: true,
		DNAT: []DNATRule{{
			InIf:    AnyInterface,
			Proto:   6,
			Dest:    ap("203.0.113.1:8080"),
			To:      ap("10.0.0.2:80"),
			Enabled: true,
		}},
	}, clock.NewVirtualClock(1))

	for _, inIf := range []int{0, 1, 2} {
		e := newTestEntry(origTuple("192.0.2.10", "203.0.113.1", uint16(50000+inIf), 8080, 6))
		if !n.ApplyDNAT(e, inIf) {
			t.Fatalf("ApplyDNAT(inIf=%d) did not match wildcard rule", inIf)
		}
		if !e.NAT.DstSet || e.NAT.DstXlate != ap("10.0.0.2:80") {
			t.Fatalf("inIf=%d NAT = %+v, want DNAT to 10.0.0.2:80", inIf, e.NAT)
		}
	}
	if st := n.Stats(); st.DNATAllocs != 3 || st.DNATFailures != 0 {
		t.Fatalf("Stats = %+v, want 3 allocations", st)
	}
}

func TestNATConcreteInterfaceRuleOverridesWildcard(t *testing.T) {
	clk := clock.NewVirtualClock(1)
	n := New(Config{
		Enabled: true,
		SNAT: []SNATRule{
			{OutIf: AnyInterface, Source: netip.MustParsePrefix("10.0.0.0/24"), To: a("203.0.113.1")},
			{OutIf: 1, Source: netip.MustParsePrefix("10.0.0.0/24"), To: a("203.0.113.9")},
		},
		DNAT: []DNATRule{
			{InIf: AnyInterface, Proto: 17, Dest: ap("203.0.113.1:5353"), To: ap("10.0.0.2:53"), Enabled: true},
			{InIf: 1, Proto: 17, Dest: ap("203.0.113.1:5353"), To: ap("10.0.0.3:53"), Enabled: true},
		},
		PortMin: 40000,
		PortMax: 40010,
	}, clk)

	eWan := newTestEntry(origTuple("10.0.0.2", "198.51.100.2", 40000, 53, 17))
	if err := n.ApplySNAT(eWan, 1); err != nil {
		t.Fatal(err)
	}
	if got := eWan.NAT.SrcXlate.Addr(); got != a("203.0.113.9") {
		t.Fatalf("outIf=1 SNAT addr = %s, want concrete rule 203.0.113.9", got)
	}
	eOther := newTestEntry(origTuple("10.0.0.2", "198.51.100.3", 40001, 53, 17))
	if err := n.ApplySNAT(eOther, 2); err != nil {
		t.Fatal(err)
	}
	if got := eOther.NAT.SrcXlate.Addr(); got != a("203.0.113.1") {
		t.Fatalf("outIf=2 SNAT addr = %s, want wildcard rule 203.0.113.1", got)
	}

	dWan := newTestEntry(origTuple("192.0.2.10", "203.0.113.1", 50000, 5353, 17))
	if !n.ApplyDNAT(dWan, 1) || dWan.NAT.DstXlate != ap("10.0.0.3:53") {
		t.Fatalf("inIf=1 DNAT = %+v, want concrete target 10.0.0.3:53", dWan.NAT)
	}
	dOther := newTestEntry(origTuple("192.0.2.10", "203.0.113.1", 50001, 5353, 17))
	if !n.ApplyDNAT(dOther, 2) || dOther.NAT.DstXlate != ap("10.0.0.2:53") {
		t.Fatalf("inIf=2 DNAT = %+v, want wildcard target 10.0.0.2:53", dOther.NAT)
	}
}

package hostpath

import (
	"net/netip"
	"sync"
	"testing"
)

func ap(s string) netip.AddrPort { return netip.MustParseAddrPort(s) }
func pfx(s string) netip.Prefix  { return netip.MustParsePrefix(s) }

func tcpTuple(src, dst string) Tuple {
	return Tuple{Src: ap(src), Dst: ap(dst), Proto: protoTCP}
}

func TestLocalPrefixMatchesTCP(t *testing.T) {
	table := New()
	table.AddAddr(pfx("10.0.0.0/24"))
	table.AddAddr(pfx("2001:db8:1::/64"))

	if !table.MatchTCP(tcpTuple("198.51.100.2:40000", "10.0.0.5:443")) {
		t.Fatal("IPv4 local prefix did not match TCP")
	}
	if !table.MatchTCP(tcpTuple("[2001:db8:1::2]:40000", "[2001:db8:1::1]:80")) {
		t.Fatal("IPv6 local prefix did not match TCP")
	}
	if table.MatchTCP(tcpTuple("198.51.100.2:40000", "198.51.100.9:443")) {
		t.Fatal("remote destination matched local TCP")
	}
	if table.MatchTCP(Tuple{Src: ap("198.51.100.2:40000"), Dst: ap("10.0.0.5:443"), Proto: 17}) {
		t.Fatal("non-TCP tuple matched local TCP")
	}

	// Host bits are masked so removal uses the canonical network prefix.
	table.AddAddr(pfx("192.0.2.77/24"))
	if !table.MatchTCP(tcpTuple("198.51.100.2:40000", "192.0.2.200:80")) {
		t.Fatal("masked address prefix did not match")
	}
	table.RemoveAddr(pfx("192.0.2.0/24"))
	if table.MatchTCP(tcpTuple("198.51.100.2:40000", "192.0.2.200:80")) {
		t.Fatal("masked prefix remained after canonical removal")
	}

	// Removing the outer prefix must keep the narrower overlapping one active.
	table.AddAddr(pfx("10.0.0.0/25"))
	table.RemoveAddr(pfx("10.0.0.0/24"))
	if !table.MatchTCP(tcpTuple("198.51.100.2:40000", "10.0.0.10:443")) {
		t.Fatal("10.0.0.10 should still match /25")
	}
	if table.MatchTCP(tcpTuple("198.51.100.2:40000", "10.0.0.200:443")) {
		t.Fatal("10.0.0.200 should no longer match")
	}
	table.RemoveAddr(pfx("10.0.0.0/25"))
	if table.MatchTCP(tcpTuple("198.51.100.2:40000", "10.0.0.10:443")) {
		t.Fatal("removed prefix still matched")
	}
}

func TestMappedAddressesNormalize(t *testing.T) {
	table := New()
	table.AddAddr(pfx("::ffff:10.0.0.0/120"))
	if !table.MatchTCP(tcpTuple("[::ffff:198.51.100.2]:40000", "[::ffff:10.0.0.7]:443")) {
		t.Fatal("mapped IPv4 local prefix did not match")
	}
	table.RemoveAddr(pfx("10.0.0.0/24"))
	if table.MatchTCP(tcpTuple("198.51.100.2:40000", "10.0.0.7:443")) {
		t.Fatal("mapped prefix remove did not normalize")
	}
}

func TestListenerAndConnectionMatching(t *testing.T) {
	table := New()
	table.AddListener(ap("192.0.2.10:8080"))
	listenerTuple := tcpTuple("198.51.100.2:40000", "192.0.2.10:8080")
	if !table.MatchTCP(listenerTuple) {
		t.Fatal("listener destination did not match")
	}
	if table.MatchTCP(tcpTuple("198.51.100.2:40000", "192.0.2.10:8081")) {
		t.Fatal("different listener port matched")
	}
	table.RemoveListener(ap("[::ffff:192.0.2.10]:8080"))
	if table.MatchTCP(listenerTuple) {
		t.Fatal("listener remained after normalized remove")
	}

	conn := tcpTuple("198.51.100.2:40000", "203.0.113.10:22")
	reverse := Tuple{Src: conn.Dst, Dst: conn.Src, Proto: protoTCP}
	table.AddConn(conn)
	if !table.MatchTCP(conn) {
		t.Fatal("established connection did not match")
	}
	if !table.MatchTCP(reverse) {
		t.Fatal("reverse direction of established connection did not match")
	}
	if table.MatchTCP(tcpTuple("198.51.100.2:40001", "203.0.113.10:22")) {
		t.Fatal("different source port matched established connection")
	}
	table.RemoveConn(reverse)
	if table.MatchTCP(conn) || table.MatchTCP(reverse) {
		t.Fatal("connection remained after reverse remove")
	}
}

func TestInvalidInputsAreIgnored(t *testing.T) {
	table := New()
	table.AddAddr(netip.Prefix{})
	table.RemoveAddr(netip.Prefix{})
	table.AddListener(netip.AddrPort{})
	table.RemoveListener(netip.AddrPort{})
	table.AddConn(Tuple{})
	table.RemoveConn(Tuple{})
	table.AddConn(Tuple{Src: ap("192.0.2.1:0"), Dst: ap("192.0.2.2:80"), Proto: protoTCP})
	table.AddConn(Tuple{Src: ap("192.0.2.1:10"), Dst: ap("192.0.2.2:80"), Proto: 17})
	if table.MatchTCP(Tuple{}) {
		t.Fatal("zero tuple matched")
	}
	if table.MatchTCP(Tuple{Src: ap("192.0.2.1:10"), Dst: ap("192.0.2.2:80"), Proto: protoTCP}) {
		t.Fatal("invalid conn registration matched")
	}
	if table.MatchTCP(tcpTuple("192.0.2.1:10", "192.0.2.2:80")) {
		t.Fatal("unexpected local match")
	}
}

func TestConcurrentAccess(t *testing.T) {
	table := New()
	table.AddAddr(pfx("10.10.0.0/16"))
	tuple := tcpTuple("198.51.100.2:40000", "10.10.1.5:443")
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				switch i % 4 {
				case 0:
					table.AddAddr(pfx("10.20.0.0/16"))
					table.RemoveAddr(pfx("10.20.0.0/16"))
				case 1:
					table.AddListener(ap("10.10.1.5:443"))
					table.RemoveListener(ap("10.10.1.5:443"))
				case 2:
					table.AddConn(tuple)
					table.RemoveConn(tuple)
				default:
					if !table.MatchTCP(tuple) {
						t.Errorf("local prefix match failed under concurrency")
						return
					}
				}
			}
		}(i)
	}
	wg.Wait()
}

func BenchmarkMatchTCPLocalPrefix(b *testing.B) {
	table := New()
	table.AddAddr(pfx("10.0.0.0/24"))
	table.AddAddr(pfx("2001:db8:1::/64"))
	table.AddListener(ap("10.0.0.1:443"))
	tuple := tcpTuple("198.51.100.2:40000", "10.0.0.5:443")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if !table.MatchTCP(tuple) {
			b.Fatal("no match")
		}
	}
}

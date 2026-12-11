package testutil

import (
	"encoding/binary"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"github.com/medivhc/fwdstack/internal/ip"
)

func TestBuildIPv4UDP(t *testing.T) {
	src := netip.MustParseAddrPort("192.0.2.1:1234")
	dst := netip.MustParseAddrPort("198.51.100.2:53")
	b := BuildIPv4UDP(src, dst, []byte("payload"))
	info, err := ip.Parse(b.Bytes())
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if info.Proto != 17 || info.L4Len != 8+7 || !ip.ValidateChecksum(b.Bytes(), info) {
		t.Fatalf("bad fixture: %+v", info)
	}
	if string(b.Bytes()[28:]) != "payload" {
		t.Fatalf("payload = %q", b.Bytes()[28:])
	}
}

func TestReplayEthernetPCAP(t *testing.T) {
	src := netip.MustParseAddrPort("192.0.2.1:1234")
	dst := netip.MustParseAddrPort("198.51.100.2:53")
	packet := BuildIPv4UDP(src, dst, []byte("pcap")).Bytes()

	path := filepath.Join(t.TempDir(), "test.pcap")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	hdr := make([]byte, 24)
	binary.LittleEndian.PutUint32(hdr[0:4], 0xa1b2c3d4)
	binary.LittleEndian.PutUint16(hdr[4:6], 2)
	binary.LittleEndian.PutUint16(hdr[6:8], 4)
	binary.LittleEndian.PutUint32(hdr[16:20], 65535)
	binary.LittleEndian.PutUint32(hdr[20:24], 1) // Ethernet
	if _, err := f.Write(hdr); err != nil {
		t.Fatal(err)
	}

	writeRecord := func(frame []byte) {
		t.Helper()
		rec := make([]byte, 16)
		binary.LittleEndian.PutUint32(rec[0:4], 1)
		binary.LittleEndian.PutUint32(rec[4:8], 2)
		binary.LittleEndian.PutUint32(rec[8:12], uint32(len(frame)))
		binary.LittleEndian.PutUint32(rec[12:16], uint32(len(frame)))
		if _, err := f.Write(rec); err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(frame); err != nil {
			t.Fatal(err)
		}
	}

	// First frame is non-IP and should be skipped, second is IPv4 in Ethernet.
	writeRecord([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 0x08, 0x06, 0, 0})
	eth := make([]byte, 14+len(packet))
	copy(eth[0:12], []byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11})
	eth[12], eth[13] = 0x08, 0x00
	copy(eth[14:], packet)
	writeRecord(eth)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}

	r, err := NewReplay(path)
	if err != nil {
		t.Fatalf("NewReplay: %v", err)
	}
	defer r.Close()
	got, ok := r.Next()
	if !ok {
		t.Fatalf("Next failed: %v", r.Err())
	}
	if string(got.Bytes()) != string(packet) {
		t.Fatal("replayed packet differs from Ethernet payload")
	}
	if _, ok := r.Next(); ok {
		t.Fatal("unexpected second packet")
	}
	if err := r.Err(); err != nil {
		t.Fatalf("Replay error: %v", err)
	}
}

func TestReplayRejectsBadPCAP(t *testing.T) {
	path := filepath.Join(t.TempDir(), "bad.pcap")
	if err := os.WriteFile(path, []byte("not a pcap file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewReplay(path); !errors.Is(err, ErrBadPCAP) {
		t.Fatalf("NewReplay error = %v, want ErrBadPCAP", err)
	}
	if _, err := NewReplay(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("missing file was accepted")
	}
}

func TestFakeDevice(t *testing.T) {
	d := NewFakeDevice(1500)
	d.Inject([]byte("inbound"))
	buf := make([]byte, 64)
	sizes := make([]int, 1)
	n, err := d.Read([][]byte{buf}, sizes, 0)
	if err != nil || n != 1 || string(buf[:sizes[0]]) != "inbound" {
		t.Fatalf("Read = %d, %v, %q", n, err, buf)
	}
	if _, err := d.Write([][]byte{[]byte("outbound")}, 0); err != nil {
		t.Fatal(err)
	}
	sent := d.Sent()
	if len(sent) != 1 || string(sent[0]) != "outbound" {
		t.Fatalf("Sent = %q", sent)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := d.Read([][]byte{buf}, sizes, 0); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("Read after Close error = %v", err)
	}
}

package stats

import (
	"encoding/json"
	"net/netip"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/medivhc/fwdstack/internal/portmap"
)

type fakePortmap struct {
	mu  sync.Mutex
	st  portmap.Stats
	sts []portmap.Status
}

func (f *fakePortmap) Stats() portmap.Stats {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.st
}

func (f *fakePortmap) Status() []portmap.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]portmap.Status(nil), f.sts...)
}

func TestCollectorPortmapSourceSnapshotCopyAndClear(t *testing.T) {
	pm := &fakePortmap{
		st: portmap.Stats{Accepts: 7, Dialed: 5, Active: 2, Bytes: 4096, Errors: 1, Rejected: 3},
		sts: []portmap.Status{
			{Spec: portmap.Spec{
				ID: "web", Direction: portmap.LocalForward, Proto: "tcp",
				Bind: netip.MustParseAddrPort("10.0.0.1:8080"), Target: "10.0.0.2:80",
				IdleTimeout: 30 * time.Second, MaxConns: 64, Enabled: true,
			}, Listening: true, Active: 2},
			{Spec: portmap.Spec{
				ID: "ssh", Direction: portmap.RemoteForward, Proto: "tcp",
				Bind: netip.MustParseAddrPort("0.0.0.0:9000"), Target: "127.0.0.1:22",
			}, LastError: "missing transport"},
		},
	}
	c := NewCollector()
	c.SetPortmap(pm)

	got := c.Snapshot()
	if got.Portmap != pm.st {
		t.Fatalf("Portmap = %+v, want %+v", got.Portmap, pm.st)
	}
	if len(got.PortmapMappings) != 2 || got.PortmapMappings[0].Spec.ID != "web" || got.PortmapMappings[1].Spec.ID != "ssh" {
		t.Fatalf("PortmapMappings = %+v", got.PortmapMappings)
	}
	// Mutating the snapshot slice must not mutate the source state.
	got.PortmapMappings[0].Spec.ID = "mutated"
	got.PortmapMappings = append(got.PortmapMappings[:0], got.PortmapMappings[1:]...)
	again := c.Snapshot()
	if len(again.PortmapMappings) != 2 || again.PortmapMappings[0].Spec.ID != "web" {
		t.Fatalf("snapshot slice mutation leaked: %+v", again.PortmapMappings)
	}

	var typedNil *fakePortmap
	c.SetPortmap(typedNil)
	cleared := c.Snapshot()
	if cleared.Portmap != (portmap.Stats{}) || len(cleared.PortmapMappings) != 0 {
		t.Fatalf("cleared portmap = %+v / %+v", cleared.Portmap, cleared.PortmapMappings)
	}
}

func TestReportPortmapJSONShapeAndDeterministicOrdering(t *testing.T) {
	snap := Snapshot{
		Uptime:  250 * time.Millisecond,
		Portmap: portmap.Stats{Accepts: 9, Dialed: 8, Active: 1, Bytes: 9000, Errors: 2, Rejected: 4},
		PortmapMappings: []portmap.Status{
			{Spec: portmap.Spec{
				ID: "zeta", Direction: portmap.RemoteForward, Proto: "TCP",
				Bind: netip.MustParseAddrPort("0.0.0.0:9000"), Target: "127.0.0.1:22", Enabled: false,
			}, LastError: "missing transport"},
			{Spec: portmap.Spec{
				ID: "alpha", Direction: portmap.LocalForward, Proto: "tcp",
				Bind: netip.MustParseAddrPort("10.0.0.1:8080"), Target: "10.0.0.2:80", Enabled: true,
			}, Listening: true, Active: 3},
		},
	}
	raw, err := snap.JSON()
	if err != nil {
		t.Fatalf("Snapshot.JSON: %v", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("JSON decode: %v\n%s", err, raw)
	}
	if _, ok := doc["portmap"]; !ok {
		t.Fatalf("JSON missing portmap: %s", raw)
	}
	if _, ok := doc["portmap_mappings"]; !ok {
		t.Fatalf("JSON missing portmap_mappings: %s", raw)
	}
	var report Report
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatalf("Report decode: %v", err)
	}
	if report.Portmap != (ReportPortmap{Accepts: 9, Dialed: 8, Active: 1, Bytes: 9000, Errors: 2, Rejected: 4}) {
		t.Fatalf("portmap = %+v", report.Portmap)
	}
	if len(report.PortmapMappings) != 2 {
		t.Fatalf("portmap_mappings = %+v", report.PortmapMappings)
	}
	if report.PortmapMappings[0].ID != "alpha" || report.PortmapMappings[1].ID != "zeta" {
		t.Fatalf("portmap_mappings not sorted by id: %+v", report.PortmapMappings)
	}
	alpha := report.PortmapMappings[0]
	if alpha.Direction != "L" || alpha.Proto != "tcp" || alpha.Bind != "10.0.0.1:8080" ||
		alpha.Target != "10.0.0.2:80" || !alpha.Enabled || !alpha.Listening || alpha.Active != 3 || alpha.LastError != "" {
		t.Fatalf("alpha mapping = %+v", alpha)
	}
	zeta := report.PortmapMappings[1]
	if zeta.Direction != "R" || zeta.Enabled || zeta.Listening || zeta.Active != 0 || zeta.LastError != "missing transport" {
		t.Fatalf("zeta mapping = %+v", zeta)
	}

	// Zero snapshot must still expose the empty array, not null.
	zeroRaw, err := (Snapshot{}).JSON()
	if err != nil {
		t.Fatalf("zero Snapshot.JSON: %v", err)
	}
	if strings.Contains(string(zeroRaw), `"portmap_mappings":null`) {
		t.Fatalf("zero snapshot encodes null portmap_mappings: %s", zeroRaw)
	}
	if !strings.Contains(string(zeroRaw), `"portmap_mappings":[]`) {
		t.Fatalf("zero snapshot missing empty portmap_mappings: %s", zeroRaw)
	}
}

func TestCollectorPortmapConcurrentSnapshots(t *testing.T) {
	c := NewCollector()
	pm := &fakePortmap{
		st:  portmap.Stats{Accepts: 1},
		sts: []portmap.Status{{Spec: portmap.Spec{ID: "web", Proto: "tcp"}}},
	}
	c.SetPortmap(pm)
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				_ = c.Snapshot()
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for j := 0; j < 100; j++ {
			c.SetPortmap(pm)
			c.SetPortmap(nil)
		}
	}()
	wg.Wait()
}

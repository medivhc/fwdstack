package queue

import "testing"

func TestDropSamplerDeterministicPattern(t *testing.T) {
	// Interval 3 drops candidates 1, 4, 7, ... and admits 2, 3, 5, 6, ...
	s := NewDropSampler(3)
	if s.Interval() != 3 {
		t.Fatalf("Interval() = %d, want 3", s.Interval())
	}
	want := []bool{true, false, false, true, false, false, true, false, false}
	for i, w := range want {
		if got := s.Drop(); got != w {
			t.Fatalf("Drop() #%d = %v, want %v", i+1, got, w)
		}
	}
	if s.Candidates() != uint64(len(want)) {
		t.Fatalf("Candidates() = %d, want %d", s.Candidates(), len(want))
	}
}

func TestDropSamplerIntervalOneDropsEveryCandidate(t *testing.T) {
	for _, interval := range []int{0, -7, DefaultDropInterval} {
		s := NewDropSampler(interval)
		if s.Interval() != DefaultDropInterval {
			t.Fatalf("NewDropSampler(%d).Interval() = %d, want %d", interval, s.Interval(), DefaultDropInterval)
		}
		for i := 0; i < 8; i++ {
			if !s.Drop() {
				t.Fatalf("interval=%d Drop() #%d = false, want true", interval, i+1)
			}
		}
	}
}

func TestDropSamplerZeroValueIsUsable(t *testing.T) {
	var s DropSampler
	if s.Interval() != 0 || s.Candidates() != 0 {
		t.Fatalf("zero sampler = interval %d candidates %d, want 0/0", s.Interval(), s.Candidates())
	}
	// A zero-value sampler has interval 0, which Drop treats as "always drop"
	// so an unconfigured queue never silently admits AQM candidates.
	for i := 0; i < 4; i++ {
		if !s.Drop() {
			t.Fatalf("zero sampler Drop() #%d = false, want true", i+1)
		}
	}
}

func TestDropSamplerMaxInterval(t *testing.T) {
	s := NewDropSampler(MaxDropInterval)
	if s.Interval() != MaxDropInterval {
		t.Fatalf("Interval() = %d, want %d", s.Interval(), MaxDropInterval)
	}
	drops := 0
	for i := 0; i < 4*MaxDropInterval; i++ {
		if s.Drop() {
			drops++
		}
	}
	if drops != 4 {
		t.Fatalf("drops over 4 intervals = %d, want 4", drops)
	}
}

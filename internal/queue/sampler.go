package queue

// DefaultDropInterval is the AQM sampling interval used when a queue's
// drop_interval (or flow_drop_interval) raw parameter is omitted. Interval 1
// preserves the P60/P61 hard early-drop behavior where every candidate packet
// is dropped.
const DefaultDropInterval = 1

// MaxDropInterval is the largest accepted AQM sampling interval.
const MaxDropInterval = 65535

// DropSampler implements the deterministic AQM sampling shared by the fifo,
// shaper, fair and prio queues. It carries no random source: the candidate
// counter is a plain per-queue (or per-flow) counter, so a given packet
// sequence always produces the same drop/admit pattern.
//
// A sampler with interval N drops the 1st, (1+N)th, (1+2N)th... candidate and
// admits the others. Interval 1 therefore drops every candidate.
type DropSampler struct {
	interval   uint64
	candidates uint64
}

// NewDropSampler returns a sampler for interval. Values below 1 are clamped to
// DefaultDropInterval so callers can pass a zero value safely.
func NewDropSampler(interval int) DropSampler {
	if interval < DefaultDropInterval {
		interval = DefaultDropInterval
	}
	return DropSampler{interval: uint64(interval)}
}

// Interval reports the configured sampling interval.
func (s *DropSampler) Interval() int { return int(s.interval) }

// Candidates reports how many AQM candidates the sampler has seen.
func (s *DropSampler) Candidates() uint64 { return s.candidates }

// Drop registers one AQM candidate and reports whether it must be dropped.
// Callers invoke it only when their early-drop threshold is already reached.
func (s *DropSampler) Drop() bool {
	s.candidates++
	return s.interval <= 1 || s.candidates%s.interval == 1
}

package native

import "errors"

var (
	// ErrClosed reports use of a closed engine, listener or connection.
	ErrClosed = errors.New("tcp: closed")
	// ErrTimeout reports a retransmission or handshake timeout.
	ErrTimeout = errors.New("tcp: timeout")
	// ErrReset reports that the peer sent RST or the connection was aborted.
	ErrReset = errors.New("tcp: connection reset")
	// ErrMalformed reports a structurally invalid TCP segment.
	ErrMalformed = errors.New("tcp: malformed segment")
	// ErrChecksum reports an invalid IPv4 or TCP checksum.
	ErrChecksum = errors.New("tcp: bad checksum")
	// ErrNotTCP reports a non-TCP packet injected into the TCP plane.
	ErrNotTCP = errors.New("tcp: not a TCP packet")
	// ErrFragment reports a fragmented packet; the forwarder must reassemble
	// before injecting it into the termination plane.
	ErrFragment = errors.New("tcp: fragmented packet")
	// ErrNoConn reports an inbound segment for an unknown flow.
	ErrNoConn = errors.New("tcp: no matching connection")
	// ErrAddrInUse reports a duplicate listener or local tuple.
	ErrAddrInUse = errors.New("tcp: address already in use")
	// ErrMaxConns reports that the configured connection limit is reached.
	ErrMaxConns = errors.New("tcp: connection limit reached")
	// ErrNoSink reports that no outbound packet sink was installed.
	ErrNoSink = errors.New("tcp: no packet sink")
	// ErrHandshake reports an invalid handshake response.
	ErrHandshake = errors.New("tcp: handshake failed")
	// ErrBacklogFull reports a listener accept queue overflow.
	ErrBacklogFull = errors.New("tcp: accept backlog full")
	// ErrListenerFull reports that a listener reached its connection limit.
	ErrListenerFull = errors.New("tcp: listener connection limit reached")
	// ErrRateLimited reports that a new connection was shed by the rate
	// limiter before reaching a listener.
	ErrRateLimited = errors.New("tcp: connection rate limited")
	// ErrIdleTimeout reports a connection closed by the idle timer.
	ErrIdleTimeout = errors.New("tcp: idle timeout")
)

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// seqLT reports a < b in TCP's 32-bit sequence space.
func seqLT(a, b uint32) bool { return int32(a-b) < 0 }

// seqLEQ reports a <= b in TCP's 32-bit sequence space.
func seqLEQ(a, b uint32) bool { return int32(a-b) <= 0 }

// seqAfter reports a > b in TCP's 32-bit sequence space.
func seqAfter(a, b uint32) bool { return int32(a-b) > 0 }

// seqDiff returns a-b as a signed sequence distance.
func seqDiff(a, b uint32) int32 { return int32(a - b) }

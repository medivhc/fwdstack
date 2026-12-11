package native

// tokenBucket is a monotonic-clock token bucket used to rate limit new
// inbound connections. It is not safe for concurrent use; Engine holds its
// mutex while calling allow.
type tokenBucket struct {
	tokens float64
	burst  float64
	rate   float64
	last   int64
}

func (b *tokenBucket) configure(ratePerSecond, burst int) {
	b.rate = float64(ratePerSecond)
	b.burst = float64(burst)
	if b.burst <= 0 {
		b.burst = b.rate
	}
	b.tokens = b.burst
	b.last = 0
}

func (b *tokenBucket) allow(now int64) bool {
	if b.rate <= 0 {
		return true
	}
	if b.last == 0 {
		b.last = now
	} else if now > b.last {
		b.tokens += float64(now-b.last) / 1e9 * b.rate
		if b.tokens > b.burst {
			b.tokens = b.burst
		}
		b.last = now
	}
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}

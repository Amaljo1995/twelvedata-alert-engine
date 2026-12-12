package engine

import (
	"sort"
	"sync"
	"time"
)

const latencySampleCap = 4096

// LatencyTracker records receive-to-alert detection delays (detected_at - ReceivedAt).
type LatencyTracker struct {
	mu      sync.Mutex
	samples []time.Duration
	next    int
	full    bool
}

func NewLatencyTracker() *LatencyTracker {
	return &LatencyTracker{samples: make([]time.Duration, latencySampleCap)}
}

func (t *LatencyTracker) Observe(d time.Duration) {
	if t == nil || d < 0 {
		return
	}
	t.mu.Lock()
	t.samples[t.next] = d
	t.next = (t.next + 1) % len(t.samples)
	if t.next == 0 {
		t.full = true
	}
	t.mu.Unlock()
}

// Snapshot returns count and percentiles. Missing percentiles are 0 when n==0.
func (t *LatencyTracker) Snapshot() (n int, p50, p99 time.Duration) {
	if t == nil {
		return 0, 0, 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	n = t.next
	if t.full {
		n = len(t.samples)
	}
	if n == 0 {
		return 0, 0, 0
	}
	cp := make([]time.Duration, n)
	if t.full {
		copy(cp, t.samples)
	} else {
		copy(cp, t.samples[:n])
	}
	sort.Slice(cp, func(i, j int) bool { return cp[i] < cp[j] })
	p50 = cp[(n-1)*50/100]
	p99 = cp[(n-1)*99/100]
	return n, p50, p99
}

// LatencyStats is the JSON shape for GET /metrics.
type LatencyStats struct {
	Samples int     `json:"samples"`
	P50Ms   float64 `json:"p50_ms"`
	P99Ms   float64 `json:"p99_ms"`
}

func (s *Service) LatencyStats() LatencyStats {
	n, p50, p99 := s.latency.Snapshot()
	return LatencyStats{
		Samples: n,
		P50Ms:   float64(p50) / float64(time.Millisecond),
		P99Ms:   float64(p99) / float64(time.Millisecond),
	}
}

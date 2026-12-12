package market

import (
	"context"
	"sync"
	"time"
)

// CreditLimiter enforces a fixed-window budget aligned to UTC minutes (the way Twelve
// Data counts credits). On exhaustion Take blocks until the next window opens.
type CreditLimiter struct {
	budget int
	period time.Duration
	now    func() time.Time
	sleep  func(ctx context.Context, d time.Duration) error

	mu         sync.Mutex
	used       int
	window     time.Time
	total      int64
	peak       int
	waits      int64
	rateLimits int64
	perWin     map[int64]int
	keepWins   int
}

func NewCreditLimiter(budget int) *CreditLimiter {
	return newCreditLimiter(budget, time.Minute, time.Now, sleepCtx)
}

// NewCreditLimiterWindow is NewCreditLimiter with a custom window length, for fast demos.
func NewCreditLimiterWindow(budget int, period time.Duration) *CreditLimiter {
	return newCreditLimiter(budget, period, time.Now, sleepCtx)
}

func newCreditLimiter(budget int, period time.Duration, now func() time.Time, sleep func(context.Context, time.Duration) error) *CreditLimiter {
	if budget < 1 {
		budget = 1
	}
	if period <= 0 {
		period = time.Minute
	}
	return &CreditLimiter{
		budget:   budget,
		period:   period,
		now:      now,
		sleep:    sleep,
		window:   now().UTC().Truncate(period),
		perWin:   map[int64]int{},
		keepWins: 120,
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Take blocks until n credits fit in the current window.
func (c *CreditLimiter) Take(n int) {
	_ = c.TakeContext(context.Background(), n)
}

// TakeContext is Take that gives up when ctx is done; no credits are spent on error.
func (c *CreditLimiter) TakeContext(ctx context.Context, n int) error {
	if n > c.budget {
		n = c.budget
	}
	for {
		c.mu.Lock()
		c.rollLocked()
		if c.used+n <= c.budget {
			c.used += n
			c.total += int64(n)
			if c.used > c.peak {
				c.peak = c.used
			}
			c.perWin[c.window.UnixNano()] = c.used
			c.mu.Unlock()
			return nil
		}
		c.waits++
		// +10ms so we land inside the next window rather than on its edge.
		wait := c.window.Add(c.period).Sub(c.now().UTC()) + 10*time.Millisecond
		c.mu.Unlock()
		if err := c.sleep(ctx, wait); err != nil {
			return err
		}
	}
}

func (c *CreditLimiter) rollLocked() {
	win := c.now().UTC().Truncate(c.period)
	if !win.After(c.window) {
		return
	}
	c.window = win
	c.used = 0
	if len(c.perWin) > c.keepWins {
		cutoff := win.Add(-time.Duration(c.keepWins) * c.period).UnixNano()
		for k := range c.perWin {
			if k < cutoff {
				delete(c.perWin, k)
			}
		}
	}
}

// Used returns credits spent in the current window.
func (c *CreditLimiter) Used() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rollLocked()
	return c.used
}

func (c *CreditLimiter) Budget() int { return c.budget }

func (c *CreditLimiter) Period() time.Duration { return c.period }

// WindowStart returns the UTC start of the current window.
func (c *CreditLimiter) WindowStart() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rollLocked()
	return c.window
}

// CreditStats is a point-in-time snapshot for metrics and load tests.
type CreditStats struct {
	Budget      int           `json:"budget"`
	Period      time.Duration `json:"period_ns"`
	Used        int           `json:"used"`
	WindowStart time.Time     `json:"window_start"`
	Total       int64         `json:"total"`
	PeakWindow  int           `json:"peak_window"`
	Waits       int64         `json:"waits"`
	RateLimits  int64         `json:"rate_limits_429"`
	Windows     map[int64]int `json:"-"`
}

// NoteRateLimit records an upstream HTTP/body 429 (or credit exhaustion) event.
func (c *CreditLimiter) NoteRateLimit() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.rateLimits++
	c.mu.Unlock()
}

func (c *CreditLimiter) Stats() CreditStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.rollLocked()
	wins := make(map[int64]int, len(c.perWin))
	for k, v := range c.perWin {
		wins[k] = v
	}
	return CreditStats{
		Budget:      c.budget,
		Period:      c.period,
		Used:        c.used,
		WindowStart: c.window,
		Total:       c.total,
		PeakWindow:  c.peak,
		Waits:       c.waits,
		RateLimits:  c.rateLimits,
		Windows:     wins,
	}
}

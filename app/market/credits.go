package market

import (
	"sync"
	"time"
)

// CreditLimiter enforces a per-minute budget. On exhaustion it waits until the next minute.
type CreditLimiter struct {
	budget int
	mu     sync.Mutex
	used   int
	window time.Time
}

func NewCreditLimiter(budget int) *CreditLimiter {
	now := time.Now().UTC()
	return &CreditLimiter{
		budget: budget,
		window: now.Truncate(time.Minute),
	}
}

func (c *CreditLimiter) Take(n int) {
	for {
		c.mu.Lock()
		now := time.Now().UTC()
		win := now.Truncate(time.Minute)
		if win.After(c.window) {
			c.window = win
			c.used = 0
		}
		if c.used+n <= c.budget {
			c.used += n
			c.mu.Unlock()
			return
		}
		waitUntil := c.window.Add(time.Minute)
		c.mu.Unlock()
		time.Sleep(time.Until(waitUntil) + 10*time.Millisecond)
	}
}

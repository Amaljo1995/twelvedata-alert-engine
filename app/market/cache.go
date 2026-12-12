package market

import (
	"context"
	"sync"
	"time"
)

// TTLCache is an in-memory cache with per-entry expiry, a size cap and
// coalescing of concurrent loads: callers asking for the same key while a load
// is in flight wait for that load instead of spending another credit.
type TTLCache struct {
	ttl        time.Duration
	maxEntries int
	now        func() time.Time

	mu      sync.Mutex
	entries map[string]*cacheEntry
	hits    int64
	misses  int64
}

type cacheEntry struct {
	ready   chan struct{}
	value   any
	err     error
	expires time.Time
}

// CacheStats is a point-in-time view of cache usage.
type CacheStats struct {
	Entries int   `json:"entries"`
	Hits    int64 `json:"hits"`
	Misses  int64 `json:"misses"`
}

func NewTTLCache(ttl time.Duration, maxEntries int) *TTLCache {
	return &TTLCache{
		ttl:        ttl,
		maxEntries: maxEntries,
		now:        time.Now,
		entries:    map[string]*cacheEntry{},
	}
}

// GetOrLoad returns the cached value for key or calls load once to fill it.
// When load returns cacheable=false or an error, the result is handed to the
// waiting callers but not kept, so the next call loads again.
func (c *TTLCache) GetOrLoad(ctx context.Context, key string, load func(context.Context) (value any, cacheable bool, err error)) (any, error) {
	c.mu.Lock()
	if e, ok := c.entries[key]; ok {
		select {
		case <-e.ready:
			if c.now().Before(e.expires) {
				c.hits++
				c.mu.Unlock()
				return e.value, e.err
			}
			delete(c.entries, key)
		default:
			c.hits++
			c.mu.Unlock()
			select {
			case <-e.ready:
				return e.value, e.err
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	c.misses++
	e := &cacheEntry{ready: make(chan struct{})}
	c.entries[key] = e
	c.mu.Unlock()

	value, cacheable, err := load(ctx)

	c.mu.Lock()
	e.value, e.err = value, err
	if err != nil || !cacheable {
		delete(c.entries, key)
	} else {
		e.expires = c.now().Add(c.ttl)
		c.evictLocked()
	}
	close(e.ready)
	c.mu.Unlock()
	return value, err
}

// evictLocked drops expired entries, then the ones closest to expiry, until the
// cache is within maxEntries. In-flight entries are never evicted.
func (c *TTLCache) evictLocked() {
	if c.maxEntries <= 0 || len(c.entries) <= c.maxEntries {
		return
	}
	now := c.now()
	for k, e := range c.entries {
		if isReady(e) && !now.Before(e.expires) {
			delete(c.entries, k)
		}
	}
	for len(c.entries) > c.maxEntries {
		var oldestKey string
		var oldest time.Time
		for k, e := range c.entries {
			if !isReady(e) {
				continue
			}
			if oldestKey == "" || e.expires.Before(oldest) {
				oldestKey, oldest = k, e.expires
			}
		}
		if oldestKey == "" {
			return
		}
		delete(c.entries, oldestKey)
	}
}

func isReady(e *cacheEntry) bool {
	select {
	case <-e.ready:
		return true
	default:
		return false
	}
}

func (c *TTLCache) Stats() CacheStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	return CacheStats{Entries: len(c.entries), Hits: c.hits, Misses: c.misses}
}

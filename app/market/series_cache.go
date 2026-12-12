package market

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// DefaultSeriesTTL bounds how long a daily series is reused; daily entries also expire
// at the next UTC midnight so a new trading day is always refetched.
const DefaultSeriesTTL = 30 * time.Minute

// seriesBuckets are the upstream outputsize values actually requested. Rounding up lets
// backtests with different `days` share one fetch (credits are per call, not per row).
var seriesBuckets = []int{100, 250, 500, 1000, 2500, 5000}

// minDailyFetch is the smallest daily+ fetch: one call covers backtests up to ~460 days,
// so a short request never forces a second credit when a longer one follows.
const minDailyFetch = 500

const maxSeriesEntries = 8192

// SeriesCache is a TTL cache plus in-flight coalescing for time_series/indicator
// responses: N concurrent requests for the same series cost one upstream credit.
type SeriesCache struct {
	ttl time.Duration
	now func() time.Time

	mu       sync.Mutex
	entries  map[string]seriesEntry
	inflight map[string]*seriesCall

	hits      atomic.Int64
	coalesced atomic.Int64
	fetches   atomic.Int64
	errors    atomic.Int64
}

type seriesEntry struct {
	vals    []TimeSeriesValue
	expires time.Time
}

type seriesCall struct {
	size int
	done chan struct{}
	vals []TimeSeriesValue
	err  error
}

// SeriesCacheStats counts how requests were served.
type SeriesCacheStats struct {
	Hits      int64 `json:"hits"`
	Coalesced int64 `json:"coalesced"`
	Fetches   int64 `json:"fetches"`
	Errors    int64 `json:"errors"`
	Entries   int   `json:"entries"`
}

func NewSeriesCache(ttl time.Duration) *SeriesCache {
	return &SeriesCache{
		ttl:      ttl,
		now:      time.Now,
		entries:  map[string]seriesEntry{},
		inflight: map[string]*seriesCall{},
	}
}

func (s *SeriesCache) Stats() SeriesCacheStats {
	s.mu.Lock()
	n := len(s.entries)
	s.mu.Unlock()
	return SeriesCacheStats{
		Hits:      s.hits.Load(),
		Coalesced: s.coalesced.Load(),
		Fetches:   s.fetches.Load(),
		Errors:    s.errors.Load(),
		Entries:   n,
	}
}

func seriesBucket(outputSize int, interval string) int {
	if outputSize <= 0 {
		outputSize = 30 // Twelve Data default
	}
	if _, intraday := intradayDuration(interval); !intraday && outputSize < minDailyFetch {
		outputSize = minDailyFetch
	}
	for _, b := range seriesBuckets {
		if outputSize <= b {
			return b
		}
	}
	return outputSize
}

// Get returns the newest outputSize values for base (symbol+endpoint+interval+params).
// fetch is called with the bucketed size at most once per key across concurrent callers.
func (s *SeriesCache) Get(ctx context.Context, base, interval string, outputSize int, fetch func(ctx context.Context, size int) ([]TimeSeriesValue, error)) ([]TimeSeriesValue, error) {
	want := outputSize
	if want <= 0 {
		want = 30
	}
	bucket := seriesBucket(outputSize, interval)

	s.mu.Lock()
	now := s.now()
	// Any live entry or in-flight call with at least as many rows can serve this request.
	for _, b := range bucketsFrom(bucket) {
		key := base + "|" + strconv.Itoa(b)
		if e, ok := s.entries[key]; ok {
			if now.Before(e.expires) {
				s.mu.Unlock()
				s.hits.Add(1)
				return tail(e.vals, want), nil
			}
			delete(s.entries, key)
		}
	}
	for _, b := range bucketsFrom(bucket) {
		if call, ok := s.inflight[base+"|"+strconv.Itoa(b)]; ok {
			s.mu.Unlock()
			s.coalesced.Add(1)
			return s.wait(ctx, call, want)
		}
	}
	key := base + "|" + strconv.Itoa(bucket)
	call := &seriesCall{size: bucket, done: make(chan struct{})}
	s.inflight[key] = call
	s.mu.Unlock()

	s.fetches.Add(1)
	// Detach from the leader's cancellation so one aborted request cannot fail every waiter.
	go s.run(context.WithoutCancel(ctx), key, interval, call, fetch)
	return s.wait(ctx, call, want)
}

func (s *SeriesCache) run(ctx context.Context, key, interval string, call *seriesCall, fetch func(context.Context, int) ([]TimeSeriesValue, error)) {
	vals, err := fetch(ctx, call.size)
	s.mu.Lock()
	delete(s.inflight, key)
	if err == nil {
		if exp := s.expiry(interval); exp.After(s.now()) {
			if len(s.entries) >= maxSeriesEntries {
				s.sweepLocked()
			}
			s.entries[key] = seriesEntry{vals: vals, expires: exp}
		}
	} else {
		s.errors.Add(1)
	}
	call.vals, call.err = vals, err
	s.mu.Unlock()
	close(call.done)
}

func (s *SeriesCache) wait(ctx context.Context, call *seriesCall, want int) ([]TimeSeriesValue, error) {
	select {
	case <-call.done:
		if call.err != nil {
			return nil, call.err
		}
		return tail(call.vals, want), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *SeriesCache) sweepLocked() {
	now := s.now()
	for k, e := range s.entries {
		if !now.Before(e.expires) {
			delete(s.entries, k)
		}
	}
	if len(s.entries) >= maxSeriesEntries {
		s.entries = map[string]seriesEntry{}
	}
}

// expiry: intraday series live at most one bar; daily+ until min(TTL, next UTC midnight).
func (s *SeriesCache) expiry(interval string) time.Time {
	now := s.now()
	ttl := s.ttl
	if d, ok := intradayDuration(interval); ok && d < ttl {
		ttl = d
	}
	exp := now.Add(ttl)
	if _, intraday := intradayDuration(interval); !intraday {
		u := now.UTC()
		midnight := time.Date(u.Year(), u.Month(), u.Day()+1, 0, 0, 0, 0, time.UTC)
		if midnight.Before(exp) {
			exp = midnight
		}
	}
	return exp
}

func intradayDuration(interval string) (time.Duration, bool) {
	switch {
	case strings.HasSuffix(interval, "min"):
		n, err := strconv.Atoi(strings.TrimSuffix(interval, "min"))
		return time.Duration(n) * time.Minute, err == nil
	case strings.HasSuffix(interval, "h"):
		n, err := strconv.Atoi(strings.TrimSuffix(interval, "h"))
		return time.Duration(n) * time.Hour, err == nil
	}
	return 0, false
}

func bucketsFrom(b int) []int {
	for i, v := range seriesBuckets {
		if v == b {
			return seriesBuckets[i:]
		}
	}
	return []int{b}
}

// tail copies the newest n values (series are oldest→newest).
func tail(vals []TimeSeriesValue, n int) []TimeSeriesValue {
	if n > 0 && len(vals) > n {
		vals = vals[len(vals)-n:]
	}
	out := make([]TimeSeriesValue, len(vals))
	copy(out, vals)
	return out
}

func (c *Client) fetchTimeSeries(ctx context.Context, symbol, interval string, outputSize int) ([]TimeSeriesValue, error) {
	if c.apiKey == "" {
		return nil, fmt.Errorf("no local candles for %s and TWELVEDATA_API_KEY not set", symbol)
	}
	base := "time_series|" + symbol + "|" + interval
	return c.series.Get(ctx, base, interval, outputSize, func(ctx context.Context, size int) ([]TimeSeriesValue, error) {
		return c.upstreamTimeSeries(ctx, symbol, interval, size)
	})
}

func (c *Client) fetchIndicator(ctx context.Context, symbol, name, interval string, timePeriod, outputSize int) ([]TimeSeriesValue, error) {
	if c.apiKey == "" {
		return nil, fmt.Errorf("no local indicator data for %s %s and TWELVEDATA_API_KEY not set", symbol, name)
	}
	base := name + "|" + symbol + "|" + interval + "|" + strconv.Itoa(timePeriod)
	return c.series.Get(ctx, base, interval, outputSize, func(ctx context.Context, size int) ([]TimeSeriesValue, error) {
		return c.upstreamIndicator(ctx, symbol, name, interval, timePeriod, size)
	})
}

func (c *Client) fetchIndicatorOpts(ctx context.Context, symbol, name, interval string, timePeriod, outputSize int, params url.Values, output string) ([]TimeSeriesValue, error) {
	if c.apiKey == "" {
		return nil, fmt.Errorf("no local indicator data for %s %s and TWELVEDATA_API_KEY not set", symbol, name)
	}
	base := name + "|" + symbol + "|" + interval + "|" + strconv.Itoa(timePeriod) + "|" + params.Encode() + "|" + output
	return c.series.Get(ctx, base, interval, outputSize, func(ctx context.Context, size int) ([]TimeSeriesValue, error) {
		return c.upstreamIndicatorOpts(ctx, symbol, name, interval, timePeriod, size, params, output)
	})
}

// SetBaseURL points the client at another Twelve Data compatible host (tests, mocks).
func (c *Client) SetBaseURL(u string) { c.baseURL = strings.TrimRight(u, "/") }

// SetSeriesTTL replaces the series cache; ttl <= 0 keeps coalescing but disables reuse.
func (c *Client) SetSeriesTTL(ttl time.Duration) { c.series = NewSeriesCache(ttl) }

func (c *Client) SeriesCacheStats() SeriesCacheStats { return c.series.Stats() }

func (c *Client) Credits() *CreditLimiter { return c.credits }

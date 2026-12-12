package market

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func mockTwelveData(t *testing.T, hits *atomic.Int64, delay time.Duration) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		time.Sleep(delay)
		n, _ := strconv.Atoi(r.URL.Query().Get("outputsize"))
		key := "close"
		if r.URL.Path != "/time_series" {
			key = r.URL.Path[1:]
		}
		vals := make([]map[string]string, n)
		day := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		for i := range vals {
			vals[i] = map[string]string{
				"datetime": day.AddDate(0, 0, i).Format("2006-01-02"),
				key:        strconv.Itoa(100 + i),
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "values": vals})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newMockClient(t *testing.T, budget int, delay time.Duration) (*Client, *atomic.Int64) {
	var hits atomic.Int64
	srv := mockTwelveData(t, &hits, delay)
	c := NewClient("test-key", NewCreditLimiter(budget), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	c.SetBaseURL(srv.URL)
	return c, &hits
}

func TestSeriesCacheCoalescesConcurrentRequests(t *testing.T) {
	c, hits := newMockClient(t, 610, 50*time.Millisecond)
	ctx := context.Background()

	var wg sync.WaitGroup
	errs := make(chan error, 200)
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			days := []int{7, 30, 60}[i%3]
			vals, err := c.DailySeries(ctx, "AAPL", days+40)
			if err == nil && len(vals) != days+40 {
				err = fmt.Errorf("len = %d, want %d", len(vals), days+40)
			}
			if err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("upstream hits = %d, want 1", got)
	}
	if got := c.Credits().Stats().Total; got != 1 {
		t.Fatalf("credits spent = %d, want 1", got)
	}
	st := c.SeriesCacheStats()
	if st.Fetches != 1 || st.Hits+st.Coalesced != 199 {
		t.Fatalf("cache stats = %+v", st)
	}
}

func TestSeriesCacheServesSmallerFromLargerAndKeysIndicators(t *testing.T) {
	c, hits := newMockClient(t, 610, 0)
	ctx := context.Background()

	big, err := c.DailySeries(ctx, "MSFT", 400)
	if err != nil {
		t.Fatal(err)
	}
	small, err := c.DailySeries(ctx, "MSFT", 70)
	if err != nil {
		t.Fatal(err)
	}
	if len(small) != 70 || small[69] != big[399] {
		t.Fatalf("small slice is not the newest 70 rows of the big one")
	}
	if hits.Load() != 1 {
		t.Fatalf("expected 1 upstream hit, got %d", hits.Load())
	}

	if _, err := c.IndicatorSeries(ctx, "MSFT", "rsi", "1day", 14, 70); err != nil {
		t.Fatal(err)
	}
	if _, err := c.IndicatorSeries(ctx, "MSFT", "rsi", "1day", 7, 70); err != nil {
		t.Fatal(err)
	}
	if _, err := c.IndicatorSeries(ctx, "MSFT", "rsi", "1day", 14, 70); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 3 {
		t.Fatalf("expected distinct rsi periods to fetch separately (3 hits), got %d", hits.Load())
	}
}

func TestSeriesCacheExpiry(t *testing.T) {
	s := NewSeriesCache(30 * time.Minute)
	now := time.Date(2026, 12, 12, 23, 50, 0, 0, time.UTC)
	s.now = func() time.Time { return now }

	if exp := s.expiry("1day"); !exp.Equal(time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("daily expiry should stop at UTC midnight, got %v", exp)
	}
	if exp := s.expiry("5min"); !exp.Equal(now.Add(5 * time.Minute)) {
		t.Fatalf("5min expiry = %v", exp)
	}

	var calls int
	fetch := func(context.Context, int) ([]TimeSeriesValue, error) {
		calls++
		return []TimeSeriesValue{{Datetime: "d", Close: 1}}, nil
	}
	ctx := context.Background()
	_, _ = s.Get(ctx, "k", "1day", 10, fetch)
	_, _ = s.Get(ctx, "k", "1day", 10, fetch)
	if calls != 1 {
		t.Fatalf("calls = %d before expiry, want 1", calls)
	}
	now = now.Add(11 * time.Minute)
	_, _ = s.Get(ctx, "k", "1day", 10, fetch)
	if calls != 2 {
		t.Fatalf("calls = %d after expiry, want 2", calls)
	}
}

func TestSeriesCacheDoesNotCacheErrors(t *testing.T) {
	s := NewSeriesCache(time.Hour)
	var calls int
	fetch := func(context.Context, int) ([]TimeSeriesValue, error) {
		calls++
		if calls == 1 {
			return nil, fmt.Errorf("boom")
		}
		return []TimeSeriesValue{{Close: 1}}, nil
	}
	ctx := context.Background()
	if _, err := s.Get(ctx, "k", "1day", 10, fetch); err == nil {
		t.Fatal("expected error")
	}
	if _, err := s.Get(ctx, "k", "1day", 10, fetch); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}

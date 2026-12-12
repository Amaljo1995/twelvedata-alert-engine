package market

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var earningsBody = map[string]any{
	"earnings": []any{
		map[string]any{"date": "2026-11-02", "eps_estimate": 1.98, "eps_actual": 2.1, "surprise_prc": 6.06},
		map[string]any{"date": "2026-07-30", "eps_estimate": 1.89, "eps_actual": 2.02, "surprise_prc": "6.88"},
	},
}

func TestFieldValuePaths(t *testing.T) {
	root := map[string]any{"earnings": earningsBody}
	cases := []struct {
		path string
		want float64
		ok   bool
	}{
		{"earnings.earnings.0.surprise_prc", 6.06, true},
		{"earnings.earnings.1.surprise_prc", 6.88, true},
		{"earnings.earnings.0.eps_actual", 2.1, true},
		{"earnings.earnings.2.surprise_prc", 0, false},
		{"earnings.earnings.x.surprise_prc", 0, false},
		{"earnings.earnings.0.missing", 0, false},
		{"earnings.earnings.0.date", 0, false},
		{"statistics.valuations_metrics.trailing_pe", 0, false},
	}
	for _, c := range cases {
		got, ok := FieldValue(root, c.path)
		if ok != c.ok || got != c.want {
			t.Errorf("%s: got (%v, %v) want (%v, %v)", c.path, got, ok, c.want, c.ok)
		}
	}
}

func TestResolveFieldWithAndWithoutWrapper(t *testing.T) {
	statistics := map[string]any{
		"meta":       map[string]any{"symbol": "NVDA"},
		"statistics": map[string]any{"valuations_metrics": map[string]any{"trailing_pe": 13.5}},
	}
	income := map[string]any{
		"income_statement": []any{map[string]any{"sales": 200.0}, map[string]any{"sales": 150.0}},
	}
	cases := []struct {
		endpoint string
		raw      any
		path     string
		want     float64
		ok       bool
	}{
		{"statistics", statistics, "statistics.valuations_metrics.trailing_pe", 13.5, true},
		{"statistics", statistics, "statistics.statistics.valuations_metrics.trailing_pe", 13.5, true},
		{"statistics", statistics, "statistics.valuations_metrics.forward_pe", 0, false},
		{"income_statement", income, "income_statement.income_statement.1.sales", 150, true},
		{"income_statement", income, "income_statement.income_statement.0.sales", 200, true},
		{"earnings", earningsBody, "earnings.earnings.0.surprise_prc", 6.06, true},
	}
	for _, c := range cases {
		got, ok := ResolveField(c.endpoint, c.raw, c.path)
		if ok != c.ok || got != c.want {
			t.Errorf("%s: got (%v, %v) want (%v, %v)", c.path, got, ok, c.want, c.ok)
		}
	}
}

func TestTTLCacheExpiry(t *testing.T) {
	c := NewTTLCache(time.Hour, 10)
	now := time.Date(2026, 12, 12, 0, 0, 0, 0, time.UTC)
	c.now = func() time.Time { return now }
	loads := 0
	load := func(context.Context) (any, bool, error) {
		loads++
		return loads, true, nil
	}
	ctx := context.Background()
	for i := 0; i < 3; i++ {
		if v, _ := c.GetOrLoad(ctx, "k", load); v != 1 {
			t.Fatalf("want cached 1, got %v", v)
		}
	}
	now = now.Add(time.Hour)
	if v, _ := c.GetOrLoad(ctx, "k", load); v != 2 {
		t.Fatalf("want reload after TTL, got %v", v)
	}
	if st := c.Stats(); st.Hits != 2 || st.Misses != 2 {
		t.Fatalf("unexpected stats %+v", st)
	}
}

func TestTTLCacheSkipsNonCacheable(t *testing.T) {
	c := NewTTLCache(time.Hour, 10)
	loads := 0
	load := func(context.Context) (any, bool, error) {
		loads++
		return nil, false, nil
	}
	if _, err := c.GetOrLoad(context.Background(), "k", load); err != nil {
		t.Fatal(err)
	}
	if _, err := c.GetOrLoad(context.Background(), "k", load); err != nil {
		t.Fatal(err)
	}
	if loads != 2 {
		t.Fatalf("non-cacheable result must not be kept, loads=%d", loads)
	}
}

func TestTTLCacheCoalescesConcurrentLoads(t *testing.T) {
	c := NewTTLCache(time.Hour, 10)
	var loads atomic.Int32
	release := make(chan struct{})
	load := func(context.Context) (any, bool, error) {
		loads.Add(1)
		<-release
		return "v", true, nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if v, _ := c.GetOrLoad(context.Background(), "k", load); v != "v" {
				t.Errorf("got %v", v)
			}
		}()
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()
	if n := loads.Load(); n != 1 {
		t.Fatalf("want 1 load, got %d", n)
	}
}

func TestTTLCacheBoundsEntries(t *testing.T) {
	c := NewTTLCache(time.Hour, 2)
	for _, k := range []string{"a", "b", "c"} {
		if _, err := c.GetOrLoad(context.Background(), k, func(context.Context) (any, bool, error) { return k, true, nil }); err != nil {
			t.Fatal(err)
		}
	}
	if n := c.Stats().Entries; n != 2 {
		t.Fatalf("want 2 entries, got %d", n)
	}
}

func TestFundamentalsCachedPerEndpointAndSymbol(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.URL.Path {
		case "/earnings":
			_, _ = io.WriteString(w, `{"meta":{"symbol":"NVDA"},"earnings":[{"surprise_prc":4.2}]}`)
		default:
			_, _ = io.WriteString(w, `{"code":404,"message":"not found","status":"error"}`)
		}
	}))
	defer srv.Close()

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	c := NewClient("test-key", NewCreditLimiter(100), nil, log)
	c.baseURL = srv.URL
	ctx := context.Background()

	for i := 0; i < 3; i++ {
		v, ok, err := c.FundamentalField(ctx, "NVDA", "earnings.earnings.0.surprise_prc")
		if err != nil || !ok || v != 4.2 {
			t.Fatalf("got (%v, %v, %v)", v, ok, err)
		}
	}
	for i := 0; i < 2; i++ {
		if _, ok, err := c.FundamentalField(ctx, "NVDA", "balance_sheet.balance_sheet.0.assets.total_assets"); ok || err != nil {
			t.Fatalf("API error must mean missing path, got ok=%v err=%v", ok, err)
		}
	}
	if n := calls.Load(); n != 2 {
		t.Fatalf("want 2 API calls (one per endpoint), got %d", n)
	}
}

func TestFundamentalsLocalFixtureETFHasNoEarnings(t *testing.T) {
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	local := &LocalStore{
		Candles:  map[string][]Candle{"SPY": {{Date: "2026-12-10", Close: 600}}, "AAPL": {{Date: "2026-12-10", Close: 250}}},
		Earnings: map[string]any{"AAPL": earningsBody},
	}
	c := NewClient("", NewCreditLimiter(100), local, log)
	ctx := context.Background()
	if v, ok, err := c.FundamentalField(ctx, "AAPL", "earnings.earnings.0.surprise_prc"); err != nil || !ok || v != 6.06 {
		t.Fatalf("AAPL: got (%v, %v, %v)", v, ok, err)
	}
	if _, ok, err := c.FundamentalField(ctx, "SPY", "earnings.earnings.0.surprise_prc"); ok || err != nil {
		t.Fatalf("SPY must have no earnings, got ok=%v err=%v", ok, err)
	}
}

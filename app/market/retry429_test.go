package market

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

// Fake 429 then success: client must wait for the next credit window (the
// production limiter is 610/min UTC; here a 200ms window keeps the test fast)
// instead of spinning retries immediately.
func TestUpstreamWaitsOnFake429(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if n == 1 {
			w.WriteHeader(429)
			_, _ = io.WriteString(w, `{"code":429,"message":"API credits used","status":"error"}`)
			return
		}
		_, _ = io.WriteString(w, `{"meta":{"symbol":"X"},"values":[{"datetime":"2026-01-02","close":"1.5"}]}`)
	}))
	defer srv.Close()

	// 200ms "minute" window so the test is fast.
	lim := NewCreditLimiterWindow(100, 200*time.Millisecond)
	c := NewClient("k", lim, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	c.SetBaseURL(srv.URL)

	start := time.Now()
	vals, err := c.DailySeries(context.Background(), "X", 5)
	elapsed := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	if len(vals) != 1 || vals[0].Close != 1.5 {
		t.Fatalf("vals=%v", vals)
	}
	if hits.Load() < 2 {
		t.Fatalf("expected retry after wait, hits=%d", hits.Load())
	}
	// Must have waited roughly one short window (not immediate tight loop).
	// Allow some scheduler slack under -race.
	if elapsed < 100*time.Millisecond {
		t.Fatalf("expected wait-for-next-window, elapsed=%s", elapsed)
	}
}

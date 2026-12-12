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

// Fake 429 then success: client must wait for the next credit window (the
// production limiter is 610/min UTC) instead of spinning retries immediately.
// Wait duration is asserted via an injectable sleeper — no wall-clock flake.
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

	period := 200 * time.Millisecond
	// Fixed clock: 75ms into a window → wait should be (period-75ms)+50ms = 175ms.
	base := time.Date(2026, 12, 12, 12, 0, 0, 0, time.UTC)
	nowAt := base.Add(75 * time.Millisecond)

	var mu sync.Mutex
	var slept []time.Duration
	lim := NewCreditLimiterWindow(100, period)
	c := NewClient("k", lim, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	c.SetBaseURL(srv.URL)
	c.now = func() time.Time { return nowAt }
	c.sleep = func(ctx context.Context, d time.Duration) error {
		mu.Lock()
		slept = append(slept, d)
		mu.Unlock()
		return nil // do not actually sleep
	}

	vals, err := c.DailySeries(context.Background(), "X", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(vals) != 1 || vals[0].Close != 1.5 {
		t.Fatalf("vals=%v", vals)
	}
	if hits.Load() < 2 {
		t.Fatalf("expected retry after wait, hits=%d", hits.Load())
	}
	mu.Lock()
	defer mu.Unlock()
	if len(slept) != 1 {
		t.Fatalf("expected one 429 wait, got %v", slept)
	}
	want := period - 75*time.Millisecond + 50*time.Millisecond // 175ms
	if slept[0] != want {
		t.Fatalf("wait=%s want %s", slept[0], want)
	}
}

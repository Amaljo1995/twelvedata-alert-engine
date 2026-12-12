package market

import (
	"context"
	"sync"
	"testing"
	"time"
)

// fakeClock advances only when the limiter sleeps, so window waits are instant.
type fakeClock struct {
	mu     sync.Mutex
	t      time.Time
	slept  []time.Duration
	onWait func()
}

func (f *fakeClock) now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.t
}

func (f *fakeClock) sleep(ctx context.Context, d time.Duration) error {
	f.mu.Lock()
	f.slept = append(f.slept, d)
	f.t = f.t.Add(d)
	cb := f.onWait
	f.mu.Unlock()
	if cb != nil {
		cb()
	}
	return ctx.Err()
}

func newFakeLimiter(budget int, start time.Time) (*CreditLimiter, *fakeClock) {
	fc := &fakeClock{t: start}
	return newCreditLimiter(budget, time.Minute, fc.now, fc.sleep), fc
}

func TestCreditLimiterWaitsUntilNextUTCMinute(t *testing.T) {
	start := time.Date(2026, 12, 12, 9, 30, 42, 0, time.UTC)
	lim, fc := newFakeLimiter(3, start)

	for i := 0; i < 3; i++ {
		lim.Take(1)
	}
	if got := lim.Used(); got != 3 {
		t.Fatalf("used = %d, want 3", got)
	}
	if len(fc.slept) != 0 {
		t.Fatalf("slept before exhaustion: %v", fc.slept)
	}

	lim.Take(1)

	if len(fc.slept) != 1 {
		t.Fatalf("expected exactly one wait, got %v", fc.slept)
	}
	// 42s into the minute → wait the remaining 18s (+10ms guard), not a fixed minute.
	if want := 18*time.Second + 10*time.Millisecond; fc.slept[0] != want {
		t.Fatalf("wait = %v, want %v", fc.slept[0], want)
	}
	if ws, want := lim.WindowStart(), time.Date(2026, 12, 12, 9, 31, 0, 0, time.UTC); !ws.Equal(want) {
		t.Fatalf("window start = %v, want %v", ws, want)
	}
	if got := lim.Used(); got != 1 {
		t.Fatalf("used in new window = %d, want 1", got)
	}
	st := lim.Stats()
	if st.Total != 4 || st.PeakWindow != 3 || st.Waits != 1 || st.Budget != 3 {
		t.Fatalf("stats = %+v", st)
	}
}

func TestCreditLimiterNeverExceedsBudgetConcurrently(t *testing.T) {
	const budget, takers = 610, 2000
	lim, _ := newFakeLimiter(budget, time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC))

	var wg sync.WaitGroup
	for i := 0; i < takers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			lim.Take(1)
		}()
	}
	wg.Wait()

	st := lim.Stats()
	if st.Total != takers {
		t.Fatalf("total = %d, want %d", st.Total, takers)
	}
	if st.PeakWindow > budget {
		t.Fatalf("peak window %d exceeds budget %d", st.PeakWindow, budget)
	}
	sum := 0
	for win, n := range st.Windows {
		if n > budget {
			t.Fatalf("window %v spent %d > %d", time.Unix(0, win).UTC(), n, budget)
		}
		sum += n
	}
	if sum != takers {
		t.Fatalf("per-window sum = %d, want %d", sum, takers)
	}
	if len(st.Windows) < (takers+budget-1)/budget {
		t.Fatalf("expected at least %d windows, got %d", (takers+budget-1)/budget, len(st.Windows))
	}
}

func TestCreditLimiterTakeContextCancelSpendsNothing(t *testing.T) {
	lim, fc := newFakeLimiter(1, time.Date(2026, 12, 12, 9, 0, 30, 0, time.UTC))
	lim.Take(1)

	ctx, cancel := context.WithCancel(context.Background())
	fc.onWait = cancel
	if err := lim.TakeContext(ctx, 1); err == nil {
		t.Fatal("expected context error while waiting for next window")
	}
	if st := lim.Stats(); st.Total != 1 {
		t.Fatalf("cancelled take spent credits: total = %d", st.Total)
	}
}

func TestCreditLimiterRealClockShortWindow(t *testing.T) {
	lim := NewCreditLimiterWindow(2, 200*time.Millisecond)
	start := time.Now()
	for i := 0; i < 5; i++ {
		lim.Take(1)
	}
	// 5 credits at 2/window need at least two window rollovers.
	if elapsed := time.Since(start); elapsed < 200*time.Millisecond {
		t.Fatalf("5 takes with budget 2 finished in %v; limiter did not wait", elapsed)
	}
	for _, n := range lim.Stats().Windows {
		if n > 2 {
			t.Fatalf("window spent %d > 2", n)
		}
	}
}

package market

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/condition"
)

// mockTD serves /time_series for 1min bars ending with a still-forming bar at
// forming. apiClose(i) is the API's final close for bar i (start = base + i min).
type mockTD struct {
	mu       sync.Mutex
	base     time.Time
	lastBar  int // index of the newest bar returned (forming)
	calls    atomic.Int64
	timezone string
}

func apiClose(i int) float64 {
	v := 100 + 3*math.Sin(float64(i)/3) + float64(i%7)*0.05
	return math.Round(v*1e6) / 1e6
}

func (m *mockTD) handler(w http.ResponseWriter, r *http.Request) {
	m.calls.Add(1)
	m.mu.Lock()
	m.timezone = r.URL.Query().Get("timezone")
	last := m.lastBar
	m.mu.Unlock()
	vals := make([]map[string]string, 0, last+1)
	for i := 0; i <= last; i++ {
		vals = append(vals, map[string]string{
			"datetime": m.base.Add(time.Duration(i) * time.Minute).Format("2006-01-02 15:04:05"),
			"close":    fmt.Sprintf("%.6f", apiClose(i)),
		})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "values": vals})
}

func rsiOf(closes []float64, p int) float64 {
	r := NewRSI(p)
	v := math.NaN()
	for _, c := range closes {
		v = r.Update(c)
	}
	return v
}

func apiCloses(n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = apiClose(i)
	}
	return out
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for background reconcile")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func TestStreamBookWarmExcludesFormingBarAndReconcilesClose(t *testing.T) {
	base := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	m := &mockTD{base: base, lastBar: 60} // bars 0..59 closed, bar 60 forming
	srv := httptest.NewServer(http.HandlerFunc(m.handler))
	defer srv.Close()

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := NewClient("test-key", NewCreditLimiter(610), nil, log)
	client.SetBaseURL(srv.URL)
	book := NewStreamBook(client, log)
	book.ReconcileDelays = []time.Duration{time.Millisecond, time.Millisecond, time.Millisecond}
	var clockNanos atomic.Int64
	setClock := func(t time.Time) { clockNanos.Store(t.UnixNano()) }
	setClock(base.Add(60*time.Minute + 20*time.Second))
	book.now = func() time.Time { return time.Unix(0, clockNanos.Load()).UTC() }

	ind := &condition.Indicator{Name: "rsi", Interval: "1min", TimePeriod: 14}
	key := condition.IndicatorKey(ind)
	book.EnsureIndicators("BTC/USD", []*condition.Indicator{ind})
	if err := book.WarmFromAPI(context.Background(), "BTC/USD"); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	tz := m.timezone
	m.mu.Unlock()
	if tz != "UTC" {
		t.Fatalf("intraday fetch must request timezone=UTC, got %q", tz)
	}
	got := book.IndicatorSnapshot("BTC/USD")[key]
	want := rsiOf(apiCloses(60), 14)
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("warm RSI=%v want %v (forming bar must be excluded)", got, want)
	}

	// Stream ticks inside bar 60 end at a price a few cents off the API's final close.
	streamClose := apiClose(60) + 0.37
	book.OnTick(context.Background(), "BTC/USD", streamClose-0.1, base.Add(60*time.Minute+25*time.Second))
	book.OnTick(context.Background(), "BTC/USD", streamClose, base.Add(60*time.Minute+50*time.Second))

	// First tick of bar 61 closes bar 60. Like the real API, the mock has not
	// published bar 60 yet, so the close is provisional (stream value).
	closeTS := base.Add(61*time.Minute + time.Second)
	setClock(closeTS)
	snap := book.OnTick(context.Background(), "BTC/USD", 123, closeTS)
	streamRSI := rsiOf(append(apiCloses(60), streamClose), 14)
	if math.Abs(snap[key]-streamRSI) > 1e-9 {
		t.Fatalf("provisional RSI=%v want stream RSI %v", snap[key], streamRSI)
	}

	// API publishes bar 60; the background reconcile swaps in its close.
	m.mu.Lock()
	m.lastBar = 61
	m.mu.Unlock()
	setClock(base.Add(61*time.Minute + 20*time.Second))
	waitFor(t, func() bool { return book.ReconcileStats().Reconciles == 1 })

	want = rsiOf(apiCloses(61), 14)
	got = book.IndicatorSnapshot("BTC/USD")[key]
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("reconciled RSI=%v want API RSI %v (stream-only %v)", got, want, streamRSI)
	}
	if math.Abs(streamRSI-want)/want*100 < 0.5 {
		t.Fatalf("fixture too weak: stream drift only %.3f%%", math.Abs(streamRSI-want)/want*100)
	}
	if st := book.ReconcileStats(); st.MaxCloseDriftP <= 0 {
		t.Fatalf("stats=%+v", st)
	}
}

func TestStreamBookWarmFillsUnpublishedLastBar(t *testing.T) {
	base := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	m := &mockTD{base: base, lastBar: 58} // API lags: bar 59 closed but not published
	srv := httptest.NewServer(http.HandlerFunc(m.handler))
	defer srv.Close()

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := NewClient("test-key", NewCreditLimiter(610), nil, log)
	client.SetBaseURL(srv.URL)
	book := NewStreamBook(client, log)
	book.ReconcileDelays = []time.Duration{20 * time.Millisecond, 20 * time.Millisecond}
	book.now = func() time.Time { return base.Add(60*time.Minute + 5*time.Second) }
	ind := &condition.Indicator{Name: "macd", Interval: "1min"}
	key := condition.IndicatorKey(ind)
	book.EnsureIndicators("EUR/USD", []*condition.Indicator{ind})
	if err := book.WarmFromAPI(context.Background(), "EUR/USD"); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.lastBar = 59
	m.mu.Unlock()
	waitFor(t, func() bool { return book.ReconcileStats().Reconciles == 1 })

	mac := NewMACD(12, 26, 9)
	want := math.NaN()
	for _, c := range apiCloses(60) {
		want, _, _ = mac.Update(c)
	}
	if got := book.IndicatorSnapshot("EUR/USD")[key]; math.Abs(got-want) > 1e-12 {
		t.Fatalf("MACD=%v want %v after filling bar 59", got, want)
	}
}

func TestStreamBookReconcileSkipsWhenBudgetSpent(t *testing.T) {
	base := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	m := &mockTD{base: base, lastBar: 60}
	srv := httptest.NewServer(http.HandlerFunc(m.handler))
	defer srv.Close()

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	lim := NewCreditLimiter(10)
	client := NewClient("test-key", lim, nil, log)
	client.SetBaseURL(srv.URL)
	book := NewStreamBook(client, log)
	book.ReconcileDelays = []time.Duration{time.Millisecond, time.Millisecond}
	book.now = func() time.Time { return base.Add(61*time.Minute + 20*time.Second) }
	ind := &condition.Indicator{Name: "roc", Interval: "1min", TimePeriod: 9}
	book.EnsureIndicators("ETH/USD", []*condition.Indicator{ind})

	book.OnTick(context.Background(), "ETH/USD", 10, base.Add(60*time.Minute+30*time.Second))
	lim.Take(10) // minute budget exhausted by other work
	before := m.calls.Load()
	start := time.Now()
	book.OnTick(context.Background(), "ETH/USD", 11, base.Add(61*time.Minute+time.Second))
	if time.Since(start) > 100*time.Millisecond {
		t.Fatal("tick path must not wait on REST or credits")
	}
	waitFor(t, func() bool { return book.ReconcileStats().Errors == 1 })
	if m.calls.Load() != before {
		t.Fatal("reconcile must not call the API when the budget is spent")
	}
	if book.ReconcileStats().Skips != 2 {
		t.Fatalf("stats=%+v", book.ReconcileStats())
	}
}

func TestMergeHistoryAPIAuthoritative(t *testing.T) {
	t0 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	at := func(i int) time.Time { return t0.Add(time.Duration(i) * time.Minute) }
	hist := []bar{{start: at(0), close: 1}, {start: at(1), close: 2}, {start: at(2), close: 3}, {start: at(3), close: 4}}
	api := []bar{{start: at(1), close: 20}, {start: at(2), close: 30}}
	got := mergeHistory(hist, api)
	want := []float64{1, 20, 30, 4}
	if len(got) != len(want) {
		t.Fatalf("len=%d", len(got))
	}
	for i := range want {
		if got[i].close != want[i] {
			t.Fatalf("got[%d]=%v want %v", i, got[i].close, want[i])
		}
	}
}

func TestCompletedBarsDropsFormingBar(t *testing.T) {
	now := time.Date(2026, 12, 12, 14, 32, 10, 0, time.UTC)
	rows := []TimeSeriesValue{
		{Datetime: "2026-12-12 14:25:00", Close: 1},
		{Datetime: "2026-12-12 14:30:00", Close: 2}, // forming until 14:35
	}
	got := completedBars(rows, "5min", now)
	if len(got) != 1 || got[0].close != 1 {
		t.Fatalf("got %+v", got)
	}
}

// (6) A price stamped with an older minute corrects that closed candle's close
// and does not disturb the forming candle.
func TestStreamBookLateMinuteCorrectsClosedCandle(t *testing.T) {
	b := NewStreamBook(nil, nil)
	sym := "EVAL:LATE"
	b.EnsureIndicators(sym, []*condition.Indicator{{Name: "sma", Interval: "1min", TimePeriod: 1}})
	key := condition.IndicatorKey(&condition.Indicator{Name: "sma", Interval: "1min", TimePeriod: 1})
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	ctx := context.Background()
	b.OnTick(ctx, sym, 1, t0.Add(10*time.Second))
	if got := b.OnTick(ctx, sym, 2, t0.Add(65*time.Second))[key]; got != 1 {
		t.Fatalf("after close sma=%v want 1", got)
	}
	if got := b.OnTick(ctx, sym, 5, t0)[key]; got != 5 {
		t.Fatalf("late 10:00 price should correct the closed close: sma=%v want 5", got)
	}
	if got := b.OnTick(ctx, sym, 3, t0.Add(125*time.Second))[key]; got != 2 {
		t.Fatalf("10:01 candle must keep close 2: sma=%v", got)
	}
}

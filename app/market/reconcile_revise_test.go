package market

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/condition"
)

// First /time_series publish can be premature; later delays must revise the frozen close.
func TestReconcileRevisesPrematureFiveMinClose(t *testing.T) {
	base := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	const nAPI = 40
	apiCloses := make([]float64, nAPI)
	v := 100.0
	for i := range apiCloses {
		v += math.Sin(float64(i)/3)*0.4 + 0.05
		apiCloses[i] = v
	}
	finalClose := apiCloses[nAPI-1]
	premature := finalClose * 0.9997 // ~0.03% low, moves RSI
	streamClose := finalClose

	var published atomic.Int64
	published.Store(int64(nAPI - 1))
	var usePremature atomic.Bool
	usePremature.Store(true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.URL.Query().Get("outputsize"))
		if n <= 0 {
			n = 30
		}
		end := int(published.Load())
		if end > len(apiCloses) {
			end = len(apiCloses)
		}
		start := 0
		if end-start > n {
			start = end - n
		}
		vals := make([]map[string]string, 0, end-start)
		for i := start; i < end; i++ {
			c := apiCloses[i]
			if i == nAPI-1 && usePremature.Load() {
				c = premature
			}
			vals = append(vals, map[string]string{
				"datetime": base.Add(time.Duration(i) * 5 * time.Minute).Format("2006-01-02 15:04:05"),
				"close":    strconv.FormatFloat(c, 'f', -1, 64),
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"values": vals})
	}))
	t.Cleanup(srv.Close)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := NewClient("k", NewCreditLimiter(100000), nil, log)
	client.SetBaseURL(srv.URL)
	book := NewStreamBook(client, log)
	book.ReconcileDelays = []time.Duration{5 * time.Millisecond, 20 * time.Millisecond, 40 * time.Millisecond}
	var clock atomic.Value
	book.now = func() time.Time { return clock.Load().(time.Time) }

	ind := &condition.Indicator{Name: "rsi", Interval: "5min", TimePeriod: 14}
	key := condition.IndicatorKey(ind)
	book.EnsureIndicators("BTC/USD", []*condition.Indicator{ind})

	warmAt := base.Add(time.Duration(nAPI-1)*5*time.Minute + 2*time.Minute)
	clock.Store(warmAt)
	if err := book.WarmFromAPI(context.Background(), "BTC/USD"); err != nil {
		t.Fatal(err)
	}

	lastStart := base.Add(time.Duration(nAPI-1) * 5 * time.Minute)
	clock.Store(lastStart.Add(3 * time.Minute))
	book.OnTick(context.Background(), "BTC/USD", streamClose, lastStart.Add(3*time.Minute))
	closeAt := lastStart.Add(5 * time.Minute)
	clock.Store(closeAt.Add(time.Second))
	book.OnTick(context.Background(), "BTC/USD", streamClose, closeAt.Add(time.Second))

	published.Store(int64(nAPI))
	clock.Store(closeAt.Add(50 * time.Millisecond))
	waitFor(t, func() bool { return book.ReconcileStats().Reconciles >= 1 })

	// First reconcile applied the premature close.
	wantPrem := rsiOf(append(append([]float64{}, apiCloses[:nAPI-1]...), premature), 14)
	if got := book.IndicatorSnapshot("BTC/USD")[key]; math.Abs(got-wantPrem) > 1e-6 {
		t.Fatalf("after premature reconcile RSI=%v want %v", got, wantPrem)
	}

	// Later delay sees the revised close.
	usePremature.Store(false)
	clock.Store(closeAt.Add(100 * time.Millisecond))
	wantFinal := rsiOf(apiCloses[:nAPI], 14)
	waitFor(t, func() bool {
		return math.Abs(book.IndicatorSnapshot("BTC/USD")[key]-wantFinal) < 1e-6
	})
	if book.ReconcileStats().Reconciles < 2 {
		t.Fatalf("expected a confirming reconcile, got %+v", book.ReconcileStats())
	}
}

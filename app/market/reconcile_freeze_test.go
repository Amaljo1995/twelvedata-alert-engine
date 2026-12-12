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

// After reconcile, stream corrections must not move an API-frozen close, and
// RSI must stay on the API series (the live failure mode: provisional match,
// then a later tick/correction drifts post-reconcile).
func TestReconcileFreezesCloseAgainstLaterCorrections(t *testing.T) {
	base := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	// 40 completed 5min bars ending at 10:00+39*5 = 13:15; we close 13:15 with a bad stream close.
	const nAPI = 40
	apiCloses := make([]float64, nAPI)
	v := 100.0
	for i := range apiCloses {
		v += math.Sin(float64(i)/3)*0.4 + 0.05
		apiCloses[i] = v
	}
	streamClose := apiCloses[nAPI-1] * 1.0005 // 0.05% high — enough to move RSI several %%

	var published atomic.Int64       // exclusive end index into apiCloses available from API
	published.Store(int64(nAPI - 1)) // warm sees all but the last (still forming)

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
			vals = append(vals, map[string]string{
				"datetime": base.Add(time.Duration(i) * 5 * time.Minute).Format("2006-01-02 15:04:05"),
				"close":    strconv.FormatFloat(apiCloses[i], 'f', -1, 64),
			})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"values": vals})
	}))
	t.Cleanup(srv.Close)

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	client := NewClient("k", NewCreditLimiter(100000), nil, log)
	client.SetBaseURL(srv.URL)
	book := NewStreamBook(client, log)
	book.ReconcileDelays = []time.Duration{5 * time.Millisecond, 10 * time.Millisecond}
	var clock atomic.Value
	book.now = func() time.Time { return clock.Load().(time.Time) }

	ind := &condition.Indicator{Name: "rsi", Interval: "5min", TimePeriod: 14}
	key := condition.IndicatorKey(ind)
	book.EnsureIndicators("BTC/USD", []*condition.Indicator{ind})

	// Warm while last API bar is still forming.
	warmAt := base.Add(time.Duration(nAPI-1)*5*time.Minute + 2*time.Minute)
	clock.Store(warmAt)
	if err := book.WarmFromAPI(context.Background(), "BTC/USD"); err != nil {
		t.Fatal(err)
	}

	// Stream ticks in the last bucket with a wrong close, then open the next bucket.
	lastStart := base.Add(time.Duration(nAPI-1) * 5 * time.Minute)
	clock.Store(lastStart.Add(3 * time.Minute))
	book.OnTick(context.Background(), "BTC/USD", streamClose, lastStart.Add(3*time.Minute))
	closeAt := lastStart.Add(5 * time.Minute)
	clock.Store(closeAt.Add(time.Second))
	prov := book.OnTick(context.Background(), "BTC/USD", streamClose, closeAt.Add(time.Second))

	wantRSI := rsiOf(apiCloses[:nAPI], 14)
	streamRSI := rsiOf(append(append([]float64{}, apiCloses[:nAPI-1]...), streamClose), 14)
	if math.Abs(prov[key]-streamRSI) > 1e-9 {
		t.Fatalf("provisional RSI=%v want stream-built %v", prov[key], streamRSI)
	}
	if math.Abs(streamRSI-wantRSI)/wantRSI*100 < 0.5 {
		t.Fatalf("fixture too weak: stream RSI only %.4f%% from API", math.Abs(streamRSI-wantRSI)/wantRSI*100)
	}

	// API publishes the bar; reconcile must snap to API RSI.
	published.Store(int64(nAPI))
	clock.Store(closeAt.Add(20 * time.Second))
	waitFor(t, func() bool { return book.ReconcileStats().Reconciles >= 1 })
	got := book.IndicatorSnapshot("BTC/USD")[key]
	if math.Abs(got-wantRSI) > 1e-9 {
		t.Fatalf("post-reconcile RSI=%v want API %v (stream was %v)", got, wantRSI, streamRSI)
	}

	// Late stream "correction" with a worse price must not move a frozen bar.
	book.OnTick(context.Background(), "BTC/USD", streamClose*1.01, lastStart.Add(4*time.Minute))
	got2 := book.IndicatorSnapshot("BTC/USD")[key]
	if math.Abs(got2-wantRSI) > 1e-9 {
		t.Fatalf("frozen bar moved after correction: RSI=%v want %v", got2, wantRSI)
	}

	st := book.ReconcileStats()
	if len(st.Recent) == 0 {
		t.Fatal("expected reconcile diagnostic sample")
	}
	last := st.Recent[len(st.Recent)-1]
	if last.APIClose != apiCloses[nAPI-1] || last.StreamClose != streamClose {
		t.Fatalf("sample=%+v", last)
	}
}

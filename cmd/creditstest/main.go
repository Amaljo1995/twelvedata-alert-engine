// creditstest drives many simulated users' daily backtest fetches through market.Client
// against an in-process mock of the Twelve Data REST API, and checks that the credit
// limiter never lets more than the budget through in any window.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/market"
)

type upstream struct {
	period time.Duration
	hits   atomic.Int64
	mu     sync.Mutex
	perWin map[int64]int
	keys   map[string]int
}

func (u *upstream) ServeHTTP(w http.ResponseWriter, r *http.Request, latency time.Duration) {
	win := time.Now().UTC().Truncate(u.period).UnixNano()
	q := r.URL.Query()
	u.hits.Add(1)
	u.mu.Lock()
	u.perWin[win]++
	u.keys[r.URL.Path+"|"+q.Get("symbol")+"|"+q.Get("time_period")]++
	u.mu.Unlock()

	time.Sleep(latency)
	n, _ := strconv.Atoi(q.Get("outputsize"))
	key := "close"
	if r.URL.Path != "/time_series" {
		key = r.URL.Path[1:]
	}
	vals := make([]map[string]string, n)
	day := time.Now().UTC().AddDate(0, 0, -n)
	for i := range vals {
		vals[i] = map[string]string{
			"datetime": day.AddDate(0, 0, i).Format("2006-01-02"),
			key:        strconv.FormatFloat(100+float64(i%50), 'f', 2, 64),
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok", "values": vals})
}

type result struct {
	Users                 int     `json:"users"`
	Symbols               int     `json:"symbols"`
	Requests              int64   `json:"requests"`
	CreditsSpent          int64   `json:"credits_spent"`
	UniqueFetches         int64   `json:"unique_fetches"`
	UpstreamHits          int64   `json:"upstream_hits"`
	CacheHits             int64   `json:"cache_hits"`
	Coalesced             int64   `json:"coalesced"`
	Errors                int64   `json:"errors"`
	Budget                int     `json:"budget"`
	Window                string  `json:"window"`
	MaxCreditsInAnyWindow int     `json:"max_credits_in_any_minute"`
	MaxUpstreamInAnyWin   int     `json:"max_upstream_hits_in_any_minute"`
	WindowsUsed           int     `json:"windows_used"`
	LimiterWaits          int64   `json:"limiter_waits"`
	DurationSec           float64 `json:"duration_s"`
	CreditsSavedPct       float64 `json:"credits_saved_pct"`
	Pass                  bool    `json:"pass"`
}

func main() {
	users := flag.Int("users", 500, "simulated users")
	symbols := flag.Int("symbols", 500, "distinct symbols")
	perUser := flag.Int("requests", 20, "backtests per user")
	indFrac := flag.Float64("indicator-frac", 0.5, "fraction of backtests that also need rsi(14)")
	budget := flag.Int("budget", envInt("CREDIT_BUDGET", 610), "credits per window")
	window := flag.Duration("window", time.Minute, "limiter window (1m matches Twelve Data)")
	ttl := flag.Duration("ttl", market.DefaultSeriesTTL, "series cache TTL (0 = coalescing only)")
	latency := flag.Duration("latency", 40*time.Millisecond, "mock upstream latency per call")
	conc := flag.Int("concurrency", 256, "concurrent in-flight user requests")
	seed := flag.Int64("seed", 7, "workload seed")
	asJSON := flag.Bool("json", false, "print only the JSON result")
	flag.Parse()

	up := &upstream{period: *window, perWin: map[int64]int{}, keys: map[string]int{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up.ServeHTTP(w, r, *latency)
	}))
	defer srv.Close()

	limiter := market.NewCreditLimiterWindow(*budget, *window)
	// Placeholder key: the mock never sees a real Twelve Data key.
	client := market.NewClient("creditstest-mock", limiter, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	client.SetBaseURL(srv.URL)
	client.SetSeriesTTL(*ttl)

	syms := make([]string, *symbols)
	for i := range syms {
		syms[i] = fmt.Sprintf("SYM%04d", i)
	}
	daysChoices := []int{7, 30, 60, 90, 180, 365}

	type job struct {
		sym  string
		days int
		rsi  bool
	}
	rng := rand.New(rand.NewSource(*seed)) //nolint:gosec // reproducible load pattern, not security-sensitive
	jobs := make([]job, 0, *users**perUser)
	for u := 0; u < *users; u++ {
		for r := 0; r < *perUser; r++ {
			jobs = append(jobs, job{
				sym:  syms[rng.Intn(len(syms))],
				days: daysChoices[rng.Intn(len(daysChoices))],
				rsi:  rng.Float64() < *indFrac,
			})
		}
	}
	// Burst: every request is released at once, in random order.
	rng.Shuffle(len(jobs), func(i, j int) { jobs[i], jobs[j] = jobs[j], jobs[i] })

	var requests, errs atomic.Int64
	ctx := context.Background()
	sem := make(chan struct{}, *conc)
	var wg sync.WaitGroup
	start := time.Now()
	stop := make(chan struct{})
	if !*asJSON {
		go progress(stop, limiter, up, &requests)
	}
	for _, j := range jobs {
		wg.Add(1)
		sem <- struct{}{}
		go func(j job) {
			defer wg.Done()
			defer func() { <-sem }()
			requests.Add(1)
			if _, err := client.DailySeries(ctx, j.sym, j.days+40); err != nil {
				errs.Add(1)
			}
			if j.rsi {
				requests.Add(1)
				if _, err := client.IndicatorSeries(ctx, j.sym, "rsi", "1day", 14, j.days+40); err != nil {
					errs.Add(1)
				}
			}
		}(j)
	}
	wg.Wait()
	close(stop)
	dur := time.Since(start)

	cs := limiter.Stats()
	sc := client.SeriesCacheStats()
	up.mu.Lock()
	maxUp := 0
	for _, n := range up.perWin {
		maxUp = max(maxUp, n)
	}
	up.mu.Unlock()
	maxCredits := 0
	for _, n := range cs.Windows {
		maxCredits = max(maxCredits, n)
	}

	res := result{
		Users:                 *users,
		Symbols:               *symbols,
		Requests:              requests.Load(),
		CreditsSpent:          cs.Total,
		UniqueFetches:         sc.Fetches,
		UpstreamHits:          up.hits.Load(),
		CacheHits:             sc.Hits,
		Coalesced:             sc.Coalesced,
		Errors:                errs.Load(),
		Budget:                *budget,
		Window:                window.String(),
		MaxCreditsInAnyWindow: maxCredits,
		MaxUpstreamInAnyWin:   maxUp,
		WindowsUsed:           len(cs.Windows),
		LimiterWaits:          cs.Waits,
		DurationSec:           round2(dur.Seconds()),
	}
	if res.Requests > 0 {
		res.CreditsSavedPct = round2(100 * float64(res.Requests-res.CreditsSpent) / float64(res.Requests))
	}
	res.Pass = res.Errors == 0 && maxCredits <= *budget && maxUp <= *budget && res.CreditsSpent == res.UpstreamHits

	if *asJSON {
		_ = json.NewEncoder(os.Stdout).Encode(res)
	} else {
		report(res, cs, up)
	}
	if !res.Pass {
		os.Exit(1)
	}
}

func progress(stop <-chan struct{}, lim *market.CreditLimiter, up *upstream, reqs *atomic.Int64) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			fmt.Fprintf(os.Stderr, "  ... requests=%d upstream=%d window_used=%d/%d\n",
				reqs.Load(), up.hits.Load(), lim.Used(), lim.Budget())
		}
	}
}

func report(r result, cs market.CreditStats, up *upstream) {
	fmt.Println("=== Twelve Data credits under load ===")
	fmt.Printf("users                        %d\n", r.Users)
	fmt.Printf("symbols                      %d\n", r.Symbols)
	fmt.Printf("requests                     %d  (credits a naive client would spend)\n", r.Requests)
	fmt.Printf("credits_spent                %d\n", r.CreditsSpent)
	fmt.Printf("unique_fetches               %d\n", r.UniqueFetches)
	fmt.Printf("upstream_hits (mock-side)    %d\n", r.UpstreamHits)
	fmt.Printf("cache_hits / coalesced       %d / %d\n", r.CacheHits, r.Coalesced)
	fmt.Printf("credits_saved                %.2f%%\n", r.CreditsSavedPct)
	fmt.Printf("budget                       %d per %s\n", r.Budget, r.Window)
	fmt.Printf("max_credits_in_any_minute    %d  (limiter)\n", r.MaxCreditsInAnyWindow)
	fmt.Printf("max_upstream_in_any_minute   %d  (mock-side)\n", r.MaxUpstreamInAnyWin)
	fmt.Printf("windows_used / limiter_waits %d / %d\n", r.WindowsUsed, r.LimiterWaits)
	fmt.Printf("errors                       %d\n", r.Errors)
	fmt.Printf("duration                     %.2fs\n", r.DurationSec)

	fmt.Println("per-window credits (window start UTC: limiter / mock):")
	up.mu.Lock()
	keys := make([]int64, 0, len(cs.Windows))
	for k := range cs.Windows {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	for _, k := range keys {
		fmt.Printf("  %s  %4d / %4d\n", time.Unix(0, k).UTC().Format("15:04:05"), cs.Windows[k], up.perWin[k])
	}
	up.mu.Unlock()

	if r.Pass {
		fmt.Printf("PASS: credits never exceeded %d per %s; every credit was a unique upstream fetch\n", r.Budget, r.Window)
	} else {
		fmt.Println("FAIL")
	}
	b, _ := json.Marshal(r)
	fmt.Println(string(b))
}

func envInt(k string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(k)); err == nil && n > 0 {
		return n
	}
	return def
}

func round2(f float64) float64 { return float64(int64(f*100+0.5)) / 100 }

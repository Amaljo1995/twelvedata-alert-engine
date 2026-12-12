//go:build ignore

// Live stream-indicator parity: feeds real /price polls into the engine's StreamBook
// (same code path as WebSocket ticks), and at every candle close compares the
// values rules would evaluate against with Twelve Data's /rsi, /macd and /roc for
// that exact bar. Usage:
//
//	TWELVEDATA_API_KEY=... go run ./scripts/live_parity.go -minutes 11
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/condition"
	"github.com/amal-jose/hackathon-alert-engine/app/market"
)

const tolPct = 0.5

func main() {
	minutes := flag.Int("minutes", 11, "how long to run")
	poll := flag.Duration("poll", 3*time.Second, "price poll interval")
	flag.Parse()
	key := os.Getenv("TWELVEDATA_API_KEY")
	if key == "" {
		fmt.Fprintln(os.Stderr, "TWELVEDATA_API_KEY required")
		os.Exit(2)
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	client := market.NewClient(key, market.NewCreditLimiter(610), nil, log)
	book := market.NewStreamBook(client, log)

	symbols := []string{"BTC/USD", "EUR/USD"}
	intervals := []string{"1min", "5min"}
	var inds []*condition.Indicator
	for _, iv := range intervals {
		inds = append(inds,
			&condition.Indicator{Name: "rsi", Interval: iv, TimePeriod: 14},
			&condition.Indicator{Name: "macd", Interval: iv},
			&condition.Indicator{Name: "roc", Interval: iv, TimePeriod: 9},
		)
	}
	ctx := context.Background()
	for _, s := range symbols {
		book.EnsureIndicators(s, inds)
		if err := book.WarmFromAPI(ctx, s); err != nil {
			fmt.Println("warm failed", s, err)
			os.Exit(1)
		}
	}

	// Twelve Data publishes a bar 10-30 s after it closes, so each closed bar is
	// checked checkAfter later: by then the engine has reconciled it and the API's
	// indicator endpoints include it. The value rules saw at the close (stream close,
	// before reconcile) is reported as "provisional" for comparison.
	const checkAfter = 40 * time.Second
	type pending struct {
		sym, iv     string
		start, due  time.Time
		provisional map[string]float64
	}
	var queue []pending
	lastBucket := map[string]time.Time{}
	worst, worstProv, checks, fails := 0.0, 0.0, 0, 0
	deadline := time.Now().Add(time.Duration(*minutes) * time.Minute)
	tick := time.NewTicker(*poll)
	defer tick.Stop()
	for time.Now().Before(deadline) || len(queue) > 0 {
		<-tick.C
		now := time.Now().UTC()
		for _, sym := range symbols {
			px, err := price(key, sym)
			if err != nil {
				continue
			}
			snap := book.OnTick(ctx, sym, px, time.Now().UTC())
			for _, iv := range intervals {
				b := now.Truncate(market.IntervalDurations[iv])
				k := sym + "|" + iv
				prev, seen := lastBucket[k]
				lastBucket[k] = b
				if seen && b.After(prev) && now.Before(deadline) {
					queue = append(queue, pending{sym: sym, iv: iv, start: prev, due: now.Add(checkAfter), provisional: snap})
				}
			}
		}
		var rest []pending
		for _, p := range queue {
			if now.Before(p.due) {
				rest = append(rest, p)
				continue
			}
			snap := book.IndicatorSnapshot(p.sym)
			for _, ind := range inds {
				if ind.Interval != p.iv {
					continue
				}
				ik := condition.IndicatorKey(ind)
				local, ok := snap[ik]
				if !ok {
					continue
				}
				api, err := indicatorAt(key, ind, p.sym, p.start)
				if err != nil {
					fmt.Printf("SKIP %s %s %s %s: %v\n", p.sym, p.iv, ind.Name, p.start.Format("15:04"), err)
					continue
				}
				errPct := relPct(local, api)
				provPct := relPct(p.provisional[ik], api)
				if ind.Name == "macd" && math.Abs(api) < 1e-4 && math.Abs(local-api) <= 1e-5 {
					errPct = 0
				}
				checks++
				st := "PASS"
				if errPct > tolPct {
					st = "FAIL"
					fails++
				}
				worst = math.Max(worst, errPct)
				worstProv = math.Max(worstProv, provPct)
				fmt.Printf("%s %-7s %-4s %-4s bar=%s engine=%.8f api=%.8f err=%.5f%% provisional_err=%.4f%%\n",
					st, p.sym, p.iv, ind.Name, p.start.Format("15:04"), local, api, errPct, provPct)
			}
		}
		queue = rest
	}
	rs := book.ReconcileStats()
	cs := client.Credits().Stats()
	fmt.Printf("\nchecks=%d fails=%d worst_err=%.5f%% worst_provisional_err=%.4f%% reconciles=%d skips=%d errors=%d max_stream_vs_api_close_drift=%.5f%% credits_total=%d\n",
		checks, fails, worst, worstProv, rs.Reconciles, rs.Skips, rs.Errors, rs.MaxCloseDriftP, cs.Total)
	if fails > 0 || checks == 0 {
		os.Exit(1)
	}
}

func relPct(local, api float64) float64 {
	d := math.Abs(api)
	if d < 1e-12 {
		d = 1e-12
	}
	return math.Abs(local-api) / d * 100
}

func price(key, sym string) (float64, error) {
	raw, err := get(key, "price", url.Values{"symbol": {sym}})
	if err != nil {
		return 0, err
	}
	var r struct {
		Price string `json:"price"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || r.Price == "" {
		return 0, fmt.Errorf("price: %s", raw)
	}
	return strconv.ParseFloat(r.Price, 64)
}

func indicatorAt(key string, ind *condition.Indicator, sym string, start time.Time) (float64, error) {
	q := url.Values{"symbol": {sym}, "interval": {ind.Interval}, "outputsize": {"5"}, "timezone": {"UTC"}}
	if ind.TimePeriod > 0 {
		q.Set("time_period", strconv.Itoa(ind.TimePeriod))
	}
	raw, err := get(key, ind.Name, q)
	if err != nil {
		return 0, err
	}
	var r struct {
		Status string              `json:"status"`
		Values []map[string]string `json:"values"`
	}
	if err := json.Unmarshal(raw, &r); err != nil || r.Status == "error" {
		return 0, fmt.Errorf("%s", raw)
	}
	want := start.Format("2006-01-02 15:04:05")
	for _, v := range r.Values {
		if v["datetime"] == want {
			return strconv.ParseFloat(v[ind.Name], 64)
		}
	}
	return 0, fmt.Errorf("bar %s not in response", want)
}

func get(key, path string, q url.Values) ([]byte, error) {
	q.Set("apikey", key)
	resp, err := http.Get("https://api.twelvedata.com/" + path + "?" + q.Encode())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}

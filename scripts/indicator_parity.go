//go:build ignore

// Credit-light check: local incremental indicators vs Twelve Data REST on the
// same closes. Usage:
//
//	TWELVEDATA_API_KEY=... go run ./scripts/indicator_parity.go
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/market"
)

const tolPct = 0.5

type seriesResp struct {
	Status string `json:"status"`
	Values []struct {
		Datetime string `json:"datetime"`
		Close    string `json:"close"`
		SMA      string `json:"sma"`
		EMA      string `json:"ema"`
		RSI      string `json:"rsi"`
		MACD     string `json:"macd"`
		Mid      string `json:"middle_band"`
		ROC      string `json:"roc"`
	} `json:"values"`
}

func main() {
	key := os.Getenv("TWELVEDATA_API_KEY")
	if key == "" {
		fmt.Fprintln(os.Stderr, "TWELVEDATA_API_KEY required")
		os.Exit(2)
	}
	symbols := []string{"EUR/USD", "BTC/USD"}
	intervals := []string{"1h", "5min"}
	type row struct {
		Symbol, Interval, Name string
		ErrPct                 float64
		Local, TD              float64
		Status                 string
	}
	var rows []row
	worst := 0.0
	for _, sym := range symbols {
		for _, iv := range intervals {
			closes, err := fetchCloses(key, sym, iv, 300)
			if err != nil {
				fmt.Println("FAIL series", sym, iv, err)
				os.Exit(1)
			}
			local := map[string]float64{
				"sma":    lastInd(closes, func() float64 { return runSMA(closes, 14) }),
				"ema":    lastInd(closes, func() float64 { return runEMA(closes, 14) }),
				"rsi":    lastInd(closes, func() float64 { return runRSI(closes, 14) }),
				"macd":   lastInd(closes, func() float64 { return runMACD(closes) }),
				"bbands": lastInd(closes, func() float64 { return runBB(closes, 14) }),
				"roc":    lastInd(closes, func() float64 { return runROC(closes, 14) }),
			}
			for _, name := range []string{"sma", "ema", "rsi", "macd", "bbands", "roc"} {
				time.Sleep(120 * time.Millisecond)
				td, err := fetchIndicatorLast(key, name, sym, iv, 14, 300)
				if err != nil {
					rows = append(rows, row{sym, iv, name, 0, local[name], 0, "SKIP:" + err.Error()})
					continue
				}
				errPct := relPct(local[name], td)
				// Near-zero MACD: use absolute floor so tiny lines aren't false FAILs.
				if name == "macd" && math.Abs(td) < 1e-4 {
					if math.Abs(local[name]-td) <= 1e-4 {
						errPct = 0
					}
				}
				st := "PASS"
				if errPct > tolPct {
					st = "FAIL"
				}
				if errPct > worst {
					worst = errPct
				}
				rows = append(rows, row{sym, iv, name, errPct, local[name], td, st})
				fmt.Printf("%s %s %s %s: err=%.4f%% local=%.8f td=%.8f\n", st, sym, iv, name, errPct, local[name], td)
			}
		}
	}
	fails := 0
	for _, r := range rows {
		if r.Status == "FAIL" {
			fails++
		}
	}
	fmt.Printf("\nworst_error=%.4f%% fails=%d\n", worst, fails)
	outPath := filepath.Join("evals", "indicator_parity_results.json")
	b, _ := json.MarshalIndent(map[string]any{"tolerance_pct": tolPct, "worst_error_pct": worst, "results": rows}, "", "  ")
	_ = os.WriteFile(outPath, b, 0o644)
	fmt.Println("wrote", outPath)
	if fails > 0 {
		os.Exit(1)
	}
}

func relPct(local, td float64) float64 {
	if math.IsNaN(local) || math.IsNaN(td) {
		return 100
	}
	denom := math.Abs(td)
	if denom < 1e-12 {
		denom = 1e-12
	}
	return math.Abs(local-td) / denom * 100
}

func lastInd(closes []float64, fn func() float64) float64 { return fn() }

func runSMA(closes []float64, p int) float64 {
	s := market.NewSMA(p)
	var v float64
	for _, c := range closes {
		v = s.Update(c)
	}
	return v
}
func runEMA(closes []float64, p int) float64 {
	e := market.NewEMA(p)
	var v float64
	for _, c := range closes {
		v = e.Update(c)
	}
	return v
}
func runRSI(closes []float64, p int) float64 {
	r := market.NewRSI(p)
	var v float64
	for _, c := range closes {
		v = r.Update(c)
	}
	return v
}
func runMACD(closes []float64) float64 {
	m := market.NewMACD(12, 26, 9)
	var line float64
	for _, c := range closes {
		line, _, _ = m.Update(c)
	}
	return line
}
func runBB(closes []float64, p int) float64 {
	b := market.NewBBands(p, 2)
	var mid float64
	for _, c := range closes {
		mid, _, _ = b.Update(c)
	}
	return mid
}
func runROC(closes []float64, p int) float64 {
	r := market.NewROC(p)
	var v float64
	for _, c := range closes {
		v = r.Update(c)
	}
	return v
}

func fetchCloses(key, sym, interval string, n int) ([]float64, error) {
	raw, err := get(key, "time_series", url.Values{
		"symbol": {sym}, "interval": {interval}, "outputsize": {fmt.Sprint(n)},
	})
	if err != nil {
		return nil, err
	}
	var sr seriesResp
	if err := json.Unmarshal(raw, &sr); err != nil {
		return nil, err
	}
	if sr.Status == "error" {
		return nil, fmt.Errorf("%s", string(raw))
	}
	out := make([]float64, 0, len(sr.Values))
	for i := len(sr.Values) - 1; i >= 0; i-- {
		var c float64
		fmt.Sscan(sr.Values[i].Close, &c)
		out = append(out, c)
	}
	return out, nil
}

func fetchIndicatorLast(key, name, sym, interval string, period, n int) (float64, error) {
	q := url.Values{"symbol": {sym}, "interval": {interval}, "outputsize": {fmt.Sprint(n)}}
	if name != "macd" {
		q.Set("time_period", fmt.Sprint(period))
	}
	if name == "bbands" {
		q.Set("sd", "2")
	}
	raw, err := get(key, name, q)
	if err != nil {
		return 0, err
	}
	var sr seriesResp
	if err := json.Unmarshal(raw, &sr); err != nil {
		return 0, err
	}
	if sr.Status == "error" || len(sr.Values) == 0 {
		return 0, fmt.Errorf("%s", string(raw))
	}
	v := sr.Values[0]
	switch name {
	case "sma":
		return parseF(v.SMA)
	case "ema":
		return parseF(v.EMA)
	case "rsi":
		return parseF(v.RSI)
	case "macd":
		return parseF(v.MACD)
	case "bbands":
		return parseF(v.Mid)
	case "roc":
		return parseF(v.ROC)
	}
	return 0, fmt.Errorf("unknown %s", name)
}

func parseF(s string) (float64, error) {
	var f float64
	_, err := fmt.Sscan(s, &f)
	return f, err
}

func get(key, path string, q url.Values) ([]byte, error) {
	q.Set("apikey", key)
	u := "https://api.twelvedata.com/" + path + "?" + q.Encode()
	resp, err := http.Get(u)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}

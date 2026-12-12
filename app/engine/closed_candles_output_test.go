package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/alert"
	"github.com/amal-jose/hackathon-alert-engine/app/market"
	"github.com/amal-jose/hackathon-alert-engine/internal/store"
)

// A 32-day series ending today: the open candle must not count, and the first
// closed day of the 30-day window (2026-11-12) must.
func TestBacktestIgnoresTodaysOpenCandle(t *testing.T) {
	start := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
	var series []market.Candle
	for i := 0; i < 32; i++ {
		c := 11.0
		if i == 0 || i == 31 {
			c = 9
		}
		series = append(series, market.Candle{Date: start.AddDate(0, 0, i).Format("2006-01-02"), Close: c})
	}
	svc := testEngineWithCandles(t, map[string][]market.Candle{"TST/USD": series})
	svc.now = func() time.Time { return time.Date(2026, 12, 12, 11, 25, 0, 0, time.UTC) }

	run := func(op string) []alert.BacktestAlert {
		cond := json.RawMessage(fmt.Sprintf(`{"left":{"price":{}},"op":%q,"right":{"value":10}}`, op))
		out, err := svc.Backtest(context.Background(), Rule{RuleID: "r-" + op, Symbols: []string{"TST/USD"}, Condition: cond}, 30)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if out := run("crosses_above"); len(out) != 1 || out[0].TriggeredAt != "2026-11-12" {
		t.Fatalf("crosses_above: want one alert on 2026-11-12, got %+v", out)
	}
	if out := run("crosses_below"); len(out) != 0 {
		t.Fatalf("crosses_below: today's open candle must not alert, got %+v", out)
	}
}

// macd crosses_above macd_signal must fire once per real cross of the two lines.
func TestStreamMACDCrossesSignal(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	cond := json.RawMessage(`{"left":{"indicator":{"name":"macd","interval":"1min"}},"op":"crosses_above","right":{"indicator":{"name":"macd","interval":"1min","output":"macd_signal"}}}`)
	rules := []Rule{{RuleID: "mx", UserID: "u", Name: "n", Symbols: []string{"EVAL:MACDX"}, Condition: cond}}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	svc := NewService(memRules{rules: rules}, alert.NewRepository(db), alert.NewFireStateRepo(db), alert.NewEvalTickRepo(db), nil, log)

	var closes []float64
	for i := 0; i < 50; i++ {
		closes = append(closes, 100-0.5*float64(i))
	}
	for i := 0; i < 40; i++ {
		closes = append(closes, closes[len(closes)-1]+0.8)
	}
	// Reference: crosses on the closed bars (the last tick's bar never closes).
	want := 0
	ref := market.NewMACD(12, 26, 9)
	prevLine, prevSig, havePrev := 0.0, 0.0, false
	for _, c := range closes[:len(closes)-1] {
		line, sig, _ := ref.Update(c)
		if math.IsNaN(line) || math.IsNaN(sig) {
			continue
		}
		if havePrev && prevLine <= prevSig && line > sig {
			want++
		}
		prevLine, prevSig, havePrev = line, sig, true
	}
	if want != 1 {
		t.Fatalf("test series should have exactly one cross, has %d", want)
	}

	base := time.Date(2026, 12, 1, 0, 0, 30, 0, time.UTC)
	ticks := make([]Tick, len(closes))
	for i, c := range closes {
		ticks[i] = Tick{Symbol: "EVAL:MACDX", Price: c, Timestamp: base.Add(time.Duration(i) * time.Minute)}
	}
	if _, err := svc.ApplyEvalTicks(context.Background(), ticks); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM alerts WHERE rule_id = 'mx'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != want {
		t.Fatalf("alerts = %d, want %d", n, want)
	}
}

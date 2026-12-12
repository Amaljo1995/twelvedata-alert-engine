package engine

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/amal-jose/hackathon-alert-engine/app/alert"
	"github.com/amal-jose/hackathon-alert-engine/app/market"
	"github.com/amal-jose/hackathon-alert-engine/internal/store"
)

func testEngineWithCandles(t *testing.T, candles map[string][]market.Candle) *Service {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	local := &market.LocalStore{Candles: candles}
	client := market.NewClient("", market.NewCreditLimiter(610), local, log)
	rules := memRules{rules: nil}
	return NewService(rules, alert.NewRepository(db), alert.NewFireStateRepo(db), alert.NewEvalTickRepo(db), client, log)
}

func TestBacktestTriggeredAtIsCandleDateNotDetection(t *testing.T) {
	// Synthetic daily closes: dates must appear exactly as triggered_at (YYYY-MM-DD).
	series := []market.Candle{
		{Date: "2026-11-01", Close: 100},
		{Date: "2026-11-02", Close: 101},
		{Date: "2026-11-03", Close: 102},
		{Date: "2026-11-04", Close: 95},  // crosses below 100
		{Date: "2026-11-05", Close: 94},  // stays below — no re-fire
		{Date: "2026-11-06", Close: 101}, // back above — re-arm
		{Date: "2026-11-07", Close: 99},  // crosses below again
	}
	svc := testEngineWithCandles(t, map[string][]market.Candle{"SYN": series})
	cond := json.RawMessage(`{"left":{"price":{}},"op":"crosses_below","right":{"value":100}}`)
	r := Rule{RuleID: "bt1", UserID: "u", Name: "x", Symbols: []string{"SYN"}, Condition: cond}
	out, err := svc.Backtest(context.Background(), r, 6)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"2026-11-04", "2026-11-07"}
	if len(out) != len(want) {
		t.Fatalf("alerts=%d want %d: %+v", len(out), len(want), out)
	}
	for i, a := range out {
		if a.TriggeredAt != want[i] {
			t.Fatalf("alert[%d] triggered_at=%q want %q", i, a.TriggeredAt, want[i])
		}
		if a.Symbol != "SYN" {
			t.Fatalf("symbol %q", a.Symbol)
		}
	}
}

func TestBacktestLevelOperatorFiresOnceUntilRearm(t *testing.T) {
	series := []market.Candle{
		{Date: "2026-11-01", Close: 50},
		{Date: "2026-11-02", Close: 60}, // gt 55 → fire
		{Date: "2026-11-03", Close: 70}, // still true → no duplicate
		{Date: "2026-11-04", Close: 40}, // false → re-arm
		{Date: "2026-11-05", Close: 56}, // fire again
	}
	svc := testEngineWithCandles(t, map[string][]market.Candle{"LVL": series})
	cond := json.RawMessage(`{"left":{"price":{}},"op":"gt","right":{"value":55}}`)
	r := Rule{RuleID: "bt2", UserID: "u", Name: "lvl", Symbols: []string{"LVL"}, Condition: cond}
	out, err := svc.Backtest(context.Background(), r, 4)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"2026-11-02", "2026-11-05"}
	if len(out) != 2 {
		t.Fatalf("got %+v", out)
	}
	for i := range want {
		if out[i].TriggeredAt != want[i] {
			t.Fatalf("got %v want %v", out[i].TriggeredAt, want[i])
		}
	}
}

func TestBacktestDeepNestingOtherSymbol(t *testing.T) {
	series := []market.Candle{
		{Date: "2026-10-01", Close: 10},
		{Date: "2026-10-02", Close: 12},
		{Date: "2026-10-03", Close: 8},
		{Date: "2026-10-04", Close: 15},
	}
	svc := testEngineWithCandles(t, map[string][]market.Candle{"BTC/USD": series})
	cond := json.RawMessage(`{
	  "all": [
	    {"any": [
	      {"left":{"price":{}},"op":"gte","right":{"value":14}},
	      {"left":{"price":{}},"op":"lt","right":{"value":9}}
	    ]},
	    {"left":{"price":{}},"op":"gt","right":{"value":0}}
	  ]
	}`)
	r := Rule{RuleID: "bt3", UserID: "u", Name: "nest", Symbols: []string{"BTC/USD"}, Condition: cond}
	out, err := svc.Backtest(context.Background(), r, 3)
	if err != nil {
		t.Fatal(err)
	}
	// warm=10/01; fires on 10/03 (lt 9). 10/04 still true via gte 14 → no re-arm/duplicate.
	if len(out) != 1 || out[0].TriggeredAt != "2026-10-03" {
		t.Fatalf("want single fire on 2026-10-03, got %+v", out)
	}
}

func TestBacktestCrossesAboveNeedsPreviousBar(t *testing.T) {
	series := []market.Candle{
		{Date: "2026-09-01", Close: 1.0},
		{Date: "2026-09-02", Close: 1.1}, // first bar in window with warm below → may cross
	}
	svc := testEngineWithCandles(t, map[string][]market.Candle{"EUR/USD": series})
	cond := json.RawMessage(`{"left":{"price":{}},"op":"crosses_above","right":{"value":1.05}}`)
	r := Rule{RuleID: "bt4", UserID: "u", Name: "fx", Symbols: []string{"EUR/USD"}, Condition: cond}
	out, err := svc.Backtest(context.Background(), r, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].TriggeredAt != "2026-09-02" {
		t.Fatalf("want single cross on 2026-09-02, got %+v", out)
	}
}

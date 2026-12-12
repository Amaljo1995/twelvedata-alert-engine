package engine

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/amal-jose/hackathon-alert-engine/app/market"
)

func TestBacktestLevelOpAlreadyTrueOnWarmDoesNotFire(t *testing.T) {
	// Warm day already above threshold; window days stay above → no new crossing into true.
	series := []market.Candle{
		{Date: "2026-11-01", Close: 60}, // warm, gt 55
		{Date: "2026-11-02", Close: 61},
		{Date: "2026-11-03", Close: 62},
	}
	svc := testEngineWithCandles(t, map[string][]market.Candle{"W": series})
	cond := json.RawMessage(`{"left":{"price":{}},"op":"gt","right":{"value":55}}`)
	r := Rule{RuleID: "warm1", UserID: "u", Name: "lvl", Symbols: []string{"W"}, Condition: cond}
	out, err := svc.Backtest(context.Background(), r, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 0 {
		t.Fatalf("expected no alert when already true before window, got %+v", out)
	}
}

func TestBacktestLevelOpRearmsAfterWarmTrue(t *testing.T) {
	series := []market.Candle{
		{Date: "2026-11-01", Close: 60}, // warm true
		{Date: "2026-11-02", Close: 40}, // false → re-arm
		{Date: "2026-11-03", Close: 70}, // fire
	}
	svc := testEngineWithCandles(t, map[string][]market.Candle{"W": series})
	cond := json.RawMessage(`{"left":{"price":{}},"op":"gt","right":{"value":55}}`)
	r := Rule{RuleID: "warm2", UserID: "u", Name: "lvl", Symbols: []string{"W"}, Condition: cond}
	out, err := svc.Backtest(context.Background(), r, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].TriggeredAt != "2026-11-03" {
		t.Fatalf("want single fire on 2026-11-03, got %+v", out)
	}
}

package market

import (
	"testing"
)

func TestParseSeriesPrefersMACDLineOverSignal(t *testing.T) {
	raw := map[string]any{
		"values": []any{
			map[string]any{
				"datetime":    "2026-01-02",
				"macd_signal": "9.9",
				"macd_hist":   "1.1",
				"macd":        "2.5",
			},
		},
	}
	vals, err := parseSeries(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(vals) != 1 || vals[0].Close != 2.5 {
		t.Fatalf("want macd line 2.5, got %+v", vals)
	}
}

func TestParseSeriesBBandsDefaultsToUpper(t *testing.T) {
	raw := map[string]any{
		"values": []any{
			map[string]any{
				"datetime":    "2026-01-02",
				"upper_band":  "12",
				"lower_band":  "8",
				"middle_band": "10",
			},
		},
	}
	vals, err := parseSeries(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(vals) != 1 || vals[0].Close != 12 {
		t.Fatalf("want upper_band 12 (first line), got %+v", vals)
	}
	low, err := parseSeriesOutput(raw, "lower_band")
	if err != nil || len(low) != 1 || low[0].Close != 8 {
		t.Fatalf("want lower_band 8, got %+v %v", low, err)
	}
}

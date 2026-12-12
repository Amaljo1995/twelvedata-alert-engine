package market

import (
	"testing"
	"time"
)

func histOf(xs []float64) []bar {
	t0 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	out := make([]bar, len(xs))
	for i, x := range xs {
		out[i] = bar{start: t0.Add(time.Duration(i) * time.Minute), close: x}
	}
	return out
}

// bbands defaults to the upper band, honours output and sd.
func TestStreamBBandsOutputAndSD(t *testing.T) {
	xs := closes()
	hist := histOf(xs)
	mid, upper, lower := batchBBands(xs, 10, 1.5)
	for output, want := range map[string]float64{"": upper, "upper_band": upper, "middle_band": mid, "lower_band": lower} {
		spec := indicatorSpec{name: "bbands", period: 10, output: output, params: map[string]float64{"sd": 1.5}}
		got, ok := computeIndicator(spec, hist)
		if !ok || !WithinPct(got, want, 0.0001) {
			t.Fatalf("bbands(10, sd 1.5) output %q: got %v want %v", output, got, want)
		}
	}
	_, upper2, _ := batchBBands(xs, 20, 2)
	if got, _ := computeIndicator(indicatorSpec{name: "bbands", period: 20}, hist); !WithinPct(got, upper2, 0.0001) {
		t.Fatalf("bbands(20) default: got %v want upper %v", got, upper2)
	}
}

// macd uses the rule's fast/slow/signal periods and output line, not 12/26/9.
func TestStreamMACDPeriodsAndOutput(t *testing.T) {
	xs := closes()
	hist := histOf(xs)
	ref := NewMACD(5, 13, 4)
	var line, signal, histo float64
	for _, x := range xs {
		line, signal, histo = ref.Update(x)
	}
	if !WithinPct(line, batchEMA(xs, 5)-batchEMA(xs, 13), 2) {
		t.Fatalf("macd(5,13) line %v far from ema5-ema13", line)
	}
	params := map[string]float64{"fast_period": 5, "slow_period": 13, "signal_period": 4}
	for output, want := range map[string]float64{"macd": line, "macd_signal": signal, "macd_hist": histo} {
		got, ok := computeIndicator(indicatorSpec{name: "macd", output: output, params: params}, hist)
		if !ok || got != want {
			t.Fatalf("macd(5,13,4) %s: got %v want %v", output, got, want)
		}
	}
	def, _ := computeIndicator(indicatorSpec{name: "macd", output: "macd"}, hist)
	if def == line {
		t.Fatal("macd(5,13,4) equals the 12/26/9 default: periods ignored")
	}
}

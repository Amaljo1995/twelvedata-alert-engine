package market

import (
	"math"
	"testing"
	"time"
)

func closes() []float64 {
	out := make([]float64, 0, 80)
	v := 100.0
	for i := 0; i < 80; i++ {
		v += math.Sin(float64(i)/3)*1.5 + 0.2
		out = append(out, v)
	}
	return out
}

func TestSMAMatchesBatch(t *testing.T) {
	period := 20
	xs := closes()
	inc := NewSMA(period)
	var got float64
	for _, x := range xs {
		got = inc.Update(x)
	}
	want := batchSMA(xs, period)
	if !WithinPct(got, want, 0.5) {
		t.Fatalf("sma got %v want %v", got, want)
	}
}

func TestEMAMatchesBatch(t *testing.T) {
	period := 12
	xs := closes()
	inc := NewEMA(period)
	var got float64
	for _, x := range xs {
		got = inc.Update(x)
	}
	want := batchEMA(xs, period)
	if !WithinPct(got, want, 0.5) {
		t.Fatalf("ema got %v want %v", got, want)
	}
}

func TestRSIMatchesBatch(t *testing.T) {
	period := 14
	xs := closes()
	inc := NewRSI(period)
	var got float64
	for _, x := range xs {
		got = inc.Update(x)
	}
	want := batchRSI(xs, period)
	if !WithinPct(got, want, 0.5) {
		t.Fatalf("rsi got %v want %v", got, want)
	}
}

func TestROCMatchesBatch(t *testing.T) {
	period := 9
	xs := closes()
	inc := NewROC(period)
	var got float64
	for _, x := range xs {
		got = inc.Update(x)
	}
	want := (xs[len(xs)-1] - xs[len(xs)-1-period]) / xs[len(xs)-1-period] * 100
	if !WithinPct(got, want, 0.5) {
		t.Fatalf("roc got %v want %v", got, want)
	}
}

func TestMACDMatchesBatch(t *testing.T) {
	xs := closes()
	inc := NewMACD(12, 26, 9)
	var line float64
	for _, x := range xs {
		line, _, _ = inc.Update(x)
	}
	fast := batchEMA(xs, 12)
	slow := batchEMA(xs, 26)
	want := fast - slow
	if !WithinPct(line, want, 0.5) {
		t.Fatalf("macd line got %v want %v", line, want)
	}
}

func TestBBandsMatchesBatch(t *testing.T) {
	period := 20
	xs := closes()
	inc := NewBBands(period, 2)
	var mid, upper, lower float64
	for _, x := range xs {
		mid, upper, lower = inc.Update(x)
	}
	wMid, wUpper, wLower := batchBBands(xs, period, 2)
	if !WithinPct(mid, wMid, 0.5) || !WithinPct(upper, wUpper, 0.5) || !WithinPct(lower, wLower, 0.5) {
		t.Fatalf("bbands got (%v,%v,%v) want (%v,%v,%v)", mid, upper, lower, wMid, wUpper, wLower)
	}
}

func TestCandleBuilderClosesOnNextBucket(t *testing.T) {
	b := NewCandleBuilder("1min")
	t0, _ := time.Parse(time.RFC3339, "2026-12-12T15:00:10Z")
	if c, _ := b.Add(1.0, t0); c != nil {
		t.Fatal("no close yet")
	}
	t1, _ := time.Parse(time.RFC3339, "2026-12-12T15:00:40Z")
	if c, _ := b.Add(1.2, t1); c != nil {
		t.Fatal("same minute")
	}
	t2, _ := time.Parse(time.RFC3339, "2026-12-12T15:01:01Z")
	c, ok := b.Add(1.3, t2)
	if !ok || c == nil {
		t.Fatal("expected close")
	}
	if c.Close != 1.2 || c.Open != 1.0 || c.High != 1.2 || c.Low != 1.0 {
		t.Fatalf("bad candle %+v", c)
	}
}

func batchSMA(xs []float64, period int) float64 {
	sum := 0.0
	for i := len(xs) - period; i < len(xs); i++ {
		sum += xs[i]
	}
	return sum / float64(period)
}

func batchEMA(xs []float64, period int) float64 {
	if len(xs) < period {
		return math.NaN()
	}
	sum := 0.0
	for i := 0; i < period; i++ {
		sum += xs[i]
	}
	ema := sum / float64(period)
	k := 2.0 / float64(period+1)
	for i := period; i < len(xs); i++ {
		ema = xs[i]*k + ema*(1-k)
	}
	return ema
}

func batchRSI(xs []float64, period int) float64 {
	if len(xs) <= period {
		return math.NaN()
	}
	var gain, loss float64
	for i := 1; i <= period; i++ {
		d := xs[i] - xs[i-1]
		if d > 0 {
			gain += d
		} else {
			loss -= d
		}
	}
	avgGain := gain / float64(period)
	avgLoss := loss / float64(period)
	for i := period + 1; i < len(xs); i++ {
		d := xs[i] - xs[i-1]
		g, l := 0.0, 0.0
		if d > 0 {
			g = d
		} else {
			l = -d
		}
		avgGain = (avgGain*float64(period-1) + g) / float64(period)
		avgLoss = (avgLoss*float64(period-1) + l) / float64(period)
	}
	if avgLoss == 0 {
		return 100
	}
	rs := avgGain / avgLoss
	return 100 - (100 / (1 + rs))
}

func batchBBands(xs []float64, period int, k float64) (mid, upper, lower float64) {
	window := xs[len(xs)-period:]
	sum := 0.0
	for _, v := range window {
		sum += v
	}
	mean := sum / float64(period)
	var variance float64
	for _, v := range window {
		d := v - mean
		variance += d * d
	}
	std := math.Sqrt(variance / float64(period))
	return mean, mean + k*std, mean - k*std
}

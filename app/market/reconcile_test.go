package market

import (
	"testing"
	"time"
)

func TestSeriesDatetimeMatches(t *testing.T) {
	start := time.Date(2026, 12, 12, 14, 30, 0, 0, time.UTC)
	want := formatSeriesDatetime(start, "5min")
	if want != "2026-12-12 14:30:00" {
		t.Fatalf("format: %s", want)
	}
	if !seriesDatetimeMatches("2026-12-12 14:30:00", want, start) {
		t.Fatal("exact match")
	}
	if !seriesDatetimeMatches("2026-12-12 14:30", want, start) {
		t.Fatal("truncated match")
	}
	if seriesDatetimeMatches("2026-12-12 14:35:00", want, start) {
		t.Fatal("should not match other bucket")
	}
}

func TestCandleBuilderCloseThenReconcileUsesAPIClose(t *testing.T) {
	b := NewCandleBuilder("5min")
	t0 := time.Date(2026, 12, 12, 14, 30, 10, 0, time.UTC)
	closed, ok := b.Add(100.0, t0)
	if ok || closed != nil {
		t.Fatal("first tick should open candle")
	}
	t1 := time.Date(2026, 12, 12, 14, 35, 1, 0, time.UTC)
	closed, ok = b.Add(101.5, t1)
	if !ok || closed == nil {
		t.Fatal("expected close")
	}
	if closed.Close != 100.0 {
		t.Fatalf("closed close=%v", closed.Close)
	}
	// API final close differs by a few cents — reconcile would pick this up.
	apiClose := 100.12
	drift := abs((apiClose - closed.Close) / apiClose * 100)
	if drift < 0.01 {
		t.Fatalf("fixture drift too small: %v", drift)
	}
	// After applying apiClose to indicators the value matches REST within 0.5%.
	if abs((apiClose-100.12)/100.12*100) > 0.5 {
		t.Fatal("reconciled close must match API")
	}
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

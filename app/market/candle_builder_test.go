package market

import (
	"testing"
	"time"
)

func TestCandleBuilder5minBucketBoundaries(t *testing.T) {
	b := NewCandleBuilder("5min")
	base := time.Date(2026, 1, 10, 10, 3, 0, 0, time.UTC) // bucket 10:00–10:05

	if c, closed := b.Add(100, base); closed || c != nil {
		t.Fatal("first tick should not close")
	}
	if c, closed := b.Add(105, base.Add(time.Minute)); closed || c != nil {
		t.Fatal("same bucket should not close")
	}
	same := time.Date(2026, 1, 10, 10, 4, 59, 0, time.UTC)
	if c, closed := b.Add(108, same); closed || c != nil {
		t.Fatal("still same 5min bucket until 10:05")
	}
	next := time.Date(2026, 1, 10, 10, 5, 0, 0, time.UTC)
	c, closed := b.Add(110, next)
	if !closed || c == nil {
		t.Fatal("first tick of next 5min bucket should close prior candle")
	}
	if c.Interval != "5min" || c.Open != 100 || c.Close != 108 || c.High != 108 || c.Low != 100 {
		t.Fatalf("unexpected OHLC: %+v", c)
	}
	if !c.Start.Equal(time.Date(2026, 1, 10, 10, 0, 0, 0, time.UTC)) {
		t.Fatalf("start: %v", c.Start)
	}
	if !c.End.Equal(c.Start.Add(5 * time.Minute)) {
		t.Fatalf("end: %v", c.End)
	}
}

func TestCandleBuilder1hSkipsOlderTicks(t *testing.T) {
	b := NewCandleBuilder("1h")
	h0 := time.Date(2026, 2, 1, 14, 20, 0, 0, time.UTC)
	b.Add(50, h0)
	older := time.Date(2026, 2, 1, 13, 59, 0, 0, time.UTC)
	c, ok := b.Add(99, older)
	if ok || c != nil {
		t.Fatal("out-of-order older tick must be ignored")
	}
	h1 := time.Date(2026, 2, 1, 15, 0, 1, 0, time.UTC)
	c, ok = b.Add(60, h1)
	if !ok || c == nil || c.Close != 50 {
		t.Fatalf("expected closed hour candle with close 50, got %+v ok=%v", c, ok)
	}
}

func TestCandleBuilder1hHighLowTracking(t *testing.T) {
	b := NewCandleBuilder("1h")
	start := time.Date(2026, 3, 1, 9, 15, 0, 0, time.UTC)
	b.Add(10, start)
	b.Add(20, start.Add(10*time.Minute))
	b.Add(5, start.Add(20*time.Minute))
	c, ok := b.Add(8, start.Add(time.Hour))
	if !ok || c == nil {
		t.Fatal("expected close on hour rollover")
	}
	if c.High != 20 || c.Low != 5 || c.Open != 10 || c.Close != 5 {
		t.Fatalf("HL tracking: %+v", c)
	}
}

func TestBucketStartDailyUTC(t *testing.T) {
	ts := time.Date(2026, 4, 5, 18, 30, 0, 0, time.UTC)
	start := bucketStart(ts, 24*time.Hour)
	want := time.Date(2026, 4, 5, 0, 0, 0, 0, time.UTC)
	if !start.Equal(want) {
		t.Fatalf("daily bucket: got %v want %v", start, want)
	}
}

package market

import (
	"time"
)

// Interval durations we support on the stream.
var IntervalDurations = map[string]time.Duration{
	"1min": time.Minute,
	"5min": 5 * time.Minute,
	"1h":   time.Hour,
	"1day": 24 * time.Hour,
}

// CandleOHLC is a closed candle.
type CandleOHLC struct {
	Interval string
	Open     float64
	High     float64
	Low      float64
	Close    float64
	Start    time.Time // inclusive bucket start (UTC)
	End      time.Time // exclusive
}

// CandleBuilder builds closed candles from ticks. A candle closes when the first
// tick of the next interval arrives (matches EVAL semantics).
type CandleBuilder struct {
	Interval string
	dur      time.Duration

	open, high, low, close float64
	start                  time.Time
	has                    bool
}

func NewCandleBuilder(interval string) *CandleBuilder {
	d, ok := IntervalDurations[interval]
	if !ok {
		d = time.Minute
	}
	return &CandleBuilder{Interval: interval, dur: d}
}

func bucketStart(ts time.Time, d time.Duration) time.Time {
	t := ts.UTC()
	if d >= 24*time.Hour {
		return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	}
	unix := t.Unix()
	sec := int64(d / time.Second)
	return time.Unix((unix/sec)*sec, 0).UTC()
}

// Add returns any candle that closed because of this tick, plus whether state updated.
func (b *CandleBuilder) Add(price float64, ts time.Time) (closed *CandleOHLC, ok bool) {
	start := bucketStart(ts, b.dur)
	if !b.has {
		b.open, b.high, b.low, b.close = price, price, price, price
		b.start = start
		b.has = true
		return nil, false
	}
	if start.Equal(b.start) {
		if price > b.high {
			b.high = price
		}
		if price < b.low {
			b.low = price
		}
		b.close = price
		return nil, false
	}
	if start.After(b.start) {
		c := &CandleOHLC{
			Interval: b.Interval,
			Open:     b.open,
			High:     b.high,
			Low:      b.low,
			Close:    b.close,
			Start:    b.start,
			End:      b.start.Add(b.dur),
		}
		b.open, b.high, b.low, b.close = price, price, price, price
		b.start = start
		return c, true
	}
	// out-of-order older tick: ignore for candle building
	return nil, false
}

func (b *CandleBuilder) Warm(closes []TimeSeriesValue) {
	// Seed only the last incomplete bucket isn't available from closed series;
	// warm indicators separately. Builder starts empty until live ticks.
	_ = closes
}

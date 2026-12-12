package market

import (
	"math"
)

// Incremental indicator calculators. Values are updated on each closed candle close.

type SMA struct {
	Period int
	buf    []float64
	sum    float64
	value  float64
	ready  bool
}

func NewSMA(period int) *SMA {
	if period < 1 {
		period = 1
	}
	return &SMA{Period: period, buf: make([]float64, 0, period)}
}

func (s *SMA) Update(close float64) float64 {
	s.buf = append(s.buf, close)
	s.sum += close
	if len(s.buf) > s.Period {
		s.sum -= s.buf[0]
		s.buf = s.buf[1:]
	}
	if len(s.buf) < s.Period {
		s.ready = false
		return math.NaN()
	}
	s.value = s.sum / float64(s.Period)
	s.ready = true
	return s.value
}

func (s *SMA) Value() (float64, bool) { return s.value, s.ready }

type EMA struct {
	Period int
	k      float64
	value  float64
	n      int
	ready  bool
}

func NewEMA(period int) *EMA {
	if period < 1 {
		period = 1
	}
	return &EMA{Period: period, k: 2.0 / float64(period+1)}
}

func (e *EMA) Update(close float64) float64 {
	e.n++
	if e.n == 1 {
		e.value = close
		e.ready = e.Period == 1
		if e.ready {
			return e.value
		}
		return math.NaN()
	}
	if e.n <= e.Period {
		// Seed with SMA until period filled.
		e.value += close
		if e.n == e.Period {
			e.value /= float64(e.Period)
			e.ready = true
			return e.value
		}
		return math.NaN()
	}
	e.value = close*e.k + e.value*(1-e.k)
	e.ready = true
	return e.value
}

func (e *EMA) Value() (float64, bool) { return e.value, e.ready }

// RSI uses Wilder's smoothing (matches Twelve Data / TradingView style).
type RSI struct {
	Period  int
	avgGain float64
	avgLoss float64
	prev    float64
	n       int
	value   float64
	ready   bool
	hasPrev bool
}

func NewRSI(period int) *RSI {
	if period < 1 {
		period = 14
	}
	return &RSI{Period: period}
}

func (r *RSI) Update(close float64) float64 {
	if !r.hasPrev {
		r.prev = close
		r.hasPrev = true
		return math.NaN()
	}
	change := close - r.prev
	r.prev = close
	gain, loss := 0.0, 0.0
	if change > 0 {
		gain = change
	} else {
		loss = -change
	}
	r.n++
	if r.n <= r.Period {
		r.avgGain += gain
		r.avgLoss += loss
		if r.n == r.Period {
			r.avgGain /= float64(r.Period)
			r.avgLoss /= float64(r.Period)
			r.ready = true
			r.value = rsiFrom(r.avgGain, r.avgLoss)
			return r.value
		}
		return math.NaN()
	}
	r.avgGain = (r.avgGain*float64(r.Period-1) + gain) / float64(r.Period)
	r.avgLoss = (r.avgLoss*float64(r.Period-1) + loss) / float64(r.Period)
	r.value = rsiFrom(r.avgGain, r.avgLoss)
	r.ready = true
	return r.value
}

func rsiFrom(avgGain, avgLoss float64) float64 {
	if avgLoss == 0 {
		return 100
	}
	rs := avgGain / avgLoss
	return 100 - (100 / (1 + rs))
}

func (r *RSI) Value() (float64, bool) { return r.value, r.ready }

type ROC struct {
	Period int
	buf    []float64
	value  float64
	ready  bool
}

func NewROC(period int) *ROC {
	if period < 1 {
		period = 1
	}
	return &ROC{Period: period, buf: make([]float64, 0, period+1)}
}

func (r *ROC) Update(close float64) float64 {
	r.buf = append(r.buf, close)
	if len(r.buf) <= r.Period {
		return math.NaN()
	}
	if len(r.buf) > r.Period+1 {
		r.buf = r.buf[len(r.buf)-(r.Period+1):]
	}
	prev := r.buf[0]
	if prev == 0 {
		return math.NaN()
	}
	r.value = (close - prev) / prev * 100
	r.ready = true
	return r.value
}

func (r *ROC) Value() (float64, bool) { return r.value, r.ready }

type MACD struct {
	Fast   *EMA
	Slow   *EMA
	Signal *EMA
	Line   float64
	Sig    float64
	Hist   float64
	ready  bool
}

func NewMACD(fast, slow, signal int) *MACD {
	if fast == 0 {
		fast = 12
	}
	if slow == 0 {
		slow = 26
	}
	if signal == 0 {
		signal = 9
	}
	return &MACD{Fast: NewEMA(fast), Slow: NewEMA(slow), Signal: NewEMA(signal)}
}

func (m *MACD) Update(close float64) (line, signal, hist float64) {
	f := m.Fast.Update(close)
	s := m.Slow.Update(close)
	if math.IsNaN(f) || math.IsNaN(s) {
		return math.NaN(), math.NaN(), math.NaN()
	}
	m.Line = f - s
	sig := m.Signal.Update(m.Line)
	if math.IsNaN(sig) {
		return m.Line, math.NaN(), math.NaN()
	}
	m.Sig = sig
	m.Hist = m.Line - m.Sig
	m.ready = true
	return m.Line, m.Sig, m.Hist
}

func (m *MACD) Value() (float64, bool) { return m.Line, m.ready }

type BBands struct {
	Period int
	K      float64
	buf    []float64
	Mid    float64
	Upper  float64
	Lower  float64
	ready  bool
}

func NewBBands(period int, k float64) *BBands {
	if period < 1 {
		period = 20
	}
	if k == 0 {
		k = 2
	}
	return &BBands{Period: period, K: k, buf: make([]float64, 0, period)}
}

func (b *BBands) Update(close float64) (mid, upper, lower float64) {
	b.buf = append(b.buf, close)
	if len(b.buf) > b.Period {
		b.buf = b.buf[1:]
	}
	if len(b.buf) < b.Period {
		return math.NaN(), math.NaN(), math.NaN()
	}
	var sum float64
	for _, v := range b.buf {
		sum += v
	}
	mean := sum / float64(b.Period)
	var variance float64
	for _, v := range b.buf {
		d := v - mean
		variance += d * d
	}
	std := math.Sqrt(variance / float64(b.Period))
	b.Mid = mean
	b.Upper = mean + b.K*std
	b.Lower = mean - b.K*std
	b.ready = true
	return b.Mid, b.Upper, b.Lower
}

func (b *BBands) Value() (float64, bool) { return b.Mid, b.ready }

// WithinPct reports whether got is within pct percent of want (relative).
func WithinPct(got, want, pct float64) bool {
	if math.IsNaN(got) || math.IsNaN(want) {
		return false
	}
	if want == 0 {
		return math.Abs(got) <= pct/100
	}
	return math.Abs(got-want)/math.Abs(want)*100 <= pct
}

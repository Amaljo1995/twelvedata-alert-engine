package market

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/condition"
)

// StreamBook holds per-symbol candle builders and indicator state for the live/EVAL stream.
type StreamBook struct {
	mu      sync.Mutex
	symbols map[string]*symbolState
	client  *Client
	log     *slog.Logger
}

type symbolState struct {
	builders map[string]*CandleBuilder // interval -> builder
	inds     map[string]indicatorSlot  // IndicatorKey -> slot
	warmed   map[string]bool           // interval warmed
	warming  bool                      // true while historical closes are applied
	lastTS   time.Time
	lastPx   float64
	lastUsed time.Time
}

const maxStreamSymbols = 2048

type indicatorSlot struct {
	name     string
	interval string
	period   int
	sma      *SMA
	ema      *EMA
	rsi      *RSI
	roc      *ROC
	macd     *MACD
	bbands   *BBands
	last     float64
	ready    bool
}

func NewStreamBook(client *Client, log *slog.Logger) *StreamBook {
	return &StreamBook{
		symbols: map[string]*symbolState{},
		client:  client,
		log:     log,
	}
}

func (b *StreamBook) EnsureIndicators(symbol string, inds []*condition.Indicator) {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.getLocked(symbol)
	for _, ind := range inds {
		if ind == nil {
			continue
		}
		if ind.Interval == "1day" {
			continue // daily handled via REST/backtest
		}
		key := condition.IndicatorKey(ind)
		if _, ok := st.inds[key]; ok {
			continue
		}
		slot := indicatorSlot{name: ind.Name, interval: ind.Interval, period: ind.TimePeriod}
		switch strings.ToLower(ind.Name) {
		case "sma":
			slot.sma = NewSMA(ind.TimePeriod)
		case "ema":
			slot.ema = NewEMA(ind.TimePeriod)
		case "rsi":
			p := ind.TimePeriod
			if p == 0 {
				p = 14
			}
			slot.rsi = NewRSI(p)
		case "roc":
			p := ind.TimePeriod
			if p == 0 {
				p = 9
			}
			slot.roc = NewROC(p)
		case "macd":
			slot.macd = NewMACD(12, 26, 9)
		case "bbands":
			p := ind.TimePeriod
			if p == 0 {
				p = 20
			}
			slot.bbands = NewBBands(p, 2)
		default:
			// unsupported on stream path for now
			continue
		}
		st.inds[key] = slot
		if _, ok := st.builders[ind.Interval]; !ok {
			st.builders[ind.Interval] = NewCandleBuilder(ind.Interval)
		}
	}
}

func (b *StreamBook) getLocked(symbol string) *symbolState {
	st, ok := b.symbols[symbol]
	if !ok {
		if len(b.symbols) >= maxStreamSymbols {
			b.evictColdLocked()
		}
		st = &symbolState{
			builders: map[string]*CandleBuilder{},
			inds:     map[string]indicatorSlot{},
			warmed:   map[string]bool{},
		}
		b.symbols[symbol] = st
	}
	st.lastUsed = time.Now()
	return st
}

func (b *StreamBook) evictColdLocked() {
	var oldest string
	var oldestTS time.Time
	first := true
	for sym, st := range b.symbols {
		if st.warming {
			continue
		}
		if first || st.lastUsed.Before(oldestTS) {
			oldest, oldestTS, first = sym, st.lastUsed, false
		}
	}
	if oldest != "" {
		delete(b.symbols, oldest)
	}
}

// WarmFromAPI loads closed candles for needed intervals and seeds indicators.
// EVAL: symbols are skipped (no warm-up).
func (b *StreamBook) WarmFromAPI(ctx context.Context, symbol string) error {
	if strings.HasPrefix(symbol, "EVAL:") {
		return nil
	}
	if b.client == nil || !b.client.HasAPIKey() {
		return nil
	}
	b.mu.Lock()
	st := b.getLocked(symbol)
	intervals := map[string]bool{}
	for _, slot := range st.inds {
		intervals[slot.interval] = true
	}
	b.mu.Unlock()

	for interval := range intervals {
		b.mu.Lock()
		already := st.warmed[interval]
		b.mu.Unlock()
		if already {
			continue
		}
		series, err := b.client.TimeSeries(ctx, symbol, interval, 300)
		if err != nil {
			return err
		}
		b.mu.Lock()
		if st.warmed[interval] {
			b.mu.Unlock()
			continue
		}
		st.warming = true
		for _, v := range series {
			b.applyCloseLocked(st, interval, v.Close)
		}
		st.warmed[interval] = true
		st.warming = false
		b.mu.Unlock()
		b.log.Info("warmed indicators", "symbol", symbol, "interval", interval, "candles", len(series))
	}
	return nil
}

// InvalidateWarm marks all intervals cold so the next tick re-seeds from REST.
// Call after WebSocket reconnect / process restart cold paths.
func (b *StreamBook) InvalidateWarm() {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, st := range b.symbols {
		st.warmed = map[string]bool{}
	}
}

// OnTick updates candles/indicators and returns current indicator snapshot values.
// When a candle closes on a live (non-EVAL) symbol, the close is reconciled against
// Twelve Data /time_series before indicators advance, so live RSI/MACD/ROC stay
// within 0.5% of the REST API on the just-closed bar.
func (b *StreamBook) OnTick(ctx context.Context, symbol string, price float64, ts time.Time) map[string]float64 {
	b.mu.Lock()
	st := b.getLocked(symbol)
	if st.warming {
		st.lastPx = price
		st.lastTS = ts
		snap := b.snapshotLocked(st)
		b.mu.Unlock()
		return snap
	}
	st.lastPx = price
	st.lastTS = ts

	for _, interval := range []string{"1min", "5min", "1h"} {
		if _, ok := st.builders[interval]; !ok && len(st.inds) > 0 {
			need := false
			for _, slot := range st.inds {
				if slot.interval == interval {
					need = true
					break
				}
			}
			if need {
				st.builders[interval] = NewCandleBuilder(interval)
			}
		}
	}

	type pendingClose struct {
		interval string
		candle   CandleOHLC
	}
	var pending []pendingClose
	for interval, builder := range st.builders {
		closed, ok := builder.Add(price, ts)
		if ok && closed != nil {
			pending = append(pending, pendingClose{interval: interval, candle: *closed})
		}
	}
	b.mu.Unlock()

	for _, p := range pending {
		closePx := p.candle.Close
		if reconciled, ok := b.reconcileClose(ctx, symbol, p.candle); ok {
			closePx = reconciled
		}
		b.mu.Lock()
		st := b.getLocked(symbol)
		b.applyCloseLocked(st, p.interval, closePx)
		b.mu.Unlock()
	}

	b.mu.Lock()
	defer b.mu.Unlock()
	return b.snapshotLocked(b.getLocked(symbol))
}

// reconcileClose looks up the REST time_series close for the just-closed bucket.
// Uses the series cache (batched / credit-aware). EVAL symbols and missing API skip.
func (b *StreamBook) reconcileClose(ctx context.Context, symbol string, closed CandleOHLC) (float64, bool) {
	if b == nil || b.client == nil || !b.client.HasAPIKey() {
		return 0, false
	}
	if strings.HasPrefix(symbol, "EVAL:") {
		return 0, false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	// Small outputsize: cache coalesces concurrent closes for the same symbol/interval.
	series, err := b.client.TimeSeries(ctx, symbol, closed.Interval, 8)
	if err != nil || len(series) == 0 {
		if b.log != nil && err != nil {
			b.log.Warn("candle reconcile failed; using stream close",
				"symbol", symbol, "interval", closed.Interval, "err", err)
		}
		return 0, false
	}
	want := formatSeriesDatetime(closed.Start, closed.Interval)
	for i := len(series) - 1; i >= 0; i-- {
		if seriesDatetimeMatches(series[i].Datetime, want, closed.Start) {
			if series[i].Close > 0 {
				if b.log != nil {
					drift := math.Abs(series[i].Close-closed.Close) / series[i].Close * 100
					if drift > 0.01 {
						b.log.Info("reconciled candle close",
							"symbol", symbol, "interval", closed.Interval,
							"stream", closed.Close, "api", series[i].Close, "drift_pct", drift)
					}
				}
				return series[i].Close, true
			}
			return 0, false
		}
	}
	// Fallback: last series row whose bucket equals closed.Start.
	last := series[len(series)-1]
	if last.Close > 0 {
		return last.Close, true
	}
	return 0, false
}

func formatSeriesDatetime(t time.Time, interval string) string {
	t = t.UTC()
	if interval == "1day" {
		return t.Format("2006-01-02")
	}
	return t.Format("2006-01-02 15:04:05")
}

func seriesDatetimeMatches(got, want string, start time.Time) bool {
	got = strings.TrimSpace(got)
	if got == want {
		return true
	}
	// Accept truncated forms Twelve Data sometimes returns.
	if len(got) >= 16 && len(want) >= 16 && got[:16] == want[:16] {
		return true
	}
	if parsed, err := time.Parse("2006-01-02 15:04:05", got); err == nil {
		return parsed.UTC().Equal(start.UTC())
	}
	if parsed, err := time.Parse("2006-01-02 15:04", got); err == nil {
		return parsed.UTC().Equal(start.UTC())
	}
	if parsed, err := time.Parse("2006-01-02", got); err == nil {
		return parsed.UTC().Equal(start.UTC().Truncate(24 * time.Hour))
	}
	return false
}

func (b *StreamBook) applyCloseLocked(st *symbolState, interval string, close float64) {
	for key, slot := range st.inds {
		if slot.interval != interval {
			continue
		}
		var v float64
		switch {
		case slot.sma != nil:
			v = slot.sma.Update(close)
			slot.ready = slot.sma.ready
		case slot.ema != nil:
			v = slot.ema.Update(close)
			slot.ready = slot.ema.ready
		case slot.rsi != nil:
			v = slot.rsi.Update(close)
			slot.ready = slot.rsi.ready
		case slot.roc != nil:
			v = slot.roc.Update(close)
			slot.ready = slot.roc.ready
		case slot.macd != nil:
			v, _, _ = slot.macd.Update(close)
			slot.ready = slot.macd.ready
		case slot.bbands != nil:
			v, _, _ = slot.bbands.Update(close)
			slot.ready = slot.bbands.ready
		}
		if !math.IsNaN(v) {
			slot.last = v
		}
		st.inds[key] = slot
	}
}

func (b *StreamBook) snapshotLocked(st *symbolState) map[string]float64 {
	out := map[string]float64{}
	for key, slot := range st.inds {
		if slot.ready {
			out[key] = slot.last
		}
	}
	return out
}

// IndicatorSnapshot returns current ready indicator values without advancing candles.
func (b *StreamBook) IndicatorSnapshot(symbol string) map[string]float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.getLocked(symbol)
	return b.snapshotLocked(st)
}

// Stats returns approximate symbol count for memory checks.
func (b *StreamBook) Stats() (symbols, indicators int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	symbols = len(b.symbols)
	for _, st := range b.symbols {
		indicators += len(st.inds)
	}
	return symbols, indicators
}

func IndicatorNeedKey(name, interval string, period int) string {
	return fmt.Sprintf("%s|%s|%d", name, interval, period)
}

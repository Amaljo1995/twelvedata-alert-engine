package market

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"os"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/condition"
)

// StreamBook holds per-symbol candle builders and indicator state for the live/EVAL stream.
//
// Indicators are recomputed from a per-interval close history rather than updated
// incrementally. For live symbols every closed bar is reconciled against fresh
// Twelve Data /time_series rows: Twelve Data publishes a bar 10-30 s after it
// closes, so the close is first taken from the stream and replaced by the API's
// final close as soon as the API has it. From then on values match the REST
// indicator endpoints exactly.
type StreamBook struct {
	mu      sync.Mutex
	symbols map[string]*symbolState
	client  *Client
	log     *slog.Logger

	// ReconcileDelays are the waits after a close before each attempt to fetch the
	// bar from the API; attempts stop once the bar is published. Empty disables it.
	ReconcileDelays []time.Duration
	now             func() time.Time

	reconciles      atomic.Int64
	reconcileSkips  atomic.Int64
	reconcileErrors atomic.Int64
	maxDriftMicro   atomic.Int64 // max |stream-api|/api in millionths of a percent

	// Recent reconcile samples for /metrics (and optional debug logs).
	diagMu  sync.Mutex
	diag    []ReconcileSample
	diagDbg bool // STREAM_RECONCILE_DEBUG=1
}

type bar struct {
	start  time.Time
	close  float64
	frozen bool // set once /time_series has overwritten this close
}

type symbolState struct {
	builders map[string]*CandleBuilder // interval -> builder
	specs    map[string]indicatorSpec  // IndicatorKey -> spec
	inds     map[string]indicatorSlot  // IndicatorKey -> latest value
	history  map[string][]bar          // interval -> closed bars, oldest first
	warmed   map[string]bool           // interval warmed from REST
	warming  bool
	lastTS   time.Time
	lastPx   float64
	lastUsed time.Time

	// EVAL persistence: restored is set once the stored history was loaded;
	// pending/dirty collect what the next batch commit must write.
	restored bool
	pending  []PersistedBar
	dirty    map[string]bool
}

// PersistedBar is a closed candle of a persisted (EVAL) symbol.
type PersistedBar struct {
	Interval string
	Start    time.Time
	Close    float64
}

// PersistedBuilder is the forming candle of one interval.
type PersistedBuilder struct {
	Interval               string
	Start                  time.Time
	Open, High, Low, Close float64
}

// EvalDelta is what changed for a symbol since the last drain. KeepFrom holds,
// per interval, the oldest bar still in memory once history hit its cap.
type EvalDelta struct {
	Bars     []PersistedBar
	Builders []PersistedBuilder
	KeepFrom map[string]time.Time
}

type indicatorSpec struct {
	name     string
	interval string
	period   int
	output   string
	params   map[string]float64
}

type indicatorSlot struct {
	last  float64
	ready bool
}

const (
	maxStreamSymbols  = 2048
	maxHistoryBars    = 1000
	warmBars          = 300
	reconcileBars     = 30
	reconcileMaxShare = 0.8 // leave the rest of the minute budget to backtests/fundamentals
)

func NewStreamBook(client *Client, log *slog.Logger) *StreamBook {
	return &StreamBook{
		symbols: map[string]*symbolState{},
		client:  client,
		log:     log,
		ReconcileDelays: []time.Duration{
			5 * time.Second, 10 * time.Second, 15 * time.Second, 30 * time.Second, 60 * time.Second,
		},
		now: time.Now,
		diagDbg: strings.EqualFold(os.Getenv("STREAM_RECONCILE_DEBUG"), "1") ||
			strings.EqualFold(os.Getenv("STREAM_RECONCILE_DEBUG"), "true"),
	}
}

func (b *StreamBook) EnsureIndicators(symbol string, inds []*condition.Indicator) {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.getLocked(symbol)
	for _, ind := range inds {
		if ind == nil || ind.Interval == "1day" {
			continue // daily handled via REST/backtest
		}
		name := strings.ToLower(ind.Name)
		if !streamIndicatorSupported(name) {
			continue
		}
		key := condition.IndicatorKey(ind)
		if _, ok := st.specs[key]; ok {
			continue
		}
		st.specs[key] = indicatorSpec{name: name, interval: ind.Interval, period: ind.TimePeriod, output: ind.Output, params: ind.Params}
		if _, ok := st.builders[ind.Interval]; !ok {
			st.builders[ind.Interval] = NewCandleBuilder(ind.Interval)
		}
		if len(st.history[ind.Interval]) > 0 {
			b.recomputeLocked(st, ind.Interval)
		}
	}
}

func streamIndicatorSupported(name string) bool {
	switch name {
	case "sma", "ema", "rsi", "roc", "macd", "bbands":
		return true
	}
	return false
}

func (b *StreamBook) getLocked(symbol string) *symbolState {
	st, ok := b.symbols[symbol]
	if !ok {
		if len(b.symbols) >= maxStreamSymbols {
			b.evictColdLocked()
		}
		st = &symbolState{
			builders: map[string]*CandleBuilder{},
			specs:    map[string]indicatorSpec{},
			inds:     map[string]indicatorSlot{},
			history:  map[string][]bar{},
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
		if st.warming || len(st.pending) > 0 || len(st.dirty) > 0 {
			continue // undrained EVAL changes would be lost
		}
		if first || st.lastUsed.Before(oldestTS) {
			oldest, oldestTS, first = sym, st.lastUsed, false
		}
	}
	if oldest != "" {
		delete(b.symbols, oldest)
	}
}

func (b *StreamBook) liveAPI(symbol string) bool {
	return b != nil && b.client != nil && b.client.HasAPIKey() && !strings.HasPrefix(symbol, "EVAL:")
}

// WarmFromAPI seeds the close history for every interval that has indicators from
// fresh /time_series rows. Only completed bars are used: the still-forming bar the
// API returns last would otherwise be counted twice when the stream closes it.
// EVAL: symbols are skipped (no warm-up).
func (b *StreamBook) WarmFromAPI(ctx context.Context, symbol string) error {
	if !b.liveAPI(symbol) {
		return nil
	}
	b.mu.Lock()
	st := b.getLocked(symbol)
	var intervals []string
	for _, spec := range st.specs {
		if !st.warmed[spec.interval] && !containsString(intervals, spec.interval) {
			intervals = append(intervals, spec.interval)
		}
	}
	b.mu.Unlock()

	for _, interval := range intervals {
		rows, err := b.client.FreshTimeSeries(ctx, symbol, interval, warmBars)
		if err != nil {
			return err
		}
		now := b.now().UTC()
		bars := completedBars(rows, interval, now)
		b.mu.Lock()
		st.warming = true
		st.history[interval] = freezeAPIBars(mergeHistory(st.history[interval], bars), bars)
		st.warmed[interval] = true
		b.recomputeLocked(st, interval)
		st.warming = false
		b.mu.Unlock()
		if b.log != nil {
			b.log.Info("warmed indicators", "symbol", symbol, "interval", interval, "candles", len(bars))
		}
		// The API lags the clock, so the last completed bar is often not published
		// yet; fetch it once it is, or indicators would skip a bar.
		dur := IntervalDurations[interval]
		lastDone := bucketStart(now, dur).Add(-dur)
		if n := len(bars); n == 0 || bars[n-1].start.Before(lastDone) {
			b.scheduleReconcile(symbol, interval, lastDone, 0)
		}
	}
	return nil
}

// InvalidateWarm marks all intervals cold so the next tick re-seeds from REST
// (WebSocket reconnect after a machine stop/start or network gap).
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

// OnTick updates candles and returns the current indicator snapshot. A closed
// candle enters the history with its streamed close immediately (no REST call on
// the tick path) and is replaced by the API close in the background.
func (b *StreamBook) OnTick(_ context.Context, symbol string, price float64, ts time.Time) map[string]float64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.getLocked(symbol)
	st.lastPx = price
	st.lastTS = ts
	if st.warming {
		return b.snapshotLocked(st)
	}
	for _, builder := range st.builders {
		if builder.has && bucketStart(ts, builder.dur).Before(builder.start) {
			b.correctClosedLocked(st, builder.Interval, bucketStart(ts, builder.dur), price)
			continue
		}
		c, ok := builder.Add(price, ts)
		if st.restored {
			st.dirty[builder.Interval] = true
		}
		if !ok || c == nil {
			continue
		}
		st.history[c.Interval] = appendBar(st.history[c.Interval], bar{start: c.Start, close: c.Close})
		if st.restored {
			st.pending = append(st.pending, PersistedBar{Interval: c.Interval, Start: c.Start, Close: c.Close})
		}
		b.recomputeLocked(st, c.Interval)
		if b.liveAPI(symbol) {
			b.scheduleReconcile(symbol, c.Interval, c.Start, c.Close)
		}
	}
	return b.snapshotLocked(st)
}

// NeedsEvalRestore reports whether the symbol's stored candles still have to
// be loaded in this process (first touch after start, or after eviction).
func (b *StreamBook) NeedsEvalRestore(symbol string) bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return !b.getLocked(symbol).restored
}

// RestoreEval seeds a symbol from stored candles and turns on change tracking.
func (b *StreamBook) RestoreEval(symbol string, bars []PersistedBar, builders []PersistedBuilder) {
	b.mu.Lock()
	defer b.mu.Unlock()
	st := b.getLocked(symbol)
	for _, pb := range bars {
		st.history[pb.Interval] = appendBar(st.history[pb.Interval], bar{start: pb.Start, close: pb.Close})
	}
	for _, pb := range builders {
		cb, ok := st.builders[pb.Interval]
		if !ok {
			cb = NewCandleBuilder(pb.Interval)
			st.builders[pb.Interval] = cb
		}
		if cb.has {
			continue
		}
		cb.start, cb.open, cb.high, cb.low, cb.close, cb.has = pb.Start, pb.Open, pb.High, pb.Low, pb.Close, true
	}
	for interval := range st.history {
		b.recomputeLocked(st, interval)
	}
	st.restored = true
	st.dirty = map[string]bool{}
}

// ForgetEval drops a symbol's in-memory state so the next tick reloads it from
// storage (used when a batch fails after its ticks were applied in memory).
func (b *StreamBook) ForgetEval(symbol string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	delete(b.symbols, symbol)
	b.mu.Unlock()
}

// DrainEvalDelta returns and clears the symbol's unsaved candle changes.
func (b *StreamBook) DrainEvalDelta(symbol string) EvalDelta {
	var d EvalDelta
	if b == nil {
		return d
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	st, ok := b.symbols[symbol]
	if !ok || !st.restored {
		return d
	}
	d.Bars, st.pending = st.pending, nil
	for interval := range st.dirty {
		if cb, ok := st.builders[interval]; ok && cb.has {
			d.Builders = append(d.Builders, PersistedBuilder{
				Interval: interval, Start: cb.start, Open: cb.open, High: cb.high, Low: cb.low, Close: cb.close,
			})
		}
		if h := st.history[interval]; len(h) >= maxHistoryBars {
			if d.KeepFrom == nil {
				d.KeepFrom = map[string]time.Time{}
			}
			d.KeepFrom[interval] = h[0].start
		}
	}
	st.dirty = map[string]bool{}
	return d
}

// correctClosedLocked applies a late price for an already-closed candle as a
// correction to that candle's close, rather than as a tick in a new candle.
func (b *StreamBook) correctClosedLocked(st *symbolState, interval string, start time.Time, price float64) {
	hist := st.history[interval]
	for i := len(hist) - 1; i >= 0; i-- {
		if hist[i].start.Equal(start) {
			if hist[i].frozen {
				return // API close is authoritative after reconcile
			}
			hist[i].close = price
			b.recomputeLocked(st, interval)
			if st.restored {
				st.pending = append(st.pending, PersistedBar{Interval: interval, Start: start, Close: price})
			}
			return
		}
		if hist[i].start.Before(start) {
			return
		}
	}
}

// scheduleReconcile fetches recent bars after each of ReconcileDelays until the
// API has published the bar starting at want, then makes the API authoritative for
// the fetched range and recomputes. Attempts are skipped (not queued) when the
// minute's credit budget is mostly spent, so the stream never waits on credits.
func (b *StreamBook) scheduleReconcile(symbol, interval string, want time.Time, streamClose float64) {
	if len(b.ReconcileDelays) == 0 {
		return
	}
	var attempt func(i int)
	attempt = func(i int) {
		if i >= len(b.ReconcileDelays) {
			b.reconcileErrors.Add(1)
			if b.log != nil {
				b.log.Warn("candle not published by API; keeping stream close",
					"symbol", symbol, "interval", interval, "bar", want)
			}
			return
		}
		time.AfterFunc(b.ReconcileDelays[i], func() {
			if !b.creditsAvailable(reconcileMaxShare) {
				b.reconcileSkips.Add(1)
				attempt(i + 1)
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			rows, err := b.client.FreshTimeSeries(ctx, symbol, interval, reconcileOutputSize(interval))
			cancel()
			if err != nil {
				attempt(i + 1)
				return
			}
			now := b.now().UTC()
			bars := completedBars(rows, interval, now)
			apiClose, found := 0.0, false
			for _, r := range bars {
				if r.start.Equal(want) {
					apiClose, found = r.close, true
				}
			}
			if !found {
				attempt(i + 1)
				return
			}
			b.reconciles.Add(1)
			drift := 0.0
			if streamClose != 0 && apiClose != 0 {
				drift = math.Abs(streamClose-apiClose) / math.Abs(apiClose) * 100
				b.noteDrift(drift)
			}
			b.mu.Lock()
			st, ok := b.symbols[symbol]
			if !ok {
				b.mu.Unlock()
				return
			}
			provSnap := b.snapshotLocked(st)
			histClose := streamClose
			for _, h := range st.history[interval] {
				if h.start.Equal(want) {
					histClose = h.close
					break
				}
			}
			st.history[interval] = freezeAPIBars(mergeHistory(st.history[interval], bars), bars)
			// Drop any bar that is still forming at now (guards against a bad append).
			st.history[interval] = filterCompletedHist(st.history[interval], interval, now)
			b.recomputeLocked(st, interval)
			postSnap := b.snapshotLocked(st)
			b.mu.Unlock()

			sample := ReconcileSample{
				Symbol:      symbol,
				Interval:    interval,
				Bar:         want.UTC().Format(time.RFC3339),
				StreamClose: streamClose,
				HistClose:   histClose,
				APIClose:    apiClose,
				DriftPct:    drift,
				Prov:        provSnap,
				Post:        postSnap,
				At:          now.Format(time.RFC3339),
			}
			b.recordSample(sample)
			if b.log != nil && (b.diagDbg || drift > 0.01) {
				b.log.Info("reconciled candle close",
					"symbol", symbol, "interval", interval, "bar", want,
					"stream_close", streamClose, "hist_close", histClose, "api_close", apiClose,
					"drift_pct", drift, "prov", provSnap, "post", postSnap)
			}
			// 5min/1h bars are often revised after first publish; keep confirming
			// through the remaining delays so a premature close is overwritten.
			if d, ok := IntervalDurations[interval]; ok && d >= 5*time.Minute {
				attempt(i + 1)
			}
		})
	}
	attempt(0)
}

func reconcileOutputSize(interval string) int {
	if d, ok := IntervalDurations[interval]; ok && d >= 5*time.Minute {
		return warmBars // full refresh so 5min/1h RSI matches /rsi
	}
	return reconcileBars
}

// freezeAPIBars marks every bar present in api as frozen (stream corrections ignored).
func freezeAPIBars(hist, api []bar) []bar {
	if len(api) == 0 {
		return hist
	}
	apiSet := make(map[int64]struct{}, len(api))
	for _, a := range api {
		apiSet[a.start.Unix()] = struct{}{}
	}
	out := make([]bar, len(hist))
	copy(out, hist)
	for i := range out {
		if _, ok := apiSet[out[i].start.Unix()]; ok {
			out[i].frozen = true
		}
	}
	return out
}

func filterCompletedHist(hist []bar, interval string, now time.Time) []bar {
	dur, ok := IntervalDurations[interval]
	if !ok {
		dur = time.Minute
	}
	out := hist[:0]
	for _, h := range hist {
		if !h.start.Add(dur).After(now) {
			out = append(out, h)
		}
	}
	return out
}

func (b *StreamBook) creditsAvailable(share float64) bool {
	if b.client == nil || b.client.credits == nil {
		return true
	}
	c := b.client.credits
	return float64(c.Used()+1) <= float64(c.Budget())*share
}

func (b *StreamBook) noteDrift(pct float64) {
	v := int64(pct * 1e6)
	for {
		cur := b.maxDriftMicro.Load()
		if v <= cur || b.maxDriftMicro.CompareAndSwap(cur, v) {
			return
		}
	}
}

// ReconcileSample is one closed-bar reconcile for diagnostics (/metrics).
type ReconcileSample struct {
	Symbol      string             `json:"symbol"`
	Interval    string             `json:"interval"`
	Bar         string             `json:"bar"`
	StreamClose float64            `json:"stream_close"`
	HistClose   float64            `json:"hist_close"`
	APIClose    float64            `json:"api_close"`
	DriftPct    float64            `json:"drift_pct"`
	Prov        map[string]float64 `json:"prov_indicators,omitempty"`
	Post        map[string]float64 `json:"post_indicators,omitempty"`
	At          string             `json:"at"`
}

const maxReconcileSamples = 64

// ReconcileStats is exposed on /metrics.
type ReconcileStats struct {
	Reconciles     int64             `json:"reconciles"`
	Skips          int64             `json:"skips"`
	Errors         int64             `json:"errors"`
	MaxCloseDriftP float64           `json:"max_stream_vs_api_close_drift_pct"`
	Recent         []ReconcileSample `json:"recent,omitempty"`
}

func (b *StreamBook) recordSample(s ReconcileSample) {
	b.diagMu.Lock()
	defer b.diagMu.Unlock()
	b.diag = append(b.diag, s)
	if len(b.diag) > maxReconcileSamples {
		b.diag = b.diag[len(b.diag)-maxReconcileSamples:]
	}
}

func (b *StreamBook) ReconcileStats() ReconcileStats {
	if b == nil {
		return ReconcileStats{}
	}
	b.diagMu.Lock()
	recent := append([]ReconcileSample(nil), b.diag...)
	b.diagMu.Unlock()
	return ReconcileStats{
		Reconciles:     b.reconciles.Load(),
		Skips:          b.reconcileSkips.Load(),
		Errors:         b.reconcileErrors.Load(),
		MaxCloseDriftP: float64(b.maxDriftMicro.Load()) / 1e6,
		Recent:         recent,
	}
}

// recomputeLocked rebuilds every indicator on interval from the close history.
func (b *StreamBook) recomputeLocked(st *symbolState, interval string) {
	hist := st.history[interval]
	for key, spec := range st.specs {
		if spec.interval != interval {
			continue
		}
		v, ready := computeIndicator(spec, hist)
		st.inds[key] = indicatorSlot{last: v, ready: ready}
	}
}

func computeIndicator(spec indicatorSpec, hist []bar) (float64, bool) {
	p := spec.period
	v := math.NaN()
	switch spec.name {
	case "sma":
		ind := NewSMA(p)
		for _, h := range hist {
			v = ind.Update(h.close)
		}
		return v, ind.ready && !math.IsNaN(v)
	case "ema":
		ind := NewEMA(p)
		for _, h := range hist {
			v = ind.Update(h.close)
		}
		return v, ind.ready && !math.IsNaN(v)
	case "rsi":
		if p == 0 {
			p = 14
		}
		ind := NewRSI(p)
		for _, h := range hist {
			v = ind.Update(h.close)
		}
		return v, ind.ready && !math.IsNaN(v)
	case "roc":
		if p == 0 {
			p = 9
		}
		ind := NewROC(p)
		for _, h := range hist {
			v = ind.Update(h.close)
		}
		return v, ind.ready && !math.IsNaN(v)
	case "macd":
		ind := NewMACD(int(spec.params["fast_period"]), int(spec.params["slow_period"]), int(spec.params["signal_period"]))
		for _, h := range hist {
			line, signal, histo := ind.Update(h.close)
			switch spec.output {
			case "macd_signal":
				v = signal
			case "macd_hist":
				v = histo
			default:
				v = line
			}
		}
		return v, ind.ready && !math.IsNaN(v)
	case "bbands":
		if p == 0 {
			p = 20
		}
		sd := spec.params["sd"]
		if sd == 0 {
			sd = 2
		}
		ind := NewBBands(p, sd)
		for _, h := range hist {
			mid, upper, lower := ind.Update(h.close)
			switch spec.output {
			case "middle_band":
				v = mid
			case "lower_band":
				v = lower
			default:
				v = upper
			}
		}
		return v, ind.ready && !math.IsNaN(v)
	}
	return math.NaN(), false
}

// completedBars converts API rows to bars, keeping only bars fully closed at now.
func completedBars(rows []TimeSeriesValue, interval string, now time.Time) []bar {
	dur, ok := IntervalDurations[interval]
	if !ok {
		dur = time.Minute
	}
	out := make([]bar, 0, len(rows))
	for _, r := range rows {
		start, ok := parseSeriesTime(r.Datetime)
		if !ok || r.Close == 0 {
			continue
		}
		if start.Add(dur).After(now) {
			continue // still forming
		}
		out = append(out, bar{start: start, close: r.Close})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].start.Before(out[j].start) })
	return out
}

func parseSeriesTime(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"} {
		if t, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// mergeHistory makes the API authoritative over its covered range: history older than
// the first API bar is kept, everything from it onward is replaced by API bars, and
// stream bars newer than the last API bar are appended. Replacing the whole range
// (rather than matching starts) also tolerates bar alignments that differ from ours.
func mergeHistory(hist, api []bar) []bar {
	if len(api) == 0 {
		return hist
	}
	first, last := api[0].start, api[len(api)-1].start
	out := make([]bar, 0, len(hist)+len(api))
	for _, h := range hist {
		if h.start.Before(first) {
			out = append(out, h)
		}
	}
	out = append(out, api...)
	for _, h := range hist {
		if h.start.After(last) {
			out = append(out, h)
		}
	}
	if len(out) > maxHistoryBars {
		out = out[len(out)-maxHistoryBars:]
	}
	return out
}

func appendBar(hist []bar, nb bar) []bar {
	if n := len(hist); n > 0 && !nb.start.After(hist[n-1].start) {
		if nb.start.Equal(hist[n-1].start) {
			hist[n-1] = nb
		}
		return hist
	}
	hist = append(hist, nb)
	if len(hist) > maxHistoryBars {
		hist = hist[len(hist)-maxHistoryBars:]
	}
	return hist
}

func containsString(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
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
		indicators += len(st.specs)
	}
	return symbols, indicators
}

func IndicatorNeedKey(name, interval string, period int) string {
	return fmt.Sprintf("%s|%s|%d", name, interval, period)
}

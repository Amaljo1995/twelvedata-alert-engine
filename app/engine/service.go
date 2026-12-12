package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/alert"
	"github.com/amal-jose/hackathon-alert-engine/app/condition"
	"github.com/amal-jose/hackathon-alert-engine/app/market"
	"github.com/amal-jose/hackathon-alert-engine/internal/apperr"
	"github.com/amal-jose/hackathon-alert-engine/internal/store"
)

type Tick struct {
	Symbol     string
	Price      float64
	Timestamp  time.Time
	ReceivedAt time.Time // wall clock when the tick entered the engine (latency start)
	// CandleTime is the minute the price belongs to (WebSocket timestamp); it
	// picks the candle. Zero means Timestamp.
	CandleTime time.Time
}

// Rule is the engine's view of a persisted rule.
type Rule struct {
	RuleID    string
	UserID    string
	Name      string
	Symbols   []string
	Condition json.RawMessage
}

type RuleSource interface {
	ListBySymbol(ctx context.Context, symbol string) ([]Rule, error)
	Get(ctx context.Context, userID, ruleID string) (Rule, error)
}

type Service struct {
	rules     RuleSource
	alerts    *alert.Repository
	fireState *alert.FireStateRepo
	evalTicks *alert.EvalTickRepo
	// evalCandles persists EVAL: candle history; nil without a database.
	evalCandles *alert.EvalCandleRepo
	market      *market.Client
	book        *market.StreamBook
	latency     *LatencyTracker
	log         *slog.Logger

	subCh chan struct{}

	evalLocks sync.Map // EVAL symbol -> *sync.Mutex
	now       func() time.Time
}

func NewService(
	rules RuleSource,
	alerts *alert.Repository,
	fireState *alert.FireStateRepo,
	evalTicks *alert.EvalTickRepo,
	marketClient *market.Client,
	log *slog.Logger,
) *Service {
	var evalCandles *alert.EvalCandleRepo
	if alerts != nil && alerts.DB() != nil {
		evalCandles = alert.NewEvalCandleRepo(alerts.DB())
	}
	return &Service{
		evalCandles: evalCandles,
		rules:       rules,
		alerts:      alerts,
		fireState:   fireState,
		evalTicks:   evalTicks,
		market:      marketClient,
		book:        market.NewStreamBook(marketClient, log),
		latency:     NewLatencyTracker(),
		log:         log,
		subCh:       make(chan struct{}, 1),
	}
}

func (s *Service) SymbolChanges() <-chan struct{} { return s.subCh }

func (s *Service) NotifySymbolsChanged() {
	select {
	case s.subCh <- struct{}{}:
	default:
	}
}

// InvalidateIndicatorWarm forces REST re-warm of stream indicators (e.g. after WS reconnect).
func (s *Service) InvalidateIndicatorWarm() {
	if s != nil && s.book != nil {
		s.book.InvalidateWarm()
	}
}

// Book exposes the stream indicator book for metrics/tests.
func (s *Service) Book() *market.StreamBook { return s.book }

// MarketClient exposes the Twelve Data client for metrics.
func (s *Service) MarketClient() *market.Client { return s.market }

func (s *Service) ProcessTick(ctx context.Context, tick Tick) error {
	if tick.ReceivedAt.IsZero() {
		tick.ReceivedAt = time.Now().UTC()
	}
	rules, err := s.rules.ListBySymbol(ctx, tick.Symbol)
	if err != nil {
		return err
	}
	parsed := make([]*condition.Node, len(rules))
	if s.book != nil && len(rules) > 0 {
		var inds []*condition.Indicator
		for i, r := range rules {
			node, err := condition.ParseCondition(r.Condition)
			if err != nil {
				continue
			}
			parsed[i] = node
			node.WalkIndicators(func(ind *condition.Indicator) {
				inds = append(inds, ind)
			})
		}
		if err := s.restoreEvalCandles(ctx, tick.Symbol); err != nil {
			return err
		}
		if len(inds) > 0 {
			s.book.EnsureIndicators(tick.Symbol, inds)
			if err := s.book.WarmFromAPI(ctx, tick.Symbol); err != nil {
				s.log.Warn("indicator warm-up failed", "symbol", tick.Symbol, "err", err)
			}
		}
		// Advance candles once per tick; closed candles are reconciled to REST closes.
		candleTS := tick.CandleTime
		if candleTS.IsZero() {
			candleTS = tick.Timestamp
		}
		_ = s.book.OnTick(ctx, tick.Symbol, tick.Price, candleTS)
	} else {
		for i, r := range rules {
			node, err := condition.ParseCondition(r.Condition)
			if err != nil {
				continue
			}
			parsed[i] = node
		}
	}
	for i, r := range rules {
		if parsed[i] == nil {
			continue
		}
		if err := s.evalRuleOnTick(ctx, r, parsed[i], tick); err != nil {
			s.log.Error("rule eval failed", "rule_id", r.RuleID, "err", err)
		}
	}
	return nil
}

// restoreEvalCandles loads an EVAL symbol's stored candles the first time the
// process sees it, so its indicators carry on after a restart instead of
// warming up again (EVAL symbols have no API history).
func (s *Service) restoreEvalCandles(ctx context.Context, symbol string) error {
	if s.evalCandles == nil || !strings.HasPrefix(symbol, "EVAL:") || !s.book.NeedsEvalRestore(symbol) {
		return nil
	}
	bars, builders, err := s.evalCandles.Load(ctx, symbol)
	if err != nil {
		return fmt.Errorf("load eval candles: %w", err)
	}
	pbars := make([]market.PersistedBar, len(bars))
	for i, b := range bars {
		pbars[i] = market.PersistedBar{Interval: b.Interval, Start: b.Start, Close: b.Close}
	}
	pbuilders := make([]market.PersistedBuilder, len(builders))
	for i, b := range builders {
		pbuilders[i] = market.PersistedBuilder{
			Interval: b.Interval, Start: b.Start, Open: b.Open, High: b.High, Low: b.Low, Close: b.Close,
		}
	}
	s.book.RestoreEval(symbol, pbars, pbuilders)
	return nil
}

func (s *Service) evalRuleOnTick(ctx context.Context, r Rule, node *condition.Node, tick Tick) error {
	if node == nil {
		var err error
		node, err = condition.ParseCondition(r.Condition)
		if err != nil {
			return err
		}
	}
	indVals := map[string]float64{}
	if s.book != nil {
		// Snapshot without advancing candles again.
		indVals = s.book.IndicatorSnapshot(tick.Symbol)
	}
	fields := map[string]float64{}
	hasField := map[string]bool{}
	node.WalkFields(func(path string) {
		if s.market == nil {
			return
		}
		v, ok, err := s.market.FundamentalField(ctx, tick.Symbol, path)
		if err != nil {
			s.log.Warn("fundamentals fetch failed", "symbol", tick.Symbol, "field", path, "err", err)
		}
		fields[path] = v
		hasField[path] = ok
	})
	snap := condition.Snapshot{
		Symbol:     tick.Symbol,
		Price:      tick.Price,
		Indicators: indVals,
		Fields:     fields,
		HasField:   hasField,
	}
	st, err := s.loadState(ctx, r.RuleID, tick.Symbol)
	if err != nil {
		return err
	}
	res, err := condition.Evaluate(node, snap, st)
	if err != nil {
		return err
	}
	return s.commitFire(ctx, r, tick, res, st)
}

func (s *Service) loadState(ctx context.Context, ruleID, symbol string) (*condition.State, error) {
	var fs alert.FireState
	if buf := writeBufFrom(ctx); buf != nil {
		if cached, ok := buf.getState(ruleID, symbol); ok {
			fs = cached
		} else {
			var err error
			fs, err = s.fireState.Get(ctx, ruleID, symbol)
			if err != nil {
				return nil, err
			}
			// Seed buffer so later ticks in the batch skip SQLite reads.
			buf.putState(ruleID, symbol, fs)
		}
	} else {
		var err error
		fs, err = s.fireState.Get(ctx, ruleID, symbol)
		if err != nil {
			return nil, err
		}
	}
	st := condition.NewState()
	st.Fired = fs.Fired
	if fs.PrevJSON != "" && fs.PrevJSON != "{}" {
		var raw struct {
			PrevLeft  map[string]float64 `json:"prev_left"`
			PrevRight map[string]float64 `json:"prev_right"`
			HasPrev   map[string]bool    `json:"has_prev"`
		}
		if err := json.Unmarshal([]byte(fs.PrevJSON), &raw); err == nil {
			if raw.PrevLeft != nil {
				st.PrevLeft = raw.PrevLeft
			}
			if raw.PrevRight != nil {
				st.PrevRight = raw.PrevRight
			}
			if raw.HasPrev != nil {
				st.HasPrev = raw.HasPrev
			}
		}
	}
	return st, nil
}

func (s *Service) saveState(ctx context.Context, ruleID, symbol string, st *condition.State) error {
	b, _ := json.Marshal(map[string]any{
		"prev_left":  st.PrevLeft,
		"prev_right": st.PrevRight,
		"has_prev":   st.HasPrev,
	})
	fs := alert.FireState{Fired: st.Fired, PrevJSON: string(b)}
	if buf := writeBufFrom(ctx); buf != nil {
		buf.putState(ruleID, symbol, fs)
		return nil
	}
	return s.fireState.Put(ctx, ruleID, symbol, fs)
}

func (s *Service) commitFire(ctx context.Context, r Rule, tick Tick, res condition.EvalResult, st *condition.State) error {
	shouldFire := res.True && !st.Fired
	if !res.True {
		st.Fired = false
	}
	if shouldFire {
		st.Fired = true
		detected := time.Now().UTC()
		triggeredAt := tick.Timestamp
		id := fmt.Sprintf("%s-%s-%d", r.RuleID, tick.Symbol, triggeredAt.UTC().UnixNano())
		a := alert.Alert{
			AlertID:     id,
			RuleID:      r.RuleID,
			UserID:      r.UserID,
			Symbol:      tick.Symbol,
			TriggeredAt: formatTS(triggeredAt),
			DetectedAt:  formatTS(detected),
			Values:      res.Values,
		}
		if a.Values == nil {
			a.Values = map[string]any{}
		}
		if buf := writeBufFrom(ctx); buf != nil {
			buf.addAlert(a)
		} else if err := s.alerts.Save(ctx, a); err != nil {
			return err
		}
		// Detection latency starts at receive time, never the EVAL/market tick timestamp.
		start := tick.ReceivedAt
		if start.IsZero() {
			start = detected
		}
		if d := detected.Sub(start.UTC()); d >= 0 {
			s.latency.Observe(d)
		}
		s.log.Info("alert fired", "rule_id", r.RuleID, "symbol", tick.Symbol, "triggered_at", a.TriggeredAt)
	}
	return s.saveState(ctx, r.RuleID, tick.Symbol, st)
}

func formatTS(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

func (s *Service) Backtest(ctx context.Context, r Rule, days int) ([]alert.BacktestAlert, error) {
	node, err := condition.ParseCondition(r.Condition)
	if err != nil {
		return nil, err
	}
	var out []alert.BacktestAlert
	for _, symbol := range r.Symbols {
		alerts, err := s.backtestSymbol(ctx, r, node, symbol, days)
		if err != nil {
			return nil, err
		}
		out = append(out, alerts...)
	}
	if out == nil {
		out = []alert.BacktestAlert{}
	}
	return out, nil
}

func (s *Service) backtestSymbol(ctx context.Context, r Rule, node *condition.Node, symbol string, days int) ([]alert.BacktestAlert, error) {
	series, err := s.market.DailySeries(ctx, symbol, days+40)
	if err != nil {
		return nil, err
	}
	series = closedDailyBars(series, s.clock())
	if len(series) == 0 {
		return nil, nil
	}

	type indReq struct {
		ind *condition.Indicator
		key string
	}
	var reqs []indReq
	seen := map[string]bool{}
	node.WalkIndicators(func(ind *condition.Indicator) {
		if ind.Interval != "1day" {
			return
		}
		key := condition.IndicatorKey(ind)
		if seen[key] {
			return
		}
		seen[key] = true
		reqs = append(reqs, indReq{ind: ind, key: key})
	})
	indSeries := map[string]map[string]float64{}
	for _, req := range reqs {
		vals, err := s.market.IndicatorSeriesFor(ctx, symbol, req.ind, days+40)
		if err != nil {
			return nil, err
		}
		m := map[string]float64{}
		for _, v := range vals {
			m[normalizeDate(v.Datetime)] = v.Close
		}
		indSeries[req.key] = m
	}

	fields := map[string]float64{}
	hasField := map[string]bool{}
	node.WalkFields(func(path string) {
		v, ok, err := s.market.FundamentalField(ctx, symbol, path)
		if err != nil {
			s.log.Warn("fundamentals fetch failed", "symbol", symbol, "field", path, "err", err)
		}
		fields[path] = v
		hasField[path] = ok
	})

	if len(series) < 2 {
		return nil, nil
	}
	startIdx := len(series) - days
	if startIdx < 1 {
		startIdx = 1
	}
	if startIdx > len(series)-1 {
		return nil, nil
	}

	st := condition.NewState()
	var out []alert.BacktestAlert

	warm := series[startIdx-1]
	warmSnap := condition.Snapshot{
		Symbol: symbol, Price: warm.Close,
		Indicators: map[string]float64{}, Fields: fields, HasField: hasField,
	}
	for key, byDate := range indSeries {
		if v, ok := byDate[normalizeDate(warm.Datetime)]; ok {
			warmSnap.Indicators[key] = v
		}
	}
	// Seed cross prev AND Fired from the bar before the window so level ops
	// already true on warm day don't emit a spurious alert on day 0.
	warmRes, _ := condition.Evaluate(node, warmSnap, st)
	if warmRes.True {
		st.Fired = true
	}

	for i := startIdx; i < len(series); i++ {
		row := series[i]
		date := normalizeDate(row.Datetime)
		snap := condition.Snapshot{
			Symbol: symbol, Price: row.Close,
			Indicators: map[string]float64{}, Fields: fields, HasField: hasField,
		}
		for key, byDate := range indSeries {
			if v, ok := byDate[date]; ok {
				snap.Indicators[key] = v
			}
		}
		res, err := condition.Evaluate(node, snap, st)
		if err != nil {
			return nil, err
		}
		shouldFire := res.True && !st.Fired
		if !res.True {
			st.Fired = false
		}
		if shouldFire {
			st.Fired = true
			out = append(out, alert.BacktestAlert{
				Symbol:      symbol,
				TriggeredAt: date,
				Values:      res.Values,
			})
		}
	}
	return out, nil
}

func (s *Service) clock() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

// closedDailyBars drops today's (UTC) still-open daily candle and anything
// later: only closed candles count in a backtest.
func closedDailyBars(series []market.TimeSeriesValue, now time.Time) []market.TimeSeriesValue {
	today := now.UTC().Format("2006-01-02")
	end := len(series)
	for end > 0 && normalizeDate(series[end-1].Datetime) >= today {
		end--
	}
	return series[:end]
}

func normalizeDate(s string) string {
	if len(s) >= 10 {
		return s[:10]
	}
	return s
}

// MaxEvalSymbolLen bounds EVAL symbols, which each get a persisted eval_ticks row.
const MaxEvalSymbolLen = 64

func (s *Service) ValidateEvalTicks(ctx context.Context, ticks []Tick) error {
	if err := validateEvalTickShape(ticks); err != nil {
		return err
	}
	return s.validateEvalTickOrder(ctx, ticks)
}

func validateEvalTickShape(ticks []Tick) error {
	last := map[string]time.Time{}
	for i, t := range ticks {
		if !strings.HasPrefix(t.Symbol, "EVAL:") {
			return apperr.Invalid("ticks[%d].symbol: %q must start with EVAL:", i, t.Symbol)
		}
		if len(t.Symbol) > MaxEvalSymbolLen {
			return apperr.Invalid("ticks[%d].symbol: must be at most %d characters", i, MaxEvalSymbolLen)
		}
		if t.Price <= 0 {
			return apperr.Invalid("ticks[%d].price: must be a positive number", i)
		}
		if prev, ok := last[t.Symbol]; ok && t.Timestamp.Before(prev) {
			return apperr.Invalid("ticks[%d].timestamp: %s is before the previous tick",
				i, formatTS(t.Timestamp))
		}
		last[t.Symbol] = t.Timestamp
	}
	return nil
}

func (s *Service) validateEvalTickOrder(ctx context.Context, ticks []Tick) error {
	checked := map[string]bool{}
	for i, t := range ticks {
		if checked[t.Symbol] {
			continue
		}
		checked[t.Symbol] = true
		if stored, _, ok, err := s.evalTicks.Last(ctx, t.Symbol); err != nil {
			return err
		} else if ok && t.Timestamp.Before(stored) {
			return apperr.Invalid("ticks[%d].timestamp: %s is before the previous tick",
				i, formatTS(t.Timestamp))
		}
	}
	return nil
}

// lockEvalSymbols serialises concurrent batches that share a symbol, so the
// order check, fire-state read and commit are atomic per symbol. Locks are
// taken in sorted order to avoid deadlock between overlapping batches.
func (s *Service) lockEvalSymbols(ticks []Tick) func() {
	seen := map[string]bool{}
	syms := make([]string, 0, 4)
	for _, t := range ticks {
		if !seen[t.Symbol] {
			seen[t.Symbol] = true
			syms = append(syms, t.Symbol)
		}
	}
	sort.Strings(syms)
	locks := make([]*sync.Mutex, 0, len(syms))
	for _, sym := range syms {
		v, _ := s.evalLocks.LoadOrStore(sym, &sync.Mutex{})
		mu := v.(*sync.Mutex)
		mu.Lock()
		locks = append(locks, mu)
	}
	return func() {
		for i := len(locks) - 1; i >= 0; i-- {
			locks[i].Unlock()
		}
	}
}

func (s *Service) ApplyEvalTicks(ctx context.Context, ticks []Tick) (n int, err error) {
	if err := validateEvalTickShape(ticks); err != nil {
		return 0, err
	}
	unlock := s.lockEvalSymbols(ticks)
	defer unlock()
	if err := s.validateEvalTickOrder(ctx, ticks); err != nil {
		return 0, err
	}
	defer func() {
		if err != nil && s.book != nil {
			for _, t := range ticks {
				s.book.ForgetEval(t.Symbol)
			}
		}
	}()
	received := time.Now().UTC()
	for i := range ticks {
		if ticks[i].ReceivedAt.IsZero() {
			ticks[i].ReceivedAt = received
		}
	}
	// Evaluate in-memory, then flush all SQLite writes in one short transaction.
	buf := newWriteBuf()
	ctx = withWriteBuf(ctx, buf)
	for _, t := range ticks {
		if err := s.ProcessTick(ctx, t); err != nil {
			return 0, err
		}
		buf.addEval(t.Symbol, t.Timestamp, t.Price)
	}
	if s.evalCandles != nil && s.book != nil {
		for sym := range buf.evals {
			buf.addCandles(sym, s.book.DrainEvalDelta(sym))
		}
	}
	if err := s.flushWriteBuf(ctx, buf); err != nil {
		return 0, err
	}
	return len(ticks), nil
}

func (s *Service) flushWriteBuf(ctx context.Context, buf *writeBuf) error {
	if buf == nil || s.alerts == nil || s.alerts.DB() == nil {
		return nil
	}
	var last error
	for attempt := 0; attempt < 32; attempt++ {
		last = s.flushWriteBufOnce(ctx, buf)
		if last == nil {
			return nil
		}
		if !isSQLiteBusy(last) {
			return last
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Duration(attempt+1) * time.Millisecond):
		}
	}
	return last
}

func (s *Service) flushWriteBufOnce(ctx context.Context, buf *writeBuf) error {
	tx, err := s.alerts.DB().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	txCtx := store.WithTx(ctx, tx)

	for _, a := range buf.alerts {
		if err := s.alerts.Save(txCtx, a); err != nil {
			return err
		}
	}
	for _, k := range buf.stateOrd {
		ruleID, symbol := splitStateKey(k)
		if err := s.fireState.Put(txCtx, ruleID, symbol, buf.states[k]); err != nil {
			return err
		}
	}
	for _, e := range buf.evals {
		if err := s.evalTicks.Put(txCtx, e.symbol, e.ts, e.price); err != nil {
			return err
		}
	}
	if err := s.saveEvalCandles(txCtx, buf); err != nil {
		return err
	}
	return tx.Commit()
}

func isSQLiteBusy(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "SQLITE_BUSY") || strings.Contains(msg, "database is locked")
}

func (s *Service) saveEvalCandles(ctx context.Context, buf *writeBuf) error {
	for sym, d := range buf.candles {
		for _, b := range d.Bars {
			if err := s.evalCandles.SaveBar(ctx, sym, alert.StoredBar{Interval: b.Interval, Start: b.Start, Close: b.Close}); err != nil {
				return err
			}
		}
		for interval, from := range d.KeepFrom {
			if err := s.evalCandles.PruneBefore(ctx, sym, interval, from); err != nil {
				return err
			}
		}
		for _, b := range d.Builders {
			sb := alert.StoredBuilder{Interval: b.Interval, Start: b.Start, Open: b.Open, High: b.High, Low: b.Low, Close: b.Close}
			if err := s.evalCandles.PutBuilder(ctx, sym, sb); err != nil {
				return err
			}
		}
	}
	return nil
}

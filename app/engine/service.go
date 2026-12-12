package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/alert"
	"github.com/amal-jose/hackathon-alert-engine/app/condition"
	"github.com/amal-jose/hackathon-alert-engine/app/market"
)

type Tick struct {
	Symbol    string
	Price     float64
	Timestamp time.Time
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
	market    *market.Client
	book      *market.StreamBook
	latency   *LatencyTracker
	log       *slog.Logger

	subCh chan struct{}
}

func NewService(
	rules RuleSource,
	alerts *alert.Repository,
	fireState *alert.FireStateRepo,
	evalTicks *alert.EvalTickRepo,
	marketClient *market.Client,
	log *slog.Logger,
) *Service {
	return &Service{
		rules:     rules,
		alerts:    alerts,
		fireState: fireState,
		evalTicks: evalTicks,
		market:    marketClient,
		book:      market.NewStreamBook(marketClient, log),
		latency:   NewLatencyTracker(),
		log:       log,
		subCh:     make(chan struct{}, 1),
	}
}

func (s *Service) SymbolChanges() <-chan struct{} { return s.subCh }

func (s *Service) NotifySymbolsChanged() {
	select {
	case s.subCh <- struct{}{}:
	default:
	}
}

func (s *Service) ProcessTick(ctx context.Context, tick Tick) error {
	rules, err := s.rules.ListBySymbol(ctx, tick.Symbol)
	if err != nil {
		return err
	}
	if s.book != nil && len(rules) > 0 {
		var inds []*condition.Indicator
		for _, r := range rules {
			node, err := condition.ParseCondition(r.Condition)
			if err != nil {
				continue
			}
			node.WalkIndicators(func(ind *condition.Indicator) {
				inds = append(inds, ind)
			})
		}
		if len(inds) > 0 {
			s.book.EnsureIndicators(tick.Symbol, inds)
			if err := s.book.WarmFromAPI(ctx, tick.Symbol); err != nil {
				s.log.Warn("indicator warm-up failed", "symbol", tick.Symbol, "err", err)
			}
		}
		// Advance candles once per tick (even with price-only rules, keep builders warm if any).
		_ = s.book.OnTick(tick.Symbol, tick.Price, tick.Timestamp)
	}
	for _, r := range rules {
		if err := s.evalRuleOnTick(ctx, r, tick); err != nil {
			s.log.Error("rule eval failed", "rule_id", r.RuleID, "err", err)
		}
	}
	return nil
}

func (s *Service) evalRuleOnTick(ctx context.Context, r Rule, tick Tick) error {
	node, err := condition.ParseCondition(r.Condition)
	if err != nil {
		return err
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
	return s.commitFire(ctx, r, tick.Symbol, tick.Timestamp, res, st)
}

func (s *Service) loadState(ctx context.Context, ruleID, symbol string) (*condition.State, error) {
	fs, err := s.fireState.Get(ctx, ruleID, symbol)
	if err != nil {
		return nil, err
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
	return s.fireState.Put(ctx, ruleID, symbol, alert.FireState{
		Fired:    st.Fired,
		PrevJSON: string(b),
	})
}

func (s *Service) commitFire(ctx context.Context, r Rule, symbol string, triggeredAt time.Time, res condition.EvalResult, st *condition.State) error {
	shouldFire := res.True && !st.Fired
	if !res.True {
		st.Fired = false
	}
	if shouldFire {
		st.Fired = true
		detected := time.Now().UTC()
		id := fmt.Sprintf("%s-%s-%d", r.RuleID, symbol, triggeredAt.UTC().UnixNano())
		a := alert.Alert{
			AlertID:     id,
			RuleID:      r.RuleID,
			UserID:      r.UserID,
			Symbol:      symbol,
			TriggeredAt: formatTS(triggeredAt),
			DetectedAt:  formatTS(detected),
			Values:      res.Values,
		}
		if a.Values == nil {
			a.Values = map[string]any{}
		}
		if err := s.alerts.Save(ctx, a); err != nil {
			return err
		}
		if d := detected.Sub(triggeredAt.UTC()); d >= 0 {
			s.latency.Observe(d)
		}
		s.log.Info("alert fired", "rule_id", r.RuleID, "symbol", symbol, "triggered_at", a.TriggeredAt)
	}
	return s.saveState(ctx, r.RuleID, symbol, st)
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
		vals, err := s.market.IndicatorSeries(ctx, symbol, req.ind.Name, req.ind.Interval, req.ind.TimePeriod, days+40)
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

func normalizeDate(s string) string {
	if len(s) >= 10 {
		return s[:10]
	}
	return s
}

func (s *Service) ValidateEvalTicks(ctx context.Context, ticks []Tick) error {
	last := map[string]time.Time{}
	for i, t := range ticks {
		if !strings.HasPrefix(t.Symbol, "EVAL:") {
			return fmt.Errorf("ticks[%d]: symbol %q must start with EVAL:", i, t.Symbol)
		}
		if prev, ok := last[t.Symbol]; ok && !t.Timestamp.After(prev) {
			return fmt.Errorf("ticks[%d]: %s timestamp %s is before the previous tick",
				i, t.Symbol, formatTS(t.Timestamp))
		}
		if stored, _, ok, err := s.evalTicks.Last(ctx, t.Symbol); err != nil {
			return err
		} else if ok && !t.Timestamp.After(stored) {
			return fmt.Errorf("ticks[%d]: %s timestamp %s is before the previous tick",
				i, t.Symbol, formatTS(t.Timestamp))
		}
		last[t.Symbol] = t.Timestamp
	}
	return nil
}

func (s *Service) ApplyEvalTicks(ctx context.Context, ticks []Tick) (int, error) {
	if err := s.ValidateEvalTicks(ctx, ticks); err != nil {
		return 0, err
	}
	for _, t := range ticks {
		if err := s.ProcessTick(ctx, t); err != nil {
			return 0, err
		}
		if err := s.evalTicks.Put(ctx, t.Symbol, t.Timestamp, t.Price); err != nil {
			return 0, err
		}
	}
	return len(ticks), nil
}

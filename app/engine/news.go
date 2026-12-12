package engine

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/alert"
	"github.com/amal-jose/hackathon-alert-engine/app/condition"
	"github.com/amal-jose/hackathon-alert-engine/app/market"
)

// HasNewsRules reports whether any rule on symbol uses the news operand, so the
// news worker only spends credits on symbols someone is watching for news.
func (s *Service) HasNewsRules(ctx context.Context, symbol string) (bool, error) {
	rules, err := s.newsRules(ctx, symbol)
	return len(rules) > 0, err
}

// ProcessNews evaluates the news rules of symbol against one fresh news item.
// A news item is a pulse: each rule is evaluated once with {"news": {}} = 1,
// which can fire it, and then once with {"news": {}} = 0, which re-arms it for
// the next item. That is what makes a news rule fire exactly once per item.
// The alert id is derived from the news id, so re-processing an item after a
// crash cannot produce a second alert.
func (s *Service) ProcessNews(ctx context.Context, symbol string, item market.NewsItem) error {
	rules, err := s.newsRules(ctx, symbol)
	if err != nil {
		return err
	}
	for _, nr := range rules {
		if err := s.evalNewsRule(ctx, nr, symbol, item); err != nil {
			s.log.Error("news rule eval failed", "rule_id", nr.rule.RuleID, "symbol", symbol, "err", err)
		}
	}
	return nil
}

type newsRule struct {
	rule Rule
	node *condition.Node
}

func (s *Service) newsRules(ctx context.Context, symbol string) ([]newsRule, error) {
	rules, err := s.rules.ListBySymbol(ctx, symbol)
	if err != nil {
		return nil, err
	}
	var out []newsRule
	for _, r := range rules {
		node, err := condition.ParseCondition(r.Condition)
		if err != nil || !node.UsesNews() {
			continue
		}
		out = append(out, newsRule{rule: r, node: node})
	}
	return out, nil
}

func (s *Service) evalNewsRule(ctx context.Context, nr newsRule, symbol string, item market.NewsItem) error {
	snap := s.dailySnapshot(ctx, nr.node, symbol)
	st, err := s.loadState(ctx, nr.rule.RuleID, symbol)
	if err != nil {
		return err
	}

	snap.FreshNews = true
	res, err := condition.Evaluate(nr.node, snap, st)
	if err != nil {
		return err
	}
	if res.True && !st.Fired {
		if err := s.saveNewsAlert(ctx, nr.rule, symbol, item, res.Values); err != nil {
			return err
		}
	}
	st.Fired = res.True || st.Fired

	snap.FreshNews = false
	res, err = condition.Evaluate(nr.node, snap, st)
	if err != nil {
		return err
	}
	if !res.True {
		st.Fired = false
	}
	return s.saveState(ctx, nr.rule.RuleID, symbol, st)
}

func (s *Service) saveNewsAlert(ctx context.Context, r Rule, symbol string, item market.NewsItem, values map[string]any) error {
	if values == nil {
		values = map[string]any{}
	}
	values["news"] = map[string]any{
		"id":           item.ID,
		"title":        item.Title,
		"source":       item.Source,
		"published_at": formatTS(item.PublishedAt),
	}
	a := alert.Alert{
		AlertID:     fmt.Sprintf("%s-%s-news-%s", r.RuleID, symbol, item.ID),
		RuleID:      r.RuleID,
		UserID:      r.UserID,
		Symbol:      symbol,
		TriggeredAt: formatTS(item.PublishedAt),
		DetectedAt:  formatTS(time.Now().UTC()),
		Values:      values,
	}
	if err := s.alerts.Save(ctx, a); err != nil {
		// The alert for this rule and news item is already stored.
		if strings.Contains(err.Error(), "UNIQUE constraint failed") {
			return nil
		}
		return err
	}
	s.log.Info("news alert fired", "rule_id", r.RuleID, "symbol", symbol, "news_id", item.ID)
	return nil
}

// dailySnapshot builds the current daily view of symbol for the operands the
// rule uses: price is the latest daily close, 1day indicators their latest
// value, stream indicators come from the stream book, fields from the cached
// fundamentals. Anything that cannot be fetched is missing, so comparisons with
// it are false.
func (s *Service) dailySnapshot(ctx context.Context, node *condition.Node, symbol string) condition.Snapshot {
	snap := condition.Snapshot{
		Symbol:     symbol,
		Price:      math.NaN(),
		Indicators: map[string]float64{},
		Fields:     map[string]float64{},
		HasField:   map[string]bool{},
	}
	if usesPrice(node) {
		if series, err := s.market.DailySeries(ctx, symbol, 1); err == nil && len(series) > 0 {
			snap.Price = series[len(series)-1].Close
		}
	}
	if s.book != nil {
		for k, v := range s.book.IndicatorSnapshot(symbol) {
			snap.Indicators[k] = v
		}
	}
	node.WalkIndicators(func(ind *condition.Indicator) {
		key := condition.IndicatorKey(ind)
		if ind.Interval != "1day" {
			return
		}
		if _, done := snap.Indicators[key]; done {
			return
		}
		vals, err := s.market.IndicatorSeries(ctx, symbol, ind.Name, ind.Interval, ind.TimePeriod, 1)
		if err == nil && len(vals) > 0 {
			snap.Indicators[key] = vals[len(vals)-1].Close
		}
	})
	node.WalkFields(func(path string) {
		if _, done := snap.HasField[path]; done {
			return
		}
		v, ok, err := s.market.FundamentalField(ctx, symbol, path)
		if err != nil {
			s.log.Warn("fundamentals fetch failed", "symbol", symbol, "field", path, "err", err)
		}
		snap.Fields[path] = v
		snap.HasField[path] = ok
	})
	return snap
}

func usesPrice(n *condition.Node) bool {
	if n == nil {
		return false
	}
	for _, c := range n.All {
		if usesPrice(c) {
			return true
		}
	}
	for _, c := range n.Any {
		if usesPrice(c) {
			return true
		}
	}
	return (n.Left != nil && n.Left.Kind == "price") || (n.Right != nil && n.Right.Kind == "price")
}

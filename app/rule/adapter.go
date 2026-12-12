package rule

import (
	"context"

	"github.com/amal-jose/hackathon-alert-engine/app/engine"
)

// EngineSource adapts Repository to engine.RuleSource.
type EngineSource struct {
	Repo *Repository
}

func (a EngineSource) ListBySymbol(ctx context.Context, symbol string) ([]engine.Rule, error) {
	rules, err := a.Repo.ListBySymbol(ctx, symbol)
	if err != nil {
		return nil, err
	}
	out := make([]engine.Rule, 0, len(rules))
	for _, r := range rules {
		out = append(out, toEngine(r))
	}
	return out, nil
}

func (a EngineSource) Get(ctx context.Context, userID, ruleID string) (engine.Rule, error) {
	r, err := a.Repo.Get(ctx, userID, ruleID)
	if err != nil {
		return engine.Rule{}, err
	}
	return toEngine(r), nil
}

func toEngine(r Rule) engine.Rule {
	return engine.Rule{
		RuleID:    r.RuleID,
		UserID:    r.UserID,
		Name:      r.Name,
		Symbols:   r.Symbols,
		Condition: r.Condition,
	}
}

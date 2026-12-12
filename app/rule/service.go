package rule

import (
	"context"
	"crypto/rand"
	"fmt"
	"strings"
	"unicode"

	"github.com/amal-jose/hackathon-alert-engine/app/condition"
	"github.com/amal-jose/hackathon-alert-engine/internal/apperr"
)

// Caps keep one unauthenticated request from subscribing thousands of symbols
// (each costs warm-up credits) while staying well above realistic rules.
const (
	MaxSymbolsPerRule = 200
	MaxSymbolLen      = 64
	MaxNameLen        = 256
)

type SymbolNotifier interface {
	NotifySymbolsChanged()
}

type Service struct {
	repo     *Repository
	notifier SymbolNotifier
}

func NewService(repo *Repository, notifier SymbolNotifier) *Service {
	return &Service{repo: repo, notifier: notifier}
}

func (s *Service) Create(ctx context.Context, userID string, req CreateRequest) (CreateResponse, error) {
	if strings.TrimSpace(req.Name) == "" {
		return CreateResponse{}, apperr.Invalid("name: required non-empty string")
	}
	if len(req.Name) > MaxNameLen {
		return CreateResponse{}, apperr.Invalid("name: must be at most %d characters", MaxNameLen)
	}
	if len(req.Symbols) == 0 {
		return CreateResponse{}, apperr.Invalid("symbols must be a non-empty array")
	}
	if len(req.Symbols) > MaxSymbolsPerRule {
		return CreateResponse{}, apperr.Invalid("symbols: at most %d allowed; got %d", MaxSymbolsPerRule, len(req.Symbols))
	}
	for i, sym := range req.Symbols {
		if strings.TrimSpace(sym) == "" {
			return CreateResponse{}, apperr.Invalid("symbols[%d]: expected non-empty string", i)
		}
		if len(sym) > MaxSymbolLen {
			return CreateResponse{}, apperr.Invalid("symbols[%d]: must be at most %d characters", i, MaxSymbolLen)
		}
		if strings.ContainsFunc(sym, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
			return CreateResponse{}, apperr.Invalid("symbols[%d]: must not contain whitespace or control characters", i)
		}
	}
	node, err := condition.ParseCondition(req.Condition)
	if err != nil {
		return CreateResponse{}, apperr.Invalid("condition: %v", err)
	}
	if err := checkIntervalMix(node); err != nil {
		return CreateResponse{}, err
	}
	id := newID()
	rule := Rule{
		RuleID:    id,
		UserID:    userID,
		Name:      req.Name,
		Symbols:   req.Symbols,
		Condition: req.Condition,
	}
	if err := s.repo.Create(ctx, rule); err != nil {
		return CreateResponse{}, err
	}
	if s.notifier != nil {
		s.notifier.NotifySymbolsChanged()
	}
	return CreateResponse{RuleID: id}, nil
}

func (s *Service) List(ctx context.Context, userID string) ([]Rule, error) {
	return s.repo.ListByUser(ctx, userID)
}

func (s *Service) Get(ctx context.Context, userID, ruleID string) (Rule, error) {
	return s.repo.Get(ctx, userID, ruleID)
}

func (s *Service) Delete(ctx context.Context, userID, ruleID string) error {
	if err := s.repo.Delete(ctx, userID, ruleID); err != nil {
		return err
	}
	if s.notifier != nil {
		s.notifier.NotifySymbolsChanged()
	}
	return nil
}

// checkIntervalMix rejects rules that combine 1day indicators (closed daily
// candles, REST) with stream intervals (candles built from ticks): the two are
// evaluated on different clocks, so a mixed rule has no well-defined moment to fire.
func checkIntervalMix(node *condition.Node) error {
	daily, stream := false, false
	node.WalkIndicators(func(ind *condition.Indicator) {
		if ind.Interval == "1day" {
			daily = true
		} else {
			stream = true
		}
	})
	if daily && stream {
		return apperr.Invalid("condition: cannot mix 1day indicators with stream intervals (1min, 5min, 1h) in one rule; create one rule per mode")
	}
	return nil
}

func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("r%x%x%x", b[0:4], b[4:8], b[8:12])
}

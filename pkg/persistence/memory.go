package persistence

import (
	"fmt"
	"sync"

	"github.com/amal-jose/hackathon-alert-engine/pkg/engine"
)

// MemoryStore is an in-memory implementation of Store
type MemoryStore struct {
	rules   map[string]*engine.Rule
	alerts  map[string]*engine.Alert
	rulesMu sync.RWMutex
	alertsMu sync.RWMutex
}

// NewMemoryStore creates a new in-memory store
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		rules:  make(map[string]*engine.Rule),
		alerts: make(map[string]*engine.Alert),
	}
}

func (s *MemoryStore) SaveRule(rule *engine.Rule) error {
	s.rulesMu.Lock()
	defer s.rulesMu.Unlock()

	s.rules[rule.ID] = rule
	return nil
}

func (s *MemoryStore) GetRule(id string) (*engine.Rule, error) {
	s.rulesMu.RLock()
	defer s.rulesMu.RUnlock()

	rule, ok := s.rules[id]
	if !ok {
		return nil, fmt.Errorf("rule not found")
	}

	return rule, nil
}

func (s *MemoryStore) ListRules(userID, symbol string) ([]*engine.Rule, error) {
	s.rulesMu.RLock()
	defer s.rulesMu.RUnlock()

	var result []*engine.Rule

	for _, rule := range s.rules {
		if userID != "" && rule.UserID != userID {
			continue
		}
		if symbol != "" && rule.Symbol != symbol {
			continue
		}
		result = append(result, rule)
	}

	return result, nil
}

func (s *MemoryStore) DeleteRule(id string) error {
	s.rulesMu.Lock()
	defer s.rulesMu.Unlock()

	if _, ok := s.rules[id]; !ok {
		return fmt.Errorf("rule not found")
	}

	delete(s.rules, id)
	return nil
}

func (s *MemoryStore) SaveAlert(alert *engine.Alert) error {
	s.alertsMu.Lock()
	defer s.alertsMu.Unlock()

	s.alerts[alert.ID] = alert
	return nil
}

func (s *MemoryStore) GetAlert(id string) (*engine.Alert, error) {
	s.alertsMu.RLock()
	defer s.alertsMu.RUnlock()

	alert, ok := s.alerts[id]
	if !ok {
		return nil, fmt.Errorf("alert not found")
	}

	return alert, nil
}

func (s *MemoryStore) ListAlerts(userID string, limit int) ([]*engine.Alert, error) {
	s.alertsMu.RLock()
	defer s.alertsMu.RUnlock()

	var result []*engine.Alert

	for _, alert := range s.alerts {
		if userID != "" && alert.UserID != userID {
			continue
		}
		result = append(result, alert)

		if limit > 0 && len(result) >= limit {
			break
		}
	}

	return result, nil
}

func (s *MemoryStore) Close() error {
	return nil
}

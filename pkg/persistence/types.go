package persistence

import (
	"github.com/amal-jose/hackathon-alert-engine/pkg/engine"
)

// Store is the main persistence interface
type Store interface {
	// Rules
	SaveRule(rule *engine.Rule) error
	GetRule(id string) (*engine.Rule, error)
	ListRules(userID, symbol string) ([]*engine.Rule, error)
	DeleteRule(id string) error

	// Alerts
	SaveAlert(alert *engine.Alert) error
	GetAlert(id string) (*engine.Alert, error)
	ListAlerts(userID string, limit int) ([]*engine.Alert, error)

	// Close closes the store
	Close() error
}

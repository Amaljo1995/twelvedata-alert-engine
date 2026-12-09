package engine

import (
	"time"

	"github.com/amal-jose/hackathon-alert-engine/pkg/feed"
)

// RuleType defines the type of alert rule
type RuleType string

const (
	RuleTypePriceAbove     RuleType = "price_above"
	RuleTypePriceBelow     RuleType = "price_below"
	RuleTypePriceCross     RuleType = "price_cross"      // crosses threshold
	RuleTypePercentChange  RuleType = "percent_change"   // % change over window
	RuleTypeVolumeSpike    RuleType = "volume_spike"     // volume above threshold
	RuleTypeMAAbove        RuleType = "ma_above"         // price above moving average
	RuleTypeMABelow        RuleType = "ma_below"         // price below moving average
	RuleTypeMACross        RuleType = "ma_cross"         // moving average crossover
	RuleTypeExpression     RuleType = "expression"       // custom expression
)

// Rule defines an alert rule
type Rule struct {
	ID          string                 `json:"id"`
	UserID      string                 `json:"user_id"`
	Symbol      string                 `json:"symbol"`
	Type        RuleType               `json:"type"`
	Params      map[string]interface{} `json:"params"`
	Description string                 `json:"description"`
	CreatedAt   time.Time              `json:"created_at"`
	Enabled     bool                   `json:"enabled"`
}

// Alert represents a triggered alert
type Alert struct {
	ID           string                 `json:"id"`
	RuleID       string                 `json:"rule_id"`
	UserID       string                 `json:"user_id"`
	Symbol       string                 `json:"symbol"`
	Message      string                 `json:"message"`
	TriggerPrice float64                `json:"trigger_price"`
	TriggerTime  time.Time              `json:"trigger_time"`
	Metadata     map[string]interface{} `json:"metadata"`
}

// RuleMatcher evaluates whether a rule should trigger
type RuleMatcher interface {
	// Match checks if the tick triggers the rule
	Match(rule *Rule, tick feed.Tick, state *RuleState) (bool, error)

	// Reset resets the matcher state
	Reset(rule *Rule, state *RuleState)
}

// RuleState maintains per-rule state for evaluation
type RuleState struct {
	// For crossing detection
	LastValue      float64
	Triggered      bool
	LastTriggerSeq uint64

	// For moving averages
	PriceWindow []float64
	WindowSum   float64

	// For percent change
	BasePrice     float64
	BaseTimestamp time.Time

	// Generic metadata
	Metadata map[string]interface{}
}

// Engine is the main alert engine interface
type Engine interface {
	// AddRule adds a new rule
	AddRule(rule *Rule) error

	// RemoveRule removes a rule by ID
	RemoveRule(ruleID string) error

	// GetRule gets a rule by ID
	GetRule(ruleID string) (*Rule, error)

	// ListRules lists all rules, optionally filtered by user or symbol
	ListRules(userID, symbol string) ([]*Rule, error)

	// ProcessTick processes a market tick and returns any triggered alerts
	ProcessTick(tick feed.Tick) ([]*Alert, error)

	// Start starts the engine
	Start() error

	// Stop stops the engine
	Stop() error

	// Stats returns engine statistics
	Stats() EngineStats
}

// EngineStats contains engine statistics
type EngineStats struct {
	TicksProcessed  uint64
	AlertsTriggered uint64
	RulesActive     int64
	AvgLatencyMs    float64
	P99LatencyMs    float64
}

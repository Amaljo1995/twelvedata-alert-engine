package rule

import "encoding/json"

// CreateRequest is the body of POST /users/{id}/rules.
type CreateRequest struct {
	Name      string          `json:"name"`
	Symbols   []string        `json:"symbols"`
	Condition json.RawMessage `json:"condition"`
}

// Rule is the persisted rule shape returned by the API.
type Rule struct {
	RuleID    string          `json:"rule_id"`
	UserID    string          `json:"user_id,omitempty"`
	Name      string          `json:"name"`
	Symbols   []string        `json:"symbols"`
	Condition json.RawMessage `json:"condition"`
}

type ListResponse struct {
	Rules []Rule `json:"rules"`
}

type CreateResponse struct {
	RuleID string `json:"rule_id"`
}

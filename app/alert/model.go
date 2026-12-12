package alert

type Alert struct {
	AlertID     string         `json:"alert_id"`
	RuleID      string         `json:"rule_id"`
	UserID      string         `json:"user_id,omitempty"`
	Symbol      string         `json:"symbol"`
	TriggeredAt string         `json:"triggered_at"`
	DetectedAt  string         `json:"detected_at"`
	Values      map[string]any `json:"values"`
}

type ListResponse struct {
	Alerts []Alert `json:"alerts"`
}

type BacktestAlert struct {
	Symbol      string         `json:"symbol"`
	TriggeredAt string         `json:"triggered_at"`
	Values      map[string]any `json:"values,omitempty"`
}

type BacktestResponse struct {
	Alerts []BacktestAlert `json:"alerts"`
}

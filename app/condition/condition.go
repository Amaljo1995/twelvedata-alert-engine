package condition

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Supported intervals for indicators (stream + daily).
var supportedIntervals = map[string]bool{
	"1min": true,
	"5min": true,
	"1h":   true,
	"1day": true,
}

var supportedOps = map[string]bool{
	"gt": true, "gte": true, "lt": true, "lte": true,
	"crosses_above": true, "crosses_below": true,
}

// Node is a parsed condition tree: all, any, or a comparison.
type Node struct {
	All   []*Node
	Any   []*Node
	Left  *Operand
	Op    string
	Right *Operand
}

type Operand struct {
	Kind      string // value | price | indicator | field | news
	Value     float64
	Indicator *Indicator
	Field     string
}

type Indicator struct {
	Name       string
	Interval   string
	TimePeriod int
	// Extra params preserved for API calls (optional).
	Extra map[string]any
}

// ParseCondition validates and parses a rule condition.
func ParseCondition(raw json.RawMessage) (*Node, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, fmt.Errorf("condition is required")
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("condition is not valid JSON: %v", err)
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("condition must be an object")
	}
	return parseNode(m)
}

func parseNode(m map[string]any) (*Node, error) {
	if all, ok := m["all"]; ok {
		arr, ok := all.([]any)
		if !ok || len(arr) == 0 {
			return nil, fmt.Errorf("all must be a non-empty array")
		}
		n := &Node{}
		for i, item := range arr {
			child, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("all[%d] must be an object", i)
			}
			cn, err := parseNode(child)
			if err != nil {
				return nil, fmt.Errorf("all[%d]: %w", i, err)
			}
			n.All = append(n.All, cn)
		}
		return n, nil
	}
	if anyv, ok := m["any"]; ok {
		arr, ok := anyv.([]any)
		if !ok || len(arr) == 0 {
			return nil, fmt.Errorf("any must be a non-empty array")
		}
		n := &Node{}
		for i, item := range arr {
			child, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("any[%d] must be an object", i)
			}
			cn, err := parseNode(child)
			if err != nil {
				return nil, fmt.Errorf("any[%d]: %w", i, err)
			}
			n.Any = append(n.Any, cn)
		}
		return n, nil
	}

	// Comparison
	leftRaw, hasLeft := m["left"]
	rightRaw, hasRight := m["right"]
	opRaw, hasOp := m["op"]
	if !hasLeft {
		return nil, fmt.Errorf("missing left side")
	}
	if !hasRight {
		return nil, fmt.Errorf("missing right side")
	}
	if !hasOp {
		return nil, fmt.Errorf("missing op")
	}
	op, ok := opRaw.(string)
	if !ok || op == "" {
		return nil, fmt.Errorf("op must be a string")
	}
	if !supportedOps[op] {
		return nil, fmt.Errorf("unknown operator %q", op)
	}
	leftMap, ok := leftRaw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("left must be an object")
	}
	rightMap, ok := rightRaw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("right must be an object")
	}
	left, err := parseOperand(leftMap)
	if err != nil {
		return nil, fmt.Errorf("left: %w", err)
	}
	right, err := parseOperand(rightMap)
	if err != nil {
		return nil, fmt.Errorf("right: %w", err)
	}
	return &Node{Left: left, Op: op, Right: right}, nil
}

func parseOperand(m map[string]any) (*Operand, error) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	switch {
	case hasKey(m, "value"):
		v, err := asFloat(m["value"])
		if err != nil {
			return nil, fmt.Errorf("value must be a number")
		}
		return &Operand{Kind: "value", Value: v}, nil
	case hasKey(m, "price"):
		return &Operand{Kind: "price"}, nil
	case hasKey(m, "indicator"):
		indRaw, ok := m["indicator"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("indicator must be an object")
		}
		ind, err := parseIndicator(indRaw)
		if err != nil {
			return nil, err
		}
		return &Operand{Kind: "indicator", Indicator: ind}, nil
	case hasKey(m, "field"):
		f, ok := m["field"].(string)
		if !ok || strings.TrimSpace(f) == "" {
			return nil, fmt.Errorf("field must be a non-empty string")
		}
		return &Operand{Kind: "field", Field: f}, nil
	case hasKey(m, "news"):
		// {"news": {}} is 1 while the symbol's newest news item is being
		// evaluated and 0 otherwise, so {"left":{"news":{}},"op":"gt","right":{"value":0}}
		// fires once per news item.
		params, ok := m["news"].(map[string]any)
		if !ok {
			return nil, fmt.Errorf(`news must be an empty object: {"news": {}}`)
		}
		if len(params) > 0 {
			return nil, fmt.Errorf(`news takes no parameters: use {"news": {}}`)
		}
		return &Operand{Kind: "news"}, nil
	default:
		if len(keys) == 0 {
			return nil, fmt.Errorf("unknown operand")
		}
		return nil, fmt.Errorf("unknown operand %q", keys[0])
	}
}

func parseIndicator(m map[string]any) (*Indicator, error) {
	name, _ := m["name"].(string)
	if name == "" {
		return nil, fmt.Errorf("indicator.name is required")
	}
	interval, _ := m["interval"].(string)
	if interval == "" {
		return nil, fmt.Errorf("indicator.interval is required")
	}
	if !supportedIntervals[interval] {
		return nil, fmt.Errorf("unsupported interval %q", interval)
	}
	tp := 0
	if v, ok := m["time_period"]; ok {
		f, err := asFloat(v)
		if err != nil {
			return nil, fmt.Errorf("indicator.time_period must be a number")
		}
		tp = int(f)
	}
	extra := map[string]any{}
	for k, v := range m {
		if k == "name" || k == "interval" || k == "time_period" {
			continue
		}
		extra[k] = v
	}
	return &Indicator{Name: name, Interval: interval, TimePeriod: tp, Extra: extra}, nil
}

func hasKey(m map[string]any, k string) bool {
	_, ok := m[k]
	return ok
}

func asFloat(v any) (float64, error) {
	switch n := v.(type) {
	case float64:
		return n, nil
	case float32:
		return float64(n), nil
	case int:
		return float64(n), nil
	case int64:
		return float64(n), nil
	case json.Number:
		return n.Float64()
	default:
		return 0, fmt.Errorf("not a number")
	}
}

// WalkIndicators visits every indicator operand in the tree.
func (n *Node) WalkIndicators(fn func(*Indicator)) {
	if n == nil {
		return
	}
	for _, c := range n.All {
		c.WalkIndicators(fn)
	}
	for _, c := range n.Any {
		c.WalkIndicators(fn)
	}
	if n.Left != nil && n.Left.Indicator != nil {
		fn(n.Left.Indicator)
	}
	if n.Right != nil && n.Right.Indicator != nil {
		fn(n.Right.Indicator)
	}
}

// WalkFields visits every field operand.
func (n *Node) WalkFields(fn func(string)) {
	if n == nil {
		return
	}
	for _, c := range n.All {
		c.WalkFields(fn)
	}
	for _, c := range n.Any {
		c.WalkFields(fn)
	}
	if n.Left != nil && n.Left.Kind == "field" {
		fn(n.Left.Field)
	}
	if n.Right != nil && n.Right.Kind == "field" {
		fn(n.Right.Field)
	}
}

// UsesNews reports whether any comparison has a news operand.
func (n *Node) UsesNews() bool {
	if n == nil {
		return false
	}
	for _, c := range n.All {
		if c.UsesNews() {
			return true
		}
	}
	for _, c := range n.Any {
		if c.UsesNews() {
			return true
		}
	}
	return (n.Left != nil && n.Left.Kind == "news") || (n.Right != nil && n.Right.Kind == "news")
}

// IsDaily reports whether the rule only uses 1day indicators (or price/fields).
// Stream rules may use 1min/5min/1h. A rule with only price is valid for both.
func (n *Node) RequiresStreamInterval() bool {
	found := false
	n.WalkIndicators(func(ind *Indicator) {
		if ind.Interval != "1day" {
			found = true
		}
	})
	return found
}

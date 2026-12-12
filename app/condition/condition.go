package condition

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Supported intervals for indicators (stream + daily).
var supportedIntervals = map[string]bool{
	"1min": true,
	"5min": true,
	"1h":   true,
	"1day": true,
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
	Kind      string // registry name: value | price | indicator | field | news
	Value     float64
	Indicator *Indicator
	Field     string
}

type Indicator struct {
	Name       string
	Interval   string
	TimePeriod int
	// Output picks one line of a multi-line indicator (macd, bbands); empty for
	// single-line indicators. Always set to the canonical line after parsing.
	Output string
	// Params are numeric indicator parameters other than time_period
	// (macd fast/slow/signal_period, bbands sd), forwarded to Twelve Data.
	Params map[string]float64
	// Extra params forwarded to Twelve Data indicator endpoints (e.g. sd for bbands).
	Extra map[string]any
}

// IndicatorOutputs lists the lines of multi-line indicators; the first is the default.
var IndicatorOutputs = map[string][]string{
	"macd":   {"macd", "macd_signal", "macd_hist"},
	"bbands": {"upper_band", "middle_band", "lower_band"},
}

var indicatorParams = map[string][]string{
	"macd":   {"fast_period", "slow_period", "signal_period"},
	"bbands": {"sd"},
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
	return parseNode(m, 1)
}

// Bounds on condition trees: generous for real rules, but they stop one request
// from making every tick evaluate a huge or deeply recursive tree.
const (
	MaxDepth      = 64
	MaxGroupWidth = 500
)

func parseNode(m map[string]any, depth int) (*Node, error) {
	if depth > MaxDepth {
		return nil, fmt.Errorf("condition: nesting deeper than %d levels", MaxDepth)
	}
	_, hasAll := m["all"]
	_, hasAny := m["any"]
	if hasAll && hasAny {
		return nil, fmt.Errorf("condition: cannot combine \"all\" and \"any\" in the same node; use one combinator")
	}
	if hasAll {
		arr, ok := m["all"].([]any)
		if !ok || len(arr) == 0 {
			return nil, fmt.Errorf("all must be a non-empty array")
		}
		if len(arr) > MaxGroupWidth {
			return nil, fmt.Errorf("all: at most %d entries allowed; got %d", MaxGroupWidth, len(arr))
		}
		n := &Node{}
		for i, item := range arr {
			child, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("all[%d] must be an object", i)
			}
			cn, err := parseNode(child, depth+1)
			if err != nil {
				return nil, fmt.Errorf("all[%d]: %w", i, err)
			}
			n.All = append(n.All, cn)
		}
		return n, nil
	}
	if hasAny {
		arr, ok := m["any"].([]any)
		if !ok || len(arr) == 0 {
			return nil, fmt.Errorf("any must be a non-empty array")
		}
		if len(arr) > MaxGroupWidth {
			return nil, fmt.Errorf("any: at most %d entries allowed; got %d", MaxGroupWidth, len(arr))
		}
		n := &Node{}
		for i, item := range arr {
			child, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("any[%d] must be an object", i)
			}
			cn, err := parseNode(child, depth+1)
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
		return nil, fmt.Errorf("op must be a string; expected one of: %s", expectedOps())
	}
	if _, ok := lookupOperator(op); !ok {
		return nil, fmt.Errorf("unknown operator %q; expected one of: %s", op, expectedOps())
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
	sort.Strings(keys)
	knownHits := make([]string, 0, 2)
	for _, name := range KnownOperands() {
		if hasKey(m, name) {
			knownHits = append(knownHits, name)
		}
	}
	if len(knownHits) > 1 {
		return nil, fmt.Errorf("operand must have exactly one key; got %s", strings.Join(knownHits, " and "))
	}
	for _, name := range knownHits {
		kind, ok := lookupOperand(name)
		if !ok {
			continue
		}
		return kind.Parse(m)
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("unknown operand; expected one of: %s", expectedOperands())
	}
	return nil, fmt.Errorf("unknown operand %q; expected one of: %s", keys[0], expectedOperands())
}

func parseIndicator(m map[string]any) (*Indicator, error) {
	name, _ := m["name"].(string)
	if name == "" {
		return nil, fmt.Errorf("indicator.name is required")
	}
	nameLower := strings.ToLower(name)
	if !SupportedIndicatorNames[nameLower] {
		return nil, fmt.Errorf("indicator.name %q is unknown; expected one of: %s", name, expectedIndicatorNames())
	}
	interval, _ := m["interval"].(string)
	if interval == "" {
		return nil, fmt.Errorf("indicator.interval is required")
	}
	if !supportedIntervals[interval] {
		return nil, fmt.Errorf("unsupported interval %q; expected one of: %s", interval, expectedIntervals())
	}
	tp := 0
	if v, ok := m["time_period"]; ok {
		f, err := asFloat(v)
		if err != nil {
			return nil, fmt.Errorf("indicator.time_period must be a number")
		}
		if f <= 0 || f != float64(int(f)) {
			return nil, fmt.Errorf("indicator.time_period must be a positive integer")
		}
		if f > 5000 {
			return nil, fmt.Errorf("indicator.time_period out of range (max 5000)")
		}
		tp = int(f)
	} else if indicatorNeedsTimePeriod(nameLower) {
		return nil, fmt.Errorf("indicator.time_period must be a positive integer")
	}
	if v, ok := m["sd"]; ok {
		f, err := asFloat(v)
		if err != nil {
			return nil, fmt.Errorf("indicator.sd must be a number")
		}
		if f <= 0 || f > 10 {
			return nil, fmt.Errorf("indicator.sd out of range")
		}
	}
	output, err := parseIndicatorOutput(nameLower, m["output"])
	if err != nil {
		return nil, err
	}
	params := map[string]float64{}
	for _, k := range indicatorParams[nameLower] {
		v, ok := m[k]
		if !ok {
			continue
		}
		f, err := asFloat(v)
		if err != nil || f <= 0 || f > 5000 {
			return nil, fmt.Errorf("indicator.%s must be a positive number", k)
		}
		if k != "sd" && f != float64(int(f)) {
			return nil, fmt.Errorf("indicator.%s must be a positive integer", k)
		}
		params[k] = f
	}
	extra := map[string]any{}
	for k, v := range m {
		if k == "name" || k == "interval" || k == "time_period" || k == "output" {
			continue
		}
		extra[k] = v
	}
	return &Indicator{Name: nameLower, Interval: interval, TimePeriod: tp, Output: output, Params: params, Extra: extra}, nil
}

func parseIndicatorOutput(name string, raw any) (string, error) {
	lines := IndicatorOutputs[name]
	if raw == nil {
		if len(lines) > 0 {
			return lines[0], nil
		}
		return "", nil
	}
	out, ok := raw.(string)
	if !ok {
		return "", fmt.Errorf("indicator.output: expected string")
	}
	out = strings.ToLower(out)
	if len(lines) == 0 {
		if out == name {
			return "", nil
		}
		return "", fmt.Errorf("indicator.output %q is unknown for %s; it has a single line (%s)", out, name, name)
	}
	for _, l := range lines {
		if out == l {
			return out, nil
		}
	}
	return "", fmt.Errorf("indicator.output %q is unknown for %s; expected one of: %s", out, name, strings.Join(lines, ", "))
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

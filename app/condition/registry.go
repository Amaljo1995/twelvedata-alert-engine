package condition

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
)

// Operator evaluates a numeric comparison. hasPrev/prev* matter for crosses.
type OperatorFunc func(left, right, prevLeft, prevRight float64, hasPrev bool) bool

// Operator is one comparison verb (gt, crosses_above, …).
type Operator struct {
	Name string
	Eval OperatorFunc
}

// OperandParser turns a JSON object keyed by the operand name into an Operand.
type OperandParser func(raw map[string]any) (*Operand, error)

// OperandResolver reads a numeric value from a Snapshot.
// ok=false means the value is missing (comparison becomes false).
type OperandResolver func(op *Operand, snap Snapshot) (value float64, ok bool, err error)

// OperandKind is one left/right side kind (price, indicator, field, …).
type OperandKind struct {
	Name    string
	Parse   OperandParser
	Resolve OperandResolver
}

var (
	regMu     sync.RWMutex
	operators = map[string]Operator{}
	operands  = map[string]OperandKind{}
)

// RegisterOperator adds or replaces a comparison operator.
// Call from init() in this package (or a tiny companion file) — one place only.
func RegisterOperator(op Operator) {
	if op.Name == "" || op.Eval == nil {
		panic("condition: RegisterOperator requires Name and Eval")
	}
	regMu.Lock()
	operators[op.Name] = op
	regMu.Unlock()
}

// RegisterOperand adds or replaces an operand kind under its JSON key name.
func RegisterOperand(kind OperandKind) {
	if kind.Name == "" || kind.Parse == nil || kind.Resolve == nil {
		panic("condition: RegisterOperand requires Name, Parse, and Resolve")
	}
	regMu.Lock()
	operands[kind.Name] = kind
	regMu.Unlock()
}

// KnownOperators returns sorted operator names (for error messages / OpenAPI).
func KnownOperators() []string {
	regMu.RLock()
	defer regMu.RUnlock()
	out := make([]string, 0, len(operators))
	for k := range operators {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// KnownOperands returns sorted operand kind names.
func KnownOperands() []string {
	regMu.RLock()
	defer regMu.RUnlock()
	out := make([]string, 0, len(operands))
	for k := range operands {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func lookupOperator(name string) (Operator, bool) {
	regMu.RLock()
	defer regMu.RUnlock()
	op, ok := operators[name]
	return op, ok
}

func lookupOperand(name string) (OperandKind, bool) {
	regMu.RLock()
	defer regMu.RUnlock()
	op, ok := operands[name]
	return op, ok
}

func expectedOps() string {
	return strings.Join(KnownOperators(), ", ")
}

func expectedOperands() string {
	return strings.Join(KnownOperands(), ", ")
}

func expectedIntervals() string {
	keys := make([]string, 0, len(supportedIntervals))
	for k := range supportedIntervals {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ", ")
}

func init() {
	registerBuiltinOperators()
	registerBuiltinOperands()
}

func registerBuiltinOperators() {
	RegisterOperator(Operator{Name: "gt", Eval: func(l, r, _, _ float64, _ bool) bool { return l > r }})
	RegisterOperator(Operator{Name: "gte", Eval: func(l, r, _, _ float64, _ bool) bool { return l >= r }})
	RegisterOperator(Operator{Name: "lt", Eval: func(l, r, _, _ float64, _ bool) bool { return l < r }})
	RegisterOperator(Operator{Name: "lte", Eval: func(l, r, _, _ float64, _ bool) bool { return l <= r }})
	RegisterOperator(Operator{Name: "crosses_above", Eval: func(l, r, pl, pr float64, hasPrev bool) bool {
		if !hasPrev {
			return false
		}
		return pl <= pr && l > r
	}})
	RegisterOperator(Operator{Name: "crosses_below", Eval: func(l, r, pl, pr float64, hasPrev bool) bool {
		if !hasPrev {
			return false
		}
		return pl >= pr && l < r
	}})
}

func registerBuiltinOperands() {
	RegisterOperand(OperandKind{
		Name: "value",
		Parse: func(m map[string]any) (*Operand, error) {
			v, err := asFloat(m["value"])
			if err != nil {
				return nil, fmt.Errorf("value must be a number")
			}
			return &Operand{Kind: "value", Value: v}, nil
		},
		Resolve: func(op *Operand, _ Snapshot) (float64, bool, error) {
			return op.Value, true, nil
		},
	})
	RegisterOperand(OperandKind{
		Name: "price",
		Parse: func(map[string]any) (*Operand, error) {
			return &Operand{Kind: "price"}, nil
		},
		Resolve: func(_ *Operand, snap Snapshot) (float64, bool, error) {
			if math.IsNaN(snap.Price) {
				return 0, false, nil
			}
			return snap.Price, true, nil
		},
	})
	RegisterOperand(OperandKind{
		Name: "indicator",
		Parse: func(m map[string]any) (*Operand, error) {
			indRaw, ok := m["indicator"].(map[string]any)
			if !ok {
				return nil, fmt.Errorf("indicator must be an object")
			}
			ind, err := parseIndicator(indRaw)
			if err != nil {
				return nil, err
			}
			return &Operand{Kind: "indicator", Indicator: ind}, nil
		},
		Resolve: func(op *Operand, snap Snapshot) (float64, bool, error) {
			key := IndicatorKey(op.Indicator)
			v, ok := snap.Indicators[key]
			if !ok || math.IsNaN(v) {
				return 0, false, nil
			}
			return v, true, nil
		},
	})
	RegisterOperand(OperandKind{
		Name: "field",
		Parse: func(m map[string]any) (*Operand, error) {
			f, ok := m["field"].(string)
			if !ok || strings.TrimSpace(f) == "" {
				return nil, fmt.Errorf("field must be a non-empty string (e.g. \"earnings.earnings.0.surprise_prc\")")
			}
			return &Operand{Kind: "field", Field: f}, nil
		},
		Resolve: func(op *Operand, snap Snapshot) (float64, bool, error) {
			if snap.HasField != nil {
				if !snap.HasField[op.Field] {
					return 0, false, nil
				}
				return snap.Fields[op.Field], true, nil
			}
			v, ok := snap.Fields[op.Field]
			return v, ok, nil
		},
	})
	RegisterOperand(OperandKind{
		Name: "news",
		Parse: func(m map[string]any) (*Operand, error) {
			params, ok := m["news"].(map[string]any)
			if !ok {
				return nil, fmt.Errorf(`news must be an empty object: {"news": {}}`)
			}
			if len(params) > 0 {
				return nil, fmt.Errorf(`news takes no parameters: use {"news": {}}`)
			}
			return &Operand{Kind: "news"}, nil
		},
		Resolve: func(_ *Operand, snap Snapshot) (float64, bool, error) {
			if snap.FreshNews {
				return 1, true, nil
			}
			return 0, true, nil
		},
	})
}

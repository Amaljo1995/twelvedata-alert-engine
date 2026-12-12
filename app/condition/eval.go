package condition

import (
	"fmt"
	"math"
)

// Snapshot holds values for one symbol at one moment in time.
type Snapshot struct {
	Symbol string
	Price  float64
	// Indicators keyed by "name|interval|time_period"
	Indicators map[string]float64
	// Fields keyed by path; missing keys mean path does not exist.
	Fields   map[string]float64
	HasField map[string]bool
	// FreshNews is true only while a new news item for Symbol is evaluated.
	FreshNews bool
}

func IndicatorKey(ind *Indicator) string {
	return fmt.Sprintf("%s|%s|%d", ind.Name, ind.Interval, ind.TimePeriod)
}

// State tracks previous comparison outcomes for edge triggers and re-arm.
// Fired is true when the whole condition is currently considered "true" (alert already sent).
type State struct {
	Fired bool
	// PrevTrue for each comparison node path is tracked via PrevComp.
	// We store previous left/right numeric values for cross ops when available.
	PrevLeft  map[string]float64
	PrevRight map[string]float64
	HasPrev   map[string]bool
}

func NewState() *State {
	return &State{
		PrevLeft:  map[string]float64{},
		PrevRight: map[string]float64{},
		HasPrev:   map[string]bool{},
	}
}

// EvalResult is the outcome of evaluating a condition against a snapshot.
type EvalResult struct {
	True   bool
	Values map[string]any
}

// Evaluate returns whether the condition is currently true, and updates state for crosses.
// FireOnce: caller should fire only when True && !state.Fired, then set Fired=true;
// when !True, set Fired=false (re-arm).
func Evaluate(node *Node, snap Snapshot, state *State) (EvalResult, error) {
	if state == nil {
		state = NewState()
	}
	values := map[string]any{}
	ok, err := evalNode(node, snap, state, "root", values)
	return EvalResult{True: ok, Values: values}, err
}

func evalNode(n *Node, snap Snapshot, state *State, path string, values map[string]any) (bool, error) {
	if n == nil {
		return false, fmt.Errorf("nil condition")
	}
	if len(n.All) > 0 {
		for i, c := range n.All {
			ok, err := evalNode(c, snap, state, fmt.Sprintf("%s.all[%d]", path, i), values)
			if err != nil {
				return false, err
			}
			if !ok {
				return false, nil
			}
		}
		return true, nil
	}
	if len(n.Any) > 0 {
		anyTrue := false
		for i, c := range n.Any {
			ok, err := evalNode(c, snap, state, fmt.Sprintf("%s.any[%d]", path, i), values)
			if err != nil {
				return false, err
			}
			if ok {
				anyTrue = true
			}
		}
		return anyTrue, nil
	}
	return evalComparison(n, snap, state, path, values)
}

func evalComparison(n *Node, snap Snapshot, state *State, path string, values map[string]any) (bool, error) {
	left, leftOK, err := resolveOperand(n.Left, snap)
	if err != nil {
		return false, err
	}
	right, rightOK, err := resolveOperand(n.Right, snap)
	if err != nil {
		return false, err
	}
	// Missing field path → every comparison is false.
	if !leftOK || !rightOK {
		updatePrev(state, path, left, right, leftOK && rightOK)
		return false, nil
	}

	values["left"] = left
	values["right"] = right
	if n.Left.Kind == "price" {
		values["price"] = left
	}

	var result bool
	switch n.Op {
	case "gt":
		result = left > right
	case "gte":
		result = left >= right
	case "lt":
		result = left < right
	case "lte":
		result = left <= right
	case "crosses_above":
		if !state.HasPrev[path] {
			result = false
		} else {
			prevL, prevR := state.PrevLeft[path], state.PrevRight[path]
			result = prevL <= prevR && left > right
		}
	case "crosses_below":
		if !state.HasPrev[path] {
			result = false
		} else {
			prevL, prevR := state.PrevLeft[path], state.PrevRight[path]
			result = prevL >= prevR && left < right
		}
	default:
		return false, fmt.Errorf("unknown operator %q", n.Op)
	}
	updatePrev(state, path, left, right, true)
	return result, nil
}

func updatePrev(state *State, path string, left, right float64, ok bool) {
	if !ok {
		return
	}
	state.PrevLeft[path] = left
	state.PrevRight[path] = right
	state.HasPrev[path] = true
}

func resolveOperand(op *Operand, snap Snapshot) (float64, bool, error) {
	if op == nil {
		return 0, false, fmt.Errorf("nil operand")
	}
	switch op.Kind {
	case "value":
		return op.Value, true, nil
	case "price":
		if math.IsNaN(snap.Price) {
			return 0, false, nil
		}
		return snap.Price, true, nil
	case "indicator":
		key := IndicatorKey(op.Indicator)
		v, ok := snap.Indicators[key]
		if !ok || math.IsNaN(v) {
			return 0, false, nil
		}
		return v, true, nil
	case "field":
		if snap.HasField != nil {
			if !snap.HasField[op.Field] {
				return 0, false, nil
			}
			return snap.Fields[op.Field], true, nil
		}
		v, ok := snap.Fields[op.Field]
		return v, ok, nil
	case "news":
		if snap.FreshNews {
			return 1, true, nil
		}
		return 0, true, nil
	default:
		return 0, false, fmt.Errorf("unknown operand kind %q", op.Kind)
	}
}

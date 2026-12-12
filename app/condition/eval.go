package condition

import (
	"fmt"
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
	key := fmt.Sprintf("%s|%s|%d", ind.Name, ind.Interval, ind.TimePeriod)
	if ind.Output != "" {
		key += "|" + ind.Output
	}
	for _, k := range indicatorParams[ind.Name] {
		if v, ok := ind.Params[k]; ok {
			key += fmt.Sprintf("|%s=%g", k, v)
		}
	}
	return key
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
		// Evaluate every child so crosses keep HasPrev even when an earlier
		// sibling is false (no short-circuit of state updates).
		allTrue := true
		for i, c := range n.All {
			ok, err := evalNode(c, snap, state, fmt.Sprintf("%s.all[%d]", path, i), values)
			if err != nil {
				return false, err
			}
			if !ok {
				allTrue = false
			}
		}
		return allTrue, nil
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

	op, ok := lookupOperator(n.Op)
	if !ok {
		return false, fmt.Errorf("unknown operator %q; expected one of: %s", n.Op, expectedOps())
	}
	prevL, prevR := state.PrevLeft[path], state.PrevRight[path]
	result := op.Eval(left, right, prevL, prevR, state.HasPrev[path])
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
	kind, ok := lookupOperand(op.Kind)
	if !ok {
		return 0, false, fmt.Errorf("unknown operand kind %q; expected one of: %s", op.Kind, expectedOperands())
	}
	return kind.Resolve(op, snap)
}

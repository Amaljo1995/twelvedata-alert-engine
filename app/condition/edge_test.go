package condition

import (
	"encoding/json"
	"testing"
)

func baseSnap(price float64) Snapshot {
	return Snapshot{
		Price:      price,
		Indicators: map[string]float64{},
		Fields:     map[string]float64{},
		HasField:   map[string]bool{},
	}
}

func TestNestedAllRequiresEveryBranch(t *testing.T) {
	raw := json.RawMessage(`{
	  "all": [
	    {"all": [
	      {"left":{"price":{}},"op":"gt","right":{"value":10}},
	      {"left":{"price":{}},"op":"lt","right":{"value":100}}
	    ]},
	    {"left":{"price":{}},"op":"gt","right":{"value":0}}
	  ]
	}`)
	node, err := ParseCondition(raw)
	if err != nil {
		t.Fatal(err)
	}
	st := NewState()
	ok, err := Evaluate(node, baseSnap(50), st)
	if err != nil || !ok.True {
		t.Fatalf("mid-range price should satisfy nested all: %v %v", ok.True, err)
	}
	ok, err = Evaluate(node, baseSnap(5), st)
	if err != nil || ok.True {
		t.Fatalf("inner gt 10 should fail: %v %v", ok.True, err)
	}
}

func TestNestedAnyShortCircuitsOnFirstTrue(t *testing.T) {
	raw := json.RawMessage(`{
	  "any": [
	    {"all": [
	      {"left":{"price":{}},"op":"lt","right":{"value":5}},
	      {"left":{"price":{}},"op":"gt","right":{"value":0}}
	    ]},
	    {"left":{"price":{}},"op":"gt","right":{"value":200}}
	  ]
	}`)
	node, err := ParseCondition(raw)
	if err != nil {
		t.Fatal(err)
	}
	st := NewState()
	ok, err := Evaluate(node, baseSnap(3), st)
	if err != nil || !ok.True {
		t.Fatalf("first any branch should match: %v %v", ok.True, err)
	}
	ok, err = Evaluate(node, baseSnap(250), st)
	if err != nil || !ok.True {
		t.Fatalf("second any branch should match: %v %v", ok.True, err)
	}
	ok, err = Evaluate(node, baseSnap(50), st)
	if err != nil || ok.True {
		t.Fatalf("no branch should match mid price: %v %v", ok.True, err)
	}
}

func TestMissingFieldOnNestedComparison(t *testing.T) {
	raw := json.RawMessage(`{
	  "all": [
	    {"left":{"price":{}},"op":"gt","right":{"value":0}},
	    {"left":{"field":"fundamentals.pe"},"op":"lt","right":{"value":20}}
	  ]
	}`)
	node, err := ParseCondition(raw)
	if err != nil {
		t.Fatal(err)
	}
	st := NewState()
	snap := baseSnap(10)
	snap.HasField["fundamentals.pe"] = false
	ok, err := Evaluate(node, snap, st)
	if err != nil || ok.True {
		t.Fatalf("missing nested field must make all false: %v %v", ok.True, err)
	}
}

func TestCrossesBelowWithoutPrevNeverFires(t *testing.T) {
	node, err := ParseCondition(json.RawMessage(`{"left":{"price":{}},"op":"crosses_below","right":{"value":50}}`))
	if err != nil {
		t.Fatal(err)
	}
	st := NewState()
	ok, err := Evaluate(node, baseSnap(40), st)
	if err != nil || ok.True {
		t.Fatalf("first tick cannot cross below: %v %v", ok.True, err)
	}
}

func TestGtLtRearmsAfterConditionGoesFalse(t *testing.T) {
	// Simulates engine re-arm: after !True, same comparison can become true again on a later tick.
	node, err := ParseCondition(json.RawMessage(`{"left":{"price":{}},"op":"gt","right":{"value":100}}`))
	if err != nil {
		t.Fatal(err)
	}
	st := NewState()
	fired := false
	eval := func(price float64) bool {
		res, err := Evaluate(node, baseSnap(price), st)
		if err != nil {
			t.Fatal(err)
		}
		shouldFire := res.True && !fired
		if !res.True {
			fired = false
		}
		if shouldFire {
			fired = true
		}
		return shouldFire
	}
	if eval(110) {
		// first fire
	} else {
		t.Fatal("expected first crossing above 100 to fire")
	}
	if eval(110) {
		t.Fatal("should not fire again while still true")
	}
	if eval(90) {
		t.Fatal("below threshold should not fire")
	}
	if !eval(110) {
		t.Fatal("re-armed gt should fire again after dip below")
	}
}

func TestLteFallsThroughAfterStrictGt(t *testing.T) {
	node, err := ParseCondition(json.RawMessage(`{"left":{"price":{}},"op":"lte","right":{"value":100}}`))
	if err != nil {
		t.Fatal(err)
	}
	st := NewState()
	res, err := Evaluate(node, baseSnap(100), st)
	if err != nil || !res.True {
		t.Fatalf("lte at boundary: %v %v", res.True, err)
	}
	res, err = Evaluate(node, baseSnap(101), st)
	if err != nil || res.True {
		t.Fatalf("lte should be false above: %v %v", res.True, err)
	}
	res, err = Evaluate(node, baseSnap(100), st)
	if err != nil || !res.True {
		t.Fatalf("lte should be true again after re-arm path: %v %v", res.True, err)
	}
}

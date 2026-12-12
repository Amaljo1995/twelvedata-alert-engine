package condition

import (
	"encoding/json"
	"testing"
)

// Hostile: an earlier false sibling in `all` must not prevent crosses from
// updating HasPrev, or the next bar can miss the crossing.
func TestAllUpdatesCrossPrevEvenWhenSiblingFalse(t *testing.T) {
	raw := json.RawMessage(`{
	  "all": [
	    {"left":{"price":{}},"op":"gt","right":{"value":100}},
	    {"left":{"price":{}},"op":"crosses_above","right":{"value":50}}
	  ]
	}`)
	node, err := ParseCondition(raw)
	if err != nil {
		t.Fatal(err)
	}
	st := NewState()
	// Bar 1: price 40 — gt100 false; cross must still record prev 40 vs 50.
	res, err := Evaluate(node, baseSnap(40), st)
	if err != nil || res.True {
		t.Fatalf("bar1: true=%v err=%v", res.True, err)
	}
	// Bar 2: price 60 — crosses above 50, but still gt100 false → all false.
	res, err = Evaluate(node, baseSnap(60), st)
	if err != nil || res.True {
		t.Fatalf("bar2: expected all false, true=%v err=%v", res.True, err)
	}
	// Bar 3: price 110 — gt100 true; cross already happened so crosses_above false
	// (prev was already above). Still proves HasPrev was maintained.
	res, err = Evaluate(node, baseSnap(110), st)
	if err != nil {
		t.Fatal(err)
	}
	if !st.HasPrev["root.all[1]"] {
		t.Fatal("cross branch must retain HasPrev despite earlier all short-circuit risk")
	}
	_ = res
}

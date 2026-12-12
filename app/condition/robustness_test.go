package condition

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDeepNestedAllAnyThreeLevels(t *testing.T) {
	raw := json.RawMessage(`{
	  "all": [
	    {"any": [
	      {"all": [
	        {"left":{"price":{}},"op":"gte","right":{"value":10}},
	        {"left":{"price":{}},"op":"lte","right":{"value":20}}
	      ]},
	      {"left":{"price":{}},"op":"gt","right":{"value":1000}}
	    ]},
	    {"left":{"price":{}},"op":"lt","right":{"value":50}}
	  ]
	}`)
	node, err := ParseCondition(raw)
	if err != nil {
		t.Fatal(err)
	}
	st := NewState()
	ok, err := Evaluate(node, baseSnap(15), st)
	if err != nil || !ok.True {
		t.Fatalf("15 should pass deep nest: %v %v", ok.True, err)
	}
	ok, err = Evaluate(node, baseSnap(40), st)
	if err != nil || ok.True {
		t.Fatalf("40 fails inner band and outer lt still true but any fails: %v %v", ok.True, err)
	}
	ok, err = Evaluate(node, baseSnap(2000), st)
	if err != nil || ok.True {
		t.Fatalf("2000 fails outer lt 50: %v %v", ok.True, err)
	}
}

func TestAllOperatorsAgainstConstants(t *testing.T) {
	cases := []struct {
		op   string
		prev float64
		cur  float64
		rhs  float64
		want bool
	}{
		{"gt", 0, 11, 10, true},
		{"gt", 0, 10, 10, false},
		{"gte", 0, 10, 10, true},
		{"lt", 0, 9, 10, true},
		{"lte", 0, 10, 10, true},
		{"crosses_above", 9, 11, 10, true},
		{"crosses_above", 11, 12, 10, false},
		{"crosses_below", 11, 9, 10, true},
		{"crosses_below", 9, 8, 10, false},
	}
	for _, tc := range cases {
		raw, _ := json.Marshal(map[string]any{
			"left":  map[string]any{"price": map[string]any{}},
			"op":    tc.op,
			"right": map[string]any{"value": tc.rhs},
		})
		node, err := ParseCondition(raw)
		if err != nil {
			t.Fatalf("%s parse: %v", tc.op, err)
		}
		st := NewState()
		if strings.HasPrefix(tc.op, "crosses") {
			if _, err := Evaluate(node, baseSnap(tc.prev), st); err != nil {
				t.Fatal(err)
			}
		}
		res, err := Evaluate(node, baseSnap(tc.cur), st)
		if err != nil {
			t.Fatal(err)
		}
		if res.True != tc.want {
			t.Fatalf("%s prev=%v cur=%v rhs=%v: got %v want %v", tc.op, tc.prev, tc.cur, tc.rhs, res.True, tc.want)
		}
	}
}

func TestUnknownOperatorListsExpected(t *testing.T) {
	_, err := ParseCondition(json.RawMessage(`{"left":{"price":{}},"op":"between","right":{"value":1}}`))
	if err == nil || !strings.Contains(err.Error(), "unknown operator") || !strings.Contains(err.Error(), "gt") {
		t.Fatalf("want helpful operator error, got %v", err)
	}
}

func TestUnknownOperandListsExpected(t *testing.T) {
	_, err := ParseCondition(json.RawMessage(`{"left":{"vibes":{}},"op":"gt","right":{"value":1}}`))
	if err == nil || !strings.Contains(err.Error(), "unknown operand") || !strings.Contains(err.Error(), "price") {
		t.Fatalf("want helpful operand error, got %v", err)
	}
}

func TestRegistryExposesBuiltins(t *testing.T) {
	ops := KnownOperators()
	if len(ops) < 6 {
		t.Fatalf("operators=%v", ops)
	}
	kinds := KnownOperands()
	for _, need := range []string{"value", "price", "indicator", "field", "news"} {
		found := false
		for _, k := range kinds {
			if k == need {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing operand %s in %v", need, kinds)
		}
	}
}

func TestFieldVsPriceIsolationBySymbolSnapshot(t *testing.T) {
	// Same rule shape, different snapshots (as if different symbols).
	raw := json.RawMessage(`{"left":{"field":"earnings.surprise"},"op":"gt","right":{"value":0}}`)
	node, err := ParseCondition(raw)
	if err != nil {
		t.Fatal(err)
	}
	aapl := Snapshot{
		Symbol: "AAPL", Fields: map[string]float64{"earnings.surprise": 5}, HasField: map[string]bool{"earnings.surprise": true},
	}
	spy := Snapshot{
		Symbol: "SPY", Fields: map[string]float64{}, HasField: map[string]bool{},
	}
	st := NewState()
	ok, _ := Evaluate(node, aapl, st)
	if !ok.True {
		t.Fatal("AAPL with surprise should fire")
	}
	st2 := NewState()
	ok, _ = Evaluate(node, spy, st2)
	if ok.True {
		t.Fatal("SPY missing field must be false")
	}
}

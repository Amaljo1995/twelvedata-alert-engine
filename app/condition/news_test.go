package condition

import (
	"encoding/json"
	"testing"
)

func TestParseNewsOperand(t *testing.T) {
	node, err := ParseCondition(json.RawMessage(`{"all":[
		{"left":{"news":{}},"op":"gt","right":{"value":0}},
		{"left":{"price":{}},"op":"gt","right":{"value":1}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if !node.UsesNews() {
		t.Fatal("UsesNews should be true")
	}
	plain, err := ParseCondition(json.RawMessage(`{"left":{"price":{}},"op":"gt","right":{"value":1}}`))
	if err != nil {
		t.Fatal(err)
	}
	if plain.UsesNews() {
		t.Fatal("UsesNews should be false for a price rule")
	}
}

func TestParseNewsOperandRejectsBadShapes(t *testing.T) {
	for _, raw := range []string{
		`{"left":{"news":true},"op":"gt","right":{"value":0}}`,
		`{"left":{"news":{"keyword":"x"}},"op":"gt","right":{"value":0}}`,
	} {
		if _, err := ParseCondition(json.RawMessage(raw)); err == nil {
			t.Fatalf("expected error for %s", raw)
		}
	}
}

func TestNewsOperandIsAPulse(t *testing.T) {
	node, err := ParseCondition(json.RawMessage(`{"left":{"news":{}},"op":"gt","right":{"value":0}}`))
	if err != nil {
		t.Fatal(err)
	}
	st := NewState()
	snap := Snapshot{Symbol: "AAPL", Indicators: map[string]float64{}, Fields: map[string]float64{}, HasField: map[string]bool{}}

	if res, _ := Evaluate(node, snap, st); res.True {
		t.Fatal("no fresh news must be false")
	}
	snap.FreshNews = true
	if res, _ := Evaluate(node, snap, st); !res.True {
		t.Fatal("fresh news must be true")
	}
}

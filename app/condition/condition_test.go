package condition

import (
	"encoding/json"
	"testing"
)

func TestParseUnsupportedInterval(t *testing.T) {
	raw := json.RawMessage(`{"left":{"indicator":{"name":"rsi","interval":"13min","time_period":14}},"op":"lt","right":{"value":30}}`)
	_, err := ParseCondition(raw)
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestParseUnknownOp(t *testing.T) {
	raw := json.RawMessage(`{"left":{"price":{}},"op":"between","right":{"value":1}}`)
	_, err := ParseCondition(raw)
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestCrossesAboveEdge(t *testing.T) {
	node, err := ParseCondition(json.RawMessage(`{"left":{"price":{}},"op":"crosses_above","right":{"value":100}}`))
	if err != nil {
		t.Fatal(err)
	}
	st := NewState()
	snap := Snapshot{Price: 99, Indicators: map[string]float64{}, Fields: map[string]float64{}, HasField: map[string]bool{}}
	res, err := Evaluate(node, snap, st)
	if err != nil || res.True {
		t.Fatalf("first tick below should not fire: %v %v", res.True, err)
	}
	snap.Price = 101
	res, err = Evaluate(node, snap, st)
	if err != nil || !res.True {
		t.Fatalf("crossing should be true: %v %v", res.True, err)
	}
}

func TestCrossesAboveNoPrevNotCrossing(t *testing.T) {
	node, err := ParseCondition(json.RawMessage(`{"left":{"price":{}},"op":"crosses_above","right":{"value":0}}`))
	if err != nil {
		t.Fatal(err)
	}
	st := NewState()
	res, err := Evaluate(node, Snapshot{Price: 100, Indicators: map[string]float64{}, Fields: map[string]float64{}, HasField: map[string]bool{}}, st)
	if err != nil {
		t.Fatal(err)
	}
	if res.True {
		t.Fatal("no previous tick must not count as crossing")
	}
}

func TestMissingFieldIsFalse(t *testing.T) {
	node, err := ParseCondition(json.RawMessage(`{"left":{"field":"earnings.earnings.0.surprise_prc"},"op":"gt","right":{"value":0}}`))
	if err != nil {
		t.Fatal(err)
	}
	st := NewState()
	res, err := Evaluate(node, Snapshot{Price: 1, Indicators: map[string]float64{}, Fields: map[string]float64{}, HasField: map[string]bool{"earnings.earnings.0.surprise_prc": false}}, st)
	if err != nil {
		t.Fatal(err)
	}
	if res.True {
		t.Fatal("missing field must be false")
	}
}

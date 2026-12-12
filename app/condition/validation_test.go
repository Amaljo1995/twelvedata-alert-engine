package condition

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseUnknownIndicatorName(t *testing.T) {
	raw := json.RawMessage(`{"left":{"indicator":{"name":"foo","interval":"1day","time_period":14}},"op":"lt","right":{"value":30}}`)
	_, err := ParseCondition(raw)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "indicator.name") || !strings.Contains(err.Error(), "foo") {
		t.Fatalf("error should name field and indicator: %v", err)
	}
}

func TestParseTimePeriodZeroOrNegative(t *testing.T) {
	cases := []string{
		`{"left":{"indicator":{"name":"rsi","interval":"1day","time_period":0}},"op":"lt","right":{"value":30}}`,
		`{"left":{"indicator":{"name":"rsi","interval":"5min","time_period":-1}},"op":"lt","right":{"value":30}}`,
	}
	for _, c := range cases {
		_, err := ParseCondition(json.RawMessage(c))
		if err == nil || !strings.Contains(err.Error(), "time_period") {
			t.Fatalf("expected time_period error, got %v for %s", err, c)
		}
	}
}

func TestParseOperandMultipleKeys(t *testing.T) {
	raw := json.RawMessage(`{"left":{"price":{},"value":1},"op":"gt","right":{"value":0}}`)
	_, err := ParseCondition(raw)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "exactly one key") {
		t.Fatalf("got %v", err)
	}
}

func TestParseBothAllAndAny(t *testing.T) {
	raw := json.RawMessage(`{"all":[{"left":{"price":{}},"op":"gt","right":{"value":0}}],"any":[{"left":{"price":{}},"op":"lt","right":{"value":1}}]}`)
	_, err := ParseCondition(raw)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "all") || !strings.Contains(err.Error(), "any") {
		t.Fatalf("got %v", err)
	}
}

func TestParseKnownIndicatorsStillOK(t *testing.T) {
	raw := json.RawMessage(`{"left":{"indicator":{"name":"rsi","interval":"5min","time_period":14}},"op":"lt","right":{"value":30}}`)
	if _, err := ParseCondition(raw); err != nil {
		t.Fatal(err)
	}
}

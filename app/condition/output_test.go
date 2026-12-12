package condition

import (
	"encoding/json"
	"strings"
	"testing"
)

func parseInd(t *testing.T, ind string) (*Indicator, error) {
	t.Helper()
	n, err := ParseCondition(json.RawMessage(`{"left":{"indicator":` + ind + `},"op":"gt","right":{"value":0}}`))
	if err != nil {
		return nil, err
	}
	return n.Left.Indicator, nil
}

func TestIndicatorOutputDefaultsAndValidation(t *testing.T) {
	for ind, want := range map[string]string{
		`{"name":"macd","interval":"1min"}`:                                          "macd",
		`{"name":"macd","interval":"1min","output":"macd_signal"}`:                   "macd_signal",
		`{"name":"macd","interval":"1min","output":"macd_hist"}`:                     "macd_hist",
		`{"name":"bbands","interval":"1min","time_period":20}`:                       "upper_band",
		`{"name":"bbands","interval":"1min","time_period":20,"output":"lower_band"}`: "lower_band",
		`{"name":"rsi","interval":"1min","time_period":14}`:                          "",
	} {
		got, err := parseInd(t, ind)
		if err != nil {
			t.Fatalf("%s: %v", ind, err)
		}
		if got.Output != want {
			t.Fatalf("%s: output=%q want %q", ind, got.Output, want)
		}
	}
	for _, ind := range []string{
		`{"name":"macd","interval":"1min","output":"macd_signall"}`,
		`{"name":"bbands","interval":"1min","time_period":20,"output":"mid_band"}`,
		`{"name":"rsi","interval":"1min","time_period":14,"output":"macd"}`,
		`{"name":"macd","interval":"1min","output":7}`,
	} {
		if _, err := parseInd(t, ind); err == nil || !strings.Contains(err.Error(), "output") {
			t.Fatalf("%s: want output error, got %v", ind, err)
		}
	}
}

func TestIndicatorKeyDistinguishesOutputAndParams(t *testing.T) {
	a, _ := parseInd(t, `{"name":"macd","interval":"1min"}`)
	b, _ := parseInd(t, `{"name":"macd","interval":"1min","output":"macd_signal"}`)
	c, _ := parseInd(t, `{"name":"macd","interval":"1min","fast_period":5,"slow_period":13,"signal_period":4}`)
	if IndicatorKey(a) == IndicatorKey(b) || IndicatorKey(a) == IndicatorKey(c) {
		t.Fatalf("keys collide: %s %s %s", IndicatorKey(a), IndicatorKey(b), IndicatorKey(c))
	}
}

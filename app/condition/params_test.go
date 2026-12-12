package condition

import (
	"strconv"
	"strings"
	"testing"
)

// A missing time_period takes Twelve Data's default, so the rule matches the
// same API values as one that spells the default out.
func TestIndicatorTimePeriodDefaults(t *testing.T) {
	for name, want := range map[string]int{"sma": 9, "ema": 9, "rsi": 14, "roc": 9, "bbands": 20} {
		got, err := parseInd(t, `{"name":"`+name+`","interval":"1day"}`)
		if err != nil {
			t.Fatalf("%s without time_period: %v", name, err)
		}
		if got.TimePeriod != want {
			t.Fatalf("%s: time_period=%d want %d", name, got.TimePeriod, want)
		}
		explicit, err := parseInd(t, `{"name":"`+name+`","interval":"1day","time_period":`+strconv.Itoa(want)+`}`)
		if err != nil {
			t.Fatal(err)
		}
		if IndicatorKey(got) != IndicatorKey(explicit) {
			t.Fatalf("%s: key %q differs from explicit default %q", name, IndicatorKey(got), IndicatorKey(explicit))
		}
	}
	macd, err := parseInd(t, `{"name":"macd","interval":"1min"}`)
	if err != nil || macd.TimePeriod != 0 {
		t.Fatalf("macd: time_period=%d err=%v", macd.TimePeriod, err)
	}
}

// Keys the engine would ignore are rejected, so a typo can't silently fall
// back to a default.
func TestIndicatorUnknownKeysRejected(t *testing.T) {
	for ind, field := range map[string]string{
		`{"name":"rsi","interval":"1min","timeperiod":5}`:                                  "indicator.timeperiod",
		`{"name":"sma","interval":"1min","time_period":5,"sd":2}`:                          "indicator.sd",
		`{"name":"rsi","interval":"1min","fast_period":5}`:                                 "indicator.fast_period",
		`{"name":"sma","interval":"1min","series_type":"open"}`:                            "indicator.series_type",
		`{"name":"bbands","interval":"1min","ma_type":"EMA"}`:                              "indicator.ma_type",
		`{"name":"sma","interval":"1min","ma_type":"SMA"}`:                                 "indicator.ma_type",
		`{"name":"macd","interval":"1min","output":"macd_signal","signal":4}`:              "indicator.signal",
		`{"name":"bbands","interval":"1min","time_period":20,"output":"upper_band","x":1}`: "indicator.x",
	} {
		_, err := parseInd(t, ind)
		if err == nil || !strings.Contains(err.Error(), field) {
			t.Fatalf("%s: want error naming %s, got %v", ind, field, err)
		}
	}
	for _, ind := range []string{
		`{"name":"sma","interval":"1min","series_type":"close"}`,
		`{"name":"bbands","interval":"1min","sd":1.5,"ma_type":"SMA"}`,
		`{"name":"macd","interval":"1min","fast_period":5,"slow_period":13,"signal_period":4}`,
	} {
		if _, err := parseInd(t, ind); err != nil {
			t.Fatalf("%s: %v", ind, err)
		}
	}
}

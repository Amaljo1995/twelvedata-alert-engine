package condition

import (
	"fmt"
	"strings"
)

// SupportedIndicatorNames are the price-based stream/daily indicators we compute.
var SupportedIndicatorNames = map[string]bool{
	"sma": true, "ema": true, "rsi": true, "macd": true, "bbands": true, "roc": true,
}

func expectedIndicatorNames() string {
	return "sma, ema, rsi, macd, bbands, roc"
}

// defaultTimePeriod is Twelve Data's time_period when a request omits it.
var defaultTimePeriod = map[string]int{"sma": 9, "ema": 9, "rsi": 14, "roc": 9, "bbands": 20}

// indicatorFixedParams are Twelve Data parameters we accept only at the value
// the engine computes with (the API default).
var indicatorFixedParams = map[string]map[string]string{
	"series_type": {"*": "close"},
	"ma_type":     {"bbands": "sma"},
}

// checkIndicatorKeys rejects keys the engine would otherwise ignore, so a
// misspelt parameter can't silently fall back to a default.
func checkIndicatorKeys(name string, m map[string]any) error {
	for k, v := range m {
		switch k {
		case "name", "interval", "time_period", "output":
			continue
		}
		if containsKey(indicatorParams[name], k) {
			continue
		}
		if fixed, ok := indicatorFixedParams[k]; ok {
			want, ok := fixed[name]
			if !ok {
				want, ok = fixed["*"]
			}
			if ok {
				if s, isStr := v.(string); isStr && strings.EqualFold(s, want) {
					continue
				}
				return fmt.Errorf("indicator.%s: only %q is supported", k, want)
			}
		}
		allowed := append([]string{"name", "interval", "time_period", "output"}, indicatorParams[name]...)
		return fmt.Errorf("indicator.%s is not a %s parameter; expected one of: %s", k, name, strings.Join(allowed, ", "))
	}
	return nil
}

func containsKey(keys []string, k string) bool {
	for _, x := range keys {
		if x == k {
			return true
		}
	}
	return false
}

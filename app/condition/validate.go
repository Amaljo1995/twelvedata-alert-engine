package condition

import "strings"

// SupportedIndicatorNames are the price-based stream/daily indicators we compute.
var SupportedIndicatorNames = map[string]bool{
	"sma": true, "ema": true, "rsi": true, "macd": true, "bbands": true, "roc": true,
}

func expectedIndicatorNames() string {
	return "sma, ema, rsi, macd, bbands, roc"
}

func indicatorNeedsTimePeriod(name string) bool {
	switch strings.ToLower(name) {
	case "sma", "ema", "rsi", "roc", "bbands":
		return true
	default:
		return false
	}
}

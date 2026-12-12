package market

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
)

type Candle struct {
	Date   string
	Close  float64
	RSI14  float64
	HasRSI bool
	SMA20  float64
	HasSMA bool
}

type LocalStore struct {
	Candles  map[string][]Candle
	Earnings map[string]any
}

func LoadLocalCandles(path string) (*LocalStore, error) {
	b, err := os.ReadFile(filepath.Clean(path)) // #nosec G304 -- operator-configured CANDLES_PATH
	if err != nil {
		return nil, err
	}
	var raw struct {
		Candles  map[string][]map[string]any `json:"candles"`
		Earnings map[string]any              `json:"earnings"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, err
	}
	out := &LocalStore{
		Candles:  map[string][]Candle{},
		Earnings: raw.Earnings,
	}
	for sym, rows := range raw.Candles {
		var list []Candle
		for _, row := range rows {
			c := Candle{Date: fmt.Sprint(row["datetime"])}
			if c.Date == "" || c.Date == "<nil>" {
				c.Date = fmt.Sprint(row["date"])
			}
			c.Close, _ = toFloat(row["close"])
			if v, ok := row["rsi_14"]; ok {
				c.RSI14, _ = toFloat(v)
				c.HasRSI = true
			}
			if v, ok := row["sma_20"]; ok {
				c.SMA20, _ = toFloat(v)
				c.HasSMA = true
			}
			list = append(list, c)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Date < list[j].Date })
		out.Candles[sym] = list
	}
	return out, nil
}

func toFloat(v any) (float64, error) {
	switch n := v.(type) {
	case float64:
		return n, nil
	case string:
		return strconv.ParseFloat(n, 64)
	case json.Number:
		return n.Float64()
	case int:
		return float64(n), nil
	default:
		return 0, fmt.Errorf("not a float")
	}
}

// FieldValue resolves paths like earnings.earnings.0.surprise_prc against a JSON object.
func FieldValue(root any, path string) (float64, bool) {
	parts := splitPath(path)
	cur := root
	for _, p := range parts {
		switch node := cur.(type) {
		case map[string]any:
			var ok bool
			cur, ok = node[p]
			if !ok {
				return 0, false
			}
		case []any:
			idx, err := strconv.Atoi(p)
			if err != nil || idx < 0 || idx >= len(node) {
				return 0, false
			}
			cur = node[idx]
		default:
			return 0, false
		}
	}
	f, err := toFloat(cur)
	if err != nil {
		return 0, false
	}
	return f, true
}

func splitPath(path string) []string {
	var parts []string
	cur := ""
	for _, ch := range path {
		if ch == '.' {
			if cur != "" {
				parts = append(parts, cur)
				cur = ""
			}
			continue
		}
		cur += string(ch)
	}
	if cur != "" {
		parts = append(parts, cur)
	}
	return parts
}

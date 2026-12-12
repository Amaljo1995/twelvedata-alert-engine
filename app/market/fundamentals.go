package market

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// FundamentalsTTL bounds how stale a fundamentals response may get: the spec
// requires fundamentals no older than one day.
const FundamentalsTTL = 24 * time.Hour

const fundamentalsCacheEntries = 20000

// Fundamentals returns the decoded response of a fundamentals endpoint
// (statistics, earnings, income_statement, balance_sheet, ...) for symbol.
// A nil result with a nil error means the data does not exist for the symbol.
// API responses are cached per endpoint+symbol for FundamentalsTTL, so repeated
// backtests and daily evaluations spend one credit per endpoint per day.
func (c *Client) Fundamentals(ctx context.Context, endpoint, symbol string) (any, error) {
	if v, ok := c.localFundamentals(endpoint, symbol); ok {
		return v, nil
	}
	if c.apiKey == "" {
		return nil, fmt.Errorf("TWELVEDATA_API_KEY not set")
	}
	key := endpoint + "|" + symbol
	return c.fundamentals.GetOrLoad(ctx, key, func(ctx context.Context) (any, bool, error) {
		return c.fetchFundamentals(ctx, endpoint, symbol)
	})
}

// FundamentalField resolves a rule `field` path such as
// "earnings.earnings.0.surprise_prc": the first segment is the endpoint, the
// rest is the path inside its response, numbers index arrays (0 = latest report).
// ok is false when the path does not exist for the symbol.
func (c *Client) FundamentalField(ctx context.Context, symbol, path string) (float64, bool, error) {
	endpoint := strings.SplitN(path, ".", 2)[0]
	raw, err := c.Fundamentals(ctx, endpoint, symbol)
	if err != nil || raw == nil {
		return 0, false, err
	}
	v, ok := ResolveField(endpoint, raw, path)
	return v, ok, nil
}

// ResolveField looks path up in the response of endpoint. Most responses wrap
// their data in a key named after the endpoint, and the spec writes paths both
// with that key ("earnings.earnings.0.surprise_prc") and without it
// ("statistics.valuations_metrics.trailing_pe" for {"statistics": {"valuations_metrics": ...}}),
// so the path is tried as written first and then inside the wrapper.
func ResolveField(endpoint string, raw any, path string) (float64, bool) {
	if v, ok := FieldValue(map[string]any{endpoint: raw}, path); ok {
		return v, true
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return 0, false
	}
	inner, ok := m[endpoint]
	if !ok {
		return 0, false
	}
	return FieldValue(map[string]any{endpoint: inner}, path)
}

func (c *Client) FundamentalsCacheStats() CacheStats {
	return c.fundamentals.Stats()
}

// localFundamentals serves earnings from the eval fixture file. A fixture
// symbol without an earnings entry (an ETF such as SPY) has no earnings.
func (c *Client) localFundamentals(endpoint, symbol string) (any, bool) {
	if c.local == nil || endpoint != "earnings" {
		return nil, false
	}
	if v, ok := c.local.Earnings[symbol]; ok {
		return v, true
	}
	if _, fixture := c.local.Candles[symbol]; fixture {
		return nil, true
	}
	return nil, false
}

// fetchFundamentals calls the API, waiting for the next minute on 429. Data
// errors from the API (unknown symbol, no earnings for an ETF) are a stable
// "missing" answer and are cached like data; server errors are not.
func (c *Client) fetchFundamentals(ctx context.Context, endpoint, symbol string) (any, bool, error) {
	for {
		c.credits.Take(1)
		u, _ := url.Parse(c.baseURL + "/" + url.PathEscape(endpoint))
		q := u.Query()
		q.Set("symbol", symbol)
		q.Set("apikey", c.apiKey)
		u.RawQuery = q.Encode()
		raw, err := c.getJSON(ctx, u.String())
		if err != nil {
			return nil, false, err
		}
		if is429(raw) {
			if c.credits != nil {
				c.credits.NoteRateLimit()
			}
			if err := ctx.Err(); err != nil {
				return nil, false, err
			}
			c.waitNextMinuteContext(ctx)
			continue
		}
		if m, ok := raw.(map[string]any); ok {
			if st, _ := m["status"].(string); st == "error" {
				code, _ := m["code"].(float64)
				c.log.Warn("fundamentals unavailable", "endpoint", endpoint, "symbol", symbol, "code", code, "message", m["message"])
				return nil, code < 500, nil
			}
		}
		return raw, true, nil
	}
}

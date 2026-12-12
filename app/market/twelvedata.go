package market

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Client struct {
	apiKey  string
	baseURL string
	http    *http.Client
	credits *CreditLimiter
	local   *LocalStore
	log     *slog.Logger
}

func NewClient(apiKey string, credits *CreditLimiter, local *LocalStore, log *slog.Logger) *Client {
	return &Client{
		apiKey:  apiKey,
		baseURL: "https://api.twelvedata.com",
		http:    &http.Client{Timeout: 30 * time.Second},
		credits: credits,
		local:   local,
		log:     log,
	}
}

type TimeSeriesValue struct {
	Datetime string
	Close    float64
}

func (c *Client) HasAPIKey() bool { return c.apiKey != "" }

// DailySeries returns closed daily candles oldest→newest. Prefer local store when present.
func (c *Client) DailySeries(ctx context.Context, symbol string, outputSize int) ([]TimeSeriesValue, error) {
	if c.local != nil {
		if rows, ok := c.local.Candles[symbol]; ok && len(rows) > 0 {
			out := make([]TimeSeriesValue, 0, len(rows))
			for _, r := range rows {
				out = append(out, TimeSeriesValue{Datetime: r.Date, Close: r.Close})
			}
			if outputSize > 0 && len(out) > outputSize {
				out = out[len(out)-outputSize:]
			}
			return out, nil
		}
	}
	return c.fetchTimeSeries(ctx, symbol, "1day", outputSize)
}

func (c *Client) IndicatorSeries(ctx context.Context, symbol, name, interval string, timePeriod, outputSize int) ([]TimeSeriesValue, error) {
	// Local candles only ship rsi_14 and sma_20 for 1day.
	if c.local != nil && interval == "1day" {
		if rows, ok := c.local.Candles[symbol]; ok {
			out := make([]TimeSeriesValue, 0, len(rows))
			for _, r := range rows {
				switch {
				case name == "rsi" && timePeriod == 14 && r.HasRSI:
					out = append(out, TimeSeriesValue{Datetime: r.Date, Close: r.RSI14})
				case name == "sma" && timePeriod == 20 && r.HasSMA:
					out = append(out, TimeSeriesValue{Datetime: r.Date, Close: r.SMA20})
				}
			}
			if len(out) > 0 {
				if outputSize > 0 && len(out) > outputSize {
					out = out[len(out)-outputSize:]
				}
				return out, nil
			}
		}
	}
	return c.fetchIndicator(ctx, symbol, name, interval, timePeriod, outputSize)
}

func (c *Client) Fundamentals(ctx context.Context, endpoint, symbol string) (any, error) {
	// Local earnings for public evals.
	if c.local != nil && endpoint == "earnings" {
		if v, ok := c.local.Earnings[symbol]; ok {
			return v, nil
		}
		return nil, nil
	}
	if c.apiKey == "" {
		return nil, fmt.Errorf("TWELVEDATA_API_KEY not set")
	}
	c.credits.Take(1)
	u, _ := url.Parse(c.baseURL + "/" + endpoint)
	q := u.Query()
	q.Set("symbol", symbol)
	q.Set("apikey", c.apiKey)
	u.RawQuery = q.Encode()
	return c.getJSON(ctx, u.String())
}

// TimeSeries fetches closed candles for an interval (uses credits).
func (c *Client) TimeSeries(ctx context.Context, symbol, interval string, outputSize int) ([]TimeSeriesValue, error) {
	return c.fetchTimeSeries(ctx, symbol, interval, outputSize)
}

func (c *Client) fetchTimeSeries(ctx context.Context, symbol, interval string, outputSize int) ([]TimeSeriesValue, error) {
	if c.apiKey == "" {
		return nil, fmt.Errorf("no local candles for %s and TWELVEDATA_API_KEY not set", symbol)
	}
	for {
		c.credits.Take(1)
		u, _ := url.Parse(c.baseURL + "/time_series")
		q := u.Query()
		q.Set("symbol", symbol)
		q.Set("interval", interval)
		q.Set("outputsize", strconv.Itoa(outputSize))
		q.Set("order", "ASC")
		q.Set("apikey", c.apiKey)
		u.RawQuery = q.Encode()
		raw, err := c.getJSON(ctx, u.String())
		if err != nil {
			return nil, err
		}
		if is429(raw) {
			c.waitNextMinute()
			continue
		}
		return parseSeries(raw)
	}
}

func (c *Client) fetchIndicator(ctx context.Context, symbol, name, interval string, timePeriod, outputSize int) ([]TimeSeriesValue, error) {
	if c.apiKey == "" {
		return nil, fmt.Errorf("no local indicator data for %s %s and TWELVEDATA_API_KEY not set", symbol, name)
	}
	for {
		c.credits.Take(1)
		u, _ := url.Parse(c.baseURL + "/" + name)
		q := u.Query()
		q.Set("symbol", symbol)
		q.Set("interval", interval)
		if timePeriod > 0 {
			q.Set("time_period", strconv.Itoa(timePeriod))
		}
		q.Set("outputsize", strconv.Itoa(outputSize))
		q.Set("order", "ASC")
		q.Set("apikey", c.apiKey)
		u.RawQuery = q.Encode()
		raw, err := c.getJSON(ctx, u.String())
		if err != nil {
			return nil, err
		}
		if is429(raw) {
			c.waitNextMinute()
			continue
		}
		return parseSeries(raw)
	}
}

func (c *Client) getJSON(ctx context.Context, rawURL string) (any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode == 429 {
		return map[string]any{"code": 429}, nil
	}
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	return v, nil
}

func (c *Client) waitNextMinute() {
	now := time.Now().UTC()
	next := now.Truncate(time.Minute).Add(time.Minute)
	wait := time.Until(next) + 50*time.Millisecond
	c.log.Warn("credit budget exhausted, waiting for next minute", "wait", wait.String())
	time.Sleep(wait)
}

func is429(raw any) bool {
	m, ok := raw.(map[string]any)
	if !ok {
		return false
	}
	if code, ok := m["code"]; ok {
		switch v := code.(type) {
		case float64:
			return int(v) == 429
		case int:
			return v == 429
		}
	}
	if st, ok := m["status"].(string); ok && st == "error" {
		msg, _ := m["message"].(string)
		// Twelve Data sometimes returns credit errors without HTTP 429.
		if containsCredit(msg) {
			return true
		}
	}
	return false
}

func containsCredit(msg string) bool {
	l := strings.ToLower(msg)
	return strings.Contains(l, "api credits") || strings.Contains(l, "run out of") || strings.Contains(l, "429")
}

func parseSeries(raw any) ([]TimeSeriesValue, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("unexpected series response")
	}
	if st, _ := m["status"].(string); st == "error" {
		return nil, fmt.Errorf("api error: %v", m["message"])
	}
	vals, ok := m["values"].([]any)
	if !ok {
		return nil, fmt.Errorf("no values in series response")
	}
	out := make([]TimeSeriesValue, 0, len(vals))
	for _, item := range vals {
		row, ok := item.(map[string]any)
		if !ok {
			continue
		}
		dt := fmt.Sprint(row["datetime"])
		// indicator responses use the indicator name as the value key
		var close float64
		var err error
		if v, ok := row["close"]; ok {
			close, err = toFloat(v)
		} else {
			for k, v := range row {
				if k == "datetime" {
					continue
				}
				close, err = toFloat(v)
				if err == nil {
					break
				}
			}
		}
		if err != nil {
			continue
		}
		out = append(out, TimeSeriesValue{Datetime: dt, Close: close})
	}
	return out, nil
}

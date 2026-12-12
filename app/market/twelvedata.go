package market

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/condition"
)

type Client struct {
	apiKey  string
	baseURL string
	http    *http.Client
	credits *CreditLimiter
	series  *SeriesCache
	local   *LocalStore
	log     *slog.Logger

	fundamentals *TTLCache

	// Optional hooks for tests (429 wait). Defaults: time.Now / sleepCtx.
	now   func() time.Time
	sleep func(context.Context, time.Duration) error
}

func NewClient(apiKey string, credits *CreditLimiter, local *LocalStore, log *slog.Logger) *Client {
	return &Client{
		apiKey:  apiKey,
		baseURL: "https://api.twelvedata.com",
		http:    &http.Client{Timeout: 30 * time.Second},
		credits: credits,
		series:  NewSeriesCache(DefaultSeriesTTL),
		local:   local,
		log:     log,

		fundamentals: NewTTLCache(FundamentalsTTL, fundamentalsCacheEntries),
		now:          time.Now,
		sleep:        sleepCtx,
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

// IndicatorSeriesFor fetches the indicator's selected output line with its
// parameters (macd periods, bbands sd) forwarded to Twelve Data.
func (c *Client) IndicatorSeriesFor(ctx context.Context, symbol string, ind *condition.Indicator, outputSize int) ([]TimeSeriesValue, error) {
	if ind.Output == "" && len(ind.Params) == 0 {
		return c.IndicatorSeries(ctx, symbol, ind.Name, ind.Interval, ind.TimePeriod, outputSize)
	}
	params := url.Values{}
	for k, v := range ind.Params {
		params.Set(k, strconv.FormatFloat(v, 'f', -1, 64))
	}
	return c.fetchIndicatorOpts(ctx, symbol, ind.Name, ind.Interval, ind.TimePeriod, outputSize, params, ind.Output)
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

// TimeSeries fetches closed candles for an interval (uses credits).
func (c *Client) TimeSeries(ctx context.Context, symbol, interval string, outputSize int) ([]TimeSeriesValue, error) {
	return c.fetchTimeSeries(ctx, symbol, interval, outputSize)
}

// FreshTimeSeries bypasses the series cache: stream warm-up and candle reconcile
// need the API's current view of recent bars, not a copy fetched before the close.
func (c *Client) FreshTimeSeries(ctx context.Context, symbol, interval string, outputSize int) ([]TimeSeriesValue, error) {
	if c.apiKey == "" {
		return nil, fmt.Errorf("TWELVEDATA_API_KEY not set")
	}
	return c.upstreamTimeSeries(ctx, symbol, interval, outputSize)
}

func (c *Client) upstreamTimeSeries(ctx context.Context, symbol, interval string, outputSize int) ([]TimeSeriesValue, error) {
	for {
		if err := c.credits.TakeContext(ctx, 1); err != nil {
			return nil, err
		}
		u, _ := url.Parse(c.baseURL + "/time_series")
		q := u.Query()
		q.Set("symbol", symbol)
		q.Set("interval", interval)
		q.Set("outputsize", strconv.Itoa(outputSize))
		q.Set("order", "ASC")
		if _, intraday := intradayDuration(interval); intraday {
			// Stream candles are bucketed in UTC; exchange-local datetimes would misalign.
			q.Set("timezone", "UTC")
		}
		q.Set("apikey", c.apiKey)
		u.RawQuery = q.Encode()
		raw, err := c.getJSON(ctx, u.String())
		if err != nil {
			return nil, err
		}
		if is429(raw) {
			if c.credits != nil {
				c.credits.NoteRateLimit()
			}
			c.waitNextMinuteContext(ctx)
			continue
		}
		return parseSeries(raw)
	}
}

func (c *Client) upstreamIndicator(ctx context.Context, symbol, name, interval string, timePeriod, outputSize int) ([]TimeSeriesValue, error) {
	return c.upstreamIndicatorOpts(ctx, symbol, name, interval, timePeriod, outputSize, nil, "")
}

func (c *Client) upstreamIndicatorOpts(ctx context.Context, symbol, name, interval string, timePeriod, outputSize int, params url.Values, output string) ([]TimeSeriesValue, error) {
	for {
		if err := c.credits.TakeContext(ctx, 1); err != nil {
			return nil, err
		}
		u, _ := url.Parse(c.baseURL + "/" + name)
		q := u.Query()
		q.Set("symbol", symbol)
		q.Set("interval", interval)
		if timePeriod > 0 {
			q.Set("time_period", strconv.Itoa(timePeriod))
		}
		for k, vs := range params {
			for _, v := range vs {
				q.Set(k, v)
			}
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
			if c.credits != nil {
				c.credits.NoteRateLimit()
			}
			c.waitNextMinuteContext(ctx)
			continue
		}
		return parseSeriesOutput(raw, output)
	}
}

func (c *Client) getJSON(ctx context.Context, rawURL string) (any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, c.redactErr(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, c.redactErr(err)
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

// RedactKey masks the apikey query parameter so a URL is safe to log or return.
func RedactKey(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "<redacted url>"
	}
	q := u.Query()
	if q.Has("apikey") {
		q.Set("apikey", "***")
		u.RawQuery = q.Encode()
	}
	return u.String()
}

// redactErr keeps the API key out of errors, which reach HTTP responses and logs.
func (c *Client) redactErr(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		ue.URL = RedactKey(ue.URL)
	}
	if c.apiKey != "" && strings.Contains(err.Error(), c.apiKey) {
		return errors.New(strings.ReplaceAll(err.Error(), c.apiKey, "***"))
	}
	return err
}

func (c *Client) waitNextMinuteContext(ctx context.Context) {
	// Align to the limiter's window (UTC minute in production; shorter in tests).
	period := time.Minute
	if c.credits != nil {
		period = c.credits.Period()
	}
	nowFn := c.now
	if nowFn == nil {
		nowFn = time.Now
	}
	sleepFn := c.sleep
	if sleepFn == nil {
		sleepFn = sleepCtx
	}
	now := nowFn().UTC()
	next := now.Truncate(period).Add(period)
	wait := next.Sub(now) + 50*time.Millisecond
	if wait < 0 {
		wait = 50 * time.Millisecond
	}
	if c.log != nil {
		c.log.Warn("credit budget exhausted, waiting for next window", "wait", wait.String(), "period", period.String())
	}
	_ = sleepFn(ctx, wait)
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

// seriesRowValue picks a stable numeric field from a TD series/indicator row.
// Preference order avoids map-iteration nondeterminism for multi-key rows
// (bbands upper/middle/lower, macd/macd_signal/macd_hist).
func seriesRowValue(row map[string]any) (float64, error) {
	for _, key := range []string{
		"close", "sma", "ema", "rsi", "roc",
		"macd", "upper_band", "middle_band", "lower_band",
		"macd_signal", "macd_hist",
	} {
		if v, ok := row[key]; ok {
			if f, err := toFloat(v); err == nil {
				return f, nil
			}
		}
	}
	for k, v := range row {
		if k == "datetime" {
			continue
		}
		if f, err := toFloat(v); err == nil {
			return f, nil
		}
	}
	return 0, fmt.Errorf("no numeric field")
}

func parseSeries(raw any) ([]TimeSeriesValue, error) {
	return parseSeriesOutput(raw, "")
}

// parseSeriesOutput reads the named column (e.g. macd_signal) when output is set.
func parseSeriesOutput(raw any, output string) ([]TimeSeriesValue, error) {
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
		var close float64
		var err error
		if output != "" {
			v, ok := row[output]
			if !ok {
				continue
			}
			close, err = toFloat(v)
		} else {
			close, err = seriesRowValue(row)
		}
		if err != nil {
			continue
		}
		out = append(out, TimeSeriesValue{Datetime: dt, Close: close})
	}
	return out, nil
}

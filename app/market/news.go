package market

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"time"
)

// NewsItem is one news item for a symbol. Twelve Data serves company news as
// press releases from /press_releases.
type NewsItem struct {
	ID          string    `json:"id"`
	PublishedAt time.Time `json:"published_at"`
	Title       string    `json:"title"`
	Source      string    `json:"source"`
}

// LatestNews returns up to limit news items for symbol, newest first. News is
// never cached: freshness is the point. Costs one credit per call.
func (c *Client) LatestNews(ctx context.Context, symbol string, limit int) ([]NewsItem, error) {
	if c.apiKey == "" {
		return nil, fmt.Errorf("TWELVEDATA_API_KEY not set")
	}
	for {
		c.credits.Take(1)
		u, _ := url.Parse(c.baseURL + "/press_releases")
		q := u.Query()
		q.Set("symbol", symbol)
		q.Set("outputsize", strconv.Itoa(limit))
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
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			c.waitNextMinuteContext(ctx)
			continue
		}
		return parseNews(raw)
	}
}

func parseNews(raw any) ([]NewsItem, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("unexpected news response")
	}
	if st, _ := m["status"].(string); st == "error" {
		return nil, fmt.Errorf("api error: %v", m["message"])
	}
	list, _ := m["press_releases"].([]any)
	out := make([]NewsItem, 0, len(list))
	for _, el := range list {
		row, ok := el.(map[string]any)
		if !ok {
			continue
		}
		id, _ := row["id"].(string)
		dt, _ := row["datetime"].(string)
		published, err := parseNewsTime(dt)
		if id == "" || err != nil {
			continue
		}
		title, _ := row["title"].(string)
		source, _ := row["source"].(string)
		out = append(out, NewsItem{ID: id, PublishedAt: published, Title: title, Source: source})
	}
	return out, nil
}

func parseNewsTime(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC(), nil
	}
	t, err := time.Parse("2006-01-02 15:04:05", s)
	return t.UTC(), err
}

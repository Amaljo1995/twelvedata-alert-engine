// Package news turns fresh news from the API into alerts for rules that use the
// {"news": {}} operand.
//
// The worker polls the latest news for every symbol that has at least one news
// rule (one request per symbol per cycle, however many rules watch it, paid
// through the shared credit limiter). Items newer than the last one seen for
// the symbol are handed to the engine oldest first, and the last seen item is
// persisted after each one. The first poll of a symbol only records a baseline,
// so creating a rule does not alert on old news.
package news

import (
	"context"
	"log/slog"
	"sort"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/market"
)

const (
	DefaultInterval = time.Minute
	// Twelve Data /press_releases pages; fetch enough that a short outage
	// still surfaces every new item (once-per-id across restarts).
	fetchLimit = 50
)

type Source interface {
	LatestNews(ctx context.Context, symbol string, limit int) ([]market.NewsItem, error)
}

type Engine interface {
	HasNewsRules(ctx context.Context, symbol string) (bool, error)
	ProcessNews(ctx context.Context, symbol string, item market.NewsItem) error
}

type Symbols interface {
	AllSymbols(ctx context.Context) ([]string, error)
}

type Worker struct {
	symbols  Symbols
	engine   Engine
	source   Source
	repo     *Repository
	interval time.Duration
	log      *slog.Logger
}

func NewWorker(symbols Symbols, eng Engine, source Source, repo *Repository, interval time.Duration, log *slog.Logger) *Worker {
	if interval <= 0 {
		interval = DefaultInterval
	}
	return &Worker{symbols: symbols, engine: eng, source: source, repo: repo, interval: interval, log: log}
}

func (w *Worker) Run(ctx context.Context) {
	ticker := time.NewTicker(w.interval)
	defer ticker.Stop()
	for {
		w.Poll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Poll runs one cycle over all symbols with news rules.
func (w *Worker) Poll(ctx context.Context) {
	symbols, err := w.symbols.AllSymbols(ctx)
	if err != nil {
		w.log.Error("news: list symbols failed", "err", err)
		return
	}
	for _, symbol := range symbols {
		if ctx.Err() != nil {
			return
		}
		has, err := w.engine.HasNewsRules(ctx, symbol)
		if err != nil {
			w.log.Error("news: list rules failed", "symbol", symbol, "err", err)
			continue
		}
		if !has {
			continue
		}
		if err := w.pollSymbol(ctx, symbol); err != nil {
			w.log.Warn("news: poll failed", "symbol", symbol, "err", err)
		}
	}
}

func (w *Worker) pollSymbol(ctx context.Context, symbol string) error {
	items, err := w.source.LatestNews(ctx, symbol, fetchLimit)
	if err != nil || len(items) == 0 {
		return err
	}
	sort.SliceStable(items, func(i, j int) bool { return items[i].PublishedAt.After(items[j].PublishedAt) })

	seen, ok, err := w.repo.Get(ctx, symbol)
	if err != nil {
		return err
	}
	if !ok {
		w.log.Info("news: baseline recorded", "symbol", symbol, "news_id", items[0].ID)
		return w.repo.Put(ctx, symbol, Seen{ID: items[0].ID, PublishedAt: items[0].PublishedAt})
	}
	for _, item := range newerThan(items, seen) {
		if err := w.engine.ProcessNews(ctx, symbol, item); err != nil {
			return err
		}
		if err := w.repo.Put(ctx, symbol, Seen{ID: item.ID, PublishedAt: item.PublishedAt}); err != nil {
			return err
		}
	}
	return nil
}

// newerThan returns the items published after seen, oldest first. items must
// be sorted newest first.
func newerThan(items []market.NewsItem, seen Seen) []market.NewsItem {
	var fresh []market.NewsItem
	for _, it := range items {
		if it.ID == seen.ID || it.PublishedAt.Before(seen.PublishedAt) {
			break
		}
		fresh = append(fresh, it)
	}
	for i, j := 0, len(fresh)-1; i < j; i, j = i+1, j-1 {
		fresh[i], fresh[j] = fresh[j], fresh[i]
	}
	return fresh
}

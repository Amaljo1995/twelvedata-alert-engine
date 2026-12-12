package news_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/alert"
	"github.com/amal-jose/hackathon-alert-engine/app/engine"
	"github.com/amal-jose/hackathon-alert-engine/app/market"
	"github.com/amal-jose/hackathon-alert-engine/app/news"
	"github.com/amal-jose/hackathon-alert-engine/app/rule"
	"github.com/amal-jose/hackathon-alert-engine/internal/store"
)

type fakeSource struct {
	items map[string][]market.NewsItem
	calls int
}

func (f *fakeSource) LatestNews(_ context.Context, symbol string, _ int) ([]market.NewsItem, error) {
	f.calls++
	out := make([]market.NewsItem, len(f.items[symbol]))
	copy(out, f.items[symbol])
	return out, nil
}

// publish prepends an item, as the API lists news newest first.
func (f *fakeSource) publish(symbol, id string, at time.Time) {
	f.items[symbol] = append([]market.NewsItem{{ID: id, PublishedAt: at, Title: "news " + id}}, f.items[symbol]...)
}

type harness struct {
	db     *sql.DB
	rules  *rule.Repository
	alerts *alert.Repository
	worker *news.Worker
	svc    *rule.Service
}

var testLocal = &market.LocalStore{
	Candles: map[string][]market.Candle{
		"AAPL": {{Date: "2026-12-10", Close: 250}},
		"SPY":  {{Date: "2026-12-10", Close: 600}},
	},
	Earnings: map[string]any{"AAPL": map[string]any{"earnings": []any{map[string]any{"surprise_prc": 6.06}}}},
}

func newHarness(t *testing.T, dbPath string, src news.Source) *harness {
	t.Helper()
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	ruleRepo := rule.NewRepository(db)
	alertRepo := alert.NewRepository(db)
	client := market.NewClient("", market.NewCreditLimiter(610), testLocal, log)
	eng := engine.NewService(rule.EngineSource{Repo: ruleRepo}, alertRepo, alert.NewFireStateRepo(db), alert.NewEvalTickRepo(db), client, log)
	repo, err := news.NewRepository(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	return &harness{
		db:     db,
		rules:  ruleRepo,
		alerts: alertRepo,
		worker: news.NewWorker(ruleRepo, eng, src, repo, time.Minute, log),
		svc:    rule.NewService(ruleRepo, eng),
	}
}

func (h *harness) createRule(t *testing.T, user string, symbols []string, cond string) {
	t.Helper()
	_, err := h.svc.Create(context.Background(), user, rule.CreateRequest{
		Name: "news", Symbols: symbols, Condition: json.RawMessage(cond),
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (h *harness) alertCount(t *testing.T, user string) int {
	t.Helper()
	list, err := h.alerts.ListSince(context.Background(), user, "2000-01-01T00:00:00.000Z")
	if err != nil {
		t.Fatal(err)
	}
	return len(list)
}

const newsRule = `{"left":{"news":{}},"op":"gt","right":{"value":0}}`

func TestNewsRuleFiresOncePerItem(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "news.db")
	t0 := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	src := &fakeSource{items: map[string][]market.NewsItem{}}
	src.publish("AAPL", "old-1", t0.Add(-2*time.Hour))
	src.publish("AAPL", "old-2", t0.Add(-time.Hour))

	h := newHarness(t, dbPath, src)
	h.createRule(t, "u1", []string{"AAPL"}, newsRule)

	h.worker.Poll(ctx)
	if n := h.alertCount(t, "u1"); n != 0 {
		t.Fatalf("baseline poll must not alert on old news, got %d", n)
	}

	src.publish("AAPL", "n1", t0)
	h.worker.Poll(ctx)
	h.worker.Poll(ctx)
	if n := h.alertCount(t, "u1"); n != 1 {
		t.Fatalf("want 1 alert for one fresh item, got %d", n)
	}

	src.publish("AAPL", "n2", t0.Add(time.Minute))
	src.publish("AAPL", "n3", t0.Add(2*time.Minute))
	h.worker.Poll(ctx)
	list, _ := h.alerts.ListSince(ctx, "u1", "2000-01-01T00:00:00.000Z")
	if len(list) != 3 {
		t.Fatalf("want one alert per item (3), got %d", len(list))
	}
	if got := list[2].TriggeredAt; got != "2026-12-12T09:02:00.000Z" {
		t.Fatalf("triggered_at must be the news time, got %s", got)
	}

	// Restart: same database, fresh worker and engine. Nothing repeats.
	_ = h.db.Close()
	h2 := newHarness(t, dbPath, src)
	h2.worker.Poll(ctx)
	if n := h2.alertCount(t, "u1"); n != 3 {
		t.Fatalf("restart must not repeat alerts, got %d", n)
	}
	src.publish("AAPL", "n4", t0.Add(3*time.Minute))
	h2.worker.Poll(ctx)
	if n := h2.alertCount(t, "u1"); n != 4 {
		t.Fatalf("want 4 alerts after a new item post-restart, got %d", n)
	}
}

func TestNewsCombinedWithEarningsField(t *testing.T) {
	ctx := context.Background()
	t0 := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)
	src := &fakeSource{items: map[string][]market.NewsItem{}}
	src.publish("AAPL", "a0", t0)
	src.publish("SPY", "s0", t0)

	h := newHarness(t, filepath.Join(t.TempDir(), "news.db"), src)
	h.createRule(t, "u1", []string{"AAPL", "SPY"}, `{"all":[`+newsRule+`,
		{"left":{"field":"earnings.earnings.0.surprise_prc"},"op":"gt","right":{"value":5}},
		{"left":{"price":{}},"op":"gt","right":{"value":100}}]}`)

	h.worker.Poll(ctx)
	src.publish("AAPL", "a1", t0.Add(time.Minute))
	src.publish("SPY", "s1", t0.Add(time.Minute))
	h.worker.Poll(ctx)

	list, _ := h.alerts.ListSince(ctx, "u1", "2000-01-01T00:00:00.000Z")
	if len(list) != 1 || list[0].Symbol != "AAPL" {
		t.Fatalf("want exactly one AAPL alert (SPY has no earnings), got %+v", list)
	}
}

func TestSymbolsWithoutNewsRulesAreNotPolled(t *testing.T) {
	src := &fakeSource{items: map[string][]market.NewsItem{}}
	h := newHarness(t, filepath.Join(t.TempDir(), "news.db"), src)
	h.createRule(t, "u1", []string{"AAPL"}, `{"left":{"price":{}},"op":"gt","right":{"value":1}}`)
	h.createRule(t, "u2", []string{"MSFT"}, newsRule)
	h.createRule(t, "u3", []string{"MSFT"}, newsRule)
	h.worker.Poll(context.Background())
	if src.calls != 1 {
		t.Fatalf("want one news request (MSFT only, coalesced across rules), got %d", src.calls)
	}
}

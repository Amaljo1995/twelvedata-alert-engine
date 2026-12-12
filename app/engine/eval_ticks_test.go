package engine_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/alert"
	"github.com/amal-jose/hackathon-alert-engine/app/engine"
	"github.com/amal-jose/hackathon-alert-engine/app/market"
	"github.com/amal-jose/hackathon-alert-engine/app/rule"
	"github.com/amal-jose/hackathon-alert-engine/internal/store"
)

type harness struct {
	eng      *engine.Service
	ruleRepo *rule.Repository
	alerts   *alert.Repository
	eval     *alert.EvalTickRepo
	ctx      context.Context
}

func newHarness(t *testing.T) harness {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "eval.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ruleRepo := rule.NewRepository(db)
	alertRepo := alert.NewRepository(db)
	fireRepo := alert.NewFireStateRepo(db)
	evalRepo := alert.NewEvalTickRepo(db)
	client := market.NewClient("", market.NewCreditLimiter(610), nil, log)
	eng := engine.NewService(rule.EngineSource{Repo: ruleRepo}, alertRepo, fireRepo, evalRepo, client, log)
	return harness{eng: eng, ruleRepo: ruleRepo, alerts: alertRepo, eval: evalRepo, ctx: context.Background()}
}

func alwaysAboveZeroCond(t *testing.T) json.RawMessage {
	t.Helper()
	c, err := json.Marshal(map[string]any{
		"left": map[string]any{"price": map[string]any{}}, "op": "gt", "right": map[string]any{"value": 0},
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestValidateEvalTicksRequiresEVALPrefix(t *testing.T) {
	h := newHarness(t)
	err := h.eng.ValidateEvalTicks(h.ctx, []engine.Tick{{Symbol: "BTC/USD", Price: 1, Timestamp: time.Now().UTC()}})
	if err == nil {
		t.Fatal("expected prefix error")
	}
}

func TestOutOfOrderBatchAppliesNothing(t *testing.T) {
	h := newHarness(t)
	sym := "EVAL:OOO"
	_, err := rule.NewService(h.ruleRepo, h.eng).Create(h.ctx, "u", rule.CreateRequest{
		Name: "t", Symbols: []string{sym}, Condition: alwaysAboveZeroCond(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	t1 := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	_, err = h.eng.ApplyEvalTicks(h.ctx, []engine.Tick{
		{Symbol: sym, Price: 10, Timestamp: t2},
		{Symbol: sym, Price: 11, Timestamp: t1},
	})
	if err == nil {
		t.Fatal("expected out-of-order error")
	}
	alerts, err := h.alerts.ListSince(h.ctx, "u", "2026-01-01T00:00:00.000Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(alerts) != 0 {
		t.Fatalf("all-or-nothing: want 0 alerts, got %d", len(alerts))
	}
	if _, _, ok, err := h.eval.Last(h.ctx, sym); err != nil {
		t.Fatal(err)
	} else if ok {
		t.Fatal("eval_ticks should not persist on failed batch")
	}
}

func TestOutOfOrderAfterStoredLastRejects(t *testing.T) {
	h := newHarness(t)
	sym := "EVAL:SEQ"
	t0 := time.Date(2026, 7, 1, 9, 0, 0, 0, time.UTC)
	if _, err := h.eng.ApplyEvalTicks(h.ctx, []engine.Tick{{Symbol: sym, Price: 1, Timestamp: t0}}); err != nil {
		t.Fatal(err)
	}
	_, err := h.eng.ApplyEvalTicks(h.ctx, []engine.Tick{{Symbol: sym, Price: 2, Timestamp: t0.Add(-time.Second)}})
	if err == nil {
		t.Fatal("expected error for tick before stored last")
	}
	if _, err := h.eng.ApplyEvalTicks(h.ctx, []engine.Tick{{Symbol: sym, Price: 2, Timestamp: t0}}); err != nil {
		t.Fatalf("equal timestamp is in order: %v", err)
	}
}

func TestTriggeredAtUsesTickTimestamp(t *testing.T) {
	h := newHarness(t)
	sym := "EVAL:TS"
	_, err := rule.NewService(h.ruleRepo, h.eng).Create(h.ctx, "trader", rule.CreateRequest{
		Name: "ts", Symbols: []string{sym}, Condition: alwaysAboveZeroCond(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2026, 3, 15, 14, 30, 45, 123000000, time.UTC)
	want := "2026-03-15T14:30:45.123Z"
	if _, err := h.eng.ApplyEvalTicks(h.ctx, []engine.Tick{{Symbol: sym, Price: 42, Timestamp: ts}}); err != nil {
		t.Fatal(err)
	}
	alerts, err := h.alerts.ListSince(h.ctx, "trader", "2026-01-01T00:00:00.000Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(alerts) != 1 {
		t.Fatalf("want 1 alert got %d", len(alerts))
	}
	if alerts[0].TriggeredAt != want {
		t.Fatalf("triggered_at: got %q want %q", alerts[0].TriggeredAt, want)
	}
}

func TestValidBatchAppliesAllTicks(t *testing.T) {
	h := newHarness(t)
	sym := "EVAL:BATCH"
	_, err := rule.NewService(h.ruleRepo, h.eng).Create(h.ctx, "u", rule.CreateRequest{
		Name: "batch", Symbols: []string{sym}, Condition: alwaysAboveZeroCond(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 8, 1, 10, 0, 0, 0, time.UTC)
	n, err := h.eng.ApplyEvalTicks(h.ctx, []engine.Tick{
		{Symbol: sym, Price: 1, Timestamp: t0},
		{Symbol: sym, Price: 2, Timestamp: t0.Add(time.Second)},
		{Symbol: sym, Price: 3, Timestamp: t0.Add(2 * time.Second)},
	})
	if err != nil || n != 3 {
		t.Fatalf("apply batch: n=%d err=%v", n, err)
	}
	last, price, ok, err := h.eval.Last(h.ctx, sym)
	if err != nil || !ok {
		t.Fatal(err)
	}
	if !last.Equal(t0.Add(2*time.Second)) || price != 3 {
		t.Fatalf("last tick: ts=%v price=%v", last, price)
	}
}

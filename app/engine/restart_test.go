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

func TestFireStateSurvivesReopen(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "t.db")
	db, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	ruleRepo := rule.NewRepository(db)
	alertRepo := alert.NewRepository(db)
	fireRepo := alert.NewFireStateRepo(db)
	evalRepo := alert.NewEvalTickRepo(db)
	credits := market.NewCreditLimiter(610)
	client := market.NewClient("", credits, nil, log)
	source := rule.EngineSource{Repo: ruleRepo}
	eng := engine.NewService(source, alertRepo, fireRepo, evalRepo, client, log)

	ctx := context.Background()
	cond, _ := json.Marshal(map[string]any{
		"left": map[string]any{"price": map[string]any{}}, "op": "gt", "right": map[string]any{"value": 0},
	})
	_, err = rule.NewService(ruleRepo, eng).Create(ctx, "u1", rule.CreateRequest{
		Name: "always", Symbols: []string{"EVAL:RST"}, Condition: cond,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2026, 12, 12, 18, 0, 0, 0, time.UTC)
	if _, err := eng.ApplyEvalTicks(ctx, []engine.Tick{{Symbol: "EVAL:RST", Price: 5, Timestamp: ts}}); err != nil {
		t.Fatal(err)
	}
	alerts, err := alertRepo.ListSince(ctx, "u1", "2026-12-12T00:00:00.000Z")
	if err != nil || len(alerts) != 1 {
		t.Fatalf("want 1 alert got %d err=%v", len(alerts), err)
	}
	_ = db.Close()

	// Reopen as if after kill -9
	db2, err := store.Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db2.Close() }()
	ruleRepo2 := rule.NewRepository(db2)
	alertRepo2 := alert.NewRepository(db2)
	fireRepo2 := alert.NewFireStateRepo(db2)
	evalRepo2 := alert.NewEvalTickRepo(db2)
	eng2 := engine.NewService(rule.EngineSource{Repo: ruleRepo2}, alertRepo2, fireRepo2, evalRepo2, client, log)
	if _, err := eng2.ApplyEvalTicks(ctx, []engine.Tick{{Symbol: "EVAL:RST", Price: 6, Timestamp: ts.Add(time.Second)}}); err != nil {
		t.Fatal(err)
	}
	alerts2, err := alertRepo2.ListSince(ctx, "u1", "2026-12-12T00:00:00.000Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(alerts2) != 1 {
		t.Fatalf("expected no repeat alert after reopen, got %d", len(alerts2))
	}
}

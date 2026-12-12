package engine

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/alert"
	"github.com/amal-jose/hackathon-alert-engine/internal/store"
)

func TestValidateEvalTicksRejectsNonPositivePrice(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	svc := NewService(memRules{}, alert.NewRepository(db), alert.NewFireStateRepo(db), alert.NewEvalTickRepo(db), nil, log)

	err = svc.ValidateEvalTicks(context.Background(), []Tick{
		{Symbol: "EVAL:X", Price: 0, Timestamp: time.Now().UTC()},
	})
	if err == nil || !strings.Contains(err.Error(), "price") {
		t.Fatalf("got %v", err)
	}
	err = svc.ValidateEvalTicks(context.Background(), []Tick{
		{Symbol: "EVAL:X", Price: -2, Timestamp: time.Now().UTC()},
	})
	if err == nil || !strings.Contains(err.Error(), "price") {
		t.Fatalf("got %v", err)
	}
}

func TestLatencyUsesReceivedAtNotEvalTimestamp(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	cond := []byte(`{"left":{"price":{}},"op":"gt","right":{"value":0}}`)
	rules := memRules{rules: []Rule{{
		RuleID: "r1", UserID: "u", Name: "n", Symbols: []string{"EVAL:LAT"}, Condition: cond,
	}}}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	svc := NewService(rules, alert.NewRepository(db), alert.NewFireStateRepo(db), alert.NewEvalTickRepo(db), nil, log)

	oldTS := time.Now().UTC().Add(-90 * 24 * time.Hour) // ~7.7e6 ms ago
	recv := time.Now().UTC()
	if _, err := svc.ApplyEvalTicks(context.Background(), []Tick{{
		Symbol: "EVAL:LAT", Price: 1, Timestamp: oldTS, ReceivedAt: recv,
	}}); err != nil {
		t.Fatal(err)
	}
	stats := svc.LatencyStats()
	if stats.Samples < 1 {
		t.Fatal("expected latency sample")
	}
	if stats.P99Ms > 5_000 {
		t.Fatalf("latency still using tick timestamp: p99=%.0f ms", stats.P99Ms)
	}
}

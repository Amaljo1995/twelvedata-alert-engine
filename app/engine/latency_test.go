package engine

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/alert"
	"github.com/amal-jose/hackathon-alert-engine/internal/store"
)

type memRules struct {
	rules []Rule
}

func (m memRules) ListBySymbol(ctx context.Context, symbol string) ([]Rule, error) {
	var out []Rule
	for _, r := range m.rules {
		for _, s := range r.Symbols {
			if s == symbol {
				out = append(out, r)
				break
			}
		}
	}
	return out, nil
}

func (m memRules) Get(ctx context.Context, userID, ruleID string) (Rule, error) {
	for _, r := range m.rules {
		if r.UserID == userID && r.RuleID == ruleID {
			return r, nil
		}
	}
	return Rule{}, context.Canceled
}

func TestTickToAlertLatencyPercentiles(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	cond := json.RawMessage(`{"left":{"price":{}},"op":"gt","right":{"value":0}}`)
	rules := memRules{rules: []Rule{{
		RuleID: "r-lat", UserID: "u1", Name: "always", Symbols: []string{"EUR/USD"}, Condition: cond,
	}}}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	svc := NewService(rules, alert.NewRepository(db), alert.NewFireStateRepo(db), alert.NewEvalTickRepo(db), nil, log)

	// Tick timestamps = wall clock at inject time so detected−triggered is pure engine delay.
	for i := 0; i < 200; i++ {
		now := time.Now().UTC()
		if err := svc.ProcessTick(context.Background(), Tick{Symbol: "EUR/USD", Price: 1.1, Timestamp: now}); err != nil {
			t.Fatal(err)
		}
		// Re-arm: price below threshold
		if err := svc.ProcessTick(context.Background(), Tick{Symbol: "EUR/USD", Price: -1, Timestamp: time.Now().UTC()}); err != nil {
			t.Fatal(err)
		}
	}

	n, p50, p99 := svc.latency.Snapshot()
	if n < 100 {
		t.Fatalf("expected many latency samples, got %d", n)
	}
	stats := svc.LatencyStats()
	t.Logf("tick-to-alert samples=%d p50_ms=%.3f p99_ms=%.3f (raw p50=%s p99=%s)",
		stats.Samples, stats.P50Ms, stats.P99Ms, p50, p99)
	if stats.P99Ms > 50 {
		t.Fatalf("p99 too high for in-process eval: %.3f ms", stats.P99Ms)
	}
}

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
	"github.com/amal-jose/hackathon-alert-engine/app/condition"
	"github.com/amal-jose/hackathon-alert-engine/app/engine"
	"github.com/amal-jose/hackathon-alert-engine/app/market"
	"github.com/amal-jose/hackathon-alert-engine/app/rule"
	"github.com/amal-jose/hackathon-alert-engine/internal/store"
)

type evalNode struct {
	db     interface{ Close() error }
	eng    *engine.Service
	rules  *rule.Repository
	alerts *alert.Repository
}

func openEvalNode(t *testing.T, path string) evalNode {
	t.Helper()
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	rules := rule.NewRepository(db)
	alerts := alert.NewRepository(db)
	client := market.NewClient("", market.NewCreditLimiter(610), nil, log)
	eng := engine.NewService(rule.EngineSource{Repo: rules}, alerts, alert.NewFireStateRepo(db), alert.NewEvalTickRepo(db), client, log)
	return evalNode{db: db, eng: eng, rules: rules, alerts: alerts}
}

func evalPriceAt(i int) float64 { return 100 + float64(i%7) - float64(i%3)*1.5 }

// An EVAL indicator rule must neither re-warm nor re-fire after a kill -9: the
// stored candles are reloaded and the indicator carries on with the same value
// as a process that never restarted.
func TestEvalIndicatorSurvivesRestart(t *testing.T) {
	const sym = "EVAL:rst"
	ctx := context.Background()
	cond, _ := json.Marshal(map[string]any{
		"left":  map[string]any{"indicator": map[string]any{"name": "rsi", "interval": "1min", "time_period": 3}},
		"op":    "gt",
		"right": map[string]any{"value": -1},
	})
	ind := &condition.Indicator{Name: "rsi", Interval: "1min", TimePeriod: 3}
	key := condition.IndicatorKey(ind)

	dir := t.TempDir()
	restarted := openEvalNode(t, filepath.Join(dir, "restarted.db"))
	control := openEvalNode(t, filepath.Join(dir, "control.db"))
	for _, n := range []evalNode{restarted, control} {
		if _, err := rule.NewService(n.rules, n.eng).Create(ctx, "u", rule.CreateRequest{
			Name: "rsi", Symbols: []string{sym}, Condition: cond,
		}); err != nil {
			t.Fatal(err)
		}
	}

	t0 := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	tick := func(i int) engine.Tick {
		return engine.Tick{Symbol: sym, Price: evalPriceAt(i), Timestamp: t0.Add(time.Duration(i) * 20 * time.Second)}
	}
	apply := func(n evalNode, from, to int) {
		t.Helper()
		for i := from; i < to; i++ {
			if _, err := n.eng.ApplyEvalTicks(ctx, []engine.Tick{tick(i)}); err != nil {
				t.Fatal(err)
			}
		}
	}

	// 10:00:00 .. 10:05:40: RSI(3) is ready once four 1min candles closed (10:04).
	apply(restarted, 0, 18)
	apply(control, 0, 18)
	before, err := restarted.alerts.ListSince(ctx, "u", "2026-12-12T00:00:00.000Z")
	if err != nil || len(before) != 1 {
		t.Fatalf("want 1 alert before restart, got %d err=%v", len(before), err)
	}

	// kill -9: no graceful close; a new process opens the same file.
	restarted = openEvalNode(t, filepath.Join(dir, "restarted.db"))
	apply(restarted, 18, 40)
	apply(control, 18, 40)

	after, err := restarted.alerts.ListSince(ctx, "u", "2026-12-12T00:00:00.000Z")
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != 1 {
		for _, a := range after {
			t.Logf("alert at %s", a.TriggeredAt)
		}
		t.Fatalf("restart re-fired: want 1 alert, got %d", len(after))
	}
	got, ok := restarted.eng.Book().IndicatorSnapshot(sym)[key]
	want, ok2 := control.eng.Book().IndicatorSnapshot(sym)[key]
	if !ok || !ok2 {
		t.Fatalf("indicator not ready after restart: restarted=%v control=%v", ok, ok2)
	}
	if got != want {
		t.Fatalf("rsi after restart %.10f, without restart %.10f", got, want)
	}
}

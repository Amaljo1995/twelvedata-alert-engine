package engine

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/alert"
	"github.com/amal-jose/hackathon-alert-engine/internal/apperr"
	"github.com/amal-jose/hackathon-alert-engine/internal/store"
)

// Concurrent batches for one symbol with identical timestamps must yield exactly
// one alert: one batch commits, the rest are rejected as out-of-order (400),
// never as a duplicate alert or a raw primary-key failure.
func TestApplyEvalTicksConcurrentSameSymbolNoDuplicates(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	rules := []Rule{{
		RuleID: "r1", UserID: "u", Name: "n", Symbols: []string{"EVAL:SAME"},
		Condition: json.RawMessage(`{"left":{"price":{}},"op":"gt","right":{"value":100}}`),
	}}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	svc := NewService(memRules{rules: rules}, alert.NewRepository(db), alert.NewFireStateRepo(db), alert.NewEvalTickRepo(db), nil, log)

	base := time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)
	const batches = 10
	var wg sync.WaitGroup
	results := make(chan error, batches)
	for b := 0; b < batches; b++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticks := []Tick{
				{Symbol: "EVAL:SAME", Price: 99, Timestamp: base},
				{Symbol: "EVAL:SAME", Price: 101, Timestamp: base.Add(time.Second)},
			}
			_, err := svc.ApplyEvalTicks(context.Background(), ticks)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	ok := 0
	for err := range results {
		switch {
		case err == nil:
			ok++
		case !apperr.IsValidation(err):
			t.Fatalf("non-validation error under concurrency: %v", err)
		}
	}
	if ok != 1 {
		t.Fatalf("committed batches = %d, want 1", ok)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM alerts`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("alerts = %d, want exactly 1", n)
	}
}

func TestValidateEvalTicksErrorsAreValidation(t *testing.T) {
	long := "EVAL:" + string(make([]byte, MaxEvalSymbolLen))
	for _, ticks := range [][]Tick{
		{{Symbol: "BTC/USD", Price: 1, Timestamp: time.Now()}},
		{{Symbol: "EVAL:X", Price: 0, Timestamp: time.Now()}},
		{{Symbol: long, Price: 1, Timestamp: time.Now()}},
	} {
		if err := validateEvalTickShape(ticks); !apperr.IsValidation(err) {
			t.Fatalf("want validation error, got %v", err)
		}
	}
}

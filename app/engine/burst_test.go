package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/alert"
	"github.com/amal-jose/hackathon-alert-engine/internal/store"
)

func TestApplyEvalTicksBurstUnderOneSecond(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	const batches = 10
	const ticksPerBatch = 24
	const rulesPerBatch = 50 // 500 rules total across 10 symbols
	cond := json.RawMessage(`{"left":{"price":{}},"op":"gt","right":{"value":0}}`)
	rules := make([]Rule, 0, batches*rulesPerBatch)
	for b := 0; b < batches; b++ {
		sym := fmt.Sprintf("EVAL:BURST%d", b)
		for i := 0; i < rulesPerBatch; i++ {
			rules = append(rules, Rule{
				RuleID: fmt.Sprintf("r%d-b%d", i, b), UserID: "u", Name: "n",
				Symbols: []string{sym}, Condition: cond,
			})
		}
	}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	svc := NewService(memRules{rules: rules}, alert.NewRepository(db), alert.NewFireStateRepo(db), alert.NewEvalTickRepo(db), nil, log)

	base := time.Now().UTC().Truncate(time.Second)
	var wg sync.WaitGroup
	errs := make(chan error, batches)
	durs := make(chan time.Duration, batches)
	for b := 0; b < batches; b++ {
		wg.Add(1)
		go func(batch int) {
			defer wg.Done()
			sym := fmt.Sprintf("EVAL:BURST%d", batch)
			ticks := make([]Tick, 0, ticksPerBatch)
			recv := time.Now().UTC()
			for i := 0; i < ticksPerBatch; i++ {
				ticks = append(ticks, Tick{
					Symbol:     sym,
					Price:      1.0 + float64(i)*0.01,
					Timestamp:  base.Add(time.Duration(batch*100+i) * time.Second),
					ReceivedAt: recv,
				})
			}
			start := time.Now()
			_, err := svc.ApplyEvalTicks(context.Background(), ticks)
			durs <- time.Since(start)
			if err != nil {
				errs <- err
			}
		}(b)
	}
	wg.Wait()
	close(errs)
	close(durs)
	for err := range errs {
		t.Fatal(err)
	}
	var max time.Duration
	n := 0
	var sum time.Duration
	for d := range durs {
		n++
		sum += d
		if d > max {
			max = d
		}
	}
	t.Logf("10 concurrent batches (50 rules × 24 ticks) p50ish=%s max=%s race=%v", sum/time.Duration(n), max, underRace)
	limit := time.Second
	if underRace {
		// Race detector roughly doubles SQLite + scheduling cost.
		limit = 2 * time.Second
	}
	if max > limit {
		t.Fatalf("max batch latency %s exceeds %s", max, limit)
	}
}

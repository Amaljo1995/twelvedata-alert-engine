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

func clarEngine(t *testing.T, sym, cond string) (*Service, func() []string) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	rules := []Rule{{RuleID: "c", UserID: "u", Name: "n", Symbols: []string{sym}, Condition: json.RawMessage(cond)}}
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	svc := NewService(memRules{rules: rules}, alert.NewRepository(db), alert.NewFireStateRepo(db), alert.NewEvalTickRepo(db), nil, log)
	alerts := func() []string {
		rows, err := db.Query(`SELECT triggered_at FROM alerts WHERE rule_id = 'c' ORDER BY triggered_at`)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var out []string
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		return out
	}
	return svc, alerts
}

func evalTicks(t *testing.T, svc *Service, sym string, base time.Time, pts ...[2]float64) {
	t.Helper()
	ticks := make([]Tick, len(pts))
	for i, p := range pts {
		ticks[i] = Tick{Symbol: sym, Price: p[1], Timestamp: base.Add(time.Duration(p[0] * float64(time.Second)))}
	}
	if _, err := svc.ApplyEvalTicks(context.Background(), ticks); err != nil {
		t.Fatal(err)
	}
}

var clarBase = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// (6) triggered_at is the arrival time, not the WebSocket minute stamp.
func TestTriggeredAtIsArrivalNotCandleMinute(t *testing.T) {
	svc, alerts := clarEngine(t, "TEST:WS", `{"left":{"price":{}},"op":"gt","right":{"value":0}}`)
	arrival := clarBase.Add(42*time.Second + 123*time.Millisecond)
	if err := svc.ProcessTick(context.Background(), Tick{Symbol: "TEST:WS", Price: 1, Timestamp: arrival, CandleTime: clarBase, ReceivedAt: arrival}); err != nil {
		t.Fatal(err)
	}
	got := alerts()
	if len(got) != 1 || got[0] != formatTS(arrival) {
		t.Fatalf("triggered_at = %v, want %s", got, formatTS(arrival))
	}
}

// (5) A cross fires on the tick that closes the candle where it crossed, and
// later ticks in the next candle do not fire it again.
func TestIndicatorCrossFiresOnlyOnClosingTick(t *testing.T) {
	sym := "EVAL:CROSS"
	svc, alerts := clarEngine(t, sym, `{"left":{"indicator":{"name":"sma","interval":"1min","time_period":2}},"op":"crosses_above","right":{"value":10}}`)
	evalTicks(t, svc, sym, clarBase,
		[2]float64{10, 5}, [2]float64{70, 5}, [2]float64{130, 20}, // sma(5,5)=5 at 10:02:10
		[2]float64{190, 20}, // closes 10:02 -> sma(5,20)=12.5: cross
		[2]float64{200, 21}, [2]float64{230, 22}, [2]float64{250, 23},
	)
	got := alerts()
	if len(got) != 1 || got[0] != formatTS(clarBase.Add(190*time.Second)) {
		t.Fatalf("alerts = %v, want one at 10:03:10", got)
	}
}

// (4) EVAL symbols have no API warm-up: an indicator without enough candles
// makes the comparison false.
func TestEvalIndicatorWithoutEnoughCandlesIsFalse(t *testing.T) {
	sym := "EVAL:FEW"
	svc, alerts := clarEngine(t, sym, `{"left":{"indicator":{"name":"sma","interval":"1min","time_period":5}},"op":"gt","right":{"value":-1000000}}`)
	evalTicks(t, svc, sym, clarBase, [2]float64{10, 1}, [2]float64{70, 2}, [2]float64{130, 3}, [2]float64{190, 4})
	if got := alerts(); len(got) != 0 {
		t.Fatalf("want no alerts with 3 closed candles for sma(5), got %v", got)
	}
}

// (3) An interval with no ticks creates no candle, as for a real symbol.
func TestEvalGapCreatesNoCandles(t *testing.T) {
	sym := "EVAL:GAP"
	svc, alerts := clarEngine(t, sym, `{"left":{"indicator":{"name":"sma","interval":"1min","time_period":2}},"op":"gt","right":{"value":0}}`)
	evalTicks(t, svc, sym, clarBase, [2]float64{30, 1}, [2]float64{330, 1}, [2]float64{390, 1})
	got := alerts()
	if len(got) != 1 || got[0] != formatTS(clarBase.Add(390*time.Second)) {
		t.Fatalf("alerts = %v, want one at 10:06:30 (second real candle), not at 10:05:30", got)
	}
}

// Equal timestamps for one symbol are in order: accepted, and a rule
// that fires twice at the same timestamp stores two alerts.
func TestEvalEqualTimestampsAccepted(t *testing.T) {
	sym := "EVAL:EQ"
	svc, alerts := clarEngine(t, sym, `{"left":{"price":{}},"op":"gt","right":{"value":1}}`)
	evalTicks(t, svc, sym, clarBase, [2]float64{0.1, 2}, [2]float64{0.1, 0.5}, [2]float64{0.1, 3})
	if got := alerts(); len(got) != 2 {
		t.Fatalf("want 2 alerts at the same timestamp, got %v", got)
	}
	evalTicks(t, svc, sym, clarBase, [2]float64{0.1, 0.5})
	ticks := []Tick{{Symbol: sym, Price: 1, Timestamp: clarBase}}
	if _, err := svc.ApplyEvalTicks(context.Background(), ticks); err == nil {
		t.Fatal("an older timestamp must still be rejected")
	}
}

package engine

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/alert"
	"github.com/amal-jose/hackathon-alert-engine/app/market"
)

type writeBufKey struct{}

// writeBuf collects alert/fire_state/eval_tick mutations so a batch can
// commit them in one short SQLite transaction after evaluation.
type writeBuf struct {
	mu       sync.Mutex
	alerts   []alert.Alert
	states   map[string]alert.FireState // ruleID\x00symbol -> latest
	stateOrd []string                   // keys in first-seen order
	evals    map[string]bufferedEval
	alertIDs map[string]int
	candles  map[string]market.EvalDelta // EVAL symbol -> candle changes
}

type bufferedEval struct {
	symbol string
	ts     time.Time
	price  float64
}

func newWriteBuf() *writeBuf {
	return &writeBuf{
		states: map[string]alert.FireState{},
		evals:  map[string]bufferedEval{},
	}
}

func withWriteBuf(ctx context.Context, buf *writeBuf) context.Context {
	return context.WithValue(ctx, writeBufKey{}, buf)
}

func writeBufFrom(ctx context.Context) *writeBuf {
	if ctx == nil {
		return nil
	}
	buf, _ := ctx.Value(writeBufKey{}).(*writeBuf)
	return buf
}

func stateKey(ruleID, symbol string) string { return ruleID + "\x00" + symbol }

func splitStateKey(k string) (ruleID, symbol string) {
	for i := 0; i < len(k); i++ {
		if k[i] == 0 {
			return k[:i], k[i+1:]
		}
	}
	return k, ""
}

// addAlert keeps alert IDs unique within a batch: equal tick timestamps are in
// order, so one rule can fire twice at the same timestamp (true, false, true).
func (b *writeBuf) addAlert(a alert.Alert) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.alertIDs == nil {
		b.alertIDs = map[string]int{}
	}
	base := a.AlertID
	if n := b.alertIDs[base]; n > 0 {
		a.AlertID = fmt.Sprintf("%s-%d", base, n+1)
	}
	b.alertIDs[base]++
	b.alerts = append(b.alerts, a)
}

func (b *writeBuf) putState(ruleID, symbol string, st alert.FireState) {
	b.mu.Lock()
	k := stateKey(ruleID, symbol)
	if _, ok := b.states[k]; !ok {
		b.stateOrd = append(b.stateOrd, k)
	}
	b.states[k] = st
	b.mu.Unlock()
}

func (b *writeBuf) getState(ruleID, symbol string) (alert.FireState, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	st, ok := b.states[stateKey(ruleID, symbol)]
	return st, ok
}

func (b *writeBuf) addEval(symbol string, ts time.Time, price float64) {
	b.mu.Lock()
	b.evals[symbol] = bufferedEval{symbol: symbol, ts: ts, price: price}
	b.mu.Unlock()
}

func (b *writeBuf) addCandles(symbol string, d market.EvalDelta) {
	if len(d.Bars) == 0 && len(d.Builders) == 0 && len(d.KeepFrom) == 0 {
		return
	}
	b.mu.Lock()
	if b.candles == nil {
		b.candles = map[string]market.EvalDelta{}
	}
	b.candles[symbol] = d
	b.mu.Unlock()
}

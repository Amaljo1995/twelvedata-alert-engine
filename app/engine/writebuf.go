package engine

import (
	"context"
	"sync"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/alert"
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

func (b *writeBuf) addAlert(a alert.Alert) {
	b.mu.Lock()
	b.alerts = append(b.alerts, a)
	b.mu.Unlock()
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

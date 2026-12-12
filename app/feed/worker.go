package feed

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/engine"
	"github.com/amal-jose/hackathon-alert-engine/app/rule"
	"github.com/gorilla/websocket"
)

type Worker struct {
	apiKey    string
	feedURL   string
	rules     *rule.Repository
	engine    *engine.Service
	log       *slog.Logger
	reconnect time.Duration

	mu          sync.Mutex
	subscribed  map[string]bool
	connected   bool
	connectedAt time.Time

	// receiveTimeFallbacks: WS ticks where minute-bucketed exchange ts was stale (>2s); use receive time for triggered_at.
	receiveTimeFallbacks atomic.Uint64
}

func NewWorker(apiKey, feedURL string, rules *rule.Repository, eng *engine.Service, reconnect time.Duration, log *slog.Logger) *Worker {
	if reconnect <= 0 {
		reconnect = time.Second
	}
	return &Worker{
		apiKey:     apiKey,
		feedURL:    feedURL,
		rules:      rules,
		engine:     eng,
		log:        log,
		reconnect:  reconnect,
		subscribed: map[string]bool{},
	}
}

func (w *Worker) Connected() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.connected
}

// ReceiveTimeFallbacks counts ticks that used local receive time instead of a stale minute quote timestamp.
func (w *Worker) ReceiveTimeFallbacks() uint64 {
	if w == nil {
		return 0
	}
	return w.receiveTimeFallbacks.Load()
}

func (w *Worker) Run(ctx context.Context) {
	if w.apiKey == "" {
		w.log.Warn("TWELVEDATA_API_KEY not set; WebSocket feed disabled (EVAL ticks and backtests still work)")
		<-ctx.Done()
		return
	}
	backoff := w.reconnect
	const maxBackoff = 10 * time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		start := time.Now()
		err := w.session(ctx)
		w.mu.Lock()
		w.connected = false
		w.mu.Unlock()
		if err != nil && ctx.Err() == nil {
			w.log.Error("websocket session ended", "err", err, "backoff", backoff.String())
		}
		// Successful long session resets backoff.
		if time.Since(start) > 30*time.Second {
			backoff = w.reconnect
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		// Exponential backoff, capped so we recover well within 30s of process start.
		next := backoff * 2
		if next > maxBackoff {
			next = maxBackoff
		}
		backoff = next
	}
}

func (w *Worker) session(ctx context.Context) error {
	u, err := url.Parse(w.feedURL)
	if err != nil {
		return err
	}
	q := u.Query()
	if q.Get("apikey") == "" {
		q.Set("apikey", w.apiKey)
	}
	u.RawQuery = q.Encode()

	dialer := websocket.Dialer{HandshakeTimeout: 10 * time.Second}
	conn, _, err := dialer.DialContext(ctx, u.String(), nil)
	if err != nil {
		return err
	}
	defer conn.Close()
	w.mu.Lock()
	w.connected = true
	w.connectedAt = time.Now()
	w.subscribed = map[string]bool{}
	w.mu.Unlock()
	// Cold start / reconnect: re-warm indicators from REST so RSI/MACD match API.
	w.engine.InvalidateIndicatorWarm()
	w.log.Info("websocket connected", "url", stripKey(w.feedURL))

	if err := w.resync(ctx, conn); err != nil {
		return err
	}

	errCh := make(chan error, 1)
	go func() {
		for {
			_ = conn.SetReadDeadline(time.Now().Add(45 * time.Second))
			_, data, err := conn.ReadMessage()
			if err != nil {
				errCh <- err
				return
			}
			w.handleMessage(ctx, data)
		}
	}()

	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-errCh:
			return err
		case <-ping.C:
			_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
			if err := conn.WriteControl(websocket.PingMessage, []byte("ping"), time.Now().Add(5*time.Second)); err != nil {
				return err
			}
		case <-ticker.C:
			if err := w.resync(ctx, conn); err != nil {
				return err
			}
		case <-w.engine.SymbolChanges():
			if err := w.resync(ctx, conn); err != nil {
				return err
			}
		}
	}
}

func stripKey(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "wss://..."
	}
	q := u.Query()
	if q.Has("apikey") {
		q.Set("apikey", "***")
		u.RawQuery = q.Encode()
	}
	return u.String()
}

func (w *Worker) resync(ctx context.Context, conn *websocket.Conn) error {
	symbols, err := w.rules.AllSymbols(ctx)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	want := map[string]bool{}
	var list []string
	for _, s := range symbols {
		if strings.HasPrefix(s, "EVAL:") {
			continue
		}
		want[s] = true
		if !w.subscribed[s] {
			list = append(list, s)
		}
	}
	if len(list) > 0 {
		msg := map[string]any{
			"action": "subscribe",
			"params": map[string]any{
				"symbols": strings.Join(list, ","),
			},
		}
		if err := conn.WriteJSON(msg); err != nil {
			return err
		}
		w.log.Info("subscribed", "count", len(list))
	}
	// Keep previously subscribed symbols that are still wanted.
	for s := range w.subscribed {
		if want[s] {
			want[s] = true
		}
	}
	for s := range want {
		if w.subscribed[s] {
			want[s] = true
		}
	}
	// Merge: all currently wanted are subscribed after this call for new ones.
	for _, s := range list {
		w.subscribed[s] = true
	}
	// Drop tracking for symbols no longer wanted (TD unsubscribe optional).
	for s := range w.subscribed {
		if !want[s] {
			delete(w.subscribed, s)
		}
	}
	return nil
}

func (w *Worker) handleMessage(ctx context.Context, data []byte) {
	var msg map[string]any
	if err := json.Unmarshal(data, &msg); err != nil {
		return
	}
	event, _ := msg["event"].(string)
	if event != "" && event != "price" {
		return
	}
	symbol, _ := msg["symbol"].(string)
	if symbol == "" {
		return
	}
	price, ok := asFloat(msg["price"])
	if !ok {
		return
	}
	now := time.Now().UTC()
	ts := now
	if v, ok := msg["timestamp"]; ok {
		switch t := v.(type) {
		case float64:
			if t > 1e12 {
				ts = time.UnixMilli(int64(t)).UTC()
			} else if t > 1e10 {
				// microseconds
				ts = time.UnixMicro(int64(t)).UTC()
			} else {
				sec, frac := mathModf(t)
				ts = time.Unix(int64(sec), int64(frac*1e9)).UTC()
			}
		case string:
			if parsed, err := time.Parse(time.RFC3339Nano, t); err == nil {
				ts = parsed.UTC()
			}
		}
	}
	// Twelve Data often buckets quotes to the minute. If the exchange timestamp is
	// coarse and lagging, use receive time so triggered_at≈detection (level 5 <1s).
	if ts.Truncate(time.Minute).Equal(ts) && now.Sub(ts) > 2*time.Second {
		ts = now
		w.receiveTimeFallbacks.Add(1)
	}
	if ts.After(now) {
		ts = now
	}
	_ = w.engine.ProcessTick(ctx, engine.Tick{
		Symbol:     symbol,
		Price:      price,
		Timestamp:  ts,
		ReceivedAt: now,
	})
}

func mathModf(f float64) (float64, float64) {
	sec := float64(int64(f))
	return sec, f - sec
}

func asFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case string:
		var f float64
		if _, err := fmtFloat(n, &f); err != nil {
			return 0, false
		}
		return f, true
	default:
		return 0, false
	}
}

func fmtFloat(s string, f *float64) (int, error) {
	var n float64
	sign := 1.0
	i := 0
	if s == "" {
		return 0, errParse
	}
	if s[0] == '-' {
		sign = -1
		i++
	} else if s[0] == '+' {
		i++
	}
	dot := false
	div := 1.0
	digits := false
	for ; i < len(s); i++ {
		ch := s[i]
		if ch == '.' && !dot {
			dot = true
			continue
		}
		if ch < '0' || ch > '9' {
			return 0, errParse
		}
		digits = true
		if !dot {
			n = n*10 + float64(ch-'0')
		} else {
			div *= 10
			n += float64(ch-'0') / div
		}
	}
	if !digits {
		return 0, errParse
	}
	*f = n * sign
	return 1, nil
}

var errParse = errString("parse")

type errString string

func (e errString) Error() string { return string(e) }

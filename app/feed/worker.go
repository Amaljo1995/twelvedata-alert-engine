package feed

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/url"
	"strings"
	"sync"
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

	mu         sync.Mutex
	subscribed map[string]bool
}

func NewWorker(apiKey, feedURL string, rules *rule.Repository, eng *engine.Service, reconnect time.Duration, log *slog.Logger) *Worker {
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

func (w *Worker) Run(ctx context.Context) {
	if w.apiKey == "" {
		w.log.Warn("TWELVEDATA_API_KEY not set; WebSocket feed disabled (EVAL ticks and backtests still work)")
		<-ctx.Done()
		return
	}
	for {
		if ctx.Err() != nil {
			return
		}
		if err := w.session(ctx); err != nil {
			w.log.Error("websocket session ended", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(w.reconnect):
		}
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
	w.log.Info("websocket connected", "url", w.feedURL)

	// Initial subscribe.
	if err := w.resync(ctx, conn); err != nil {
		return err
	}

	errCh := make(chan error, 1)
	go func() {
		for {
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
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-errCh:
			return err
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
		w.log.Info("subscribed", "symbols", list)
	}
	w.subscribed = want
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
	ts := time.Now().UTC()
	if v, ok := msg["timestamp"]; ok {
		switch t := v.(type) {
		case float64:
			// Twelve Data often sends unix seconds.
			if t > 1e12 {
				ts = time.UnixMilli(int64(t)).UTC()
			} else {
				ts = time.Unix(int64(t), 0).UTC()
			}
		case string:
			if parsed, err := time.Parse(time.RFC3339Nano, t); err == nil {
				ts = parsed.UTC()
			}
		}
	}
	_ = w.engine.ProcessTick(ctx, engine.Tick{Symbol: symbol, Price: price, Timestamp: ts})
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
		_, err := parseFloat(n, &f)
		return f, err == nil
	default:
		return 0, false
	}
}

func parseFloat(s string, f *float64) (int, error) {
	var n float64
	dot := false
	div := 1.0
	if s == "" {
		return 0, errParse
	}
	for i, ch := range s {
		if ch == '.' && !dot {
			dot = true
			continue
		}
		if ch < '0' || ch > '9' {
			if i == 0 && (ch == '-' || ch == '+') {
				continue
			}
			return 0, errParse
		}
		if !dot {
			n = n*10 + float64(ch-'0')
		} else {
			div *= 10
			n += float64(ch-'0') / div
		}
	}
	if s[0] == '-' {
		n = -n
	}
	*f = n
	return 1, nil
}

var errParse = errString("parse")

type errString string

func (e errString) Error() string { return string(e) }

package rule

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amal-jose/hackathon-alert-engine/app/alert"
	"github.com/amal-jose/hackathon-alert-engine/app/condition"
	"github.com/amal-jose/hackathon-alert-engine/app/engine"
	"github.com/amal-jose/hackathon-alert-engine/internal/httpx"
	"github.com/amal-jose/hackathon-alert-engine/internal/store"
	"github.com/gin-gonic/gin"
)

func TestCreateRuleValidation400(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	eng := engine.NewService(EngineSource{Repo: NewRepository(db)}, alert.NewRepository(db), alert.NewFireStateRepo(db), alert.NewEvalTickRepo(db), nil, log)
	svc := NewService(NewRepository(db), eng)
	ctrl := NewController(svc, eng, EngineSource{Repo: NewRepository(db)})
	r := gin.New()
	ctrl.Register(r)

	cases := []struct {
		name string
		body string
		want string
	}{
		{"symbols string", `{"name":"x","symbols":"BTC/USD","condition":{"left":{"price":{}},"op":"gt","right":{"value":0}}}`, "symbols"},
		{"unknown indicator", `{"name":"x","symbols":["BTC/USD"],"condition":{"left":{"indicator":{"name":"foo","interval":"1day","time_period":14}},"op":"lt","right":{"value":30}}}`, "indicator.name"},
		{"time_period 0", `{"name":"x","symbols":["BTC/USD"],"condition":{"left":{"indicator":{"name":"rsi","interval":"1day","time_period":0}},"op":"lt","right":{"value":30}}}`, "time_period"},
		{"multi operand", `{"name":"x","symbols":["BTC/USD"],"condition":{"left":{"price":{},"value":1},"op":"gt","right":{"value":0}}}`, "exactly one key"},
		{"all and any", `{"name":"x","symbols":["BTC/USD"],"condition":{"all":[{"left":{"price":{}},"op":"gt","right":{"value":0}}],"any":[{"left":{"price":{}},"op":"lt","right":{"value":1}}]}}`, "all"},
	}
	cases = append(cases,
		struct{ name, body, want string }{"too many symbols", ruleBody(symbolsJSON(MaxSymbolsPerRule+1), priceCmp), "symbols: at most"},
		struct{ name, body, want string }{"long symbol", ruleBody(`["`+strings.Repeat("A", MaxSymbolLen+1)+`"]`, priceCmp), "symbols[0]"},
		struct{ name, body, want string }{"symbol with space", ruleBody(`["BTC USD"]`, priceCmp), "symbols[0]"},
		struct{ name, body, want string }{"too deep", ruleBody(`["BTC/USD"]`, nested(condition.MaxDepth+1)), "nesting deeper"},
		struct{ name, body, want string }{"mixed daily and stream", ruleBody(`["BTC/USD"]`, `{"all":[{"left":{"indicator":{"name":"rsi","interval":"1day","time_period":14}},"op":"lt","right":{"value":30}},{"left":{"indicator":{"name":"rsi","interval":"1min","time_period":14}},"op":"lt","right":{"value":30}}]}`), "cannot mix"},
		struct{ name, body, want string }{"unknown output", ruleBody(`["BTC/USD"]`, `{"left":{"indicator":{"name":"macd","interval":"1day","output":"macd_signall"}},"op":"gt","right":{"value":0}}`), "output"},
		struct{ name, body, want string }{"too wide", ruleBody(`["BTC/USD"]`, wide(condition.MaxGroupWidth+1)), "at most"},
	)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/users/u1/rules", bytes.NewReader([]byte(tc.body)))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			if w.Code == http.StatusCreated {
				t.Fatal("must never 201 on invalid body")
			}
			var resp map[string]string
			_ = json.Unmarshal(w.Body.Bytes(), &resp)
			if !strings.Contains(resp["error"], tc.want) {
				t.Fatalf("error=%q want substring %q", resp["error"], tc.want)
			}
		})
	}
}

const priceCmp = `{"left":{"price":{}},"op":"gt","right":{"value":0}}`

func ruleBody(symbols, cond string) string {
	return `{"name":"x","symbols":` + symbols + `,"condition":` + cond + `}`
}

func symbolsJSON(n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = fmt.Sprintf(`"EVAL:S%d"`, i)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

func nested(depth int) string {
	c := priceCmp
	for i := 1; i < depth; i++ {
		c = `{"all":[` + c + `]}`
	}
	return c
}

func wide(n int) string {
	parts := make([]string, n)
	for i := range parts {
		parts[i] = priceCmp
	}
	return `{"any":[` + strings.Join(parts, ",") + `]}`
}

func newTestRouter(t *testing.T) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.ReleaseMode)
	db, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError}))
	eng := engine.NewService(EngineSource{Repo: NewRepository(db)}, alert.NewRepository(db), alert.NewFireStateRepo(db), alert.NewEvalTickRepo(db), nil, log)
	ctrl := NewController(NewService(NewRepository(db), eng), eng, EngineSource{Repo: NewRepository(db)})
	r := gin.New()
	r.Use(httpx.LimitBody(log))
	ctrl.Register(r)
	return r
}

func TestCreateRuleWithinCapsIs201(t *testing.T) {
	r := newTestRouter(t)
	for name, body := range map[string]string{
		"depth 32":              ruleBody(`["BTC/USD"]`, nested(32)),
		"200 symbols":           ruleBody(symbolsJSON(MaxSymbolsPerRule), priceCmp),
		"slash and dot symbols": ruleBody(`["EUR/USD","BRK.B","EVAL:X"]`, priceCmp),
	} {
		req := httptest.NewRequest(http.MethodPost, "/users/u1/rules", strings.NewReader(body))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != http.StatusCreated {
			t.Fatalf("%s: status=%d body=%s", name, w.Code, w.Body.String())
		}
	}
}

func TestCreateRuleOversizedBody413(t *testing.T) {
	r := newTestRouter(t)
	body := ruleBody(`["`+strings.Repeat("A", httpx.MaxBodyBytes)+`"]`, priceCmp)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/users/u1/rules", strings.NewReader(body)))
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("status=%d", w.Code)
	}
}

func TestBacktestDaysValidation(t *testing.T) {
	r := newTestRouter(t)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/users/u1/rules", strings.NewReader(ruleBody(`["BTC/USD"]`, priceCmp))))
	var created struct {
		RuleID string `json:"rule_id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || created.RuleID == "" {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	for _, days := range []string{"0", "-1", "5001", "abc", "9223372036854775807"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/users/u1/rules/"+created.RuleID+"/backtest?days="+days, nil))
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "days") {
			t.Fatalf("days=%s: status=%d body=%s", days, w.Code, w.Body.String())
		}
	}
}

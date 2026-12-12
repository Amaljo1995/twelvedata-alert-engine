package rule

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amal-jose/hackathon-alert-engine/app/alert"
	"github.com/amal-jose/hackathon-alert-engine/app/engine"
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
	defer db.Close()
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

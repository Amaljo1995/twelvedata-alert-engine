package httpx

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestServerTimeoutsWithoutWriteTimeout(t *testing.T) {
	s := NewServer(":0", http.NotFoundHandler(), slog.Default())
	hs := s.httpServer
	if hs.ReadTimeout <= 0 || hs.ReadHeaderTimeout <= 0 || hs.IdleTimeout <= 0 || hs.MaxHeaderBytes <= 0 {
		t.Fatalf("missing limits: %+v", hs)
	}
	if hs.WriteTimeout != 0 {
		t.Fatalf("WriteTimeout must stay 0 (backtests may wait for the next credit window), got %v", hs.WriteTimeout)
	}
	if hs.ReadTimeout > time.Minute {
		t.Fatalf("ReadTimeout too long: %v", hs.ReadTimeout)
	}
}

func newTestRouter() *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(LimitBody(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelError + 4}))))
	r.POST("/x", func(c *gin.Context) {
		var v map[string]any
		if err := c.ShouldBindJSON(&v); err != nil {
			BodyReadError(c, err)
			return
		}
		c.Status(http.StatusOK)
	})
	r.GET("/boom", func(c *gin.Context) {
		Internal(c, "boom", errBoom("secret detail /data/engine.db"))
	})
	return r
}

type errBoom string

func (e errBoom) Error() string { return string(e) }

func TestBodyLimit413And400(t *testing.T) {
	r := newTestRouter()
	big := `{"a":"` + strings.Repeat("x", MaxBodyBytes) + `"}`
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(big)))
	if w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body: status=%d", w.Code)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"a":`)))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("malformed body: status=%d", w.Code)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(`{"a":1}`)))
	if w.Code != http.StatusOK {
		t.Fatalf("small body: status=%d", w.Code)
	}
}

func TestInternalHidesDetails(t *testing.T) {
	w := httptest.NewRecorder()
	newTestRouter().ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/boom", nil))
	if w.Code != http.StatusInternalServerError || strings.Contains(w.Body.String(), "secret") {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
}

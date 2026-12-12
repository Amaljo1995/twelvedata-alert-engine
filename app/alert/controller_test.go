package alert

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/amal-jose/hackathon-alert-engine/internal/store"
	"github.com/gin-gonic/gin"
)

func TestAlertsSinceInvalidTimestamp(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	c := NewController(NewRepository(db))
	r := gin.New()
	c.Register(r)

	req := httptest.NewRequest(http.MethodGet, "/users/u1/alerts?since=not-a-time", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "since") {
		t.Fatalf("body=%s", w.Body.String())
	}
}

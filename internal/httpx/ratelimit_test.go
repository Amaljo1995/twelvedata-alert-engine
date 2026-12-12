package httpx

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestPerIPRateLimitAllowsBurstThen429(t *testing.T) {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(PerIPRateLimit(100, 3))
	r.GET("/x", func(c *gin.Context) { c.String(200, "ok") })
	r.GET("/healthz", func(c *gin.Context) { c.String(200, "ok") })

	hit := func(path string) int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "1.2.3.4:9999"
		r.ServeHTTP(w, req)
		return w.Code
	}
	for i := 0; i < 3; i++ {
		if hit("/x") != 200 {
			t.Fatalf("burst hit %d not 200", i)
		}
	}
	if hit("/x") != 429 {
		t.Fatal("expected 429 after burst")
	}
	if hit("/healthz") != 200 {
		t.Fatal("healthz must bypass the limiter")
	}
}

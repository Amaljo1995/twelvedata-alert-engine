package api

import (
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/alert"
	"github.com/amal-jose/hackathon-alert-engine/app/eval"
	"github.com/amal-jose/hackathon-alert-engine/app/openapi"
	"github.com/amal-jose/hackathon-alert-engine/app/rule"
	"github.com/amal-jose/hackathon-alert-engine/app/ui"
	"github.com/amal-jose/hackathon-alert-engine/internal/httpx"
	"github.com/gin-gonic/gin"
)

type Deps struct {
	Rules   *rule.Controller
	Alerts  *alert.Controller
	Eval    *eval.Controller
	Metrics func() gin.H
	Log     *slog.Logger
}

func NewRouter(deps Deps) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	// Explicit middleware only — never gin.Default().
	r := gin.New()
	r.Use(gin.CustomRecoveryWithWriter(io.Discard, func(c *gin.Context, rec any) {
		if deps.Log != nil {
			deps.Log.Error("panic", "panic", rec, "path", c.Request.URL.Path)
		}
		httpx.Error(c, http.StatusInternalServerError, "internal error")
	}))
	r.Use(requestLog(deps.Log))
	r.Use(httpx.LimitBody(deps.Log))
	r.Use(httpx.DefaultAPILimit())

	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	r.GET("/metrics", func(c *gin.Context) {
		if deps.Metrics == nil {
			c.JSON(http.StatusOK, gin.H{"latency": gin.H{"samples": 0, "p50_ms": 0, "p99_ms": 0}})
			return
		}
		c.JSON(http.StatusOK, deps.Metrics())
	})

	openapi.Register(r)
	deps.Rules.Register(r)
	deps.Alerts.Register(r)
	deps.Eval.Register(r)
	ui.Register(r)

	return r
}

func requestLog(log *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		log.Info("http",
			"method", c.Request.Method,
			"path", c.Request.URL.Path,
			"status", c.Writer.Status(),
			"dur", time.Since(start).String(),
		)
	}
}

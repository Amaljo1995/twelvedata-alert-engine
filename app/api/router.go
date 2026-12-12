package api

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/alert"
	"github.com/amal-jose/hackathon-alert-engine/app/eval"
	"github.com/amal-jose/hackathon-alert-engine/app/openapi"
	"github.com/amal-jose/hackathon-alert-engine/app/rule"
	"github.com/amal-jose/hackathon-alert-engine/app/ui"
	"github.com/gin-gonic/gin"
)

type Deps struct {
	Rules  *rule.Controller
	Alerts *alert.Controller
	Eval   *eval.Controller
	Log    *slog.Logger
}

func NewRouter(deps Deps) *gin.Engine {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.Use(gin.Recovery())
	r.Use(requestLog(deps.Log))

	r.GET("/healthz", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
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

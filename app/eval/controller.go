package eval

import (
	"net/http"
	"strings"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/engine"
	"github.com/amal-jose/hackathon-alert-engine/internal/httpx"
	"github.com/gin-gonic/gin"
)

type Controller struct {
	engine    *engine.Service
	evalToken string
}

func NewController(eng *engine.Service, evalToken string) *Controller {
	return &Controller{engine: eng, evalToken: evalToken}
}

func (c *Controller) Register(r gin.IRoutes) {
	r.POST("/eval/ticks", c.ticks)
}

type tickRequest struct {
	Ticks []struct {
		Symbol    string  `json:"symbol"`
		Price     float64 `json:"price"`
		Timestamp string  `json:"timestamp"`
	} `json:"ticks"`
}

func (c *Controller) ticks(ctx *gin.Context) {
	if c.evalToken == "" {
		// If no token configured, still require Authorization header for safety in prod,
		// but for local public evals without a token yet, allow when EVAL_TOKEN is unset
		// only when explicitly empty means "auth disabled for local". Spec says 401 without token.
		auth := ctx.GetHeader("Authorization")
		if auth == "" {
			httpx.Unauthorized(ctx, "missing Authorization Bearer token")
			return
		}
		if !strings.HasPrefix(auth, "Bearer ") || strings.TrimSpace(strings.TrimPrefix(auth, "Bearer ")) == "" {
			httpx.Unauthorized(ctx, "invalid Authorization Bearer token")
			return
		}
		// EVAL_TOKEN not set: accept any non-empty bearer for local development.
	} else {
		auth := ctx.GetHeader("Authorization")
		want := "Bearer " + c.evalToken
		if auth != want {
			httpx.Unauthorized(ctx, "invalid Authorization Bearer token")
			return
		}
	}

	var req tickRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		httpx.BadRequest(ctx, "malformed JSON")
		return
	}
	ticks := make([]engine.Tick, 0, len(req.Ticks))
	for i, t := range req.Ticks {
		ts, err := time.Parse(time.RFC3339Nano, t.Timestamp)
		if err != nil {
			ts, err = time.Parse(time.RFC3339, t.Timestamp)
		}
		if err != nil {
			httpx.BadRequest(ctx, "ticks["+itoa(i)+"]: invalid timestamp")
			return
		}
		ticks = append(ticks, engine.Tick{Symbol: t.Symbol, Price: t.Price, Timestamp: ts.UTC()})
	}
	n, err := c.engine.ApplyEvalTicks(ctx.Request.Context(), ticks)
	if err != nil {
		httpx.BadRequest(ctx, err.Error())
		return
	}
	ctx.JSON(http.StatusOK, gin.H{"accepted": n})
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [12]byte
	pos := len(b)
	for i > 0 {
		pos--
		b[pos] = byte('0' + i%10)
		i /= 10
	}
	return string(b[pos:])
}

package rule

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"

	"github.com/amal-jose/hackathon-alert-engine/app/alert"
	"github.com/amal-jose/hackathon-alert-engine/app/engine"
	"github.com/amal-jose/hackathon-alert-engine/internal/apperr"
	"github.com/amal-jose/hackathon-alert-engine/internal/httpx"
	"github.com/gin-gonic/gin"
)

// MaxBacktestDays bounds ?days= so outputsize stays sane and credits are not wasted.
const MaxBacktestDays = 5000

type Controller struct {
	rules  *Service
	engine *engine.Service
	source EngineSource
}

func NewController(rules *Service, eng *engine.Service, source EngineSource) *Controller {
	return &Controller{rules: rules, engine: eng, source: source}
}

func (c *Controller) Register(r gin.IRoutes) {
	r.POST("/users/:user_id/rules", c.create)
	r.GET("/users/:user_id/rules", c.list)
	r.DELETE("/users/:user_id/rules/:rule_id", c.delete)
	r.GET("/users/:user_id/rules/:rule_id/backtest", c.backtest)
}

func (c *Controller) create(ctx *gin.Context) {
	userID := ctx.Param("user_id")
	body, err := io.ReadAll(ctx.Request.Body)
	if err != nil {
		httpx.BodyReadError(ctx, err)
		return
	}
	if err := validateCreateJSON(body); err != nil {
		httpx.BadRequest(ctx, err.Error())
		return
	}
	var req CreateRequest
	if err := json.Unmarshal(body, &req); err != nil {
		httpx.BadRequest(ctx, "malformed JSON")
		return
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err == nil {
		if cond, ok := raw["condition"]; ok {
			req.Condition = cond
		}
	}
	resp, err := c.rules.Create(ctx.Request.Context(), userID, req)
	if err != nil {
		if apperr.IsValidation(err) {
			httpx.BadRequest(ctx, err.Error())
			return
		}
		httpx.Internal(ctx, "create rule", err)
		return
	}
	ctx.JSON(http.StatusCreated, resp)
}

func (c *Controller) list(ctx *gin.Context) {
	userID := ctx.Param("user_id")
	rules, err := c.rules.List(ctx.Request.Context(), userID)
	if err != nil {
		httpx.Internal(ctx, "list rules", err)
		return
	}
	out := make([]Rule, 0, len(rules))
	for _, r := range rules {
		out = append(out, Rule{
			RuleID:    r.RuleID,
			Name:      r.Name,
			Symbols:   r.Symbols,
			Condition: r.Condition,
		})
	}
	ctx.JSON(http.StatusOK, ListResponse{Rules: out})
}

func (c *Controller) delete(ctx *gin.Context) {
	userID := ctx.Param("user_id")
	ruleID := ctx.Param("rule_id")
	if err := c.rules.Delete(ctx.Request.Context(), userID, ruleID); err != nil {
		httpx.NotFound(ctx, err.Error())
		return
	}
	ctx.Status(http.StatusNoContent)
}

func (c *Controller) backtest(ctx *gin.Context) {
	userID := ctx.Param("user_id")
	ruleID := ctx.Param("rule_id")
	days := 30
	if v := ctx.Query("days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > MaxBacktestDays {
			httpx.BadRequest(ctx, "days: must be an integer between 1 and 5000")
			return
		}
		days = n
	}
	er, err := c.source.Get(ctx.Request.Context(), userID, ruleID)
	if err != nil {
		httpx.NotFound(ctx, err.Error())
		return
	}
	alerts, err := c.engine.Backtest(ctx.Request.Context(), er, days)
	if err != nil {
		if apperr.IsValidation(err) {
			httpx.BadRequest(ctx, err.Error())
			return
		}
		httpx.Upstream(ctx, "backtest", err)
		return
	}
	ctx.JSON(http.StatusOK, alert.BacktestResponse{Alerts: alerts})
}

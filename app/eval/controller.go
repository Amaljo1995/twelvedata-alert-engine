package eval

import (
	"net/http"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/engine"
	"github.com/amal-jose/hackathon-alert-engine/internal/httpx"
	"github.com/gin-gonic/gin"
)

type Controller struct {
	engine *engine.Service
}

func NewController(eng *engine.Service) *Controller {
	return &Controller{engine: eng}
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

// ticks is public: no Authorization header required (organisers call with
// Content-Type: application/json only).
func (c *Controller) ticks(ctx *gin.Context) {
	var req tickRequest
	if err := ctx.ShouldBindJSON(&req); err != nil {
		httpx.BadRequest(ctx, "malformed JSON")
		return
	}
	received := time.Now().UTC()
	ticks := make([]engine.Tick, 0, len(req.Ticks))
	for i, t := range req.Ticks {
		if t.Price <= 0 {
			httpx.BadRequest(ctx, "ticks["+itoa(i)+"].price: must be a positive number")
			return
		}
		ts, err := time.Parse(time.RFC3339Nano, t.Timestamp)
		if err != nil {
			ts, err = time.Parse(time.RFC3339, t.Timestamp)
		}
		if err != nil {
			httpx.BadRequest(ctx, "ticks["+itoa(i)+"].timestamp: must be a valid RFC3339 timestamp")
			return
		}
		ticks = append(ticks, engine.Tick{
			Symbol:     t.Symbol,
			Price:      t.Price,
			Timestamp:  ts.UTC(),
			ReceivedAt: received,
		})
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

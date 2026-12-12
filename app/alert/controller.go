package alert

import (
	"net/http"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/internal/httpx"
	"github.com/gin-gonic/gin"
)

type Controller struct {
	repo *Repository
}

func NewController(repo *Repository) *Controller {
	return &Controller{repo: repo}
}

func (c *Controller) Register(r gin.IRoutes) {
	r.GET("/users/:user_id/alerts", c.list)
}

func (c *Controller) list(ctx *gin.Context) {
	userID := ctx.Param("user_id")
	since := ctx.Query("since")
	if since == "" {
		since = time.Now().UTC().Add(-24 * time.Hour).Format(time.RFC3339)
	} else {
		var t time.Time
		var err error
		if t, err = time.Parse(time.RFC3339Nano, since); err != nil {
			if t, err = time.Parse(time.RFC3339, since); err != nil {
				httpx.BadRequest(ctx, "since: must be a valid RFC3339 timestamp")
				return
			}
		}
		since = t.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	// Normalize default since for lexicographic string compare.
	if t, err := time.Parse(time.RFC3339Nano, since); err == nil {
		since = t.UTC().Format("2006-01-02T15:04:05.000Z")
	} else if t, err := time.Parse(time.RFC3339, since); err == nil {
		since = t.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	alerts, err := c.repo.ListSince(ctx.Request.Context(), userID, since)
	if err != nil {
		httpx.Error(ctx, http.StatusInternalServerError, err.Error())
		return
	}
	out := make([]Alert, 0, len(alerts))
	for _, a := range alerts {
		out = append(out, Alert{
			AlertID:     a.AlertID,
			RuleID:      a.RuleID,
			Symbol:      a.Symbol,
			TriggeredAt: a.TriggeredAt,
			DetectedAt:  a.DetectedAt,
			Values:      a.Values,
		})
	}
	ctx.JSON(http.StatusOK, ListResponse{Alerts: out})
}

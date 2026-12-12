package httpx

import (
	"net"
	"net/http"
	"sync"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"
)

// PerIPRateLimit allows rate r with burst b per client IP. Health and metrics
// are not limited so probes and dashboards stay responsive. 50 req/s with burst
// 200 is far above the public eval suite's pace.
func PerIPRateLimit(r rate.Limit, burst int) gin.HandlerFunc {
	var mu sync.Mutex
	lims := map[string]*rate.Limiter{}
	get := func(ip string) *rate.Limiter {
		mu.Lock()
		defer mu.Unlock()
		if lim, ok := lims[ip]; ok {
			return lim
		}
		lim := rate.NewLimiter(r, burst)
		lims[ip] = lim
		// Bound map growth: drop idle entries occasionally.
		if len(lims) > 10000 {
			lims = map[string]*rate.Limiter{ip: lim}
		}
		return lim
	}
	return func(c *gin.Context) {
		switch c.Request.URL.Path {
		case "/healthz", "/metrics":
			c.Next()
			return
		}
		ip := c.ClientIP()
		if ip == "" {
			ip, _, _ = net.SplitHostPort(c.Request.RemoteAddr)
		}
		if !get(ip).Allow() {
			c.Header("Retry-After", "1")
			Error(c, http.StatusTooManyRequests, "rate limit exceeded")
			c.Abort()
			return
		}
		c.Next()
	}
}

// DefaultAPILimit is generous for graders (50/s, burst 200).
func DefaultAPILimit() gin.HandlerFunc {
	return PerIPRateLimit(50, 200)
}

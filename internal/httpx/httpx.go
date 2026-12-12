package httpx

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

func Error(c *gin.Context, status int, reason string) {
	c.AbortWithStatusJSON(status, gin.H{"error": reason})
}

func BadRequest(c *gin.Context, reason string) {
	Error(c, http.StatusBadRequest, reason)
}

// MaxBodyBytes caps request bodies; about 10k ticks, far above any real batch.
const MaxBodyBytes = 1 << 20

const loggerKey = "httpx.logger"

// LimitBody caps the request body and makes the logger available to handlers.
func LimitBody(log *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, MaxBodyBytes)
		if log != nil {
			c.Set(loggerKey, log)
		}
		c.Next()
	}
}

func logger(c *gin.Context) *slog.Logger {
	if v, ok := c.Get(loggerKey); ok {
		if l, ok := v.(*slog.Logger); ok {
			return l
		}
	}
	return slog.Default()
}

// BodyReadError answers 413 for an oversized body and 400 for anything else
// that stops the body from being read or decoded.
func BodyReadError(c *gin.Context, err error) {
	var mbe *http.MaxBytesError
	if errors.As(err, &mbe) {
		Error(c, http.StatusRequestEntityTooLarge, "request body must be at most 1 MiB")
		return
	}
	BadRequest(c, "malformed JSON")
}

// Internal logs err and answers 500 without exposing its details.
func Internal(c *gin.Context, op string, err error) {
	logger(c).Error(op+" failed", "err", err.Error(), "path", c.Request.URL.Path)
	Error(c, http.StatusInternalServerError, "internal error")
}

// Upstream logs err and answers 502 for market-data failures, without details.
func Upstream(c *gin.Context, op string, err error) {
	logger(c).Warn(op+" upstream failed", "err", err.Error(), "path", c.Request.URL.Path)
	Error(c, http.StatusBadGateway, "market data provider unavailable; try again shortly")
}

func Unauthorized(c *gin.Context, reason string) {
	Error(c, http.StatusUnauthorized, reason)
}

func NotFound(c *gin.Context, reason string) {
	Error(c, http.StatusNotFound, reason)
}

type Server struct {
	httpServer *http.Server
	log        *slog.Logger
}

func NewServer(addr string, handler http.Handler, log *slog.Logger) *Server {
	return &Server{
		// No WriteTimeout: a backtest can legitimately wait up to a minute for
		// the next credit window after a 429.
		httpServer: &http.Server{
			Addr:              addr,
			Handler:           handler,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			IdleTimeout:       60 * time.Second,
			MaxHeaderBytes:    64 << 10,
		},
		log: log,
	}
}

func (s *Server) Start() error {
	s.log.Info("listening", "addr", s.httpServer.Addr)
	return s.httpServer.ListenAndServe()
}

func (s *Server) Shutdown(ctx context.Context) error {
	return s.httpServer.Shutdown(ctx)
}

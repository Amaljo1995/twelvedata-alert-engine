package config

import (
	"os"
	"strconv"
	"time"
)

type Config struct {
	HTTPAddr         string
	Port             string
	DatabasePath     string
	TwelveDataAPIKey string
	EvalToken        string
	FeedURL          string
	CandlesPath      string // optional local candles for offline/daily evals
	LogLevel         string
	CreditBudget     int
	WSReconnectDelay time.Duration
	ShutdownTimeout  time.Duration
}

func Load() Config {
	port := env("PORT", "")
	if port == "" {
		port = env("HTTP_PORT", "8080")
	}
	return Config{
		HTTPAddr:         env("HTTP_ADDR", "0.0.0.0"),
		Port:             port,
		DatabasePath:     env("DATABASE_PATH", "data/engine.db"),
		TwelveDataAPIKey: firstNonEmpty(os.Getenv("TWELVEDATA_API_KEY"), os.Getenv("FEED_API_KEY")),
		EvalToken:        env("EVAL_TOKEN", ""),
		FeedURL:          env("FEED_URL", "wss://ws.twelvedata.com/v1/quotes/price"),
		CandlesPath:      env("CANDLES_PATH", "evals/public_candles.json"),
		LogLevel:         env("LOG_LEVEL", "info"),
		CreditBudget:     envInt("CREDIT_BUDGET", 610),
		WSReconnectDelay: envDuration("WS_RECONNECT_DELAY", 2*time.Second),
		ShutdownTimeout:  envDuration("SHUTDOWN_TIMEOUT", 30*time.Second),
	}
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envInt(k string, def int) int {
	if v := os.Getenv(k); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

func envDuration(k string, def time.Duration) time.Duration {
	if v := os.Getenv(k); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return def
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

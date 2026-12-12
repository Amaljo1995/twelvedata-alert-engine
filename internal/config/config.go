package config

import (
	"bufio"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	HTTPAddr         string
	Port             string
	DatabasePath     string
	TwelveDataAPIKey string
	FeedURL          string
	CandlesPath      string // optional local candles for offline/daily evals
	LogLevel         string
	CreditBudget     int
	SeriesCacheTTL   time.Duration
	WSReconnectDelay time.Duration
	ShutdownTimeout  time.Duration
	NewsPollInterval time.Duration
}

// LoadDotEnv loads KEY=VALUE pairs from path into the process env if not already set.
// Secrets must live in a gitignored file; values are never logged.
func LoadDotEnv(path string) {
	f, err := os.Open(filepath.Clean(path)) // #nosec G304 -- fixed .env path chosen by the operator
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if len(v) >= 2 {
			if (v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'') {
				v = v[1 : len(v)-1]
			}
		}
		if os.Getenv(k) == "" {
			_ = os.Setenv(k, v)
		}
	}
}

func Load() Config {
	LoadDotEnv(".env")
	port := env("PORT", "")
	if port == "" {
		port = env("HTTP_PORT", "8080")
	}
	return Config{
		HTTPAddr:         env("HTTP_ADDR", "0.0.0.0"),
		Port:             port,
		DatabasePath:     env("DATABASE_PATH", "data/engine.db"),
		TwelveDataAPIKey: firstNonEmpty(os.Getenv("TWELVEDATA_API_KEY"), os.Getenv("FEED_API_KEY")),
		FeedURL:          env("FEED_URL", "wss://ws.twelvedata.com/v1/quotes/price"),
		CandlesPath:      env("CANDLES_PATH", "evals/public_candles.json"),
		LogLevel:         env("LOG_LEVEL", "info"),
		CreditBudget:     envInt("CREDIT_BUDGET", 610),
		SeriesCacheTTL:   envDuration("SERIES_CACHE_TTL", 30*time.Minute),
		WSReconnectDelay: envDuration("WS_RECONNECT_DELAY", 2*time.Second),
		ShutdownTimeout:  envDuration("SHUTDOWN_TIMEOUT", 30*time.Second),
		NewsPollInterval: envDuration("NEWS_POLL_INTERVAL", time.Minute),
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

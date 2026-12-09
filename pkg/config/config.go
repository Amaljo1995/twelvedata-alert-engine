package config

import (
	"os"
	"strconv"
	"time"
)

// Config holds all application configuration
type Config struct {
	// Server
	HTTPAddr string
	HTTPPort int

	// Feed
	FeedType           string // "twelvedata-ws", "twelvedata-rest", "generic-ws", "synthetic"
	FeedURL            string
	FeedAPIKey         string
	FeedSymbols        []string
	FeedPollInterval   time.Duration
	FeedQueueSize      int
	FeedReconnectDelay time.Duration

	// Synthetic feed for testing
	SyntheticTickRate    int   // ticks per second
	SyntheticNumSymbols  int   // number of symbols to generate
	SyntheticPriceMin    int   // min price in cents
	SyntheticPriceMax    int   // max price in cents
	SyntheticVariability int   // price change variability (0-100)

	// Engine
	EngineWorkers      int           // number of worker goroutines per symbol
	EngineBufferSize   int           // per-symbol buffer size
	EngineMaxRules     int           // max rules per user
	EngineHysteresisPct float64      // hysteresis for crossing rules (%)
	EngineTimeout      time.Duration // tick processing timeout

	// Delivery
	DeliveryWorkers   int
	DeliveryQueueSize int
	DeliveryRetries   int
	DeliveryTimeout   time.Duration

	// Persistence
	PersistenceType string // "memory", "sqlite", "postgres"
	DatabaseURL     string

	// Observability
	MetricsEnabled bool
	LogLevel       string
}

// LoadFromEnv loads configuration from environment variables with defaults
func LoadFromEnv() *Config {
	// PORT env var takes precedence (used by most cloud platforms)
	port := getEnvInt("PORT", 0)
	if port == 0 {
		port = getEnvInt("HTTP_PORT", 8080)
	}

	return &Config{
		// Server
		HTTPAddr: getEnv("HTTP_ADDR", "0.0.0.0"),
		HTTPPort: port,

		// Feed
		FeedType:           getEnv("FEED_TYPE", "synthetic"),
		FeedURL:            getEnv("FEED_URL", "wss://ws.twelvedata.com/v1/quotes/price"),
		FeedAPIKey:         getAPIKey(),
		FeedSymbols:        getEnvSlice("FEED_SYMBOLS", []string{"AAPL", "GOOGL", "MSFT", "TSLA", "BTC/USD"}),
		FeedPollInterval:   getEnvDuration("FEED_POLL_INTERVAL", 1*time.Second),
		FeedQueueSize:      getEnvInt("FEED_QUEUE_SIZE", 10000),
		FeedReconnectDelay: getEnvDuration("FEED_RECONNECT_DELAY", 5*time.Second),

		// Synthetic feed
		SyntheticTickRate:    getEnvInt("SYNTHETIC_TICK_RATE", 1000),
		SyntheticNumSymbols:  getEnvInt("SYNTHETIC_NUM_SYMBOLS", 100),
		SyntheticPriceMin:    getEnvInt("SYNTHETIC_PRICE_MIN", 1000),
		SyntheticPriceMax:    getEnvInt("SYNTHETIC_PRICE_MAX", 500000),
		SyntheticVariability: getEnvInt("SYNTHETIC_VARIABILITY", 5),

		// Engine
		EngineWorkers:      getEnvInt("ENGINE_WORKERS", 4),
		EngineBufferSize:   getEnvInt("ENGINE_BUFFER_SIZE", 1000),
		EngineMaxRules:     getEnvInt("ENGINE_MAX_RULES", 1000),
		EngineHysteresisPct: getEnvFloat("ENGINE_HYSTERESIS_PCT", 0.1),
		EngineTimeout:      getEnvDuration("ENGINE_TIMEOUT", 100*time.Millisecond),

		// Delivery
		DeliveryWorkers:   getEnvInt("DELIVERY_WORKERS", 10),
		DeliveryQueueSize: getEnvInt("DELIVERY_QUEUE_SIZE", 10000),
		DeliveryRetries:   getEnvInt("DELIVERY_RETRIES", 3),
		DeliveryTimeout:   getEnvDuration("DELIVERY_TIMEOUT", 5*time.Second),

		// Persistence
		PersistenceType: getEnv("PERSISTENCE_TYPE", "memory"),
		DatabaseURL:     getEnv("DATABASE_URL", ""),

		// Observability
		MetricsEnabled: getEnvBool("METRICS_ENABLED", true),
		LogLevel:       getEnv("LOG_LEVEL", "info"),
	}
}

func getEnv(key, defaultVal string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return defaultVal
}

func getEnvInt(key string, defaultVal int) int {
	if val := os.Getenv(key); val != "" {
		if i, err := strconv.Atoi(val); err == nil {
			return i
		}
	}
	return defaultVal
}

func getEnvFloat(key string, defaultVal float64) float64 {
	if val := os.Getenv(key); val != "" {
		if f, err := strconv.ParseFloat(val, 64); err == nil {
			return f
		}
	}
	return defaultVal
}

func getEnvBool(key string, defaultVal bool) bool {
	if val := os.Getenv(key); val != "" {
		if b, err := strconv.ParseBool(val); err == nil {
			return b
		}
	}
	return defaultVal
}

func getEnvDuration(key string, defaultVal time.Duration) time.Duration {
	if val := os.Getenv(key); val != "" {
		if d, err := time.ParseDuration(val); err == nil {
			return d
		}
	}
	return defaultVal
}

func getEnvSlice(key string, defaultVal []string) []string {
	if val := os.Getenv(key); val != "" {
		// Simple comma-separated parsing
		result := []string{}
		current := ""
		for _, ch := range val {
			if ch == ',' {
				if current != "" {
					result = append(result, current)
					current = ""
				}
			} else {
				current += string(ch)
			}
		}
		if current != "" {
			result = append(result, current)
		}
		if len(result) > 0 {
			return result
		}
	}
	return defaultVal
}

func getAPIKey() string {
	// Try FEED_API_KEY first, then TWELVEDATA_API_KEY
	if key := os.Getenv("FEED_API_KEY"); key != "" {
		return key
	}
	if key := os.Getenv("TWELVEDATA_API_KEY"); key != "" {
		return key
	}
	return ""
}

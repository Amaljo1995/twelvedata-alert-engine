package main

import (
	"context"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/internal/server"
	"github.com/amal-jose/hackathon-alert-engine/pkg/config"
	"github.com/amal-jose/hackathon-alert-engine/pkg/delivery"
	"github.com/amal-jose/hackathon-alert-engine/pkg/engine"
	"github.com/amal-jose/hackathon-alert-engine/pkg/feed"
	"github.com/amal-jose/hackathon-alert-engine/pkg/metrics"
	"github.com/amal-jose/hackathon-alert-engine/pkg/persistence"
)

func main() {
	// Handle healthcheck flag for Docker HEALTHCHECK
	healthcheck := flag.Bool("healthcheck", false, "Run health check and exit")
	flag.Parse()

	if *healthcheck {
		resp, err := http.Get("http://localhost:8080/healthz")
		if err != nil || resp.StatusCode != 200 {
			os.Exit(1)
		}
		os.Exit(0)
	}

	log.SetFlags(log.LstdFlags | log.Lshortfile)
	log.Println("Starting Alert Engine...")

	// Load configuration
	cfg := config.LoadFromEnv()

	// Initialize metrics
	var metricsClient *metrics.Client
	if cfg.MetricsEnabled {
		metricsClient = metrics.NewClient()
		log.Println("Metrics enabled on /metrics")
	}

	// Initialize feed source
	var feedSource feed.Source
	switch cfg.FeedType {
	case "twelvedata-ws":
		feedSource = feed.NewTwelveDataWSSource(
			cfg.FeedURL,
			cfg.FeedAPIKey,
			cfg.FeedSymbols,
			cfg.FeedQueueSize,
			cfg.FeedReconnectDelay,
		)
	case "synthetic":
		feedSource = feed.NewSyntheticSource(
			cfg.SyntheticTickRate,
			cfg.SyntheticNumSymbols,
			cfg.SyntheticPriceMin,
			cfg.SyntheticPriceMax,
			cfg.SyntheticVariability,
		)
	default:
		log.Fatalf("Unknown feed type: %s", cfg.FeedType)
	}

	log.Printf("Feed source: %s", cfg.FeedType)

	// Initialize persistence
	var store persistence.Store
	switch cfg.PersistenceType {
	case "memory":
		store = persistence.NewMemoryStore()
	default:
		log.Fatalf("Unknown persistence type: %s", cfg.PersistenceType)
	}

	// Initialize engine
	engineCfg := engine.EngineConfig{
		Workers:      cfg.EngineWorkers,
		BufferSize:   cfg.EngineBufferSize,
		Timeout:      cfg.EngineTimeout,
		HysteresisPct: cfg.EngineHysteresisPct,
		MaxRules:     cfg.EngineMaxRules,
	}
	alertEngine := engine.NewAlertEngine(engineCfg, metricsClient)

	// Initialize delivery
	sseChannel := delivery.NewSSEChannel()
	logChannel := delivery.NewLogChannel()
	channels := []delivery.Channel{sseChannel, logChannel}

	dedupStore := delivery.NewMemoryDedupStore(24 * time.Hour)

	deliveryCfg := delivery.Config{
		Workers:   cfg.DeliveryWorkers,
		QueueSize: cfg.DeliveryQueueSize,
		Retries:   cfg.DeliveryRetries,
		Timeout:   cfg.DeliveryTimeout,
	}
	deliveryManager := delivery.NewDeliveryManager(deliveryCfg, channels, dedupStore)

	// Initialize HTTP server
	serverCfg := server.Config{
		Addr: cfg.HTTPAddr,
		Port: cfg.HTTPPort,
	}
	httpServer := server.NewServer(serverCfg, alertEngine, feedSource, deliveryManager, sseChannel, store)

	// Start components
	if err := feedSource.Start(); err != nil {
		log.Fatalf("Failed to start feed: %v", err)
	}
	log.Println("Feed source started")

	if err := alertEngine.Start(); err != nil {
		log.Fatalf("Failed to start engine: %v", err)
	}
	log.Println("Alert engine started")

	if err := deliveryManager.Start(); err != nil {
		log.Fatalf("Failed to start delivery: %v", err)
	}
	log.Println("Delivery manager started")

	// Connect feed to engine
	go func() {
		for tick := range feedSource.Ticks() {
			alertEngine.ProcessTick(tick)
		}
	}()

	// Connect engine to delivery
	go func() {
		for alert := range alertEngine.Alerts() {
			if err := deliveryManager.Deliver(alert); err != nil {
				log.Printf("Failed to deliver alert: %v", err)
			}
			// Also save to persistence
			if err := store.SaveAlert(alert); err != nil {
				log.Printf("Failed to save alert: %v", err)
			}
		}
	}()

	// Start HTTP server in goroutine
	go func() {
		if err := httpServer.Start(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("HTTP server failed: %v", err)
		}
	}()

	log.Printf("HTTP server started on http://%s:%d", cfg.HTTPAddr, cfg.HTTPPort)
	log.Println("Dashboard available at http://localhost:8080")
	log.Println("Metrics available at http://localhost:8080/metrics")

	// Wait for shutdown signal
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	<-sigChan

	log.Println("Shutting down gracefully...")

	// Graceful shutdown
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := httpServer.Stop(ctx); err != nil {
		log.Printf("HTTP server shutdown error: %v", err)
	}

	if err := deliveryManager.Stop(); err != nil {
		log.Printf("Delivery manager shutdown error: %v", err)
	}

	if err := alertEngine.Stop(); err != nil {
		log.Printf("Engine shutdown error: %v", err)
	}

	if err := feedSource.Stop(); err != nil {
		log.Printf("Feed shutdown error: %v", err)
	}

	if err := store.Close(); err != nil {
		log.Printf("Store shutdown error: %v", err)
	}

	log.Println("Shutdown complete")
}

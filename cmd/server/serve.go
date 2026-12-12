package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/app/alert"
	"github.com/amal-jose/hackathon-alert-engine/app/api"
	"github.com/amal-jose/hackathon-alert-engine/app/condition"
	"github.com/amal-jose/hackathon-alert-engine/app/engine"
	"github.com/amal-jose/hackathon-alert-engine/app/eval"
	"github.com/amal-jose/hackathon-alert-engine/app/feed"
	"github.com/amal-jose/hackathon-alert-engine/app/market"
	"github.com/amal-jose/hackathon-alert-engine/app/news"
	"github.com/amal-jose/hackathon-alert-engine/app/rule"
	"github.com/amal-jose/hackathon-alert-engine/internal/config"
	"github.com/amal-jose/hackathon-alert-engine/internal/httpx"
	"github.com/amal-jose/hackathon-alert-engine/internal/store"
	"github.com/gin-gonic/gin"
	"github.com/spf13/cobra"
)

func serveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Run the HTTP API, WebSocket feed and UI",
		RunE:  runServe,
	}
}

func runServe(cmd *cobra.Command, args []string) error {
	cfg := config.Load()
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: parseLevel(cfg.LogLevel)}))

	db, err := store.Open(cfg.DatabasePath)
	if err != nil {
		return fmt.Errorf("open db: %w", err)
	}
	defer func() { _ = db.Close() }()

	var local *market.LocalStore
	if cfg.CandlesPath != "" {
		if ls, err := market.LoadLocalCandles(cfg.CandlesPath); err != nil {
			log.Warn("local candles not loaded", "path", cfg.CandlesPath, "err", err)
		} else {
			local = ls
			log.Info("loaded local candles", "path", cfg.CandlesPath, "symbols", len(ls.Candles))
		}
	}

	credits := market.NewCreditLimiter(cfg.CreditBudget)
	td := market.NewClient(cfg.TwelveDataAPIKey, credits, local, log)
	td.SetSeriesTTL(cfg.SeriesCacheTTL)

	ruleRepo := rule.NewRepository(db)
	alertRepo := alert.NewRepository(db)
	fireRepo := alert.NewFireStateRepo(db)
	evalRepo := alert.NewEvalTickRepo(db)
	source := rule.EngineSource{Repo: ruleRepo}

	eng := engine.NewService(source, alertRepo, fireRepo, evalRepo, td, log)
	ruleSvc := rule.NewService(ruleRepo, eng)

	router := api.NewRouter(api.Deps{
		Rules:  rule.NewController(ruleSvc, eng, source),
		Alerts: alert.NewController(alertRepo),
		Eval:   eval.NewController(eng),
		Metrics: func() gin.H {
			lat := eng.LatencyStats()
			cs := credits.Stats()
			return gin.H{
				"latency": gin.H{
					"samples": lat.Samples,
					"p50_ms":  lat.P50Ms,
					"p99_ms":  lat.P99Ms,
				},
				"credits": gin.H{
					"used_this_minute": cs.Used,
					"budget":           cs.Budget,
					"rate_limits_429":  cs.RateLimits,
					"wait_events":      cs.Waits,
					"total":            cs.Total,
					"window_start":     cs.WindowStart.UTC().Format(time.RFC3339),
				},
				"stream_reconcile": eng.Book().ReconcileStats(),
				"operators":        condition.KnownOperators(),
				"operands":         condition.KnownOperands(),
				"data_sources":     market.KnownDataSources(),
			}
		},
		Log: log,
	})

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	feedWorker := feed.NewWorker(cfg.TwelveDataAPIKey, cfg.FeedURL, ruleRepo, eng, cfg.WSReconnectDelay, log)
	go feedWorker.Run(ctx)

	if td.HasAPIKey() {
		newsRepo, err := news.NewRepository(ctx, db)
		if err != nil {
			return fmt.Errorf("news repository: %w", err)
		}
		go news.NewWorker(ruleRepo, eng, td, newsRepo, cfg.NewsPollInterval, log).Run(ctx)
	}

	addr := fmt.Sprintf("%s:%s", cfg.HTTPAddr, cfg.Port)
	srv := httpx.NewServer(addr, router, log)

	errCh := make(chan error, 1)
	go func() {
		if err := srv.Start(); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	select {
	case <-ctx.Done():
		log.Info("shutting down")
	case err := <-errCh:
		return err
	}

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer shutdownCancel()
	return srv.Shutdown(shutdownCtx)
}

func parseLevel(s string) slog.Level {
	switch s {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}

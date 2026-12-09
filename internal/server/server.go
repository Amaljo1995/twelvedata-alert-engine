package server

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/pkg/delivery"
	"github.com/amal-jose/hackathon-alert-engine/pkg/engine"
	"github.com/amal-jose/hackathon-alert-engine/pkg/feed"
	"github.com/amal-jose/hackathon-alert-engine/pkg/persistence"
	"github.com/gorilla/mux"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

//go:embed static/*
var staticFS embed.FS

// Server is the HTTP server
type Server struct {
	engine          engine.Engine
	feedSource      feed.Source
	deliveryManager delivery.Manager
	sseChannel      *delivery.SSEChannel
	store           persistence.Store

	httpServer *http.Server
}

// Config holds server configuration
type Config struct {
	Addr string
	Port int
}

// NewServer creates a new HTTP server
func NewServer(
	cfg Config,
	engine engine.Engine,
	feedSource feed.Source,
	deliveryManager delivery.Manager,
	sseChannel *delivery.SSEChannel,
	store persistence.Store,
) *Server {
	s := &Server{
		engine:          engine,
		feedSource:      feedSource,
		deliveryManager: deliveryManager,
		sseChannel:      sseChannel,
		store:           store,
	}

	router := mux.NewRouter()

	// API routes
	api := router.PathPrefix("/api").Subrouter()
	api.HandleFunc("/rules", s.handleListRules).Methods("GET")
	api.HandleFunc("/rules", s.handleCreateRule).Methods("POST")
	api.HandleFunc("/rules/{id}", s.handleGetRule).Methods("GET")
	api.HandleFunc("/rules/{id}", s.handleDeleteRule).Methods("DELETE")
	api.HandleFunc("/alerts", s.handleListAlerts).Methods("GET")
	api.HandleFunc("/stats", s.handleStats).Methods("GET")
	api.HandleFunc("/alerts/stream", s.handleAlertStream).Methods("GET")

	// Metrics
	router.Handle("/metrics", promhttp.Handler())

	// Health
	router.HandleFunc("/healthz", s.handleHealth).Methods("GET")

	// Static files - serve from the static subdirectory
	staticSub, _ := fs.Sub(staticFS, "static")
	router.PathPrefix("/").Handler(http.FileServer(http.FS(staticSub)))

	s.httpServer = &http.Server{
		Addr:    fmt.Sprintf("%s:%d", cfg.Addr, cfg.Port),
		Handler: router,
	}

	return s
}

func (s *Server) Start() error {
	log.Printf("Starting HTTP server on %s", s.httpServer.Addr)
	return s.httpServer.ListenAndServe()
}

func (s *Server) Stop(ctx context.Context) error {
	return s.httpServer.Shutdown(ctx)
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{
		"status": "healthy",
	})
}

func (s *Server) handleListRules(w http.ResponseWriter, r *http.Request) {
	userID := r.URL.Query().Get("user_id")
	symbol := r.URL.Query().Get("symbol")

	rules, err := s.engine.ListRules(userID, symbol)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(rules)
}

func (s *Server) handleCreateRule(w http.ResponseWriter, r *http.Request) {
	var rule engine.Rule
	if err := json.NewDecoder(r.Body).Decode(&rule); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	// Set defaults
	if rule.ID == "" {
		rule.ID = fmt.Sprintf("rule-%d", time.Now().UnixNano())
	}
	if rule.CreatedAt.IsZero() {
		rule.CreatedAt = time.Now()
	}
	rule.Enabled = true

	if err := s.engine.AddRule(&rule); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if err := s.store.SaveRule(&rule); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(rule)
}

func (s *Server) handleGetRule(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id := vars["id"]

	rule, err := s.engine.GetRule(id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(rule)
}

func (s *Server) handleDeleteRule(w http.ResponseWriter, r *http.Request) {
	vars := mux.Vars(r)
	id := vars["id"]

	if err := s.engine.RemoveRule(id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if err := s.store.DeleteRule(id); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleListAlerts(w http.ResponseWriter, r *http.Request) {
	userID := r.URL.Query().Get("user_id")

	alerts, err := s.store.ListAlerts(userID, 100)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(alerts)
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	engineStats := s.engine.Stats()
	feedStats := s.feedSource.Stats()
	deliveryStats := s.deliveryManager.Stats()

	stats := map[string]interface{}{
		"engine": map[string]interface{}{
			"ticks_processed":  engineStats.TicksProcessed,
			"alerts_triggered": engineStats.AlertsTriggered,
			"rules_active":     engineStats.RulesActive,
			"avg_latency_ms":   engineStats.AvgLatencyMs,
			"p99_latency_ms":   engineStats.P99LatencyMs,
		},
		"feed": map[string]interface{}{
			"ticks_received": feedStats.TicksReceived,
			"ticks_dropped":  feedStats.TicksDropped,
			"reconnects":     feedStats.Reconnects,
			"connected":      feedStats.Connected,
			"last_tick":      feedStats.LastTick,
		},
		"delivery": map[string]interface{}{
			"delivered":       deliveryStats.Delivered,
			"failed":          deliveryStats.Failed,
			"duplicates":      deliveryStats.Duplicates,
			"in_flight":       deliveryStats.InFlight,
			"avg_delivery_ms": deliveryStats.AvgDeliveryMs,
		},
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(stats)
}

func (s *Server) handleAlertStream(w http.ResponseWriter, r *http.Request) {
	// Set SSE headers
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("Access-Control-Allow-Origin", "*")

	// Subscribe to alerts
	alertChan := s.sseChannel.Subscribe()
	defer s.sseChannel.Unsubscribe(alertChan)

	// Send heartbeat and alerts
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-r.Context().Done():
			return

		case <-ticker.C:
			fmt.Fprintf(w, ": heartbeat\n\n")
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}

		case alert := <-alertChan:
			data, _ := json.Marshal(alert)
			fmt.Fprintf(w, "data: %s\n\n", data)
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
		}
	}
}

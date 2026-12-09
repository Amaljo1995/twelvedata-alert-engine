package engine

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/pkg/feed"
	"github.com/amal-jose/hackathon-alert-engine/pkg/metrics"
)

// AlertEngine is the main implementation of the Engine interface
type AlertEngine struct {
	cfg     EngineConfig
	matcher RuleMatcher

	// Rules indexed by symbol for fast lookup
	rules   map[string]map[string]*Rule // symbol -> ruleID -> rule
	rulesMu sync.RWMutex

	// Per-rule state
	states   map[string]*RuleState // ruleID -> state
	statesMu sync.RWMutex

	// Symbol sharding: each symbol gets its own worker to preserve ordering
	symbolWorkers map[string]*symbolWorker
	workersMu     sync.RWMutex

	// Channels
	ticks   chan feed.Tick
	alerts  chan *Alert
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	started atomic.Bool

	// Metrics
	stats         EngineStats
	latencies     []time.Duration
	latenciesMu   sync.Mutex
	metricsClient *metrics.Client
}

// EngineConfig holds engine configuration
type EngineConfig struct {
	Workers      int
	BufferSize   int
	Timeout      time.Duration
	HysteresisPct float64
	MaxRules     int
}

type symbolWorker struct {
	symbol string
	ticks  chan feed.Tick
	cancel context.CancelFunc
}

// NewAlertEngine creates a new alert engine
func NewAlertEngine(cfg EngineConfig, metricsClient *metrics.Client) *AlertEngine {
	ctx, cancel := context.WithCancel(context.Background())

	matcher := NewCompositeMatcher(cfg.HysteresisPct)

	return &AlertEngine{
		cfg:           cfg,
		matcher:       matcher,
		rules:         make(map[string]map[string]*Rule),
		states:        make(map[string]*RuleState),
		symbolWorkers: make(map[string]*symbolWorker),
		ticks:         make(chan feed.Tick, cfg.BufferSize),
		alerts:        make(chan *Alert, cfg.BufferSize),
		ctx:           ctx,
		cancel:        cancel,
		metricsClient: metricsClient,
	}
}

func (e *AlertEngine) Start() error {
	if !e.started.CompareAndSwap(false, true) {
		return fmt.Errorf("engine already started")
	}

	// Start dispatcher that routes ticks to symbol workers
	e.wg.Add(1)
	go e.dispatcher()

	return nil
}

func (e *AlertEngine) Stop() error {
	if !e.started.Load() {
		return nil
	}

	e.cancel()
	e.wg.Wait()
	close(e.alerts)

	return nil
}

func (e *AlertEngine) AddRule(rule *Rule) error {
	if rule == nil || rule.ID == "" || rule.Symbol == "" {
		return fmt.Errorf("invalid rule")
	}

	e.rulesMu.Lock()
	defer e.rulesMu.Unlock()

	// Check max rules
	totalRules := 0
	for _, rules := range e.rules {
		totalRules += len(rules)
	}
	if totalRules >= e.cfg.MaxRules {
		return fmt.Errorf("max rules limit reached")
	}

	if e.rules[rule.Symbol] == nil {
		e.rules[rule.Symbol] = make(map[string]*Rule)
	}
	e.rules[rule.Symbol][rule.ID] = rule

	// Initialize state
	e.statesMu.Lock()
	if e.states[rule.ID] == nil {
		e.states[rule.ID] = &RuleState{
			Metadata: make(map[string]interface{}),
		}
	}
	e.statesMu.Unlock()

	atomic.AddInt64(&e.stats.RulesActive, 1)
	if e.metricsClient != nil {
		e.metricsClient.SetRulesActive(int(atomic.LoadInt64(&e.stats.RulesActive)))
	}

	return nil
}

func (e *AlertEngine) RemoveRule(ruleID string) error {
	e.rulesMu.Lock()
	defer e.rulesMu.Unlock()

	found := false
	for symbol, rules := range e.rules {
		if _, ok := rules[ruleID]; ok {
			delete(rules, ruleID)
			if len(rules) == 0 {
				delete(e.rules, symbol)
			}
			found = true
			break
		}
	}

	if !found {
		return fmt.Errorf("rule not found")
	}

	e.statesMu.Lock()
	delete(e.states, ruleID)
	e.statesMu.Unlock()

	atomic.AddInt64(&e.stats.RulesActive, -1)
	if e.metricsClient != nil {
		e.metricsClient.SetRulesActive(int(atomic.LoadInt64(&e.stats.RulesActive)))
	}

	return nil
}

func (e *AlertEngine) GetRule(ruleID string) (*Rule, error) {
	e.rulesMu.RLock()
	defer e.rulesMu.RUnlock()

	for _, rules := range e.rules {
		if rule, ok := rules[ruleID]; ok {
			return rule, nil
		}
	}

	return nil, fmt.Errorf("rule not found")
}

func (e *AlertEngine) ListRules(userID, symbol string) ([]*Rule, error) {
	e.rulesMu.RLock()
	defer e.rulesMu.RUnlock()

	var result []*Rule

	if symbol != "" {
		// Filter by symbol
		if rules, ok := e.rules[symbol]; ok {
			for _, rule := range rules {
				if userID == "" || rule.UserID == userID {
					result = append(result, rule)
				}
			}
		}
	} else {
		// All rules
		for _, rules := range e.rules {
			for _, rule := range rules {
				if userID == "" || rule.UserID == userID {
					result = append(result, rule)
				}
			}
		}
	}

	return result, nil
}

func (e *AlertEngine) ProcessTick(tick feed.Tick) ([]*Alert, error) {
	select {
	case e.ticks <- tick:
		return nil, nil
	case <-e.ctx.Done():
		return nil, fmt.Errorf("engine stopped")
	default:
		// Buffer full, drop
		return nil, fmt.Errorf("tick buffer full")
	}
}

func (e *AlertEngine) Alerts() <-chan *Alert {
	return e.alerts
}

func (e *AlertEngine) Stats() EngineStats {
	e.latenciesMu.Lock()
	defer e.latenciesMu.Unlock()

	stats := EngineStats{
		TicksProcessed:  atomic.LoadUint64(&e.stats.TicksProcessed),
		AlertsTriggered: atomic.LoadUint64(&e.stats.AlertsTriggered),
		RulesActive:     atomic.LoadInt64(&e.stats.RulesActive),
	}

	if len(e.latencies) > 0 {
		var sum time.Duration
		for _, l := range e.latencies {
			sum += l
		}
		stats.AvgLatencyMs = float64(sum.Microseconds()) / float64(len(e.latencies)) / 1000.0

		// Calculate p99
		if len(e.latencies) > 0 {
			sorted := make([]time.Duration, len(e.latencies))
			copy(sorted, e.latencies)
			// Simple sort for small samples
			for i := 0; i < len(sorted); i++ {
				for j := i + 1; j < len(sorted); j++ {
					if sorted[i] > sorted[j] {
						sorted[i], sorted[j] = sorted[j], sorted[i]
					}
				}
			}
			p99Idx := int(float64(len(sorted)) * 0.99)
			if p99Idx >= len(sorted) {
				p99Idx = len(sorted) - 1
			}
			stats.P99LatencyMs = float64(sorted[p99Idx].Microseconds()) / 1000.0
		}
	}

	return stats
}

// dispatcher routes ticks to per-symbol workers
func (e *AlertEngine) dispatcher() {
	defer e.wg.Done()

	for {
		select {
		case <-e.ctx.Done():
			// Stop all workers
			e.workersMu.Lock()
			for _, worker := range e.symbolWorkers {
				worker.cancel()
			}
			e.workersMu.Unlock()
			return

		case tick := <-e.ticks:
			e.getOrCreateWorker(tick.Symbol).ticks <- tick
		}
	}
}

func (e *AlertEngine) getOrCreateWorker(symbol string) *symbolWorker {
	e.workersMu.RLock()
	worker, exists := e.symbolWorkers[symbol]
	e.workersMu.RUnlock()

	if exists {
		return worker
	}

	e.workersMu.Lock()
	defer e.workersMu.Unlock()

	// Check again after acquiring write lock
	if worker, exists := e.symbolWorkers[symbol]; exists {
		return worker
	}

	// Create new worker
	ctx, cancel := context.WithCancel(e.ctx)
	worker = &symbolWorker{
		symbol: symbol,
		ticks:  make(chan feed.Tick, e.cfg.BufferSize),
		cancel: cancel,
	}

	e.symbolWorkers[symbol] = worker

	e.wg.Add(1)
	go e.symbolWorkerLoop(ctx, worker)

	return worker
}

func (e *AlertEngine) symbolWorkerLoop(ctx context.Context, worker *symbolWorker) {
	defer e.wg.Done()

	for {
		select {
		case <-ctx.Done():
			return

		case tick := <-worker.ticks:
			start := time.Now()

			// Process tick
			alerts := e.processTick(tick)

			// Record latency
			latency := time.Since(start)
			e.recordLatency(latency)

			// Send alerts
			for _, alert := range alerts {
				select {
				case e.alerts <- alert:
					atomic.AddUint64(&e.stats.AlertsTriggered, 1)
					if e.metricsClient != nil {
						e.metricsClient.IncAlertsTriggered()
					}
				default:
					// Alert buffer full
				}
			}

			atomic.AddUint64(&e.stats.TicksProcessed, 1)
			if e.metricsClient != nil {
				e.metricsClient.IncTicksProcessed()
				e.metricsClient.ObserveLatency(latency.Seconds())
			}
		}
	}
}

func (e *AlertEngine) processTick(tick feed.Tick) []*Alert {
	e.rulesMu.RLock()
	symbolRules := e.rules[tick.Symbol]
	e.rulesMu.RUnlock()

	if len(symbolRules) == 0 {
		return nil
	}

	var alerts []*Alert

	for _, rule := range symbolRules {
		if !rule.Enabled {
			continue
		}

		e.statesMu.RLock()
		state := e.states[rule.ID]
		e.statesMu.RUnlock()

		match, err := e.matcher.Match(rule, tick, state)
		if err != nil {
			continue
		}

		if match {
			alert := &Alert{
				ID:           fmt.Sprintf("%s-%d", rule.ID, tick.Sequence),
				RuleID:       rule.ID,
				UserID:       rule.UserID,
				Symbol:       rule.Symbol,
				Message:      fmt.Sprintf("Alert: %s triggered at %.2f", rule.Description, tick.Price),
				TriggerPrice: tick.Price,
				TriggerTime:  tick.Timestamp,
				Metadata:     make(map[string]interface{}),
			}
			alerts = append(alerts, alert)
		}
	}

	return alerts
}

func (e *AlertEngine) recordLatency(latency time.Duration) {
	e.latenciesMu.Lock()
	defer e.latenciesMu.Unlock()

	e.latencies = append(e.latencies, latency)

	// Keep only last 1000 samples
	if len(e.latencies) > 1000 {
		e.latencies = e.latencies[1:]
	}
}

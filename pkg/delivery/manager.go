package delivery

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/pkg/engine"
)

// DeliveryManager implements the Manager interface
type DeliveryManager struct {
	channels   []Channel
	dedupStore DedupStore

	alerts     chan *engine.Alert
	workers    int
	retries    int
	timeout    time.Duration
	ctx        context.Context
	cancel     context.CancelFunc
	wg         sync.WaitGroup
	started    atomic.Bool

	stats Stats
	latencies []time.Duration
	latenciesMu sync.Mutex
}

// Config holds delivery manager configuration
type Config struct {
	Workers   int
	QueueSize int
	Retries   int
	Timeout   time.Duration
}

// NewDeliveryManager creates a new delivery manager
func NewDeliveryManager(cfg Config, channels []Channel, dedupStore DedupStore) *DeliveryManager {
	ctx, cancel := context.WithCancel(context.Background())

	return &DeliveryManager{
		channels:   channels,
		dedupStore: dedupStore,
		alerts:     make(chan *engine.Alert, cfg.QueueSize),
		workers:    cfg.Workers,
		retries:    cfg.Retries,
		timeout:    cfg.Timeout,
		ctx:        ctx,
		cancel:     cancel,
	}
}

func (m *DeliveryManager) Start() error {
	if !m.started.CompareAndSwap(false, true) {
		return fmt.Errorf("delivery manager already started")
	}

	for i := 0; i < m.workers; i++ {
		m.wg.Add(1)
		go m.worker()
	}

	return nil
}

func (m *DeliveryManager) Stop() error {
	if !m.started.Load() {
		return nil
	}

	m.cancel()
	
	// Drain alerts channel with timeout
	go func() {
		time.Sleep(5 * time.Second)
		close(m.alerts)
	}()

	m.wg.Wait()

	return nil
}

func (m *DeliveryManager) Deliver(alert *engine.Alert) error {
	select {
	case m.alerts <- alert:
		atomic.AddInt64(&m.stats.InFlight, 1)
		return nil
	case <-m.ctx.Done():
		return fmt.Errorf("delivery manager stopped")
	default:
		return fmt.Errorf("delivery queue full")
	}
}

func (m *DeliveryManager) Stats() Stats {
	m.latenciesMu.Lock()
	defer m.latenciesMu.Unlock()

	stats := Stats{
		Delivered:  atomic.LoadUint64(&m.stats.Delivered),
		Failed:     atomic.LoadUint64(&m.stats.Failed),
		Duplicates: atomic.LoadUint64(&m.stats.Duplicates),
		InFlight:   atomic.LoadInt64(&m.stats.InFlight),
	}

	if len(m.latencies) > 0 {
		var sum time.Duration
		for _, l := range m.latencies {
			sum += l
		}
		stats.AvgDeliveryMs = float64(sum.Milliseconds()) / float64(len(m.latencies))
	}

	return stats
}

func (m *DeliveryManager) worker() {
	defer m.wg.Done()

	for {
		select {
		case <-m.ctx.Done():
			return

		case alert, ok := <-m.alerts:
			if !ok {
				return
			}

			start := time.Now()
			m.deliverAlert(alert)
			latency := time.Since(start)

			m.recordLatency(latency)
			atomic.AddInt64(&m.stats.InFlight, -1)
		}
	}
}

func (m *DeliveryManager) deliverAlert(alert *engine.Alert) {
	// Generate idempotency key
	idempotencyKey := fmt.Sprintf("%s-%s", alert.RuleID, alert.ID)

	// Check if already delivered
	delivered, err := m.dedupStore.IsDelivered(idempotencyKey)
	if err != nil {
		atomic.AddUint64(&m.stats.Failed, 1)
		return
	}

	if delivered {
		atomic.AddUint64(&m.stats.Duplicates, 1)
		return
	}

	// Deliver to all channels with retries
	success := true
	for _, channel := range m.channels {
		if err := m.deliverWithRetry(channel, alert); err != nil {
			success = false
		}
	}

	if success {
		// Mark as delivered
		if err := m.dedupStore.MarkDelivered(idempotencyKey); err != nil {
			atomic.AddUint64(&m.stats.Failed, 1)
			return
		}

		atomic.AddUint64(&m.stats.Delivered, 1)
	} else {
		atomic.AddUint64(&m.stats.Failed, 1)
	}
}

func (m *DeliveryManager) deliverWithRetry(channel Channel, alert *engine.Alert) error {
	var lastErr error

	for attempt := 0; attempt <= m.retries; attempt++ {
		ctx, cancel := context.WithTimeout(m.ctx, m.timeout)
		
		errChan := make(chan error, 1)
		go func() {
			errChan <- channel.Send(alert)
		}()

		select {
		case err := <-errChan:
			cancel()
			if err == nil {
				return nil
			}
			lastErr = err
		case <-ctx.Done():
			cancel()
			lastErr = fmt.Errorf("delivery timeout")
		}

		if attempt < m.retries {
			time.Sleep(time.Duration(attempt+1) * 100 * time.Millisecond)
		}
	}

	return lastErr
}

func (m *DeliveryManager) recordLatency(latency time.Duration) {
	m.latenciesMu.Lock()
	defer m.latenciesMu.Unlock()

	m.latencies = append(m.latencies, latency)

	if len(m.latencies) > 1000 {
		m.latencies = m.latencies[1:]
	}
}

package feed

import (
	"context"
	"fmt"
	"math/rand"
	"sync"
	"sync/atomic"
	"time"
)

// SyntheticSource generates synthetic market data for testing
type SyntheticSource struct {
	tickRate    int     // ticks per second
	numSymbols  int     // number of symbols
	priceMin    float64 // minimum price
	priceMax    float64 // maximum price
	variability float64 // price change variability (0-1)

	ticks   chan Tick
	errors  chan error
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	stats   Stats
	started atomic.Bool

	// Current prices for each symbol
	prices map[string]float64
	mu     sync.RWMutex
}

// NewSyntheticSource creates a new synthetic feed source
func NewSyntheticSource(tickRate, numSymbols, priceMinCents, priceMaxCents, variability int) *SyntheticSource {
	ctx, cancel := context.WithCancel(context.Background())

	// Generate symbol list
	prices := make(map[string]float64)
	for i := 0; i < numSymbols; i++ {
		symbol := fmt.Sprintf("SYM%04d", i)
		// Random initial price
		prices[symbol] = float64(priceMinCents+rand.Intn(priceMaxCents-priceMinCents)) / 100.0
	}

	return &SyntheticSource{
		tickRate:    tickRate,
		numSymbols:  numSymbols,
		priceMin:    float64(priceMinCents) / 100.0,
		priceMax:    float64(priceMaxCents) / 100.0,
		variability: float64(variability) / 100.0,
		ticks:       make(chan Tick, 10000),
		errors:      make(chan error, 10),
		ctx:         ctx,
		cancel:      cancel,
		prices:      prices,
		stats: Stats{
			Connected: false,
		},
	}
}

func (s *SyntheticSource) Start() error {
	if !s.started.CompareAndSwap(false, true) {
		return fmt.Errorf("synthetic source already started")
	}

	s.stats.Connected = true

	s.wg.Add(1)
	go s.generate()

	return nil
}

func (s *SyntheticSource) Stop() error {
	if !s.started.Load() {
		return nil
	}

	s.cancel()
	s.wg.Wait()
	close(s.ticks)
	close(s.errors)
	s.stats.Connected = false

	return nil
}

func (s *SyntheticSource) Ticks() <-chan Tick {
	return s.ticks
}

func (s *SyntheticSource) Errors() <-chan error {
	return s.errors
}

func (s *SyntheticSource) Stats() Stats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.stats
}

func (s *SyntheticSource) generate() {
	defer s.wg.Done()

	// Calculate interval between ticks
	interval := time.Second / time.Duration(s.tickRate)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	var sequence uint64

	symbols := make([]string, 0, len(s.prices))
	for sym := range s.prices {
		symbols = append(symbols, sym)
	}

	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			// Pick a random symbol
			symbol := symbols[rand.Intn(len(symbols))]

			s.mu.Lock()
			currentPrice := s.prices[symbol]

			// Apply random walk
			change := (rand.Float64()*2 - 1) * s.variability * currentPrice
			newPrice := currentPrice + change

			// Clamp to min/max
			if newPrice < s.priceMin {
				newPrice = s.priceMin
			}
			if newPrice > s.priceMax {
				newPrice = s.priceMax
			}

			s.prices[symbol] = newPrice

			// Generate volume (random)
			volume := float64(rand.Intn(10000) + 100)

			sequence++
			tick := Tick{
				Symbol:    symbol,
				Price:     newPrice,
				Volume:    volume,
				Timestamp: time.Now(),
				Sequence:  sequence,
			}

			s.stats.TicksReceived++
			s.stats.LastTick = tick.Timestamp
			s.mu.Unlock()

			// Try to send tick, drop if buffer full
			select {
			case s.ticks <- tick:
			default:
				atomic.AddUint64(&s.stats.TicksDropped, 1)
			}
		}
	}
}

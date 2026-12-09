package feed

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// TwelveDataWSSource connects to Twelve Data WebSocket API
type TwelveDataWSSource struct {
	url     string
	apiKey  string
	symbols []string

	ticks   chan Tick
	errors  chan error
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	stats   Stats
	started atomic.Bool

	reconnectDelay time.Duration
	queueSize      int
	sequence       uint64
}

// TwelveDataWSMessage represents a Twelve Data WebSocket message
type TwelveDataWSMessage struct {
	Event  string  `json:"event"`
	Symbol string  `json:"symbol"`
	Price  float64 `json:"price"`
	Volume float64 `json:"volume"`
	Time   int64   `json:"timestamp"`
}

// NewTwelveDataWSSource creates a Twelve Data WebSocket source
func NewTwelveDataWSSource(url, apiKey string, symbols []string, queueSize int, reconnectDelay time.Duration) *TwelveDataWSSource {
	ctx, cancel := context.WithCancel(context.Background())

	return &TwelveDataWSSource{
		url:            url,
		apiKey:         apiKey,
		symbols:        symbols,
		ticks:          make(chan Tick, queueSize),
		errors:         make(chan error, 10),
		ctx:            ctx,
		cancel:         cancel,
		reconnectDelay: reconnectDelay,
		queueSize:      queueSize,
		stats: Stats{
			Connected: false,
		},
	}
}

func (s *TwelveDataWSSource) Start() error {
	if !s.started.CompareAndSwap(false, true) {
		return fmt.Errorf("twelve data ws source already started")
	}

	s.wg.Add(1)
	go s.connect()

	return nil
}

func (s *TwelveDataWSSource) Stop() error {
	if !s.started.Load() {
		return nil
	}

	s.cancel()
	s.wg.Wait()
	close(s.ticks)
	close(s.errors)

	return nil
}

func (s *TwelveDataWSSource) Ticks() <-chan Tick {
	return s.ticks
}

func (s *TwelveDataWSSource) Errors() <-chan error {
	return s.errors
}

func (s *TwelveDataWSSource) Stats() Stats {
	return Stats{
		TicksReceived: atomic.LoadUint64(&s.stats.TicksReceived),
		TicksDropped:  atomic.LoadUint64(&s.stats.TicksDropped),
		Reconnects:    atomic.LoadUint64(&s.stats.Reconnects),
		LastTick:      s.stats.LastTick,
		Connected:     s.stats.Connected,
	}
}

func (s *TwelveDataWSSource) connect() {
	defer s.wg.Done()

	for {
		select {
		case <-s.ctx.Done():
			return
		default:
		}

		if err := s.connectOnce(); err != nil {
			s.stats.Connected = false
			select {
			case s.errors <- fmt.Errorf("connection failed: %w", err):
			default:
			}

			atomic.AddUint64(&s.stats.Reconnects, 1)

			// Wait before reconnecting
			select {
			case <-s.ctx.Done():
				return
			case <-time.After(s.reconnectDelay):
			}
		}
	}
}

func (s *TwelveDataWSSource) connectOnce() error {
	dialer := websocket.DefaultDialer
	conn, _, err := dialer.Dial(s.url, nil)
	if err != nil {
		return fmt.Errorf("dial failed: %w", err)
	}
	defer conn.Close()

	s.stats.Connected = true

	// Subscribe to symbols
	subscribeMsg := map[string]interface{}{
		"action": "subscribe",
		"params": map[string]interface{}{
			"symbols": s.symbols,
		},
	}
	if s.apiKey != "" {
		subscribeMsg["params"].(map[string]interface{})["apikey"] = s.apiKey
	}

	if err := conn.WriteJSON(subscribeMsg); err != nil {
		return fmt.Errorf("subscribe failed: %w", err)
	}

	// Read messages
	for {
		select {
		case <-s.ctx.Done():
			return nil
		default:
		}

		_, message, err := conn.ReadMessage()
		if err != nil {
			return fmt.Errorf("read failed: %w", err)
		}

		if err := s.processMessage(message); err != nil {
			select {
			case s.errors <- err:
			default:
			}
		}
	}
}

func (s *TwelveDataWSSource) processMessage(data []byte) error {
	var msg TwelveDataWSMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		return fmt.Errorf("unmarshal failed: %w", err)
	}

	// Skip non-price events
	if msg.Event != "price" && msg.Event != "" {
		return nil
	}

	atomic.AddUint64(&s.sequence, 1)
	tick := Tick{
		Symbol:    msg.Symbol,
		Price:     msg.Price,
		Volume:    msg.Volume,
		Timestamp: time.Now(), // Use current time if not provided
		Sequence:  atomic.LoadUint64(&s.sequence),
	}

	if msg.Time > 0 {
		tick.Timestamp = time.Unix(msg.Time, 0)
	}

	atomic.AddUint64(&s.stats.TicksReceived, 1)
	s.stats.LastTick = tick.Timestamp

	// Try to send, drop if full
	select {
	case s.ticks <- tick:
	default:
		atomic.AddUint64(&s.stats.TicksDropped, 1)
	}

	return nil
}

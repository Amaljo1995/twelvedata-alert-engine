package feed

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// GenericWSSource is a generic WebSocket feed source with pluggable decoder
type GenericWSSource struct {
	url     string
	decoder Decoder

	ticks   chan Tick
	errors  chan error
	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	stats   Stats
	started atomic.Bool

	reconnectDelay time.Duration
	queueSize      int
}

// NewGenericWSSource creates a generic WebSocket source
func NewGenericWSSource(url string, decoder Decoder, queueSize int, reconnectDelay time.Duration) *GenericWSSource {
	ctx, cancel := context.WithCancel(context.Background())

	return &GenericWSSource{
		url:            url,
		decoder:        decoder,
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

func (s *GenericWSSource) Start() error {
	if !s.started.CompareAndSwap(false, true) {
		return fmt.Errorf("generic ws source already started")
	}

	s.wg.Add(1)
	go s.connect()

	return nil
}

func (s *GenericWSSource) Stop() error {
	if !s.started.Load() {
		return nil
	}

	s.cancel()
	s.wg.Wait()
	close(s.ticks)
	close(s.errors)

	return nil
}

func (s *GenericWSSource) Ticks() <-chan Tick {
	return s.ticks
}

func (s *GenericWSSource) Errors() <-chan error {
	return s.errors
}

func (s *GenericWSSource) Stats() Stats {
	return Stats{
		TicksReceived: atomic.LoadUint64(&s.stats.TicksReceived),
		TicksDropped:  atomic.LoadUint64(&s.stats.TicksDropped),
		Reconnects:    atomic.LoadUint64(&s.stats.Reconnects),
		LastTick:      s.stats.LastTick,
		Connected:     s.stats.Connected,
	}
}

func (s *GenericWSSource) connect() {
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

			select {
			case <-s.ctx.Done():
				return
			case <-time.After(s.reconnectDelay):
			}
		}
	}
}

func (s *GenericWSSource) connectOnce() error {
	dialer := websocket.DefaultDialer
	conn, _, err := dialer.Dial(s.url, nil)
	if err != nil {
		return fmt.Errorf("dial failed: %w", err)
	}
	defer conn.Close()

	s.stats.Connected = true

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

func (s *GenericWSSource) processMessage(data []byte) error {
	ticks, err := s.decoder.Decode(data)
	if err != nil {
		return fmt.Errorf("decode failed: %w", err)
	}

	for _, tick := range ticks {
		atomic.AddUint64(&s.stats.TicksReceived, 1)
		s.stats.LastTick = tick.Timestamp

		select {
		case s.ticks <- tick:
		default:
			atomic.AddUint64(&s.stats.TicksDropped, 1)
		}
	}

	return nil
}

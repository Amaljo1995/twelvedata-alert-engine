package feed

import "time"

// Tick represents a single market data tick
type Tick struct {
	Symbol    string    `json:"symbol"`
	Price     float64   `json:"price"`
	Volume    float64   `json:"volume,omitempty"`
	Timestamp time.Time `json:"timestamp"`
	Sequence  uint64    `json:"sequence"` // For ordering and deduplication
}

// Source is the interface for feed sources
type Source interface {
	// Start begins consuming from the feed
	Start() error

	// Stop gracefully shuts down the feed
	Stop() error

	// Ticks returns a channel of market ticks
	Ticks() <-chan Tick

	// Errors returns a channel of feed errors
	Errors() <-chan error

	// Stats returns current feed statistics
	Stats() Stats
}

// Stats contains feed statistics
type Stats struct {
	TicksReceived uint64
	TicksDropped  uint64
	Reconnects    uint64
	LastTick      time.Time
	Connected     bool
}

// Decoder decodes raw messages into Ticks
type Decoder interface {
	Decode(data []byte) ([]Tick, error)
}

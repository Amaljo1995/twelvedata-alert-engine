package delivery

import (
	"github.com/amal-jose/hackathon-alert-engine/pkg/engine"
)

// Channel is the interface for alert delivery channels
type Channel interface {
	// Send delivers an alert
	Send(alert *engine.Alert) error

	// Name returns the channel name
	Name() string
}

// Manager manages alert delivery with exactly-once semantics
type Manager interface {
	// Deliver enqueues an alert for delivery
	Deliver(alert *engine.Alert) error

	// Start starts the delivery manager
	Start() error

	// Stop stops the delivery manager
	Stop() error

	// Stats returns delivery statistics
	Stats() Stats
}

// Stats contains delivery statistics
type Stats struct {
	Delivered      uint64
	Failed         uint64
	Duplicates     uint64
	InFlight       int64
	AvgDeliveryMs  float64
}

// DedupStore tracks delivered alerts for deduplication
type DedupStore interface {
	// MarkDelivered marks an alert as delivered
	MarkDelivered(idempotencyKey string) error

	// IsDelivered checks if an alert was already delivered
	IsDelivered(idempotencyKey string) (bool, error)
}

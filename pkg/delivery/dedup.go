package delivery

import (
	"sync"
	"time"
)

// MemoryDedupStore is an in-memory deduplication store
type MemoryDedupStore struct {
	delivered map[string]time.Time
	mu        sync.RWMutex
	ttl       time.Duration
}

// NewMemoryDedupStore creates a new memory-based dedup store
func NewMemoryDedupStore(ttl time.Duration) *MemoryDedupStore {
	store := &MemoryDedupStore{
		delivered: make(map[string]time.Time),
		ttl:       ttl,
	}

	// Cleanup goroutine
	go store.cleanup()

	return store
}

func (s *MemoryDedupStore) MarkDelivered(key string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.delivered[key] = time.Now()
	return nil
}

func (s *MemoryDedupStore) IsDelivered(key string) (bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	_, exists := s.delivered[key]
	return exists, nil
}

func (s *MemoryDedupStore) cleanup() {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	for range ticker.C {
		s.mu.Lock()
		now := time.Now()
		for key, deliveredAt := range s.delivered {
			if now.Sub(deliveredAt) > s.ttl {
				delete(s.delivered, key)
			}
		}
		s.mu.Unlock()
	}
}

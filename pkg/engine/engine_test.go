package engine

import (
	"testing"
	"time"

	"github.com/amal-jose/hackathon-alert-engine/pkg/feed"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnginePriceAbove(t *testing.T) {
	cfg := EngineConfig{
		Workers:      1,
		BufferSize:   100,
		Timeout:      1 * time.Second,
		HysteresisPct: 1.0,
		MaxRules:     100,
	}

	engine := NewAlertEngine(cfg, nil)
	require.NoError(t, engine.Start())
	defer engine.Stop()

	rule := &Rule{
		ID:          "test-1",
		UserID:      "user1",
		Symbol:      "TEST",
		Type:        RuleTypePriceAbove,
		Description: "Price above 100",
		Params: map[string]interface{}{
			"threshold": 100.0,
		},
		Enabled: true,
	}

	require.NoError(t, engine.AddRule(rule))

	// Send tick below threshold - should not trigger
	engine.ProcessTick(feed.Tick{
		Symbol:    "TEST",
		Price:     90.0,
		Timestamp: time.Now(),
		Sequence:  1,
	})

	// Send tick above threshold - should trigger
	engine.ProcessTick(feed.Tick{
		Symbol:    "TEST",
		Price:     105.0,
		Timestamp: time.Now(),
		Sequence:  2,
	})

	// Wait for alert
	select {
	case alert := <-engine.Alerts():
		assert.Equal(t, rule.ID, alert.RuleID)
		assert.Equal(t, "TEST", alert.Symbol)
		assert.Equal(t, 105.0, alert.TriggerPrice)
	case <-time.After(1 * time.Second):
		t.Fatal("No alert received")
	}

	// Send another tick above - should NOT trigger again (already triggered)
	engine.ProcessTick(feed.Tick{
		Symbol:    "TEST",
		Price:     110.0,
		Timestamp: time.Now(),
		Sequence:  3,
	})

	// Should not get another alert
	select {
	case <-engine.Alerts():
		t.Fatal("Should not trigger duplicate alert")
	case <-time.After(100 * time.Millisecond):
		// Good, no duplicate
	}
}

func TestEnginePriceCrossing(t *testing.T) {
	cfg := EngineConfig{
		Workers:      1,
		BufferSize:   100,
		Timeout:      1 * time.Second,
		HysteresisPct: 1.0,
		MaxRules:     100,
	}

	engine := NewAlertEngine(cfg, nil)
	require.NoError(t, engine.Start())
	defer engine.Stop()

	rule := &Rule{
		ID:          "test-2",
		UserID:      "user1",
		Symbol:      "TEST",
		Type:        RuleTypePriceCross,
		Description: "Price crosses 100 upward",
		Params: map[string]interface{}{
			"threshold": 100.0,
			"direction": "up",
		},
		Enabled: true,
	}

	require.NoError(t, engine.AddRule(rule))

	// Send tick below threshold
	engine.ProcessTick(feed.Tick{
		Symbol:    "TEST",
		Price:     95.0,
		Timestamp: time.Now(),
		Sequence:  1,
	})

	// Cross upward - should trigger
	engine.ProcessTick(feed.Tick{
		Symbol:    "TEST",
		Price:     105.0,
		Timestamp: time.Now(),
		Sequence:  2,
	})

	// Wait for alert
	select {
	case alert := <-engine.Alerts():
		assert.Equal(t, rule.ID, alert.RuleID)
	case <-time.After(1 * time.Second):
		t.Fatal("No alert received")
	}

	// Send another tick above - should NOT trigger (not crossing again)
	engine.ProcessTick(feed.Tick{
		Symbol:    "TEST",
		Price:     110.0,
		Timestamp: time.Now(),
		Sequence:  3,
	})

	select {
	case <-engine.Alerts():
		t.Fatal("Should not trigger without crossing")
	case <-time.After(100 * time.Millisecond):
		// Good
	}

	// Cross back down (re-arm)
	engine.ProcessTick(feed.Tick{
		Symbol:    "TEST",
		Price:     98.0,
		Timestamp: time.Now(),
		Sequence:  4,
	})

	// Cross upward again - should trigger again
	engine.ProcessTick(feed.Tick{
		Symbol:    "TEST",
		Price:     102.0,
		Timestamp: time.Now(),
		Sequence:  5,
	})

	select {
	case alert := <-engine.Alerts():
		assert.Equal(t, rule.ID, alert.RuleID)
	case <-time.After(1 * time.Second):
		t.Fatal("Should trigger on re-crossing")
	}
}

func TestEngineMultipleSymbols(t *testing.T) {
	cfg := EngineConfig{
		Workers:      2,
		BufferSize:   100,
		Timeout:      1 * time.Second,
		HysteresisPct: 1.0,
		MaxRules:     100,
	}

	engine := NewAlertEngine(cfg, nil)
	require.NoError(t, engine.Start())
	defer engine.Stop()

	// Add rules for different symbols
	for i := 0; i < 10; i++ {
		rule := &Rule{
			ID:          string(rune('A' + i)),
			UserID:      "user1",
			Symbol:      string(rune('A' + i)),
			Type:        RuleTypePriceAbove,
			Description: "Test rule",
			Params: map[string]interface{}{
				"threshold": 100.0,
			},
			Enabled: true,
		}
		require.NoError(t, engine.AddRule(rule))
	}

	// Send ticks for all symbols
	for i := 0; i < 10; i++ {
		engine.ProcessTick(feed.Tick{
			Symbol:    string(rune('A' + i)),
			Price:     105.0,
			Timestamp: time.Now(),
			Sequence:  uint64(i + 1),
		})
	}

	// Should receive 10 alerts
	alertsReceived := 0
	timeout := time.After(2 * time.Second)

	for alertsReceived < 10 {
		select {
		case <-engine.Alerts():
			alertsReceived++
		case <-timeout:
			t.Fatalf("Only received %d alerts, expected 10", alertsReceived)
		}
	}

	assert.Equal(t, 10, alertsReceived)
}

func TestEngineDeduplication(t *testing.T) {
	cfg := EngineConfig{
		Workers:      1,
		BufferSize:   100,
		Timeout:      1 * time.Second,
		HysteresisPct: 1.0,
		MaxRules:     100,
	}

	engine := NewAlertEngine(cfg, nil)
	require.NoError(t, engine.Start())
	defer engine.Stop()

	rule := &Rule{
		ID:          "test-dedup",
		UserID:      "user1",
		Symbol:      "TEST",
		Type:        RuleTypePriceAbove,
		Description: "Test dedup",
		Params: map[string]interface{}{
			"threshold": 100.0,
		},
		Enabled: true,
	}

	require.NoError(t, engine.AddRule(rule))

	// Send same tick twice (simulate duplicate)
	tick := feed.Tick{
		Symbol:    "TEST",
		Price:     105.0,
		Timestamp: time.Now(),
		Sequence:  1,
	}

	engine.ProcessTick(tick)

	// Wait for first alert
	select {
	case <-engine.Alerts():
		// Good
	case <-time.After(1 * time.Second):
		t.Fatal("No alert received")
	}

	// Send duplicate tick with same sequence
	engine.ProcessTick(tick)

	// Should NOT trigger again due to same sequence
	select {
	case <-engine.Alerts():
		t.Fatal("Should not trigger on duplicate sequence")
	case <-time.After(100 * time.Millisecond):
		// Good
	}
}

func BenchmarkEngine(b *testing.B) {
	cfg := EngineConfig{
		Workers:      4,
		BufferSize:   10000,
		Timeout:      1 * time.Second,
		HysteresisPct: 1.0,
		MaxRules:     1000,
	}

	engine := NewAlertEngine(cfg, nil)
	engine.Start()
	defer engine.Stop()

	// Add some rules
	for i := 0; i < 100; i++ {
		rule := &Rule{
			ID:          string(rune(i)),
			UserID:      "bench",
			Symbol:      "BENCH",
			Type:        RuleTypePriceAbove,
			Description: "Bench",
			Params: map[string]interface{}{
				"threshold": 1000.0,
			},
			Enabled: true,
		}
		engine.AddRule(rule)
	}

	// Drain alerts
	go func() {
		for range engine.Alerts() {
		}
	}()

	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		tick := feed.Tick{
			Symbol:    "BENCH",
			Price:     float64(900 + i%200),
			Timestamp: time.Now(),
			Sequence:  uint64(i),
		}
		engine.ProcessTick(tick)
	}
}

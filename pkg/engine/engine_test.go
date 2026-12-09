package engine

import (
	"fmt"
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

func TestEngineCrossingReArm(t *testing.T) {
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
		ID:          "test-rearm",
		UserID:      "user1",
		Symbol:      "TEST",
		Type:        RuleTypePriceCross,
		Description: "Test re-arm",
		Params: map[string]interface{}{
			"threshold": 100.0,
			"direction": "up",
		},
		Enabled: true,
	}

	require.NoError(t, engine.AddRule(rule))

	// Start below threshold
	engine.ProcessTick(feed.Tick{Symbol: "TEST", Price: 95.0, Timestamp: time.Now(), Sequence: 1})

	// Cross up - should trigger
	engine.ProcessTick(feed.Tick{Symbol: "TEST", Price: 105.0, Timestamp: time.Now(), Sequence: 2})
	select {
	case alert := <-engine.Alerts():
		assert.Equal(t, rule.ID, alert.RuleID)
	case <-time.After(1 * time.Second):
		t.Fatal("First alert not received")
	}

	// Stay above - should NOT trigger again
	engine.ProcessTick(feed.Tick{Symbol: "TEST", Price: 110.0, Timestamp: time.Now(), Sequence: 3})
	select {
	case <-engine.Alerts():
		t.Fatal("Should not trigger without re-arm")
	case <-time.After(100 * time.Millisecond):
		// Good
	}

	// Drop below threshold minus hysteresis (1%) - re-arms
	engine.ProcessTick(feed.Tick{Symbol: "TEST", Price: 98.0, Timestamp: time.Now(), Sequence: 4})

	// Cross up again - should trigger
	engine.ProcessTick(feed.Tick{Symbol: "TEST", Price: 102.0, Timestamp: time.Now(), Sequence: 5})
	select {
	case alert := <-engine.Alerts():
		assert.Equal(t, rule.ID, alert.RuleID)
	case <-time.After(1 * time.Second):
		t.Fatal("Re-armed alert not received")
	}
}

func TestEngineOutOfOrderTicks(t *testing.T) {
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
		ID:          "test-ooo",
		UserID:      "user1",
		Symbol:      "TEST",
		Type:        RuleTypePriceAbove,
		Description: "Test out-of-order",
		Params: map[string]interface{}{
			"threshold": 100.0,
		},
		Enabled: true,
	}

	require.NoError(t, engine.AddRule(rule))

	// Send tick above threshold (sequence 2)
	engine.ProcessTick(feed.Tick{Symbol: "TEST", Price: 105.0, Timestamp: time.Now(), Sequence: 2})

	// Should trigger
	select {
	case <-engine.Alerts():
		// Good
	case <-time.After(1 * time.Second):
		t.Fatal("Alert not received")
	}

	// Send older tick (sequence 1) - out of order
	// Rule already triggered, so this shouldn't cause another alert
	engine.ProcessTick(feed.Tick{Symbol: "TEST", Price: 110.0, Timestamp: time.Now().Add(-1 * time.Second), Sequence: 1})

	select {
	case <-engine.Alerts():
		t.Fatal("Should not trigger on out-of-order tick")
	case <-time.After(100 * time.Millisecond):
		// Good
	}
}

func TestEngineDuplicateTicks(t *testing.T) {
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
		ID:          "test-dup",
		UserID:      "user1",
		Symbol:      "TEST",
		Type:        RuleTypePriceAbove,
		Description: "Test duplicates",
		Params: map[string]interface{}{
			"threshold": 100.0,
		},
		Enabled: true,
	}

	require.NoError(t, engine.AddRule(rule))

	tick := feed.Tick{Symbol: "TEST", Price: 105.0, Timestamp: time.Now(), Sequence: 1}

	// Send same tick twice
	engine.ProcessTick(tick)
	engine.ProcessTick(tick)

	// Should only get one alert
	alertCount := 0
	timeout := time.After(500 * time.Millisecond)

	for {
		select {
		case <-engine.Alerts():
			alertCount++
		case <-timeout:
			goto done
		}
	}

done:
	assert.Equal(t, 1, alertCount, "Should only receive one alert for duplicate ticks")
}

func TestEnginePercentChange(t *testing.T) {
	// Test the matcher directly first
	matcher := NewCompositeMatcher(1.0)
	rule := &Rule{
		Type: RuleTypePercentChange,
		Params: map[string]interface{}{
			"percent": 5.0,
		},
	}
	state := &RuleState{
		Metadata: make(map[string]interface{}),
	}

	// First tick - sets baseline
	tick1 := feed.Tick{Price: 100.0, Sequence: 1}
	match, err := matcher.Match(rule, tick1, state)
	require.NoError(t, err)
	assert.False(t, match, "First tick should not trigger (sets baseline)")
	assert.Equal(t, 100.0, state.BasePrice)

	// 3% change - should not trigger
	tick2 := feed.Tick{Price: 103.0, Sequence: 2}
	match, err = matcher.Match(rule, tick2, state)
	require.NoError(t, err)
	assert.False(t, match, "3% change should not trigger with 5% threshold")

	// 6% change - should trigger
	tick3 := feed.Tick{Price: 106.0, Sequence: 3}
	match, err = matcher.Match(rule, tick3, state)
	require.NoError(t, err)
	assert.True(t, match, "6% change should trigger with 5% threshold")
}

func TestEngineIntegrationWithSyntheticFeed(t *testing.T) {
	// Create synthetic feed
	synth := feed.NewSyntheticSource(1000, 10, 10000, 50000, 5)
	require.NoError(t, synth.Start())
	defer synth.Stop()

	// Create engine
	cfg := EngineConfig{
		Workers:      4,
		BufferSize:   1000,
		Timeout:      1 * time.Second,
		HysteresisPct: 1.0,
		MaxRules:     100,
	}

	engine := NewAlertEngine(cfg, nil)
	require.NoError(t, engine.Start())
	defer engine.Stop()

	// Add rules for synthetic symbols
	for i := 0; i < 10; i++ {
		rule := &Rule{
			ID:          fmt.Sprintf("rule-%d", i),
			UserID:      "integration-test",
			Symbol:      fmt.Sprintf("SYM%04d", i),
			Type:        RuleTypePriceAbove,
			Description: "Integration test rule",
			Params: map[string]interface{}{
				"threshold": 200.0, // $2.00
			},
			Enabled: true,
		}
		require.NoError(t, engine.AddRule(rule))
	}

	// Connect feed to engine
	go func() {
		for tick := range synth.Ticks() {
			engine.ProcessTick(tick)
		}
	}()

	// Collect alerts for 2 seconds
	alerts := []*Alert{}
	timeout := time.After(2 * time.Second)

collectLoop:
	for {
		select {
		case alert := <-engine.Alerts():
			alerts = append(alerts, alert)
		case <-timeout:
			break collectLoop
		}
	}

	// Verify we got some alerts
	assert.Greater(t, len(alerts), 0, "Should receive alerts from synthetic feed")

	// Verify all alerts have valid fields
	for _, alert := range alerts {
		assert.NotEmpty(t, alert.ID)
		assert.NotEmpty(t, alert.RuleID)
		assert.NotEmpty(t, alert.Symbol)
		assert.Greater(t, alert.TriggerPrice, 0.0)
		assert.False(t, alert.TriggerTime.IsZero())
	}

	// Check engine stats
	stats := engine.Stats()
	assert.Greater(t, stats.TicksProcessed, uint64(1000), "Should have processed >1000 ticks")
	assert.Greater(t, stats.AlertsTriggered, uint64(0), "Should have triggered alerts")
	assert.Equal(t, 10, int(stats.RulesActive), "Should have 10 active rules")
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
			ID:          fmt.Sprintf("bench-%d", i),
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

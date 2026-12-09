package engine

import (
	"fmt"
	"math"

	"github.com/amal-jose/hackathon-alert-engine/pkg/feed"
)

// CompositeMatcher implements multiple rule types
type CompositeMatcher struct {
	hysteresisPct float64
}

// NewCompositeMatcher creates a new composite matcher
func NewCompositeMatcher(hysteresisPct float64) *CompositeMatcher {
	return &CompositeMatcher{
		hysteresisPct: hysteresisPct,
	}
}

func (m *CompositeMatcher) Match(rule *Rule, tick feed.Tick, state *RuleState) (bool, error) {
	switch rule.Type {
	case RuleTypePriceAbove:
		return m.matchPriceAbove(rule, tick, state)
	case RuleTypePriceBelow:
		return m.matchPriceBelow(rule, tick, state)
	case RuleTypePriceCross:
		return m.matchPriceCross(rule, tick, state)
	case RuleTypePercentChange:
		return m.matchPercentChange(rule, tick, state)
	case RuleTypeVolumeSpike:
		return m.matchVolumeSpike(rule, tick, state)
	case RuleTypeMAAbove:
		return m.matchMAAbove(rule, tick, state)
	case RuleTypeMABelow:
		return m.matchMABelow(rule, tick, state)
	case RuleTypeMACross:
		return m.matchMACross(rule, tick, state)
	default:
		return false, fmt.Errorf("unsupported rule type: %s", rule.Type)
	}
}

func (m *CompositeMatcher) Reset(rule *Rule, state *RuleState) {
	state.LastValue = 0
	state.Triggered = false
	state.LastTriggerSeq = 0
	state.PriceWindow = nil
	state.WindowSum = 0
	state.BasePrice = 0
}

func (m *CompositeMatcher) matchPriceAbove(rule *Rule, tick feed.Tick, state *RuleState) (bool, error) {
	threshold, ok := rule.Params["threshold"].(float64)
	if !ok {
		return false, fmt.Errorf("invalid threshold parameter")
	}

	// Simple: fire once when price crosses above
	if tick.Price > threshold && !state.Triggered {
		state.Triggered = true
		state.LastTriggerSeq = tick.Sequence
		return true, nil
	}

	// Re-arm when price falls below (with hysteresis)
	hysteresis := threshold * m.hysteresisPct / 100.0
	if tick.Price < (threshold - hysteresis) {
		state.Triggered = false
	}

	return false, nil
}

func (m *CompositeMatcher) matchPriceBelow(rule *Rule, tick feed.Tick, state *RuleState) (bool, error) {
	threshold, ok := rule.Params["threshold"].(float64)
	if !ok {
		return false, fmt.Errorf("invalid threshold parameter")
	}

	if tick.Price < threshold && !state.Triggered {
		state.Triggered = true
		state.LastTriggerSeq = tick.Sequence
		return true, nil
	}

	hysteresis := threshold * m.hysteresisPct / 100.0
	if tick.Price > (threshold + hysteresis) {
		state.Triggered = false
	}

	return false, nil
}

func (m *CompositeMatcher) matchPriceCross(rule *Rule, tick feed.Tick, state *RuleState) (bool, error) {
	threshold, ok := rule.Params["threshold"].(float64)
	if !ok {
		return false, fmt.Errorf("invalid threshold parameter")
	}

	direction, _ := rule.Params["direction"].(string) // "up" or "down"

	triggered := false

	if direction == "up" || direction == "" {
		// Crosses upward
		if state.LastValue < threshold && tick.Price >= threshold && !state.Triggered {
			triggered = true
			state.Triggered = true
			state.LastTriggerSeq = tick.Sequence
		}
		// Re-arm
		hysteresis := threshold * m.hysteresisPct / 100.0
		if tick.Price < (threshold - hysteresis) {
			state.Triggered = false
		}
	} else if direction == "down" {
		// Crosses downward
		if state.LastValue > threshold && tick.Price <= threshold && !state.Triggered {
			triggered = true
			state.Triggered = true
			state.LastTriggerSeq = tick.Sequence
		}
		hysteresis := threshold * m.hysteresisPct / 100.0
		if tick.Price > (threshold + hysteresis) {
			state.Triggered = false
		}
	}

	state.LastValue = tick.Price
	return triggered, nil
}

func (m *CompositeMatcher) matchPercentChange(rule *Rule, tick feed.Tick, state *RuleState) (bool, error) {
	percentThreshold, ok := rule.Params["percent"].(float64)
	if !ok {
		return false, fmt.Errorf("invalid percent parameter")
	}

	// Initialize base price
	if state.BasePrice == 0 {
		state.BasePrice = tick.Price
		state.BaseTimestamp = tick.Timestamp
		return false, nil
	}

	// Calculate percent change
	change := (tick.Price - state.BasePrice) / state.BasePrice * 100.0

	triggered := false
	if math.Abs(change) >= percentThreshold && !state.Triggered {
		triggered = true
		state.Triggered = true
		state.LastTriggerSeq = tick.Sequence
	}

	// Re-arm when change drops below threshold (only if already triggered)
	if state.Triggered && math.Abs(change) < percentThreshold*0.9 {
		state.Triggered = false
		state.BasePrice = tick.Price
		state.BaseTimestamp = tick.Timestamp
	}

	return triggered, nil
}

func (m *CompositeMatcher) matchVolumeSpike(rule *Rule, tick feed.Tick, state *RuleState) (bool, error) {
	threshold, ok := rule.Params["threshold"].(float64)
	if !ok {
		return false, fmt.Errorf("invalid threshold parameter")
	}

	triggered := false
	if tick.Volume > threshold && !state.Triggered {
		triggered = true
		state.Triggered = true
		state.LastTriggerSeq = tick.Sequence
	}

	// Re-arm when volume drops
	if tick.Volume < threshold*0.8 {
		state.Triggered = false
	}

	return triggered, nil
}

func (m *CompositeMatcher) matchMAAbove(rule *Rule, tick feed.Tick, state *RuleState) (bool, error) {
	windowSize, ok := rule.Params["window"].(float64)
	if !ok {
		return false, fmt.Errorf("invalid window parameter")
	}

	window := int(windowSize)

	// Update price window
	state.PriceWindow = append(state.PriceWindow, tick.Price)
	state.WindowSum += tick.Price

	if len(state.PriceWindow) > window {
		removed := state.PriceWindow[0]
		state.PriceWindow = state.PriceWindow[1:]
		state.WindowSum -= removed
	}

	if len(state.PriceWindow) < window {
		return false, nil
	}

	ma := state.WindowSum / float64(len(state.PriceWindow))

	triggered := false
	if tick.Price > ma && !state.Triggered {
		triggered = true
		state.Triggered = true
		state.LastTriggerSeq = tick.Sequence
	}

	hysteresis := ma * m.hysteresisPct / 100.0
	if tick.Price < (ma - hysteresis) {
		state.Triggered = false
	}

	return triggered, nil
}

func (m *CompositeMatcher) matchMABelow(rule *Rule, tick feed.Tick, state *RuleState) (bool, error) {
	windowSize, ok := rule.Params["window"].(float64)
	if !ok {
		return false, fmt.Errorf("invalid window parameter")
	}

	window := int(windowSize)

	state.PriceWindow = append(state.PriceWindow, tick.Price)
	state.WindowSum += tick.Price

	if len(state.PriceWindow) > window {
		removed := state.PriceWindow[0]
		state.PriceWindow = state.PriceWindow[1:]
		state.WindowSum -= removed
	}

	if len(state.PriceWindow) < window {
		return false, nil
	}

	ma := state.WindowSum / float64(len(state.PriceWindow))

	triggered := false
	if tick.Price < ma && !state.Triggered {
		triggered = true
		state.Triggered = true
		state.LastTriggerSeq = tick.Sequence
	}

	hysteresis := ma * m.hysteresisPct / 100.0
	if tick.Price > (ma + hysteresis) {
		state.Triggered = false
	}

	return triggered, nil
}

func (m *CompositeMatcher) matchMACross(rule *Rule, tick feed.Tick, state *RuleState) (bool, error) {
	// Two moving averages: fast and slow
	fastWindow, ok := rule.Params["fast_window"].(float64)
	if !ok {
		return false, fmt.Errorf("invalid fast_window parameter")
	}

	slowWindow, ok := rule.Params["slow_window"].(float64)
	if !ok {
		return false, fmt.Errorf("invalid slow_window parameter")
	}

	// Store two windows in metadata
	if state.Metadata == nil {
		state.Metadata = make(map[string]interface{})
	}

	fastPrices, _ := state.Metadata["fast_prices"].([]float64)
	slowPrices, _ := state.Metadata["slow_prices"].([]float64)
	fastSum, _ := state.Metadata["fast_sum"].(float64)
	slowSum, _ := state.Metadata["slow_sum"].(float64)

	// Update fast window
	fastPrices = append(fastPrices, tick.Price)
	fastSum += tick.Price
	if len(fastPrices) > int(fastWindow) {
		removed := fastPrices[0]
		fastPrices = fastPrices[1:]
		fastSum -= removed
	}

	// Update slow window
	slowPrices = append(slowPrices, tick.Price)
	slowSum += tick.Price
	if len(slowPrices) > int(slowWindow) {
		removed := slowPrices[0]
		slowPrices = slowPrices[1:]
		slowSum -= removed
	}

	state.Metadata["fast_prices"] = fastPrices
	state.Metadata["slow_prices"] = slowPrices
	state.Metadata["fast_sum"] = fastSum
	state.Metadata["slow_sum"] = slowSum

	if len(fastPrices) < int(fastWindow) || len(slowPrices) < int(slowWindow) {
		return false, nil
	}

	fastMA := fastSum / float64(len(fastPrices))
	slowMA := slowSum / float64(len(slowPrices))

	lastCross, _ := state.Metadata["last_cross"].(string)

	triggered := false
	if fastMA > slowMA && lastCross != "up" && !state.Triggered {
		triggered = true
		state.Triggered = true
		state.LastTriggerSeq = tick.Sequence
		state.Metadata["last_cross"] = "up"
	} else if fastMA < slowMA && lastCross != "down" && !state.Triggered {
		triggered = true
		state.Triggered = true
		state.LastTriggerSeq = tick.Sequence
		state.Metadata["last_cross"] = "down"
	}

	// Re-arm after some distance
	if state.Triggered {
		diff := math.Abs(fastMA - slowMA)
		if diff > slowMA*m.hysteresisPct/100.0 {
			state.Triggered = false
		}
	}

	return triggered, nil
}

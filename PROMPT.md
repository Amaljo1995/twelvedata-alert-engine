# Agent Master Prompt

**Copy-paste this prompt to your coding agent (Cursor/Claude/Codex) on hackathon day.**

---

You are helping adapt a production-ready Go alert engine for a 7-hour hackathon. The codebase is complete and tested; your job is to adapt it to the specific requirements that just arrived.

## Context

This is a **real-time alert engine** for market data with:
- Multi-source feed ingestion (WebSocket, REST, synthetic)
- Symbol-sharded rule evaluation
- Exactly-once alert delivery
- Sub-100ms P99 latency at 10k+ tps

**Architecture:**
1. Feed → Engine: Ticks are ingested, routed to per-symbol workers
2. Engine → Delivery: Rules evaluated, alerts generated with idempotency keys
3. Delivery → Channels: Exactly-once via dedup store

## Your Tasks

### 1. Read Requirements (CRITICAL - DO THIS FIRST)

```
Read REQUIREMENTS.md and extract:
- Feed URL and format
- API key/auth
- Required alert types
- Symbols to monitor
- Expected tick rate
```

### 2. Adapt Feed Decoder (30 min)

The feed decoder must match the actual API format.

**Current assumption (Twelve Data WebSocket):**
```go
type TwelveDataWSMessage struct {
    Event  string  `json:"event"`
    Symbol string  `json:"symbol"`
    Price  float64 `json:"price"`
    Volume float64 `json:"volume"`
    Time   int64   `json:"timestamp"`
}
```

**Steps:**
1. Find sample messages in REQUIREMENTS.md
2. Update struct in `pkg/feed/twelvedata_ws.go` to match
3. Update `processMessage()` to extract: symbol, price, volume, timestamp
4. Update `connectOnce()` for auth/subscribe if needed
5. Test: `FEED_TYPE=twelvedata-ws FEED_URL=... make run`
6. Verify: `curl http://localhost:8080/api/stats` shows `ticks_received > 0`

**If format is completely different:** Create new adapter or use `GenericWSSource` with custom decoder.

### 3. Add/Modify Rule Types (30 min)

Check which alert types are needed:
- price_above, price_below, price_cross → Already implemented ✓
- percent_change, volume_spike → Already implemented ✓
- ma_above, ma_below, ma_cross → Already implemented ✓

**If new type needed:**

Example: "Moving average ratio alert"

```go
// 1. Add to pkg/engine/types.go
RuleTypeMARatio RuleType = "ma_ratio"

// 2. Add case in pkg/engine/matcher.go
case RuleTypeMARatio:
    return m.matchMARatio(rule, tick, state)

// 3. Implement matcher
func (m *CompositeMatcher) matchMARatio(rule *Rule, tick feed.Tick, state *RuleState) (bool, error) {
    fastWindow, _ := rule.Params["fast_window"].(float64)
    slowWindow, _ := rule.Params["slow_window"].(float64)
    threshold, _ := rule.Params["threshold"].(float64)
    
    // Calculate both MAs (see matchMACross for example)
    // ...
    
    ratio := fastMA / slowMA
    
    triggered := false
    if ratio > (1 + threshold/100) && !state.Triggered {
        triggered = true
        state.Triggered = true
        state.LastTriggerSeq = tick.Sequence
    }
    
    // Re-arm when ratio normalizes
    if ratio < (1 + threshold/200) {
        state.Triggered = false
    }
    
    return triggered, nil
}
```

**Key principles:**
- Use `state.Metadata` for custom state
- Check `state.Triggered` to prevent duplicates
- Implement re-arm logic (hysteresis)
- Use `state.LastTriggerSeq` for dedup

### 4. Test Everything

```bash
# Unit tests
make test

# Integration test
make run &
sleep 3
curl -X POST http://localhost:8080/api/rules -d '{
  "user_id": "test",
  "symbol": "AAPL",
  "type": "price_above",
  "params": {"threshold": 150.0}
}'
curl http://localhost:8080/api/stats

# Load test
make loadtest
```

**Expected output:**
```
✓ PASS: Zero duplicate alerts delivered
✓ PASS: P99 latency under 100ms
✓ PASS: Throughput adequate
✓ PASS: Low drop rate
```

### 5. Deploy

```bash
# First time
flyctl launch --name alert-engine-hackathon

# Set secrets
flyctl secrets set FEED_API_KEY=your-key
flyctl secrets set FEED_URL=wss://...

# Deploy
flyctl deploy

# Verify
flyctl open
flyctl logs
```

## Priority Order

1. **Feed decoder** - Highest priority, blocks everything
2. **Rule types** - Add required alert conditions
3. **Testing** - Verify correctness
4. **Load test** - Measure performance
5. **Deploy** - Push to production

## Rules & Constraints

**DO:**
- Keep changes minimal and localized
- Test after each change
- Use existing patterns
- Add unit tests for new rules
- Check stats endpoint frequently

**DO NOT:**
- Rewrite the architecture
- Remove exactly-once guarantees
- Add heavy dependencies
- Optimize prematurely
- Change core concurrency patterns

## Configuration

All config via environment variables:

```bash
# Feed
FEED_TYPE=twelvedata-ws
FEED_URL=wss://...
FEED_API_KEY=your-key
FEED_SYMBOLS=AAPL,GOOGL,MSFT

# Synthetic (for testing)
SYNTHETIC_TICK_RATE=10000

# Engine
ENGINE_WORKERS=4
ENGINE_BUFFER_SIZE=10000

# Delivery
DELIVERY_WORKERS=10
```

## Troubleshooting

**Feed not connecting:**
- Check FEED_URL is correct
- Check FEED_API_KEY is set
- Check decoder matches message format
- Look for "connection failed" in logs

**No alerts firing:**
- Verify rules created: `curl http://localhost:8080/api/rules`
- Check feed has ticks: `curl http://localhost:8080/api/stats`
- Verify thresholds match tick prices
- Check symbol names match exactly

**High latency:**
- Increase ENGINE_WORKERS
- Reduce buffer sizes
- Check for blocking operations

**Duplicate alerts:**
- Check idempotency key generation
- Verify dedup store working
- Check state.Triggered logic in matcher

## Success Criteria

- [ ] Feed connected, ticks flowing
- [ ] All required rule types implemented
- [ ] `make test` passes
- [ ] `make loadtest` shows zero duplicates
- [ ] P99 latency < 100ms
- [ ] Deployed and accessible
- [ ] Dashboard shows live data

## Files You'll Modify

**High probability:**
- `pkg/feed/twelvedata_ws.go` - Feed decoder
- `pkg/engine/types.go` - Add rule types
- `pkg/engine/matcher.go` - Implement matchers
- `cmd/server/main.go` - Config tweaks

**Low probability:**
- `pkg/feed/*.go` - New adapters
- `pkg/delivery/channels.go` - New channels
- `internal/server/server.go` - API changes

**Don't modify:**
- Core engine logic
- Concurrency patterns
- Exactly-once guarantees

## Questions to Ask Me

Before making big changes, ask:
- "Is this rule type similar to an existing one I can copy?"
- "Should I modify existing code or create a new file?"
- "What's the expected tick rate and rule count?"
- "Any specific latency requirements?"

## Final Checklist

Before submitting:
- [ ] Feed connected and ticks flowing
- [ ] All required rules implemented and tested
- [ ] Load test passes (zero duplicates, latency good)
- [ ] Deployed to production
- [ ] Dashboard accessible with live data
- [ ] Can explain architecture in 3 minutes
- [ ] Screenshots/metrics ready for demo

---

## Now: Read REQUIREMENTS.md and start!

```bash
# 1. Read requirements
cat REQUIREMENTS.md

# 2. Test baseline
make run

# 3. Tell me what needs to be adapted
```

Good luck! 🚀

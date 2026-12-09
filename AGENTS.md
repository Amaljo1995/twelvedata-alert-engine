# Agent Instructions

This file contains precise instructions for coding agents (Cursor/Claude/Codex) to adapt this codebase for the hackathon.

## Architecture Overview

This is a **production-ready Go alert engine** with three main pipelines:

1. **Feed → Engine**: Market ticks are ingested, deduplicated, and routed to per-symbol workers
2. **Engine → Delivery**: Rules are evaluated, alerts are generated with idempotency keys
3. **Delivery → Channels**: Alerts are delivered exactly-once via dedup store

### Key Design Decisions

- **Symbol sharding**: Each symbol gets its own worker goroutine to preserve ordering
- **Lock-free hot path**: Channels + atomic ops, no mutex in tick processing
- **Crossing semantics**: Rules fire once per crossing, re-arm with hysteresis
- **Exactly-once**: Idempotency key = `{rule_id}-{alert_id}`, checked before delivery
- **Backpressure**: Bounded channels, drop with metrics rather than block

## Adaptation Priority

**When the requirements arrive, follow this order:**

1. **Feed decoder** (30 min) - Highest priority, blocks everything
2. **Rule types** (30 min) - Add/modify alert conditions
3. **Testing** (20 min) - Verify correctness
4. **Load test** (10 min) - Measure performance
5. **Deploy** (10 min) - Push to production

**DO NOT:**
- Rewrite the architecture
- Remove exactly-once guarantees
- Add heavy dependencies
- Optimize prematurely

## Task 1: Adapt Feed Decoder

**Location**: `pkg/feed/`

### If feed is Twelve Data WebSocket (default)

File: `pkg/feed/twelvedata_ws.go`

The `TwelveDataWSMessage` struct and `processMessage` method need to match the real API.

**Current (assumed format):**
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
1. Connect to real feed and capture a few messages
2. Update struct fields to match (json tags matter!)
3. Update `processMessage` to extract symbol, price, volume, timestamp
4. Handle any subscribe/auth messages in `connectOnce`
5. Test connection: `FEED_TYPE=twelvedata-ws FEED_URL=wss://... make run`

### If feed is different (HTTP polling, NDJSON stream, etc.)

Create a new adapter in `pkg/feed/`:

```go
// Example: HTTP polling
type HTTPPollingSource struct {
    // ...
}

func (s *HTTPPollingSource) Start() error {
    go s.poll()
    return nil
}

func (s *HTTPPollingSource) poll() {
    ticker := time.NewTicker(s.interval)
    for range ticker.C {
        ticks := s.fetch()
        for _, tick := range ticks {
            s.ticks <- tick
        }
    }
}
```

Then update `cmd/server/main.go` to instantiate it based on `FEED_TYPE`.

### Generic Adapter

If the format is unusual, use `GenericWSSource` with a custom `Decoder`:

```go
type MyDecoder struct{}

func (d *MyDecoder) Decode(data []byte) ([]feed.Tick, error) {
    // Parse data into ticks
    var msg MyMessage
    json.Unmarshal(data, &msg)
    
    return []feed.Tick{{
        Symbol: msg.Sym,
        Price: msg.Px,
        // ...
    }}, nil
}
```

## Task 2: Add/Modify Rule Types

**Location**: `pkg/engine/matcher.go`

### If requirements need a new signal type

Example: "Volume-weighted price spike"

1. Add to `RuleType` enum in `pkg/engine/types.go`:
```go
RuleTypeVWAPSpike RuleType = "vwap_spike"
```

2. Add case in `CompositeMatcher.Match()`:
```go
case RuleTypeVWAPSpike:
    return m.matchVWAPSpike(rule, tick, state)
```

3. Implement matcher:
```go
func (m *CompositeMatcher) matchVWAPSpike(rule *Rule, tick feed.Tick, state *RuleState) (bool, error) {
    threshold, _ := rule.Params["threshold"].(float64)
    
    // Update VWAP state
    if state.Metadata == nil {
        state.Metadata = make(map[string]interface{})
    }
    
    sumPriceVolume, _ := state.Metadata["sum_pv"].(float64)
    sumVolume, _ := state.Metadata["sum_v"].(float64)
    
    sumPriceVolume += tick.Price * tick.Volume
    sumVolume += tick.Volume
    
    state.Metadata["sum_pv"] = sumPriceVolume
    state.Metadata["sum_v"] = sumVolume
    
    vwap := sumPriceVolume / sumVolume
    
    triggered := false
    if tick.Price > vwap * (1 + threshold/100) && !state.Triggered {
        triggered = true
        state.Triggered = true
        state.LastTriggerSeq = tick.Sequence
    }
    
    // Re-arm logic
    if tick.Price < vwap * (1 + threshold/200) {
        state.Triggered = false
    }
    
    return triggered, nil
}
```

**Key principles:**
- Use `state.Metadata` for custom state (maps to `map[string]interface{}`)
- Always check `state.Triggered` to avoid duplicate alerts
- Implement re-arm logic (hysteresis) so the rule can fire again
- Use `state.LastTriggerSeq` to track last fire (for dedup)

### If requirements change existing rules

Modify the corresponding `match*` function. Keep the crossing semantics.

## Task 3: Testing

### Unit Tests

Add test cases to `pkg/engine/engine_test.go`:

```go
func TestEngineVWAPSpike(t *testing.T) {
    cfg := EngineConfig{
        Workers: 1,
        BufferSize: 100,
        Timeout: 1 * time.Second,
        HysteresisPct: 1.0,
        MaxRules: 100,
    }
    
    engine := NewAlertEngine(cfg, nil)
    require.NoError(t, engine.Start())
    defer engine.Stop()
    
    rule := &Rule{
        ID: "test-vwap",
        UserID: "user1",
        Symbol: "TEST",
        Type: RuleTypeVWAPSpike,
        Params: map[string]interface{}{
            "threshold": 5.0, // 5% above VWAP
        },
        Enabled: true,
    }
    
    require.NoError(t, engine.AddRule(rule))
    
    // Send ticks that build up VWAP
    engine.ProcessTick(feed.Tick{Symbol: "TEST", Price: 100, Volume: 100, Sequence: 1})
    engine.ProcessTick(feed.Tick{Symbol: "TEST", Price: 102, Volume: 100, Sequence: 2})
    
    // Spike above VWAP
    engine.ProcessTick(feed.Tick{Symbol: "TEST", Price: 110, Volume: 100, Sequence: 3})
    
    select {
    case alert := <-engine.Alerts():
        assert.Equal(t, rule.ID, alert.RuleID)
    case <-time.After(1 * time.Second):
        t.Fatal("No alert received")
    }
}
```

Run: `make test`

### Integration Test

```bash
# Start server
make run &

# Wait for ready
sleep 3

# Create rule via API
curl -X POST http://localhost:8080/api/rules \
  -H "Content-Type: application/json" \
  -d '{
    "user_id": "test",
    "symbol": "SYM0001",
    "type": "price_above",
    "params": {"threshold": 50.0},
    "description": "Test rule"
  }'

# Check stats
curl http://localhost:8080/api/stats

# Kill server
pkill server
```

### Load Test

```bash
make loadtest
```

Expected output:
```
✓ PASS: Zero duplicate alerts delivered
✓ PASS: P99 latency under 100ms (45.23ms)
✓ PASS: Throughput adequate (10234 ticks/s)
✓ PASS: Low drop rate (0.12%)
```

**If tests fail:**
- Duplicate alerts → check dedup store, idempotency keys
- High latency → increase workers, reduce buffer sizes
- Low throughput → check for blocking, increase buffers
- Drops → increase `FEED_QUEUE_SIZE`, `ENGINE_BUFFER_SIZE`

## Task 4: Deploy

### Pre-flight Checklist

- [ ] `make test` passes
- [ ] `make loadtest` shows zero duplicates
- [ ] P99 latency < 100ms
- [ ] Dashboard works (http://localhost:8080)
- [ ] Feed connected (check `/api/stats`)

### Deploy to Fly.io

```bash
# First time
flyctl launch --dockerfile Dockerfile --name alert-engine-hackathon

# Updates
flyctl deploy

# Check status
flyctl status

# View logs
flyctl logs

# Open dashboard
flyctl open
```

**Set environment variables:**
```bash
flyctl secrets set FEED_API_KEY=your-key
flyctl secrets set FEED_URL=wss://...
```

### Deploy to Railway

1. Connect GitHub repo
2. Add environment variables (from docker-compose.yml)
3. Deploy from main branch
4. Railway auto-detects Dockerfile

## Common Issues

### "Feed not connected"

Check:
- `FEED_URL` correct
- `FEED_API_KEY` set (if needed)
- WebSocket can reach the URL (firewall, etc.)
- Decoder matches message format

Logs: Look for "connection failed" or "read failed"

### "No alerts firing"

Check:
- Rules created: `curl http://localhost:8080/api/rules`
- Feed has ticks: `curl http://localhost:8080/api/stats` → `ticks_received > 0`
- Rule thresholds match tick prices
- Symbol names match exactly (case-sensitive!)

### "High latency"

Check:
- Buffer sizes too large (queuing delay)
- Too few workers
- Blocking in hot path (use profiler: `go tool pprof`)

Increase workers: `ENGINE_WORKERS=16`

### "Dropped ticks"

Increase buffers:
```bash
FEED_QUEUE_SIZE=20000
ENGINE_BUFFER_SIZE=20000
DELIVERY_QUEUE_SIZE=20000
```

### "Duplicate alerts"

Check:
- Idempotency key generation (should be unique per alert)
- Dedup store working (`stats.delivery.duplicates` should increment)
- Alert ID includes sequence number

**Debug**: Add log in `delivery/manager.go`:
```go
log.Printf("Idempotency key: %s, delivered: %v", idempotencyKey, delivered)
```

## Code Style

**DO:**
- Keep functions small (<100 lines)
- Use channels for concurrency (no mutexes in hot path)
- Add comments for non-obvious logic
- Use atomic ops for counters
- Fail fast (return early on errors)

**DON'T:**
- Add global state
- Use `time.Sleep` in loops (use `time.Ticker`)
- Block on channel sends (use `select` with `default`)
- Panic (return errors)

## Performance Checklist

- [ ] No mutex locks in tick processing path
- [ ] Channels are buffered and sized appropriately
- [ ] Workers scale with symbol count
- [ ] Dedup store is O(1) lookup
- [ ] Rule matching is O(rules per symbol), not O(total rules)
- [ ] Metrics don't block (use channels or atomic ops)

## Final Notes

**Time Budget:**
- Feed adaptation: 30 min
- Rule changes: 30 min
- Testing: 20 min
- Load test: 10 min
- Deploy: 10 min
- **Buffer: 5h 20min** for unexpected issues

**When stuck:**
1. Check logs: `docker logs` or `flyctl logs`
2. Check stats: `curl http://localhost:8080/api/stats`
3. Check tests: `make test`
4. Revert to working state: `git reset --hard`

**Remember:**
- Correctness > latency > throughput
- Exactly-once > best-effort
- Working demo > perfect code
- Ship early, iterate

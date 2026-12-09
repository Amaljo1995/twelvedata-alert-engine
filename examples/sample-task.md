# Sample Hackathon Task

**Use this for Friday dry-run testing. Paste into REQUIREMENTS.md and run the master prompt.**

---

## Official Brief

**Challenge:** Build a real-time cryptocurrency alert system

You will receive a live WebSocket feed of cryptocurrency prices (BTC, ETH, SOL, DOGE, ADA) with the following format:

```json
{
  "stream": "ticker",
  "symbol": "BTCUSD",
  "price": 42350.50,
  "volume_24h": 1234567.89,
  "change_24h": 2.5,
  "timestamp": 1670832720
}
```

### Required Alert Types

1. **Price Level Alert**: Trigger when a coin reaches a specific price (above or below)
2. **Momentum Alert**: Trigger when 24h price change exceeds a percentage threshold
3. **Volume Surge**: Trigger when 24h volume jumps by >50% compared to previous period
4. **Multi-Coin Alert**: Trigger when BTC AND ETH both rise by >5% in 24h

### Feed Connection

- **URL**: `wss://crypto-feed.example.com/v1/stream` (replace with actual)
- **Auth**: Include `?apikey=YOUR_KEY` in WebSocket URL
- **Subscribe**: Send `{"action": "subscribe", "symbols": ["BTCUSD", "ETHUSD", "SOLUSD", "DOGEUSD", "ADAUSD"]}`

### Expected Volume

- ~500 ticks/second during normal hours
- Up to 5,000 ticks/second during volatile periods
- Must handle burst without drops

### Judging Criteria

1. **Latency**: Tick to alert delivery <100ms p99
2. **Exactly-once**: Zero duplicate alerts under load
3. **Correctness**: Alerts fire when conditions met, not before/after
4. **Load handling**: Zero drops at 5k tps, graceful degradation beyond

### Deliverables

- Running system accessible via HTTPS
- Dashboard showing live alerts
- Load test results (screenshots or logs)
- 3-minute live demo

---

## Adaptation Notes

**Feed Decoder Changes:**
- Update struct: `stream`, `symbol`, `price`, `volume_24h`, `change_24h`, `timestamp`
- Handle subscribe message after connection
- Add apikey to WebSocket URL

**New Rule Types:**
- Momentum alert (uses `change_24h` field)
- Volume surge (track previous volume, compare)
- Multi-coin alert (coordinate across symbols)

**Testing:**
- Create rules for each type
- Verify momentum triggers at ±5%
- Verify volume surge at 50% jump
- Verify multi-coin requires both conditions

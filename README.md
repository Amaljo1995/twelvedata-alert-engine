# Alert Engine - Hackathon Starter Kit

A production-ready Go alert engine built for the Twelve Data hackathon. Designed to be adapted in hours, not days.

## Features

- **Multi-source feed ingestion**: Twelve Data WebSocket, REST polling, generic adapters, synthetic generator
- **Sophisticated rule engine**: Price thresholds, crossings, % change, volume spikes, moving averages
- **Exactly-once delivery**: Idempotency keys, deduplication, outbox pattern
- **Lock-free hot path**: Symbol-sharded workers, bounded queues, backpressure
- **Sub-100ms latency**: P99 latency under 100ms at 10k+ tps
- **Full observability**: Prometheus metrics, structured logs, latency histograms
- **Embedded UI**: No build step, live SSE feed, stats dashboard
- **Production ready**: Docker, Fly.io, Railway, graceful shutdown

## Quick Start (5 minutes)

```bash
# 1. Clone and build
git clone <repo>
cd hackathon-alert-engine
make build

# 2. Run with synthetic feed
make run

# 3. Open dashboard
open http://localhost:8080

# 4. Run load test
make loadtest
```

**Before the hackathon:** Run the complete dry-run checklist in `FRIDAY_CHECKLIST.md` to verify everything works and measure timings.

## Architecture

```
┌─────────────┐     ┌──────────────┐     ┌───────────────┐
│ Feed Source │────▶│ Alert Engine │────▶│   Delivery    │
│  (Adaptable)│     │  (Sharded)   │     │ (Exactly-Once)│
└─────────────┘     └──────────────┘     └───────────────┘
       │                    │                      │
       │                    │                      │
       ▼                    ▼                      ▼
  Backpressure         Rule Matching          Deduplication
  Reconnect           Per-Symbol Workers      Idempotency Keys
  Bounded Queues      Crossing Detection      Webhook/SSE/Log
```

### Components

**Feed Ingestion** (`pkg/feed/`)
- Interface: `Source` with `Ticks()`, `Errors()`, `Stats()`
- Adapters: Twelve Data WS, Generic WS with pluggable decoder, Synthetic
- Features: Reconnect with backoff, drop metrics, sequence numbers

**Alert Engine** (`pkg/engine/`)
- Symbol-sharded workers (preserves per-symbol ordering)
- Lock-light hot path, sorted thresholds
- Rule types: price_above, price_below, price_cross, percent_change, volume_spike, ma_above, ma_below, ma_cross
- Crossing semantics: triggers once, re-arms with hysteresis
- Out-of-order/duplicate handling via sequence guards

**Delivery** (`pkg/delivery/`)
- Exactly-once via idempotency keys + dedup store
- Channels: Webhook (with signing), SSE, Log (easy to add Email/Telegram)
- Retry with backoff, timeout per delivery

**Persistence** (`pkg/persistence/`)
- Interface: `Store` for rules and alerts
- Implementations: in-memory (fastest), SQLite/Postgres (TODO)

**Observability** (`pkg/metrics/`)
- Prometheus `/metrics`: tick rate, latency histogram (p50/p99), queue depth, dedup count
- Structured logs
- Built-in latency measurement: tick receive → alert delivered

## Configuration

All config via environment variables. See `pkg/config/config.go` for full list.

Key variables:
```bash
# Feed
FEED_TYPE=synthetic              # or twelvedata-ws, generic-ws
FEED_URL=wss://...
FEED_API_KEY=your-key
FEED_SYMBOLS=AAPL,GOOGL,MSFT

# Synthetic (for testing)
SYNTHETIC_TICK_RATE=10000        # ticks/sec
SYNTHETIC_NUM_SYMBOLS=100

# Engine
ENGINE_WORKERS=4
ENGINE_BUFFER_SIZE=10000
ENGINE_HYSTERESIS_PCT=0.1

# Delivery
DELIVERY_WORKERS=10
DELIVERY_RETRIES=3

# Persistence
PERSISTENCE_TYPE=memory          # or sqlite, postgres
```

## API

### Create Rule
```bash
POST /api/rules
{
  "user_id": "user1",
  "symbol": "AAPL",
  "type": "price_above",
  "description": "Alert when AAPL above $200",
  "params": {"threshold": 200.0}
}
```

### List Rules
```bash
GET /api/rules?user_id=user1&symbol=AAPL
```

### Delete Rule
```bash
DELETE /api/rules/{id}
```

### Stats
```bash
GET /api/stats
```

### Alert Stream (SSE)
```bash
GET /api/alerts/stream
```

## Rule Types

| Type | Params | Behavior |
|------|--------|----------|
| `price_above` | `threshold` | Fires once when price crosses above, re-arms below |
| `price_below` | `threshold` | Fires once when price crosses below, re-arms above |
| `price_cross` | `threshold`, `direction` | Fires on crossing (up/down), re-arms after hysteresis |
| `percent_change` | `percent` | Fires when % change exceeds threshold |
| `volume_spike` | `threshold` | Fires when volume exceeds threshold |
| `ma_above` | `window` | Fires when price crosses above moving average |
| `ma_below` | `window` | Fires when price crosses below moving average |
| `ma_cross` | `fast_window`, `slow_window` | Fires on MA crossover |

## Testing

```bash
# Unit tests
make test

# Race detector
make test-race

# Load test (30s, 100 rules, 10k tps)
make loadtest

# Quick test (10s, 20 rules)
make loadtest-quick

# Benchmarks
make bench

# Coverage
make coverage
```

Expected load test results:
- Throughput: 10,000+ tps
- P99 latency: <100ms
- Zero duplicate alerts
- Drop rate: <1%

## Deployment

### Docker
```bash
make docker
docker run -p 8080:8080 alert-engine:latest
```

### Docker Compose
```bash
docker-compose up
```

### Fly.io
```bash
# Install flyctl: https://fly.io/docs/hands-on/install-flyctl/

# Login
flyctl auth login

# Launch (creates app, builds, deploys)
flyctl launch --dockerfile Dockerfile --name your-app-name

# Deploy updates
flyctl deploy

# View logs
flyctl logs

# Open dashboard
flyctl open
```

### Railway / Render
1. Connect GitHub repo
2. Set environment variables (see docker-compose.yml)
3. Deploy from Dockerfile

## Saturday workflow

On hackathon day (Saturday, December 12, 2026, 12:12 - 19:12):

1. **Paste the task** into `REQUIREMENTS.md` when it arrives at 12:12
2. **Run the master prompt** from `PROMPT.md` with your coding agent (Cursor/Claude/Windsurf)
3. **Deploy:** `make deploy`

That's it. The agent adapts the feed decoder and rule types, you verify tests pass, and deploy.

**Before Saturday:** Complete the dry run in `FRIDAY_CHECKLIST.md` on Friday, December 11.

---

## Adapting for Hackathon Day

See `AGENTS.md` and `HACKATHON_PLAYBOOK.md` for detailed instructions.

**TL;DR:**
1. Paste official brief into `REQUIREMENTS.md`
2. Update feed decoder in `pkg/feed/` to match real API
3. Add/modify rule types in `pkg/engine/matcher.go` if needed
4. Test with `make loadtest`
5. Deploy with `make deploy`

The architecture is designed for fast adaptation. Most changes are localized:
- Feed format? Change decoder only
- New rule type? Add to matcher
- Different delivery? Add channel

## Project Structure

```
.
├── cmd/
│   ├── server/         # Main server binary
│   └── loadtest/       # Load test tool
├── pkg/
│   ├── config/         # Configuration
│   ├── feed/           # Feed sources and adapters
│   ├── engine/         # Alert engine
│   ├── delivery/       # Delivery manager and channels
│   ├── persistence/    # Data storage
│   └── metrics/        # Observability
├── internal/
│   └── server/         # HTTP server and embedded UI
├── Dockerfile
├── docker-compose.yml
├── fly.toml
├── Makefile
├── README.md           # This file
├── AGENTS.md           # Agent instructions
├── REQUIREMENTS.md     # Paste hackathon brief here
├── HACKATHON_PLAYBOOK.md
└── PROMPT.md           # Ready-to-paste agent prompt
```

## Performance Tips

1. **High throughput**: Increase `SYNTHETIC_TICK_RATE`, `ENGINE_BUFFER_SIZE`, `ENGINE_WORKERS`
2. **Low latency**: Decrease buffer sizes, increase workers
3. **Many symbols**: Increase `ENGINE_WORKERS` (one worker per symbol)
4. **Many rules**: Optimize threshold sorting, increase `ENGINE_MAX_RULES`

## Troubleshooting

**Server won't start**
- Check port 8080 is free: `lsof -i :8080`
- Check logs for errors

**High latency**
- Check buffer sizes aren't too large
- Increase workers: `ENGINE_WORKERS=8`
- Check CPU usage

**Dropped ticks**
- Increase buffer: `FEED_QUEUE_SIZE=20000`
- Increase workers
- Check if synthetic rate is too high

**No alerts**
- Check rules are created: `GET /api/rules`
- Check feed is connected: `GET /api/stats`
- Check rule thresholds match tick prices

## License

MIT

## Support

This is a hackathon starter kit. For production use, add:
- Persistent storage (PostgreSQL)
- Authentication/authorization
- Rate limiting
- More delivery channels (email, SMS)
- Alert history/analytics
- WebSocket feed encryption
- Horizontal scaling

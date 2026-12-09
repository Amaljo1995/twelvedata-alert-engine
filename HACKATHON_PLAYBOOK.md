# Hackathon Playbook

7-hour hackathon schedule with buffer time for unexpected issues.

## Timeline: 12:12 → 19:12

| Time | Phase | Duration | Tasks |
|------|-------|----------|-------|
| 12:12 - 12:30 | **Brief & Setup** | 18 min | Read brief, paste into REQUIREMENTS.md, setup workspace |
| 12:30 - 13:00 | **Feed Adaptation** | 30 min | Connect to real feed, update decoder |
| 13:00 - 13:30 | **Rule Implementation** | 30 min | Add/modify alert rules per requirements |
| 13:30 - 14:00 | **Initial Testing** | 30 min | Unit tests, manual API tests |
| 14:00 - 14:30 | **Integration Test** | 30 min | End-to-end with real feed |
| 14:30 - 15:00 | **Load Testing** | 30 min | Run load tests, measure performance |
| 15:00 - 15:30 | **First Deploy** | 30 min | Deploy to Fly.io, verify live |
| 15:30 - 17:00 | **Buffer / Polish** | 90 min | Fix issues, improve performance, add features |
| 17:00 - 17:30 | **Final Testing** | 30 min | Full test suite, load test, manual QA |
| 17:30 - 18:00 | **Performance Tuning** | 30 min | Optimize latency, throughput |
| 18:00 - 18:30 | **Documentation** | 30 min | Update README, add screenshots |
| 18:30 - 19:00 | **Final Deploy** | 30 min | Production deploy, smoke test |
| 19:00 - 19:12 | **Pre-Demo Check** | 12 min | Verify everything works |
| **19:12** | **CODE FREEZE** | | No more changes! |
| 19:45 | **Live Demo** | | Show it off |

## Detailed Hour-by-Hour

### 12:12 - 12:30: Brief & Setup (18 min)

**Tasks:**
- [ ] Read official brief carefully (5 min)
- [ ] Paste brief into `REQUIREMENTS.md` (1 min)
- [ ] Note feed URL, API key, symbols (1 min)
- [ ] Note required signals/alert types (3 min)
- [ ] Clone repo if not already done (2 min)
- [ ] Run `make build` to verify setup (2 min)
- [ ] Run `make run` to test baseline (2 min)
- [ ] Open `http://localhost:8080` to verify UI (1 min)

**Outcome:** Understand requirements, working baseline

---

### 12:30 - 13:00: Feed Adaptation (30 min)

**Tasks:**
- [ ] Connect to real feed with curl/websocat (5 min)
  ```bash
  websocat wss://feed-url -H "Authorization: Bearer $API_KEY"
  ```
- [ ] Capture 10+ sample messages (5 min)
- [ ] Document format in `REQUIREMENTS.md` (2 min)
- [ ] Update `TwelveDataWSMessage` struct in `pkg/feed/twelvedata_ws.go` (5 min)
- [ ] Update `processMessage` to parse fields (5 min)
- [ ] Test connection: `FEED_TYPE=twelvedata-ws FEED_URL=... make run` (5 min)
- [ ] Verify ticks in stats: `curl http://localhost:8080/api/stats` (3 min)

**Red flags:**
- Feed not connecting → check URL, API key, firewall
- Zero ticks → check decoder, symbol names
- Parse errors → check json tags match exactly

**Outcome:** Live ticks flowing into engine

---

### 13:00 - 13:30: Rule Implementation (30 min)

**Tasks:**
- [ ] List required alert types from brief (2 min)
- [ ] Check which are already implemented (5 min)
  - price_above, price_below, price_cross → ✓
  - percent_change, volume_spike → ✓
  - ma_above, ma_below, ma_cross → ✓
- [ ] For each NEW type needed: (20 min total)
  - Add to `RuleType` enum
  - Add case in `CompositeMatcher.Match()`
  - Implement `match*` function
  - Add unit test
- [ ] Run tests: `make test` (3 min)

**Example:** If brief needs "price volatility alert"
```go
// 1. Add type
RuleTypeVolatility RuleType = "volatility"

// 2. Add case
case RuleTypeVolatility:
    return m.matchVolatility(rule, tick, state)

// 3. Implement
func (m *CompositeMatcher) matchVolatility(rule *Rule, tick feed.Tick, state *RuleState) (bool, error) {
    // Track price variance, trigger when stddev > threshold
}
```

**Outcome:** All required alert types implemented

---

### 13:30 - 14:00: Initial Testing (30 min)

**Tasks:**
- [ ] Run unit tests: `make test` (5 min)
- [ ] Fix any failures (10 min)
- [ ] Manual API tests (15 min):
  ```bash
  # Create rule
  curl -X POST http://localhost:8080/api/rules -d '{
    "user_id": "test",
    "symbol": "AAPL",
    "type": "price_above",
    "params": {"threshold": 150.0}
  }'
  
  # List rules
  curl http://localhost:8080/api/rules
  
  # Watch for alerts (SSE stream)
  curl -N http://localhost:8080/api/alerts/stream
  
  # Check stats
  curl http://localhost:8080/api/stats
  ```

**Red flags:**
- Rules not saving → check persistence
- No alerts → check thresholds match tick prices
- Duplicate alerts → check crossing logic

**Outcome:** Basic functionality verified

---

### 14:00 - 14:30: Integration Test (30 min)

**Tasks:**
- [ ] Start server with real feed (2 min)
- [ ] Create 5 rules via API covering different types (5 min)
- [ ] Monitor alert stream for 10 minutes (10 min)
- [ ] Verify alerts fire correctly (5 min)
- [ ] Verify no duplicates (3 min)
- [ ] Check stats for health (5 min)

**Checklist:**
- [ ] Feed connected
- [ ] Ticks > 1000
- [ ] Alerts triggered
- [ ] Zero duplicates
- [ ] Latency < 100ms

**Outcome:** System working end-to-end

---

### 14:30 - 15:00: Load Testing (30 min)

**Tasks:**
- [ ] Run load test: `make loadtest` (10 min)
- [ ] Review results (5 min):
  ```
  ✓ PASS: Zero duplicate alerts delivered
  ✓ PASS: P99 latency under 100ms
  ✓ PASS: Throughput adequate
  ✓ PASS: Low drop rate
  ```
- [ ] If fails, tune config (10 min):
  ```bash
  ENGINE_WORKERS=8
  ENGINE_BUFFER_SIZE=20000
  DELIVERY_WORKERS=20
  ```
- [ ] Re-test until passing (5 min)

**Outcome:** Performance validated

---

### 15:00 - 15:30: First Deploy (30 min)

**Tasks:**
- [ ] Install flyctl if needed (2 min)
- [ ] `flyctl auth login` (1 min)
- [ ] `flyctl launch --name alert-engine-hackathon` (5 min)
- [ ] Set secrets: (3 min)
  ```bash
  flyctl secrets set FEED_API_KEY=...
  flyctl secrets set FEED_URL=wss://...
  ```
- [ ] Deploy: `flyctl deploy` (10 min)
- [ ] Verify: `flyctl open` (2 min)
- [ ] Check logs: `flyctl logs` (5 min)
- [ ] Smoke test: create rule, verify alert (2 min)

**Red flags:**
- Build fails → check Dockerfile, dependencies
- Deploy fails → check fly.toml config
- Not connecting → check secrets, network

**Outcome:** Live production system

---

### 15:30 - 17:00: Buffer / Polish (90 min)

**Use this time for:**
- [ ] Fix any issues from testing/deploy
- [ ] Add extra rule types if easy
- [ ] Improve UI (better styling, charts)
- [ ] Add more delivery channels (email, Telegram)
- [ ] Performance optimizations
- [ ] Better error handling
- [ ] More comprehensive tests

**Or just:** Take a break, eat, review code

---

### 17:00 - 17:30: Final Testing (30 min)

**Tasks:**
- [ ] Full test suite: `make test test-race` (10 min)
- [ ] Load test: `make loadtest` (10 min)
- [ ] Manual end-to-end test (10 min)

**Final checklist:**
- [ ] All tests pass
- [ ] Load test shows zero duplicates
- [ ] P99 latency < 100ms
- [ ] Feed connected
- [ ] Dashboard accessible
- [ ] Metrics endpoint working

---

### 17:30 - 18:00: Performance Tuning (30 min)

**If latency high:**
- Reduce buffer sizes (less queuing)
- Increase workers
- Profile with `pprof`

**If throughput low:**
- Increase buffer sizes
- Increase workers
- Check for blocking operations

**If drops high:**
- Increase buffer sizes
- Optimize hot path
- Add more workers

---

### 18:00 - 18:30: Documentation (30 min)

**Tasks:**
- [ ] Update README with actual feed details (5 min)
- [ ] Add screenshots of dashboard (5 min)
- [ ] Document rule types used (5 min)
- [ ] Add deployment URL (2 min)
- [ ] Add load test results (5 min)
- [ ] Write 1-page architecture summary (8 min)

---

### 18:30 - 19:00: Final Deploy (30 min)

**Tasks:**
- [ ] Commit all changes (2 min)
- [ ] `flyctl deploy` (10 min)
- [ ] Verify deployment (5 min)
- [ ] Run smoke tests (5 min)
- [ ] Screenshot dashboard with live data (3 min)
- [ ] Prepare demo script (5 min)

---

### 19:00 - 19:12: Pre-Demo Check (12 min)

**Tasks:**
- [ ] Open dashboard, verify live (2 min)
- [ ] Check metrics: ticks flowing, alerts firing (2 min)
- [ ] Create a demo rule (2 min)
- [ ] Verify alert fires (3 min)
- [ ] Practice 3-minute demo (3 min)

---

## 19:12 CODE FREEZE 🔒

**STOP MAKING CHANGES!**

From now until demo:
- No deploys
- No code changes
- Just monitor, document results

---

## 19:45 Live Demo

### 3-Minute Demo Script

**0:00 - 0:30: Overview**
> "This is a real-time alert engine processing live market data from Twelve Data. It evaluates rules per tick and delivers alerts with exactly-once semantics."

**0:30 - 1:00: Architecture**
> "The architecture has three stages: feed ingestion with reconnect and backpressure, a symbol-sharded engine for lock-free evaluation, and exactly-once delivery via idempotency keys."

[Show architecture diagram or code]

**1:00 - 1:30: Create Alert**
> "Let me create an alert for when AAPL crosses above $175."

[Open dashboard, create rule, show in UI]

**1:30 - 2:00: Show Alert Firing**
> "Here's the alert firing when the condition is met. Notice it fires once, not repeatedly."

[Wait for alert or trigger manually]

**2:00 - 2:30: Performance**
> "Under load testing at 10,000 ticks per second with 100 rules, we see P99 latency of 45ms and zero duplicate alerts."

[Show metrics dashboard: `/metrics` or stats page]

**2:30 - 3:00: Exactly-Once**
> "The exactly-once guarantee comes from idempotency keys and a dedup store. Even if we retry delivery, the same alert is never delivered twice."

[Show delivery stats, dedup counter]

**Done!**

---

## Troubleshooting Guide

### Emergency Fixes

**"Demo is in 10 minutes and nothing works!"**

1. Revert to last working commit: `git reset --hard HEAD~1`
2. Redeploy: `flyctl deploy`
3. Use synthetic feed if real feed broken: `FEED_TYPE=synthetic`
4. Prep recorded video as backup

**"Feed disconnected during demo"**

- Have synthetic feed ready: `FEED_TYPE=synthetic`
- Or use pre-recorded demo video

**"No alerts firing"**

- Pre-create rules with guaranteed triggers
- Use synthetic feed with known prices
- Show metrics instead (throughput, latency)

---

## Post-Hackathon

After submitting:
- [ ] Push code to GitHub (make public)
- [ ] Add demo video to README
- [ ] Share deployment URL
- [ ] Write blog post about architecture
- [ ] Tweet about it!

---

## Judging Criteria Checklist

**Latency:**
- [ ] P99 < 100ms (shown in metrics)
- [ ] Tick-to-alert measured
- [ ] Latency histogram available

**Exactly-Once:**
- [ ] Idempotency keys implemented
- [ ] Dedup store working
- [ ] Load test shows zero duplicates
- [ ] Can explain mechanism

**Correctness:**
- [ ] Rules fire when expected
- [ ] No false positives
- [ ] Crossing logic correct
- [ ] Re-arm works

**Load Behavior:**
- [ ] 10k+ tps throughput
- [ ] <1% drop rate
- [ ] No duplicate alerts under load
- [ ] Graceful degradation

**Presentation:**
- [ ] Working demo
- [ ] Clear metrics
- [ ] Can explain architecture
- [ ] Handles questions

---

## Good Luck! 🚀

Remember:
- **Ship early, iterate**
- **Working > perfect**
- **Measure, don't guess**
- **Demo what works**
- **Have fun!**

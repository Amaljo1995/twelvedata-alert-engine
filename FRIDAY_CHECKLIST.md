# Friday Dry-Run Checklist

**Date:** Friday, December 11, 2026  
**Purpose:** Full rehearsal before Saturday's hackathon  
**Expected Duration:** 2-3 hours

---

## Overview

This is your complete dry run. Walk through every step you'll do on Saturday, measure timings, and fix any issues **today**.

---

## Setup & Prerequisites

### 1. Environment Check (5 min)

**Tasks:**
- [ ] Clone or pull latest from repo
- [ ] Check Go version: `go version` (need 1.21+)
- [ ] Check git status: `git status`
- [ ] Review any uncommitted changes

**Expected Results:**
```bash
$ go version
go version go1.21.x linux/amd64

$ git status
On branch main
Your branch is up to date with 'origin/main'.
```

**Time Taken:** _____ min

---

### 2. Local Testing (10 min)

#### 2a. Run Tests

**Tasks:**
- [ ] Run test suite: `make test`
- [ ] All tests pass with no errors

**Expected Results:**
```
=== RUN   TestEnginePriceAbove
--- PASS: TestEnginePriceAbove (1.00s)
=== RUN   TestEnginePriceCrossing
--- PASS: TestEnginePriceCrossing (1.01s)
...
PASS
ok      github.com/amal-jose/hackathon-alert-engine/pkg/engine  5.432s
```

**Time Taken:** _____ min

#### 2b. Run Server Locally

**Tasks:**
- [ ] Start server: `make run`
- [ ] Open browser: `http://localhost:8080`
- [ ] Dashboard loads successfully
- [ ] Stats show ticks flowing (ticks_received increasing)
- [ ] Create a test rule via UI
- [ ] Verify alert fires in "Live Alerts" section
- [ ] Stop server: Ctrl+C

**Expected Results:**
- Dashboard loads in <2 seconds
- Feed status shows green (connected)
- Tick rate ~1000/s (synthetic default)
- Alert fires within 10 seconds
- Graceful shutdown on Ctrl+C

**Time Taken:** _____ min

---

### 3. Load Test (15 min)

**Tasks:**
- [ ] Run load test: `make loadtest`
- [ ] Record results in table below
- [ ] Verify all checks pass

**Expected Results:**

| Metric | Expected | Actual |
|--------|----------|--------|
| Duration | 30s | _____ s |
| Ticks Processed | >200,000 | _____ |
| Throughput | >8,000 tps | _____ tps |
| Alerts Triggered | >100 | _____ |
| **P99 Latency** | <100ms | _____ ms |
| **Duplicates** | **0** | **_____** |
| **Missed Alerts** | **0** | **_____** |
| Ticks Dropped | <1% | _____ % |

**Pass/Fail Criteria:**
```
✓ PASS: Zero duplicate alerts delivered
✓ PASS: P99 latency under 100ms
✓ PASS: Throughput adequate
✓ PASS: Low drop rate
```

**If any test fails:** Debug now, not Saturday!

**Time Taken:** _____ min

---

### 4. Production Deploy (20 min)

#### 4a. Install Fly.io CLI

**Tasks:**
- [ ] Check if flyctl installed: `flyctl version`
- [ ] If not: `curl -L https://fly.io/install.sh | sh`
- [ ] Login: `flyctl auth login`
- [ ] Verify: `flyctl auth whoami`

**Alternative: Railway**
- [ ] Install Railway CLI: `npm i -g @railway/cli`
- [ ] Login: `railway login`

**Time Taken:** _____ min

#### 4b. Configure Environment

**Tasks:**
- [ ] Copy env template: `cp .env.example .env`
- [ ] Edit `.env` and fill in:
  - [ ] `FLY_APP_NAME=alert-engine-dryrun-YOURNAME`
  - [ ] `FLY_REGION=sjc` (or closest region)
  - [ ] `FEED_TYPE=synthetic` (for testing)
  - [ ] Other settings as needed
- [ ] Verify `.env` is in `.gitignore` (never commit secrets!)

**Time Taken:** _____ min

#### 4c. Deploy to Fly.io

**Tasks:**
- [ ] Run deploy: `make deploy`
- [ ] Wait for deployment to complete
- [ ] Note the app URL: `https://______.fly.dev`

**Expected Results:**
```bash
$ make deploy
Checking flyctl installation...
✓ flyctl found
Checking authentication...
✓ Authenticated as: your-email@example.com
Creating app if needed...
✓ App alert-engine-dryrun exists
Setting secrets...
✓ Secrets imported
Deploying...
✓ Deployment successful
URL: https://alert-engine-dryrun.fly.dev
Testing health endpoint...
✓ /healthz returned 200
```

**Time Taken:** _____ min

---

### 5. Production Verification (10 min)

**Tasks:**
- [ ] Open app URL: `https://YOUR-APP.fly.dev`
- [ ] Verify dashboard loads
- [ ] Check `/healthz`: `curl https://YOUR-APP.fly.dev/healthz`
- [ ] Check `/metrics`: `curl https://YOUR-APP.fly.dev/metrics`
- [ ] Check `/api/stats`: `curl https://YOUR-APP.fly.dev/api/stats`
- [ ] Create alert via UI
- [ ] Wait and verify alert fires
- [ ] Check Fly.io logs: `flyctl logs`

**Expected Results:**

| Endpoint | Expected | Status |
|----------|----------|--------|
| `/` | Dashboard loads | [ ] |
| `/healthz` | `{"status":"healthy"}` | [ ] |
| `/metrics` | Prometheus metrics | [ ] |
| `/api/stats` | JSON stats | [ ] |
| Alert creation | Rule created | [ ] |
| Alert firing | Alert appears in UI | [ ] |

**Time Taken:** _____ min

---

### 6. Agent Adaptation Test (30 min)

**Purpose:** Verify coding agent can adapt the system

#### 6a. Prepare Sample Task

**Tasks:**
- [ ] Copy sample task: `cp examples/sample-task.md REQUIREMENTS.md`
- [ ] Read through the task
- [ ] Note required changes:
  - New feed format with `volume_24h`, `change_24h`
  - New rule types: momentum, volume_surge, multi-coin

**Time Taken:** _____ min

#### 6b. Run Agent Prompt

**Tasks:**
- [ ] Open coding agent (Cursor/Claude/Windsurf)
- [ ] Copy-paste master prompt from `PROMPT.md`
- [ ] Let agent read `REQUIREMENTS.md`
- [ ] Agent should:
  - [ ] Identify feed format changes
  - [ ] Update feed decoder
  - [ ] Add new rule types
  - [ ] Update tests
- [ ] Review agent's changes (don't just accept blindly!)

**Expected Changes:**
- `pkg/feed/twelvedata_ws.go` or new decoder
- `pkg/engine/types.go` (new rule types)
- `pkg/engine/matcher.go` (new matchers)
- `pkg/engine/engine_test.go` (new tests)

**Time Taken:** _____ min

#### 6c. Verify Changes

**Tasks:**
- [ ] Run tests: `make test`
- [ ] All tests pass
- [ ] Run server: `make run`
- [ ] Create momentum alert (e.g., BTC change >5%)
- [ ] Verify it works with synthetic feed
- [ ] Run load test: `make loadtest-quick`

**Expected Results:**
- Tests pass
- New rules visible in UI
- Alerts fire correctly
- Load test passes

**Time Taken:** _____ min

---

### 7. Full E2E Deploy Test (15 min)

**Tasks:**
- [ ] Stop local server
- [ ] Deploy changes: `make deploy`
- [ ] Wait for deployment
- [ ] Open production URL
- [ ] Create momentum alert via production UI
- [ ] Verify alert fires
- [ ] Check metrics

**Expected Results:**
- Deployment succeeds
- New rule types available
- Alerts fire correctly
- Zero errors in logs

**Time Taken:** _____ min

---

## Timing Summary

**Total time for Saturday workflow:**

| Step | Estimated | Actual (Dry Run) |
|------|-----------|------------------|
| Environment check | 5 min | _____ min |
| Local testing | 10 min | _____ min |
| Load test | 15 min | _____ min |
| Deploy setup | 20 min | _____ min |
| Production verify | 10 min | _____ min |
| Agent adaptation | 30 min | _____ min |
| Final deploy | 15 min | _____ min |
| **TOTAL** | **~2 hours** | **_____ min** |

**Buffer on Saturday:** 7 hours - 2 hours = **5 hours** for unexpected issues

---

## Saturday Morning Prep Checklist

**Complete these on Friday night or Saturday morning before 12:12:**

### Hardware & Power
- [ ] Laptop fully charged (100%)
- [ ] Charger packed and working
- [ ] Battery health check: `pmset -g batt` (macOS) or equivalent
- [ ] External battery/power bank charged (backup)

### Internet & Connectivity
- [ ] Primary internet tested and stable
- [ ] Speed test: >10 Mbps up/down
- [ ] Mobile hotspot configured as backup
- [ ] Hotspot data plan has sufficient quota
- [ ] Test hotspot connectivity
- [ ] VPN disabled (can cause connection issues)

### Credentials & Access
- [ ] Fly.io logged in: `flyctl auth whoami`
- [ ] Or Railway logged in: `railway whoami`
- [ ] GitHub credentials working: `git push` test
- [ ] API keys ready (keep in password manager)
- [ ] Coding agent (Cursor/Claude) account active
- [ ] Coding agent tokens/credits sufficient

### Environment Warm-Up
- [ ] Pull latest repo: `git pull`
- [ ] Run `make build` to cache dependencies
- [ ] Run `make test` to verify working state
- [ ] Keep VM/environment running (don't cold start)
- [ ] Docker daemon running if using Docker
- [ ] Terminal/IDE open with tabs ready

### Documentation Ready
- [ ] `REQUIREMENTS.md` open and empty (ready to paste)
- [ ] `PROMPT.md` open (ready to copy)
- [ ] `HACKATHON_PLAYBOOK.md` open in browser
- [ ] `AGENTS.md` open for reference
- [ ] This checklist printed or on second screen

### Final Checks
- [ ] No OS updates scheduled for Saturday
- [ ] Notifications silenced (Do Not Disturb)
- [ ] Close unnecessary apps (save RAM)
- [ ] Multiple browser tabs open:
  - [ ] Hackathon page
  - [ ] Dashboard (after deploy)
  - [ ] Fly.io dashboard
  - [ ] API docs (if provided)
- [ ] Snacks and water ready
- [ ] Comfortable workspace

---

## Issues Found & Fixed

**Use this section to track any problems during dry run:**

### Issue 1
- **Problem:** _______________________________________________
- **Solution:** _______________________________________________
- **Time Lost:** _____ min

### Issue 2
- **Problem:** _______________________________________________
- **Solution:** _______________________________________________
- **Time Lost:** _____ min

### Issue 3
- **Problem:** _______________________________________________
- **Solution:** _______________________________________________
- **Time Lost:** _____ min

---

## Lessons Learned

**What went well:**
- _____________________________________________________
- _____________________________________________________
- _____________________________________________________

**What to improve:**
- _____________________________________________________
- _____________________________________________________
- _____________________________________________________

**Things that took longer than expected:**
- _____________________________________________________
- _____________________________________________________

**Things that were faster than expected:**
- _____________________________________________________
- _____________________________________________________

---

## Saturday Game Plan Adjustments

Based on dry run, adjust Saturday's plan:

**Changes to timeline:**
- _____________________________________________________
- _____________________________________________________

**Things to do differently:**
- _____________________________________________________
- _____________________________________________________

**Backup plans if something fails:**
- _____________________________________________________
- _____________________________________________________

---

## Final Confidence Check

Rate your confidence for Saturday (1-10):

- [ ] Feed adaptation: _____ / 10
- [ ] Rule implementation: _____ / 10
- [ ] Testing: _____ / 10
- [ ] Deployment: _____ / 10
- [ ] Agent workflow: _____ / 10

**If any score <7, spend more time on that area Friday evening!**

---

## Emergency Contacts & Resources

- Fly.io Status: https://status.fly.io
- Fly.io Docs: https://fly.io/docs
- Go Docs: https://go.dev/doc
- This repo issues: (add link)
- Coding agent support: (add link)

---

## Post-Dry-Run Checklist

- [ ] All tests passed
- [ ] Deploy successful
- [ ] Agent adaptation worked
- [ ] No critical issues outstanding
- [ ] Timing documented
- [ ] Saturday prep list complete
- [ ] Confident and ready to go!

---

**You're ready for Saturday! Get some rest. 🚀**

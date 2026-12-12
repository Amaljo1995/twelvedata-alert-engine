# Alert Engine (Twelve Data hackathon — backend track)

Go alert engine for the Twelve Data hackathon: nested `all`/`any`/comparison rules, daily backtests, EVAL ticks, WebSocket stream, SQLite durability, stream indicators, and a trader UI.

## How to run

```bash
# Put secrets in a gitignored .env (never commit):
# TWELVEDATA_API_KEY=...
# EVAL_TOKEN=...          # official morning token; use any value locally

go build -o bin/alert-engine ./cmd/server
./bin/alert-engine serve
```

The process loads `.env` automatically. Defaults:

- `PORT=8080`
- `DATABASE_PATH=data/engine.db`
- `CANDLES_PATH=evals/public_candles.json` (offline daily/fundamentals)

Public evals:

```bash
python3 evals/run_evals.py --url http://localhost:8080 --cases evals/public_cases.json \
  --only validation,crud,daily,fundamentals
python3 evals/run_evals.py --url http://localhost:8080 --cases evals/public_cases.json \
  --only stream --stream-wait 90
```

Load test (per-symbol index / bounded memory):

```bash
make loadtest
```

Deploy (Fly.io, always-on + volume for SQLite):

```bash
fly volumes create engine_data --region ams --size 1
fly secrets set TWELVEDATA_API_KEY=... EVAL_TOKEN=...
fly deploy
```

UI: `/` · OpenAPI: `/openapi.yaml` · Health: `/healthz`

## Levels completed

| Level | Status | Evidence |
| --- | --- | --- |
| 1 Daily data + backtest | **Done** | Public D01–D13 pass |
| 2 Stream (WebSocket) | **Done** | Public S01–S05 + field/order/isolation pass on live forex/crypto |
| 3 Restart / durability | **Done** | SQLite for rules, alerts, fire state, EVAL ticks; unit test + WS reconnect with exponential backoff (≤10s) |
| 4 Stream indicators | **Done (local)** | Candles from ticks (1min/5min/1h); incremental sma/ema/rsi/macd/bbands/roc; warm-up from `/time_series` when keyed; fixture math within 0.5% |
| 5 Scale | **Partial** | Per-symbol `rule_symbols` index; loadtest creates 2k rules + 2k EVAL ticks; heap stayed low |
| 6 Fundamentals | **Done** | Public F01–F03 pass |
| 7 Credits under load | **Groundwork** | 610/min limiter; waits until next minute on exhaustion/429 |
| 8 News/earnings | **Partial** | Earnings via `field` paths; any `field` endpoint (incl. news) resolves through the same fundamentals client |
| 9 UI | **Done** | Templates for common rules; active list; live alerts |

## How rules are found for a tick

1. Tick arrives (WebSocket **or** `POST /eval/ticks`) into the **same** `engine.Service.ProcessTick`.
2. `rule_symbols` returns only rules that include that symbol.
3. Stream book advances candles once, refreshes indicators, then each rule’s condition AST is evaluated.
4. `crosses_above` / `crosses_below` need a previous value — the first observation is never a crossing.

## How duplicate alerts are prevented

- Per `(rule_id, symbol)` fire state in SQLite: `fired` + previous left/right for crosses.
- Fire only when `condition == true && !fired`, then set `fired=true`.
- Re-arm only when the condition becomes false again.
- After `kill -9`, fire state reloads from SQLite so the same true condition does not alert twice.
- `alert_id` is unique per firing.

## How credits are spent

- Every Twelve Data REST call costs 1 credit (`/time_series`, indicators, fundamentals, …).
- `market.CreditLimiter` enforces 610/minute.
- On exhaustion or HTTP 429 the client **waits until the next UTC minute** (no tight retry loop).
- WebSocket ticks do not consume REST credits.
- `evals/public_candles.json` covers public daily/fundamentals without burning credits.

## API

Machine-readable schema: `/openapi.yaml`.

- `POST /users/{id}/rules` → `201 {"rule_id"}` or `400 {"error":"..."}`
- `GET /users/{id}/rules` → `{"rules":[...]}`
- `DELETE /users/{id}/rules/{rule_id}` → `204`
- `GET /users/{id}/alerts?since=` → `{"alerts":[...]}`
- `GET /users/{id}/rules/{id}/backtest?days=30` → `{"alerts":[...]}`
- `POST /eval/ticks` + `Authorization: Bearer <EVAL_TOKEN>` → `200 {"accepted":N}` after alerts are saved

## Env

| Var | Purpose |
| --- | --- |
| `PORT` | Listen port |
| `DATABASE_PATH` | SQLite path |
| `TWELVEDATA_API_KEY` | REST + WebSocket (from `.env`, never commit) |
| `EVAL_TOKEN` | Bearer for `/eval/ticks` |
| `FEED_URL` | WebSocket URL |
| `CANDLES_PATH` | Local candles JSON |
| `CREDIT_BUDGET` | Per-minute REST budget (default 610) |

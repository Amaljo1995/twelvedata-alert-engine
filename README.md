# Alert Engine (Twelve Data hackathon — backend track)

Go alert engine for the Twelve Data hackathon: nested `all`/`any`/comparison rules, daily backtests, EVAL ticks, WebSocket stream, SQLite durability, and a small trader UI.

## How to run

```bash
# local (uses evals/public_candles.json for daily/fundamentals without an API key)
go build -o bin/alert-engine ./cmd/server
DATABASE_PATH=./data/engine.db \
CANDLES_PATH=evals/public_candles.json \
EVAL_TOKEN=dev-token \
PORT=8080 \
./bin/alert-engine serve
```

Optional live stream:

```bash
export TWELVEDATA_API_KEY=...   # never commit
export EVAL_TOKEN=...          # for POST /eval/ticks
./bin/alert-engine serve
```

Public evals:

```bash
python3 evals/run_evals.py --url http://localhost:8080 --cases evals/public_cases.json --only validation,crud,daily,fundamentals
```

Deploy (Fly.io, always-on + volume for SQLite):

```bash
fly volumes create engine_data --region ams --size 1
fly secrets set TWELVEDATA_API_KEY=... EVAL_TOKEN=...
fly deploy
```

UI: `https://<app>.fly.dev/`  
OpenAPI: `/openapi.yaml`  
Health: `/healthz`

## Levels completed

| Level | Status | Evidence |
| --- | --- | --- |
| 1 Daily data + backtest | **Done** | Public D01–D13 all pass |
| 2 Stream (WebSocket) | Ready (needs API key) | Price rules + edge semantics implemented; feed worker disabled until `TWELVEDATA_API_KEY` |
| 3 Restart / durability | **Done** | SQLite for rules, alerts, fire state, EVAL last ticks |
| 4 Stream indicators | Not yet | Price-only on stream today |
| 5 Scale | Partial | Per-symbol rule index via `rule_symbols` |
| 6 Fundamentals | **Done** | Public F01–F03 all pass |
| 9 UI | **Done** | Embedded trader UI for create / list / alerts |

## How rules are found for a tick

1. Tick arrives (WebSocket **or** `POST /eval/ticks`) into the **same** `engine.Service.ProcessTick`.
2. `rule_symbols` index returns only rules that include that symbol.
3. Each rule's condition AST is evaluated against a snapshot (`price`, optional indicators/fields).
4. Edge operators (`crosses_above` / `crosses_below`) require a previous value; the first observation is never a crossing.

## How duplicate alerts are prevented

- Per `(rule_id, symbol)` fire state in SQLite: `fired` boolean + previous left/right values for crosses.
- Fire only when `condition == true && !fired`, then set `fired=true`.
- Re-arm only when the condition becomes false again (`fired=false`).
- After `kill -9`, fire state is reloaded from SQLite so the same crossing does not alert twice.
- `alert_id` is unique per firing (`rule_id-symbol-triggered_at_nanos`).

## How credits are spent

- Every Twelve Data REST call costs 1 credit (`/time_series`, `/rsi`, `/sma`, fundamentals, …).
- `market.CreditLimiter` enforces a 610/minute budget.
- On exhaustion (or HTTP 429) the client **waits until the next UTC minute** instead of retrying immediately.
- WebSocket ticks do not consume REST credits.
- Local `evals/public_candles.json` is used for public daily/fundamentals when present so demos don't burn credits.

## API (exact shapes)

See `/openapi.yaml`. Highlights:

- `POST /users/{id}/rules` → `201 {"rule_id"}` or `400 {"error":"..."}`
- `GET /users/{id}/rules` → `{"rules":[...]}`
- `DELETE /users/{id}/rules/{rule_id}` → `204`
- `GET /users/{id}/alerts?since=` → `{"alerts":[{alert_id,rule_id,symbol,triggered_at,detected_at,values}]}`
- `GET /users/{id}/rules/{id}/backtest?days=30` → `{"alerts":[{symbol,triggered_at,values}]}`
- `POST /eval/ticks` with `Authorization: Bearer <EVAL_TOKEN>` → `200 {"accepted":N}` after alerts are saved; out-of-order → `400` all-or-nothing; missing token → `401`

## Env

| Var | Purpose |
| --- | --- |
| `PORT` | Listen port (default 8080) |
| `DATABASE_PATH` | SQLite path (default `data/engine.db`) |
| `TWELVEDATA_API_KEY` | REST + WebSocket |
| `EVAL_TOKEN` | Bearer token for `/eval/ticks` |
| `FEED_URL` | WebSocket URL |
| `CANDLES_PATH` | Local candles JSON for offline daily evals |
| `CREDIT_BUDGET` | Per-minute REST budget (default 610) |

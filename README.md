# Alert Engine (Twelve Data hackathon — backend track)

Go alert engine for the Twelve Data hackathon: nested `all`/`any`/comparison rules, daily backtests, EVAL ticks, WebSocket stream, SQLite durability, stream indicators, and a trader UI.

## How to run

```bash
# Put secrets in a gitignored .env (never commit):
# TWELVEDATA_API_KEY=...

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

Credits under load (mock upstream, no API key needed): `make creditstest`

Deploy (Fly.io, always-on + volume for SQLite):

```bash
fly volumes create engine_data --region ams --size 1
fly secrets set TWELVEDATA_API_KEY=...
fly deploy
```

UI: `/` · **OpenAPI (stable):** [`/openapi.yaml`](./app/openapi/spec/openapi.yaml) · Health: `/healthz` · Metrics: `/metrics`

Live demo: https://td-alerts-amaljose.fly.dev/ (OpenAPI: https://td-alerts-amaljose.fly.dev/openapi.yaml)

## Levels completed

| Level | Status | Evidence |
| --- | --- | --- |
| 1 Daily data + backtest | **Done** | Public D01–D13 pass |
| 2 Stream (WebSocket) | **Done** | Public S01–S05 + field/order/isolation pass on live forex/crypto |
| 3 Restart / durability | **Done** | Live Fly `fly machine restart`: health+rules back in **~3.8 s**; rules persisted; no duplicate alerts; stream re-fired after restart |
| 4 Stream indicators | **Done** (1min + 5min live-verified) | Candles from ticks; `/time_series` overwrites closes and freezes them against stream corrections. 5min/1h keep confirming through later delays so premature API closes are revised. Live samples on `GET /metrics` → `stream_reconcile.recent`. See [Live indicator accuracy](#live-indicator-accuracy-level-4) |
| 5 Scale | **Done** | Per-symbol index; EVAL batches commit in **one SQLite WAL transaction** and are serialised per symbol (no duplicate or missed alerts under concurrent POSTs). Live Fly: 500 rules, 10 concurrent `POST /eval/ticks` with 240 ticks total → **0.72 s wall, p50 0.64 s** |
| 6 Fundamentals | **Done** | Public F01–F03 pass |
| 7 Credits under load | **Done** | 610/min UTC-minute limiter + series cache/coalescing; `GET /metrics` → `credits.{used_this_minute,budget,rate_limits_429,wait_events}` |
| 8 News/earnings | **Done** | Earnings via `field`; news alerts via `{"news":{}}` + `/press_releases` worker (once per item) |
| 9 UI | **Done** | Trader desk at `/` with a visual condition builder (see [UI](#ui-level-9)); JSON stays available as an advanced view; alerts poll every 3 s |

## Tick-to-alert latency

Latency is `detected_at − ReceivedAt` (engine wall clock when the alert is saved minus when the tick was received). It does **not** use the EVAL/market tick timestamp. Live samples: `GET /metrics` → `latency.{samples,p50_ms,p99_ms}` and `credits.*`.

| Source | Samples | p50 | p99 |
| --- | ---: | ---: | ---: |
| In-process (`go test ./app/engine -run Latency`) | 200 | **~0.03 ms** | **~0.13 ms** |
| Public stream evals against Fly (`run_evals.py`) | stream alerts | **~2–5 ms** | **~6 ms** |

Level 5 asks for under 1 s; we stay well under that on both synthetic and live paths.

### Live indicator accuracy (level 4)

A candle built from stream ticks can close a few cents away from the candle Twelve Data
serves from REST, and that small difference is enough to move RSI, MACD or ROC by several
percent. The engine therefore treats the API's candles as the source of truth:

1. **Warm-up** (first tick for a symbol, and again after every WebSocket reconnect,
   including a machine stop/start): one fresh `/time_series?timezone=UTC&outputsize=300`
   per symbol × interval. Only bars that are already complete are used. If the API has not
   yet published the last completed bar, it is fetched later, as in step 3.
2. **Candle close:** the bar enters the history with its streamed close and indicators are
   recomputed, so rules evaluate immediately with no REST call on the tick path.
3. **Reconcile:** Twelve Data publishes a 1min bar 10–30 s after it closes (measured live).
   A background task fetches recent bars (last **30** for 1min, last **300** for 5min/1h)
   at 5, 10, 15, 30 and 60 s after the close and stops at the first attempt that contains
   the bar. Those API closes are merged in and **frozen** so a later WebSocket correction
   cannot move them. Indicators are recomputed from the API series.
4. Each attempt costs 1 credit and bypasses the series cache. An attempt is skipped when the
   current minute is already above 80% of the 610 budget, so reconcile never makes a backtest wait.
5. **Diagnostics:** `STREAM_RECONCILE_DEBUG=1` logs per closed bar `stream_close`, `api_close`,
   and indicator snapshots before/after reconcile (never the API key). The same samples are
   on `GET /metrics` → `stream_reconcile.recent` (ring of 64).

Proof:

- `app/market/reconcile_test.go` runs against a mock Twelve Data server. The forming bar is
  excluded at warm-up. After a close the value is provisional (stream close), and once the
  API publishes the bar RSI equals the API-close RSI to 1e-9, where the stream-only value
  was more than 0.5% off. A bar missing at warm-up is filled in, and a spent budget causes
  skips with no API calls and no stall on the tick path.
- `scripts/live_parity.go` feeds real `/price` polls for BTC/USD and EUR/USD through the same
  `StreamBook`. For every 1min and 5min close it compares RSI(14), MACD and ROC(9) with
  `/rsi`, `/macd` and `/roc` for that exact bar: `TWELVEDATA_API_KEY=... go run ./scripts/live_parity.go`.

Measured with the live API (12 Dec 2026):

| Interval | Checks | Within 0.5% | Worst error after reconcile | Error at close (stream only) |
| --- | ---: | ---: | ---: | ---: |
| 1min | 66 | 63 | 0.00002% on reconciled bars | up to ~40% (MACD/ROC on EUR/USD) |
| 5min | live `/metrics` + `/rsi` | match after confirm | RSI equal to Twelve Data `/rsi` (e.g. BTC/USD 13:30 UTC → `64.62968`) | first `/time_series` can be premature |

- **1min:** every reconciled bar matched the API to 0.00002% (11:13–11:25 UTC sample). The three
  misses were one EUR/USD bar that the API had not yet published 40 s after the close (still
  provisional).
- **5min:** an early `/time_series` publish can be premature (~0.03% off) and disagree with
  `/rsi`. Fix: freeze bars only against **stream** corrections; keep confirming 5min/1h through
  later reconcile delays so a revised API close overwrites; fetch 300 bars. Live Fly
  `stream_reconcile.recent` for BTC/USD 13:30 showed a first-pass close revise then a confirm
  pass whose post-RSI matched `/rsi` exactly. Regressions: `reconcile_freeze_test.go`,
  `reconcile_revise_test.go`.

`GET /metrics` → `stream_reconcile.{reconciles,skips,errors,max_stream_vs_api_close_drift_pct,recent}`.

### Rule semantics

- **`output`** picks the line of a multi-line indicator: `macd` → `macd` (default),
  `macd_signal`, `macd_hist`; `bbands` → `upper_band` (default), `middle_band`, `lower_band`.
  An unknown output is a `400`. `macd` accepts `fast_period`, `slow_period` and `signal_period`,
  and `bbands` accepts `sd`. Daily rules forward them to Twelve Data, and stream rules
  compute them from candles. The UI builder has a line picker for both indicators.
- **Mixing `1day` with stream intervals** (`1min`, `5min`, `1h`) in one rule is a `400`
  (`cannot mix 1day indicators with stream intervals`). Daily candles and stream candles run on
  different clocks, so such a rule has no well-defined moment to fire. Create one rule per mode.
- **Closed candles only:** daily backtests drop today's (UTC) still-open candle, so `days=30`
  means the last 30 closed days.
- **`EVAL:` symbols** behave like real symbols fed by `/eval/ticks`. An interval with no ticks
  produces no candle, and nothing is filled in. With no API warm-up, an indicator that lacks
  enough candles makes its comparison false, so no alert fires.
- **Tick order:** ticks for one symbol may share a timestamp (equal counts as in order). Only
  an earlier timestamp is a `400`.
- **Crosses** of an indicator are true only on the tick that closes the candle where the cross
  happened, and false on later ticks.
- **WebSocket timestamps** give the minute the price belongs to, and that picks the candle.
  `triggered_at` and latency use the arrival time. A price stamped with an older minute
  corrects that closed candle's close instead of opening a new candle.

### Hardening

- The Twelve Data API key is redacted from every upstream error, so it never reaches an HTTP
  response or a log line.
- Request bodies are capped at 1 MiB (413). A `400` is only returned for validation errors
  and names the field; server faults return `500`, and market-data failures `502`, each with
  a generic message (details go to the slog log).
- Limits: up to 200 symbols per rule, 64 characters per symbol (no whitespace), condition
  depth 64, 500 entries per `all`/`any`, backtest `days` 1–5000.
- The HTTP server sets read, read-header and idle timeouts plus `MaxHeaderBytes`. There is
  deliberately no write timeout, because a backtest can wait for the next credit window.
- 429 waits honour the request context. `golangci-lint` v2 is clean, including gosec and noctx.
- Per-IP rate limit: 50 req/s with burst 200 (`/healthz` and `/metrics` exempt), well above
  the public eval suite.
- Distroless static image (no shell). The process runs as root so the Fly volume at
  `/data` stays writable for SQLite WAL (a `nonroot` uid sees “readonly database” on
  the root-owned mount).

### UI (level 9)

The trader desk at `/` (`app/ui`: embedded `index.html`, `app.js` and `app.css`, with no CDN
or build step) creates rules without writing JSON:

- **Visual condition builder:** pick symbols, a daily or stream mode, then rows of
  *left operand · operator · right operand*. Operands are price, an indicator (sma, ema, rsi,
  macd, bbands or roc, with interval and period), a fundamental field, a value, or fresh news.
  Rows sit in an `ALL`/`ANY` group, and groups nest (`+ ANY group` / `+ ALL group`). The mode
  limits indicator intervals to `1day` for daily or `1min`/`5min`/`1h` for stream. Operator and
  operand lists come from the live registry on `GET /metrics`.
- **Advanced JSON view:** the request body stays editable as JSON and syncs both ways with
  the builder.
- **Inline errors:** a `400` reason such as `condition: all[0]: left: indicator.name "foo" is unknown ...` is shown next to
  the control that caused it.
- **Rules and alerts:** active rules with a 30-day backtest button and two-step delete. Recent
  alerts are polled **every 3 s**, and a health strip polls `/healthz`.

### Live restart (level 3)

Measured on `td-alerts-amaljose` with `fly machine restart 8655302b735208`:

- Time from restart command until `/healthz` + `/users/.../rules` returned 200: **3842 ms**
- Rules still present; alert_id set unchanged (no duplicates)
- New EUR/USD price rule fired again from the live WebSocket after restart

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
- `market.CreditLimiter` enforces **610 credits per UTC minute** (fixed window, like Twelve Data's counter).
  When a window is full, `Take` blocks until the next UTC minute starts. It sleeps for the time
  left in the window, not a full minute, and there is no tight retry loop. An upstream HTTP 429 or
  "run out of API credits" reply also waits for the next minute.
- `market.SeriesCache` (`app/market/series_cache.go`) sits in front of every `/time_series` and
  indicator fetch:
  - **Coalescing:** concurrent requests for the same series share one in-flight upstream call.
  - **TTL cache:** daily+ series are reused for `SERIES_CACHE_TTL` (default 30m) and always expire
    at the next UTC midnight. Intraday series live at most one bar.
  - **Batching by size:** Twelve Data charges per call, not per row. Daily fetches therefore ask for
    at least 500 rows (larger requests round up to 1000/2500/5000), and every backtest `days` value
    up to about 460 is sliced from that one response.
  - Cache key: endpoint + symbol + interval (+ `time_period` for indicators). Errors are never cached.
- WebSocket ticks do not consume REST credits.
- Stream candle reconcile (level 4) runs in the background and costs 1 credit per attempt,
  usually 2–3 per symbol × interval close. It bypasses the cache on purpose, because a cached
  copy predates the close. Attempts are skipped, not queued, when the current minute is above
  80% of the budget, so the tick path never waits on credits. Example: 5 symbols on 1min
  candles cost about 10–15 credits/min.
- `GET /metrics` shows `credits.used_this_minute`, `credits.budget` (610), `credits.rate_limits_429`
  (upstream 429 or "run out of credits" replies), `credits.wait_events` (times the limiter made a
  caller wait for the next minute) and `stream_reconcile.{reconciles,skips,errors}`.
- `evals/public_candles.json` covers public daily/fundamentals without burning credits (local
  candles bypass the client entirely).

### Measured under load (`cmd/creditstest`)

`cmd/creditstest` sends a burst of simulated users' daily backtests (`/time_series`, plus `rsi(14)`
for half of them, with random `days` of 7–365) through the real `market.Client`. The client talks to
an in-process mock Twelve Data server, so no API key is used and no real credits are spent. The mock
counts upstream hits per UTC minute on its own, which cross-checks the limiter's figures.

```bash
make creditstest                                              # 610/min, 500 users x 500 symbols
CREDIT_BUDGET=50 go run ./cmd/creditstest -users 200 -symbols 60 -requests 10
go run ./cmd/creditstest -budget 50 -window 5s -users 200 -symbols 60 -requests 10   # ~10s demo
```

| Run | Users | Symbols | Requests | Credits spent | Unique fetches | Max credits in any minute | Duration |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| `CREDIT_BUDGET=610` (default) | 500 | 500 | 15,057 | 1,000 | 1,000 | **610** (610 + 390) | 43.0s |
| `CREDIT_BUDGET=610`, heavy | 1,000 | 1,000 | 30,020 | 2,000 | 2,000 | **610** (610 × 3 + 170) | 175.1s |
| `CREDIT_BUDGET=50` | 200 | 60 | 3,052 | 120 | 120 | **50** (50 + 50 + 20) | 99.3s |
| `-budget 50 -window 5s` | 200 | 60 | 3,052 | 120 | 120 | **50 per 5s** | 8.7s |

- The cache and coalescing cut credits by 93–96% versus one call per request. Credits spent equals
  the number of distinct series exactly (500 symbols × {time_series, rsi} = 1,000).
- Even when the burst needs more than 610 unique fetches, no UTC minute goes over budget. The
  overflow waits for the next minute, and the mock-side count matches the limiter in every window.
- Duration depends on where in the minute the burst starts, because the windows are wall-clock
  aligned.
- Unit tests: `app/market/credits_test.go` injects a fake clock to prove wait-until-next-minute (for
  example, 18.01s at :42), the budget holding under 2,000 concurrent takers, and that cancellation
  spends nothing. `app/market/series_cache_test.go` shows 200 concurrent backtests costing 1 credit.

## API

Stable machine-readable schema: **`GET /openapi.yaml`** (also linked above). JSON is consistent (`{"error":"..."}` on failures). Create-rule `400`s name the field path and what to send, e.g. `condition: unknown operator "between"; expected one of: crosses_above, crosses_below, gt, gte, lt, lte`.

- `POST /users/{id}/rules` → `201 {"rule_id"}` or `400 {"error":"..."}`
- `GET /users/{id}/rules` → `{"rules":[...]}`
- `DELETE /users/{id}/rules/{rule_id}` → `204`
- `GET /users/{id}/alerts?since=` → `{"alerts":[...]}` (`since` must be RFC3339 or **400**)
- `GET /users/{id}/rules/{id}/backtest?days=30` → `{"alerts":[...]}`
- `POST /eval/ticks` (public, no auth) → `200 {"accepted":N}`; non-positive `price` → **400** `ticks[i].price`
- `GET /metrics` → receive-time latency percentiles + credit counters + operators/operands/sources
- `GET /healthz` → `{"status":"ok"}`

Create-rule validation returns **400** (never 201) naming the field for: unknown `indicator.name`, non-positive/`out of range` `time_period`, unknown indicator keys, multi-key operands, `all`+`any` on one node, wrong JSON types (e.g. `symbols` as string). A missing `time_period` uses Twelve Data's defaults (sma/ema/roc 9, rsi 14, bbands 20).

## Extensibility (one registry each)

| Add… | Where (one place) | How |
| --- | --- | --- |
| **Operator** (`eq`, …) | `condition.RegisterOperator` in `app/condition/registry.go` | Provide `Name` + `Eval` func; parse/eval pick it up automatically. |
| **Operand** (`volume`, …) | `condition.RegisterOperand` in `app/condition/registry.go` | Provide `Parse` + `Resolve`; JSON key = `Name`. |
| **Data source** (fundamentals endpoint) | `market.RegisterDataSource` in `app/market/sources.go` | First segment of a `field` path; `Client.Fundamentals` already GETs any registered endpoint. |
| **News-like poller** | `app/news` worker pattern | New worker + optional operand; keep credits on `CreditLimiter`. |

No unused “future” interfaces — packages only expose layers they use (`controller` / `service` / `repository` / `worker` as needed).

## Code layout & quality

- Domains under `app/<name>/` with the layers that exist for that domain (`rule` has controller+service+repository; `feed`/`news` are workers; `engine` is the match service).
- `cmd/server/main.go` only registers cobra commands; `serve` wires deps in `serve.go`.
- HTTP: `gin.New()` + explicit `Recovery` + request logging (`log/slog`) — never `gin.Default()`.
- Logging: `log/slog` only in the server path.
- Tests: stdlib `testing` only (no testify). Prefer stdlib before third-party deps.
- Quality gate: `gofmt`, `go test -race ./...`, `golangci-lint run ./...` (v2, default config, no issue caps; also with gosec, noctx and bodyclose enabled) — all clean.

## Env

| Var | Purpose |
| --- | --- |
| `PORT` | Listen port |
| `DATABASE_PATH` | SQLite path |
| `TWELVEDATA_API_KEY` | REST + WebSocket (from `.env`, never commit) |
| `FEED_URL` | WebSocket URL |
| `CANDLES_PATH` | Local candles JSON |
| `CREDIT_BUDGET` | Per-minute REST budget (default 610) |
| `SERIES_CACHE_TTL` | Reuse window for daily `/time_series` + indicator responses (default `30m`; `0` = coalescing only) |

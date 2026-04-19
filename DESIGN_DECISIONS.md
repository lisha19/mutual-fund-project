# DESIGN_DECISIONS.md

## 1. Rate-limiting strategy

### Algorithm: sliding-window log with three simultaneous windows

The external API imposes three independent limits that must ALL hold at once:
`2 req/sec`, `50 req/min`, `300 req/hour`. A token-bucket
(`golang.org/x/time/rate`) can only refill at one rate — composing three
interacting buckets is awkward and hard to prove correct at the boundaries.

Instead, we keep a **sorted log of request timestamps** (unix-ms) trimmed to the
last hour (at most 300 entries). Before issuing a request, the limiter checks:

```
c_1s = count of entries in (now-1s,   now]
c_1m = count of entries in (now-60s,  now]
c_1h = count of entries in (now-3600s, now]
```

and proceeds iff `c_1s < 2 ∧ c_1m < 50 ∧ c_1h < 300`. Otherwise it sleeps for
the shortest duration that releases at least one slot (computed from the
timestamp of the bucket-boundary event — see `waitDurationLocked` in
[internal/ratelimit/limiter.go](internal/ratelimit/limiter.go)). The
"check-decide-append" sequence is covered by a single `sync.Mutex`, so no two
goroutines can observe the same free slot and both claim it.

### Proof of correctness

**Invariant**: for any window `W ∈ {1s, 60s, 3600s}` with limit `L(W)`, and at
any wall-clock time `t`, `|{e ∈ events : t − W < e ≤ t}| ≤ L(W)`.

**Base case**: `events = ∅`, trivially satisfied.

**Inductive step**: assume the invariant holds before `Wait()` appends `t`.
Inside the mutex, we compute `c_W = |{e ∈ events : t − W < e ≤ t}|` for each
window. We append `t` only when `c_W < L(W)` for every `W`. After the append,
the count in each window becomes `c_W + 1 ≤ L(W)`, preserving the invariant.
No other goroutine can modify `events` between check and append because of the
mutex. ∎

The `Last1h` count equals `len(events)` because the in-memory slice is trimmed
to the last hour on every call via `trimLocked`.

### Coordinating the three limits

We do NOT coordinate them as separate limiters and take `max()` — that approach
is susceptible to subtle races where one limiter approves while another's state
hasn't been re-read. Instead **all three constraints are evaluated from a
single event log**, inside one critical section, so the decision is atomic.

### Compliance demonstration

Every successful `Wait()` emits a structured JSON log event:

```json
{"level":"info","component":"ratelimit","ts":...,"c1s":2,"c1m":50,"c1h":300,"message":"rl.acquired"}
```

`make rl-audit` greps the log for any event where `c1s>2`, `c1m>50`, or
`c1h>300`. The test `TestAllThreeLimitsEnforced` performs the same check
offline: it replays the appended timestamps and asserts that, for every
timestamp, the count of preceding stamps within each window never exceeds the
limit.

### Persistence and resumability

Events are mirrored into the `rl_events(ts_unix_ms INTEGER PRIMARY KEY)` table.
On startup, the limiter hydrates its in-memory ring from the last hour of
stored events, so rate-limit budget survives restarts and process crashes:

```
TestPersistenceAcrossRestart — seed 5 events, close, reopen; new limiter
  reports Last1h=5 and the next Wait() blocks because the hour budget is
  exhausted until the oldest seeded event exits the window.
```

A background janitor (`JanitorLoop`) purges events older than 1 hour every 5
minutes, so the table never grows beyond ~300 rows.

## 2. Backfill orchestration

Key observation: `api.mfapi.in/mf/{code}` returns **the entire NAV history in
one response** — so a full ten-year backfill for all 10 schemes costs only
10 rate-limited GET requests plus 1 for the master list. Incremental daily
sync costs another 10 requests. Even running backfill + incremental
back-to-back stays comfortably inside every window.

Given that, backfill strategy is straightforward: one pass, one scheme at a
time, inside `pipeline.Run()`. Per-scheme state is tracked in `sync_state`:

| status    | meaning                                        |
|-----------|------------------------------------------------|
| running   | fetch in progress (set before HTTP call)       |
| ok        | fetch succeeded, NAV rows committed            |
| failed    | fetch or parse failed; next run will re-fetch  |

`INSERT OR IGNORE` on `nav_history(code, date)` makes re-fetches idempotent —
a crashed run simply reruns on next invocation with zero duplicate rows
(verified by `TestPipelineResumeAfterInterruption`).

## 3. Storage schema

SQLite via `modernc.org/sqlite` (pure Go, no CGO, trivial deployment).
Schema lives in [internal/storage/migrations/001_init.sql](internal/storage/migrations/001_init.sql):

- `schemes` — scheme metadata. Indexed on `(amc, category)` for the `/funds` filter.
- `nav_history(code, date, nav)` — PK on `(code, date)`, index on `(code, date DESC)`.
- `analytics_cache` — denormalizes `median_return` and `max_drawdown` into columns
  for the indexed rank query, plus stores the pre-serialized JSON response as
  `payload_json` so `/funds/{code}/analytics` is a single indexed lookup.
- `sync_state` — per-scheme resumability marker.
- `rl_events` — rate-limiter log (see above).
- `pipeline_runs` — history of sync runs, surfaced via `/sync/status`.

SQLite is opened with `journal_mode=WAL`, `synchronous=NORMAL`, `foreign_keys=ON`,
`busy_timeout=5000`. WAL permits concurrent readers without blocking writers,
which keeps `/funds/*` reads snappy while a sync is in flight.

## 4. Pre-computation vs on-demand analytics

We pre-compute after every sync. Rationale:

1. **Latency budget**: rolling returns for a 10-year series with 2500 NAV
   points means ~1,500 binary searches per window × 4 windows = ~6k operations
   per scheme. Cheap, but a cold hit would still blow past 200ms once you add
   JSON encoding.
2. **Ranking**: `/funds/rank` needs `ORDER BY median_return DESC` across a
   category. Without a pre-computed column, we'd have to recompute rolling
   returns for every fund in the category on each call.
3. **Cache coherence is easy**: analytics depend only on NAV data, which only
   changes on sync completion, so we invalidate the LRU at that moment and
   nothing else.

On-demand tradeoff: the spec hints at future queries like "analytics post
COVID" or "returns after event X". The engine's `Rolling()` and `MaxDrawdown()`
accept an arbitrary `[]NAVPoint`, so a future endpoint
`GET /funds/{code}/analytics?from=2020-03-23&to=...` can slice the series and
compute on-demand without pre-computation — that's a natural extension rather
than a rewrite.

## 5. Handling schemes with insufficient history

If `Rolling(series, years)` returns zero rolling periods (series span < window),
we persist an `analytics_cache` row with `status='insufficient_history'`, empty
`rolling_returns` / `cagr` / `max_drawdown`, and keep the `data_availability`
block so callers can still see what data exists. The API returns the row with
its `status` field — callers can display "insufficient history" rather than a
404. Rank queries filter to `status='ok'`, so insufficient-history funds don't
show up in rankings.

## 6. Caching strategy

Two layers:
- **`analytics_cache.payload_json`** — pre-serialized JSON written by the
  engine. `/funds/{code}/analytics` reads this column verbatim, no
  re-marshalling.
- **In-process LRU (256 entries)** — wraps both analytics and rank responses.
  Invalidated wholesale on sync completion via `cache.Invalidate()` and on
  manual `/sync/trigger`. Keyed by `(code, window)` and `(category, window,
  sort_by, limit)`.

Given the scope (10 schemes × 4 windows = 40 analytics keys; a handful of rank
variants), 256 entries is more than enough and the in-process LRU adds <1µs.

## 7. Failure handling

- **Transient 5xx / network errors**: exponential backoff (`500ms * 2^n`, up to
  5 attempts) inside the mfapi client.
- **HTTP 429**: honor `Retry-After` (numeric seconds or HTTP-date), fall back
  to exponential backoff.
- **Other 4xx**: fail fast, propagate the error, mark the scheme `failed` in
  `sync_state`. Next scheduled run retries.
- **Individual scheme failures in a run**: logged and counted, but do not
  abort the whole run — other schemes still sync and analytics still recompute.
- **Rate limiter DB write failure**: the in-memory append is rolled back so
  the two stay consistent. The caller gets the DB error.
- **Pipeline crash mid-run**: `sync_state` left in `running` status; the next
  run re-fetches those schemes. `INSERT OR IGNORE` on `nav_history` makes the
  retry idempotent.

## 8. "Your Call" table

| Area               | Choice                                                     | Why                                                                                           |
|--------------------|------------------------------------------------------------|-----------------------------------------------------------------------------------------------|
| Rate-limiter algo  | Sliding-window log across 3 windows, single mutex          | Provably correct; three bucket-style limiters don't compose cleanly                           |
| Backfill strategy  | One call per scheme, `INSERT OR IGNORE`, resumable via `sync_state` | mfapi returns full history in one call, so no paginated spread is needed                      |
| Storage            | SQLite (`modernc.org/sqlite`, pure Go) in WAL mode         | Zero-config, transactional, ample headroom for 10 schemes × ~25k rows; trivial deployment    |
| Caching            | Pre-serialized `payload_json` + 256-entry in-process LRU   | Keeps GET handlers at <5ms reads; cache invalidated atomically on sync completion             |
| Failure handling   | Retries w/ backoff + Retry-After + per-scheme resumable state + transactional RL writes | Covers transient 5xx, 429 blocks, and process crashes without losing rate-limit budget        |
| Scheduling         | `robfig/cron/v3` in-process daily + startup backfill + manual trigger | Matches NAV publishing cadence (~once/day), no external orchestrator required                 |

## 9. Evolution notes

- **New AMCs / categories**: add a `TrackedAMC` entry in
  [internal/domain/types.go](internal/domain/types.go) and extend the
  `categories` slice in [internal/discovery/discover.go](internal/discovery/discover.go).
  Discovery will pick up the new schemes on the next startup.
- **Event-window analytics (post-COVID, post-budget)**: `Rolling()` and
  `MaxDrawdown()` accept any `[]NAVPoint`, so a future handler
  `GET /funds/{code}/analytics?from=YYYY-MM-DD&to=YYYY-MM-DD` can be added
  without changing the engine — just slice the stored series and call the
  existing primitives.
- **Scaling to many schemes / heavy read traffic**: swap SQLite for Postgres
  by replacing [internal/storage/db.go](internal/storage/db.go) — the repo
  interfaces and SQL stay the same. The rate-limiter, pipeline, and analytics
  engine are storage-agnostic.

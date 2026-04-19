# Mutual Fund Analytics Service

A Go service that ingests NAV history from [api.mfapi.in](https://api.mfapi.in)
under strict rate limits (2/s · 50/m · 300/h), pre-computes rolling performance
analytics, and serves fast ranking / analytics queries.

See [DESIGN_DECISIONS.md](DESIGN_DECISIONS.md) for architecture and trade-offs.

## Build & run

```bash
go mod tidy
make build
./bin/server
```

On first start the service runs scheme discovery (once), backfills NAV history
for the 10 tracked schemes, and begins serving on `:8080`. A daily incremental
sync is scheduled via cron at 02:00 local time (configurable via `SYNC_CRON`).

Configuration is via environment variables — see [.env.example](.env.example).

## Tests

```bash
make test
```

- **Rate limiter** ([internal/ratelimit](internal/ratelimit)): per-second /
  per-minute / per-hour limits, concurrent access, persistence across
  restart, per-hour with seeded history (~80s total because real time must
  pass for the per-minute test).
- **Analytics** ([internal/analytics](internal/analytics)): percentile
  interpolation, max-drawdown on a hand-computed series, rolling returns /
  CAGR against a known geometric series.
- **Pipeline** ([internal/pipeline](internal/pipeline)): end-to-end backfill
  against an embedded test server, resume-after-interruption, analytics-cache
  populated.
- **API latency** ([internal/api](internal/api)): asserts p95 < 200ms across
  all four read endpoints over 200 requests each on a pre-warmed DB.

## Endpoints

```
GET  /funds                         List tracked funds (?category=, ?amc=)
GET  /funds/{code}                  Fund details + latest NAV
GET  /funds/{code}/analytics        ?window=1Y|3Y|5Y|10Y (required)
GET  /funds/rank                    ?category=...&window=...&sort_by=median_return|max_drawdown&limit=5
POST /sync/trigger                  Kick off an ad-hoc incremental sync
GET  /sync/status                   Pipeline + rate-limiter state
GET  /healthz                       Liveness probe
```

### Sample queries

```bash
curl 'http://localhost:8080/funds'
curl 'http://localhost:8080/funds?category=Equity:%20Mid%20Cap'
curl 'http://localhost:8080/funds/119598'
curl 'http://localhost:8080/funds/119598/analytics?window=3Y'
curl 'http://localhost:8080/funds/rank?category=Equity:%20Mid%20Cap&window=3Y&sort_by=median_return&limit=5'
curl -XPOST http://localhost:8080/sync/trigger
curl http://localhost:8080/sync/status
```

## Rate-limit compliance

Every `Wait()` emits a `rl.acquired` log line with counts for all three
windows. To audit a run:

```bash
./bin/server 2>&1 | tee server.log
# in another shell, after load:
make rl-audit
```

`make rl-audit` flags any log line where `c1s>2`, `c1m>50`, or `c1h>300` —
should always be empty.

## Project layout

See the "Project Layout" section of [DESIGN_DECISIONS.md](DESIGN_DECISIONS.md).

## Future work

- `GET /funds/{code}/analytics?from=YYYY-MM-DD&to=YYYY-MM-DD` for event-window
  analytics (post-COVID, post-budget, etc.). The engine's `Rolling()` and
  `MaxDrawdown()` already accept arbitrary slices — only the handler wiring
  needs to be added.
- Swap SQLite for Postgres to scale past 10k schemes. Repo interfaces are
  storage-agnostic; only `internal/storage/db.go` changes.

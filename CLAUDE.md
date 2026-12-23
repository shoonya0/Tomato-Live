# TomatoLive: project rules

Go + Gin, Postgres 16 (source of truth), Redis 7 (GEO, presence, pub/sub, rate limit). Plan: _docs/MODULES.md, _docs/ARCHITECTURE.md. Method: TDD (failing test first), code-review-graph for navigation and review.

## Concurrency rules (never break)
1. Postgres is the only source of truth for order status, assignment, offers and reservations. Never decide or answer from Redis or a cache. Redis candidates are hints that Postgres re-checks.
2. Only `internal/offers` writes `offers` and `riders.reserved`. Release a reservation only for rows an `UPDATE ... WHERE status IN (...) RETURNING` actually changed. Never decrement unconditionally.
3. Every state change is a conditional UPDATE (`WHERE status=$from`, plus `rider_id` where relevant) and checks RowsAffected. No read-then-write without `FOR UPDATE`.
4. Correctness uses the DB clock: expiry, `run_at` and backoff use `now()` in SQL (accept uses `clock_timestamp()`, since its tx may wait on a lock past the deadline). Never pass `time.Now()` into offer or job comparisons.
5. Lock order: orders by ascending id, then offers, then riders. No network I/O (Redis, LLM, HTTP) while holding row locks.
6. Side effects inside the tx (`dispatch_jobs`, `order_events`, payment marks). External effects after commit (pub/sub publish, LLM). HTTP handlers never dispatch.
7. Money is BIGINT minor units; compare as int64, no floats.

## API rules
8. Errors only through `internal/httpx`, with stable codes (OFFER_EXPIRED, OFFER_NOT_AVAILABLE, PAYMENT_REQUIRED, IDEMPOTENCY_MISMATCH, RATE_LIMITED). The webhook reads the raw body before any binding.
9. `/api/eval/*` returns 404 unless `EVAL_ENABLED=true`. Eval restaurants default to `auto_accept=false`. Webhook secret default is `whsec_aiopen_r2_test`.
10. Support answers state only what tools returned; off-topic questions are refused without an LLM call.

## Testing rules
11. Every concurrency guarantee has a goroutine race test against real Postgres/Redis (the compose Postgres/Redis, isolated schema per test) under `go test -race`. Do not mock the DB in concurrency tests. Run `internal/invariants` after integration tests.
12. Run `go vet ./...` and `go test ./...` before every commit.

## Git rules
Follow the user's global rules: branch per phase (`feature/...`), Conventional Commits, stage by explicit path, no AI attribution, never commit on main, open PRs but do not merge. Update _docs/PROGRESS.md in each phase's last commit.

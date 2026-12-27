# TomatoLive

Food-delivery dispatch backend: when food is READY, the nearest free rider is offered the order within seconds. No order goes to two riders, no rider carries more than capacity, and customers see the rider move live with an ETA. Go + Gin, Postgres 16, Redis 7.

## Live demo and testing it
- **URL:** https://tomato-live-thg1.onrender.com (Swagger UI at `/docs`, spec at `/docs/openapi.yaml`, health at `/healthz`).
- **Free-tier sleep:** this runs on Render's free plan, which **sleeps after 15 idle minutes**. The first request after that takes 30 to 60 seconds to wake it, and while it sleeps nothing dispatches or sweeps. Open `/healthz` first and wait for `{"status":"ok"}` before testing. For anything beyond a demo use an always-on plan (`plan: starter` in `render.yaml`).
- **Test hooks are on** (`EVAL_ENABLED=true`): `POST /api/eval/actors` returns riders, restaurants, customers and an admin, each with a token.
- **Full API guide with curl examples, error codes and an end-to-end script:** [`_docs/API.md`](_docs/API.md). Simulator: `go run ./cmd/sim -base https://tomato-live-thg1.onrender.com -riders 100 -orders 300 -duration 2m`.

## Run
```
docker compose up -d --build          # Postgres, Redis, API on :8080 (EVAL_ENABLED=true)
curl localhost:8080/healthz
open http://localhost:8080/docs       # OpenAPI + Swagger UI (loads its assets from a CDN)
go run ./cmd/sim -riders 100 -orders 300 -duration 2m   # simulator, exits 1 on double assignment
go test -race ./...                   # needs the compose Postgres and Redis
```
Local config: copy values into a `.env` file in the repo root; `go run ./cmd/server` (or `go run main.go` inside `cmd/server`) loads it, and real environment variables override it. Config and Render deploy: `_docs/DEPLOY.md`. Endpoints: `_docs/API.md`.

## How it works (the three walkthrough questions)
Details and SQL in `_docs/DISPATCH.md`.
1. **No double assignment.** Postgres decides. A partial unique index allows one live offer per order, and a conditional `UPDATE riders ... WHERE reserved < capacity` reserves a slot, in the same transaction as the offer.
2. **Late accept.** Accept checks expiry with the database clock (`clock_timestamp()`), so a rider answering after 30 s gets 409 `OFFER_EXPIRED` even if the sweeper has not run yet.
3. **Location writes.** Pings go to Redis GEO in one pipeline (about 1k writes/s for 5k riders), never to Postgres. Silent riders are swept offline after 60 s.

## Modules
`internal/`: `auth`, `orders` (state machine, idempotent create), `payments` (signed webhook), `riders` (locations), `offers` (the only writer of offers and reservations), `dispatch` (job queue, sweeper, ranking), `tracking` (SSE, ETA), `support` (decision tree, RAG, delay classifier), `geo` (hex grid), `ratelimit`, `evalhooks`, `docs`. Design: `_docs/ARCHITECTURE.md`, decisions: `_docs/adr/`, progress: `_docs/PROGRESS.md`.

## Features
Mandatory M1 to M7, integration race tests, the simulator, and the bonus: 1+1 pooling on a hex grid, surge-aware search, rate limiting.

## Tests
`go test -race ./...` against the compose Postgres and Redis. Every milestone has tests, and all pass (checked 2026-12-27):

| Milestone | Tests | Key proof |
|---|---|---|
| M1 Auth, roles, validation, errors | 24 | bad tokens 401, wrong role 403, one error shape |
| M2 Order state machine, idempotent create | 23 | illegal moves refused; 50 parallel same-key creates make 1 order |
| M3 Payments webhook | 15 | HMAC checked on the raw body; 30 parallel same events have 1 effect |
| M4 Locations | 24 | nearest by distance; silent riders swept after 60 s |
| M5 Dispatch | 62 | one live offer per order, capacity held, late accept 409, reject releases once, POISON and Redis-error requeue, invariants shown to fail, simulation with no double assignment |
| M6 Tracking | 24 | snapshot then live events; owner only; closes at token or session expiry; stream cap under parallel opens; no goroutine leak; no publish on rollback |
| M7 Support | 23 | answers come only from tools; refusal and FAQ make no LLM call; the paraphraser sees only the tool answer and falls back on error or timeout; "data does not show why" instead of a guess |

Exact files and lines per requirement, and the known gaps: [`_docs/TESTS.md`](_docs/TESTS.md).

## Assumptions (the brief leaves these open)
- **Create order body:** `restaurant_id` plus `total` or `items[{quantity,price}]`, optional `delivery{lat,lng}`. Amounts are plain decimals in major units (`250.00`), stored as integer minor units.
- **Webhook amount:** the same unit, compared as a number to the order total. A mismatch or unknown order is rejected and not recorded.
- **Restaurant acceptance:** manual by default; per-restaurant `auto_accept` is off for eval restaurants. Payment must succeed before ACCEPTED.
- **Support:** `order_id` is optional; without it the answer asks which order. Refunds: the FAQ promises nothing and says the operations team reviews cancelled paid orders.
- **Admin token:** `POST /api/eval/actors` also returns one `admin` token for `/api/admin/delays`.
- **One instance:** the dispatcher and sweepers run in the API process (see ADR 2).
- **One city:** the hex grid uses a fixed projection near latitude 12.97.
- **Webhook secret:** `whsec_aiopen_r2_test` by default; set `WEBHOOK_SECRET` on any public deploy.

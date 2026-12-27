# TomatoLive

Food-delivery dispatch backend: when food is READY, the nearest free rider is offered the order within seconds. No order goes to two riders, no rider carries more than capacity, and customers see the rider move live with an ETA. Go + Gin, Postgres 16, Redis 7.

## Live demo and testing it
- **URL:** https://tomato-live-thg1.onrender.com (Swagger UI at `/docs`, spec at `/docs/openapi.yaml`, health at `/healthz`).
- **Free-tier sleep:** this runs on Render's free plan, which **sleeps after 15 idle minutes**. The first request after that takes 30 to 60 seconds to wake it, and while it sleeps nothing dispatches or sweeps. Open `/healthz` first and wait for `{"status":"ok"}` before testing. For anything beyond a demo use an always-on plan (`plan: starter` in `render.yaml`).
- **Test hooks are on** (`EVAL_ENABLED=true`): see [Test logins](#test-logins).
- **Full API guide with curl examples, error codes and an end-to-end script:** [`_docs/API.md`](_docs/API.md). Simulator: `go run ./cmd/sim -base https://tomato-live-thg1.onrender.com -riders 100 -orders 300 -duration 2m`.

## Test logins
There are no passwords. With `EVAL_ENABLED=true`, `POST /api/eval/actors` creates riders, restaurants, customers and one admin, and returns a bearer token for each. Tokens last 24 hours. `near` is required; `riders`, `restaurants` and `customers` are counts; `rider_capacity` defaults to 2.
```bash
U=https://tomato-live-thg1.onrender.com
curl -s -X POST $U/api/eval/actors -H 'Content-Type: application/json' \
  -d '{"riders":1,"restaurants":1,"customers":1,"near":{"lat":12.97,"lng":77.59}}'
```
```json
{"admin":{"id":"admin-…","token":"eyJ…"},
 "customers":[{"id":"cust-…","token":"eyJ…"}],
 "restaurants":[{"id":"rest-…","token":"eyJ…"}],
 "riders":[{"id":"rider-…","token":"eyJ…","capacity":2}]}
```
Send a token as `Authorization: Bearer <token>`. The token sets the role (`admin`, `customer`, `restaurant`, `rider`):
```bash
curl -s -X POST $U/api/support/ask -H 'Authorization: Bearer <token>' \
  -H 'Content-Type: application/json' -d '{"node_id":"root"}'
```

## Run
```
docker compose up -d --build          # Postgres, Redis, API on :8080 (EVAL_ENABLED=true)
curl localhost:8080/healthz
open http://localhost:8080/docs       # OpenAPI + Swagger UI (loads its assets from a CDN)
go run ./cmd/sim -riders 100 -orders 300 -duration 2m   # simulator, exits 1 on double assignment
go test -race ./...                   # needs the compose Postgres and Redis
```
Local config: `cp .env.example .env`, then edit it. `go run ./cmd/server` (or `go run main.go` inside `cmd/server`) loads it, and real environment variables override it. Config and Render deploy: `_docs/DEPLOY.md`. Endpoints: `_docs/API.md`.

## How it works (the three walkthrough questions)
Details and SQL in `_docs/DISPATCH.md`.
1. **No double assignment.** Postgres decides. A partial unique index allows one live offer per order, and a conditional `UPDATE riders ... WHERE reserved < capacity` reserves a slot, in the same transaction as the offer.
2. **Late accept.** Accept checks expiry with the database clock (`clock_timestamp()`), so a rider answering after 30 s gets 409 `OFFER_EXPIRED` even if the sweeper has not run yet.
3. **Location writes.** Pings go to Redis GEO in one pipeline (about 1k writes/s for 5k riders), never to Postgres. Silent riders are swept offline after 60 s.

## Modules
`internal/`: `auth`, `orders` (state machine, idempotent create), `payments` (signed webhook), `riders` (locations), `offers` (the only writer of offers and reservations), `dispatch` (job queue, sweeper, ranking), `tracking` (SSE, ETA), `support` (decision tree, RAG, delay classifier), `geo` (hex grid), `ratelimit`, `evalhooks`, `docs`. Design: `ARCHITECTURE.md`, decisions: `_docs/adr/`, progress: `_docs/PROGRESS.md`.

## Feature status
| Feature | Status |
|---|---|
| M1 Auth, roles, validation | Done |
| M2 Order state machine, idempotent create | Done |
| M3 Signed payments webhook | Done |
| M4 Rider locations and offline sweeper | Done |
| M5 Dispatch: offers, accept, reject, expiry | Done |
| M6 Live tracking (SSE) and ETA | Done |
| M7 Support bot | Done |
| Bonus: 1+1 pooling on a hex grid, surge-aware search, rate limiting | Done |
| Simulator and integration race tests | Done |

Not done, and limits:
- No real LLM paraphraser is shipped. The seam exists and is off by default.
- No refund logic. The refund FAQ wording is a placeholder.
- A stranger opening an order's stream gets 404, not 403. This is deliberate ([`_docs/TRACKING.md`](_docs/TRACKING.md)).
- One instance only: the dispatcher runs in the API process.
- One city: the hex grid uses a fixed projection.
- ETA uses straight-line distance with a road factor, not routing.
- The free-tier demo sleeps when idle, and free Postgres expires after 30 days.
- Some test gaps remain: see [`_docs/TESTS.md`](_docs/TESTS.md).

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

## AI usage log
Claude Code was the coding assistant.

**Rules and method**
- [`CLAUDE.md`](CLAUDE.md) holds the concurrency, API and testing rules the assistant had to follow.
- Reusable skills in `.claude/skills`: `apply-review`, `debug-race`, `dispatch-review`, `lean-audit`, `lean-review`, `new-endpoint`, `phase-plan`, `race-test`, `right-size`, `tdd`, `verify`.
- The project method is test first (TDD). A later coverage review added missing tests for M5 to M7 after the code was written.
- code-review-graph was used for navigation and review.
- Recorded reviews include `/security-review` of the payments phase, `/code-review` with a follow-up `/security-review` near the end ([`_docs/PROGRESS.md`](_docs/PROGRESS.md)), and dispatch review fixes ([`_docs/DISPATCH.md`](_docs/DISPATCH.md)).
- Test runs are logged in [`_docs/EVIDENCE.md`](_docs/EVIDENCE.md).
- Changes went through branches and pull requests.

**Who did what**
- Human: set the project rules, made the design decisions recorded in [`_docs/adr/`](_docs/adr/) (some with AI advice), and merged pull requests. The assistant was told to open them but not merge.
- AI: wrote most of the code and tests under those rules, ran the checks and drafted the docs.

**Where the AI got it wrong, and what caught it**
- The per-IP rate limit was too tight. The simulator showed 100 riders on one IP being throttled and 45 orders left unassigned.
- `MarkOffline` stopped at the first error. `/code-review` found it.
- Some off-topic support questions were answered instead of refused (issue #39), and there was no offer reject route (issue #40). A test coverage review found both.

## Assumptions (the brief leaves these open)
- **Create order body:** `restaurant_id` plus `total` or `items[{quantity,price}]`, optional `delivery{lat,lng}`. Amounts are plain decimals in major units (`250.00`), stored as integer minor units.
- **Webhook amount:** the same unit, compared as a number to the order total. A mismatch or unknown order is rejected and not recorded.
- **Restaurant acceptance:** manual by default; per-restaurant `auto_accept` is off for eval restaurants. Payment must succeed before ACCEPTED.
- **Support:** `order_id` is optional; without it the answer asks which order. Refunds: the FAQ promises nothing and says the operations team reviews cancelled paid orders.
- **Admin token:** `POST /api/eval/actors` also returns one `admin` token for `/api/admin/delays`.
- **One instance:** the dispatcher and sweepers run in the API process (see ADR 2).
- **One city:** the hex grid uses a fixed projection near latitude 12.97.
- **Webhook secret:** `whsec_aiopen_r2_test` by default; set `WEBHOOK_SECRET` on any public deploy.

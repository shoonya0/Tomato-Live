# Work breakdown: modules and submodules

M = mandatory, B = bonus. Grade: Auth 10, SM 15, Loc 10, Disp 20, Track 15, Hook 10, AI 10, Eng 10, Bonus 30.
Every submodule starts with its failing tests (TDD). Dependencies are by id.

## Phase 0 Foundation (chore/scaffold) M, Eng
| id | Submodule | Purpose | First failing tests | Deps |
|---|---|---|---|---|
| 0.1 | internal/config (done) | env config; add worker/sweep/rate/hex/LLM knobs | defaults, required secret, bad int | - |
| 0.2 | internal/httpx (done) | one error shape, request id, stable code constants | shape, validation details, 500 no leak | - |
| 0.3 | internal/store/pg | pgxpool, embedded migrations, WithTx, map 23505/23514 to domain errors | migrate idempotent, tx rollback, second live offer rejected, reserved over capacity rejected | 0.1 |
| 0.4 | internal/store/redisx | go-redis client, pipeline helper | ping, pipeline | 0.1 |
| 0.5 | internal/testutil | testcontainers PG/Redis, truncate, fixture builders | fixture smoke | 0.3, 0.4 |
| 0.6 | cmd/server wiring | router, role flag, graceful shutdown | healthz, shutdown stops workers | 0.1-0.4 |

## Phase 1 Auth and orders (feature/auth-orders)
| id | Submodule | Grade | First failing tests | Deps |
|---|---|---|---|---|
| 1.1 | internal/auth: HS256 JWT, roles, RequireRole; ?token= only on track route | Auth | wrong secret/alg=none 401, expired 401, role mismatch 403 | 0.2 |
| 1.2 | internal/orders/fsm (pure): transition table + actor rules | SM | table-driven, no cancel after PICKED_UP, rider must be assigned | - |
| 1.3 | internal/orders service+repo: idempotent create, conditional UPDATE, events, READY inserts dispatch_jobs in same tx, payment gate | SM | 50 parallel same-key = 1 order, same key diff body 422, READY job atomic, unpaid accept 409 | 1.2, 0.3 |
| 1.4 | orders HTTP: create/get/status + ownership | Auth, SM | missing key 400, other customer denied, bad body error shape | 1.1, 1.3 |
| 1.5 | internal/evalhooks: POST /api/eval/actors (EVAL_ENABLED) | Auth | disabled 404, tokens per role, restaurant auto_accept=false | 1.1, 1.3 |

## Phase 2 Payments (feature/payments) M, Hook
| id | Submodule | First failing tests | Deps |
|---|---|---|---|
| 2.1 | payments/signature (pure): t=,v1= HMAC over "t.rawbody", constant-time, +-5 min | valid, forged, stale and future, malformed | - |
| 2.2 | payments service+handler: raw body first; one tx: payment_events ON CONFLICT, mark paid, auto-accept if flag and still PLACED | duplicate 200 no effect, parallel same id one effect, amount mismatch 4xx not recorded, cancelled stays cancelled | 2.1, 1.3 |

## Phase 3 Locations (feature/locations) M, Loc
| id | Submodule | First failing tests | Deps |
|---|---|---|---|
| 3.1 | geo haversine (pure) | known pair, zero | - |
| 3.2 | riders/location: pipelined GEOADD+ZADD+HSET, Nearest(lat,lng,r,k) | writes all three, sorted asc limit k, invalid coords 400, other rider 403 | 0.4, 1.1 |
| 3.3 | riders/presence: offline sweeper (60 s), ping revives | removes stale, keeps fresh, revive | 3.2, 0.3 |
| 3.4 | riders HTTP: POST /api/riders/:id/location | self only | 3.2 |

## Phase 4 Dispatch (feature/dispatch) M, Disp
| id | Submodule | First failing tests | Deps |
|---|---|---|---|
| 4.1 | internal/offers (sole writer of offers and riders.reserved): create, accept, reject, expire, cancelForOrder, releaseOnDelivered | 100 goroutines one winner; capacity 2 with 10 parallel offers max 2; late accept 409 without sweeper; reject vs expire released once; cancel vs accept; order taken cancels offer | 0.3, 1.3 |
| 4.2 | dispatch/queue: SKIP LOCKED claim, attempts, jittered backoff, POISON | disjoint claims, poison, requeue with jitter, killed worker reclaimed | 0.3 |
| 4.3 | dispatch/select: Redis candidates then PG filter | skips full, skips decliners unless only, Redis error requeues | 3.2, 4.1 |
| 4.4 | dispatch/worker + sweeper (1 s): expire, offer next, recover orphan READY | expire and offer next, orphan requeued, concurrent sweeps idempotent, kill worker still offered in 10 s | 4.1-4.3 |
| 4.5 | offers HTTP: GET offers, accept, reject | only live pending, other rider 403, repeat accept 200 | 4.1, 1.1 |
| 4.6 | orders<->offers: cancel from READY cancels queued job and offers and releases (the dispatcher also skips non-READY orders); DELIVERED releases once | cancel releases, delivered once, wrong rider 403 | 4.1, 1.3 |
| 4.7 | internal/invariants: SQL checks shared by tests, sim, admin | over capacity, double accepted, reserved matches live offers | 0.3 |

## Phase 5 Tracking (feature/tracking) M, Track
| id | Submodule | First failing tests | Deps |
|---|---|---|---|
| 5.1 | tracking/eta (pure) | two legs before pickup, one after, zero at destination | 3.1 |
| 5.2 | tracking/publish: status/location/eta on order:{id}, after commit only | published after commit, rollback no publish, ping publishes | 0.4, 1.3, 3.2 |
| 5.3 | tracking/sse: auth, subscribe then PG snapshot, flush, 15 s heartbeat | snapshot first, stranger 403, receives location, no goroutine leak, ?token= | 5.1, 5.2, 1.1 |

## Phase 6 Support (feature/support) M, AI
| id | Submodule | First failing tests | Deps |
|---|---|---|---|
| 6.1 | support/tree (pure) | where, why late, ambiguous clarify, no match goes to RAG | - |
| 6.2 | support/tools: get_order, get_rider_eta, get_order_events, owner-scoped, templated | others' order denied, status verbatim from DB | 1.3, 5.1 |
| 6.3 | support/delay: rule classifier, orders.delay_reason, admin summary | prep delay, no rider, offer timeouts, on time none | 1.3, 4.4 |
| 6.4 | support/rag: BM25 over _docs/support | off-topic refused with no LLM call, refund policy chunk, no key returns chunk | - |
| 6.5 | support/llm + HTTP: POST /api/support/ask, GET /api/admin/delays | only grounded context sent, error shape | 6.1-6.4 |

## Phase 7 Bonus (feature/bonus) B, build in this order, cut from the bottom
| id | Submodule | First failing tests | Deps |
|---|---|---|---|
| 7.1 | ratelimit: Redis Lua token bucket | burst then 429, refill, per-key isolation, 429 shape | 0.4, 0.2 |
| 7.2 | geo/hex (pure): axial grid ~400 m, k-ring | round trip, neighbours, ring count, cell size | 3.1 |
| 7.3 | dispatch/surge: 5 s snapshot behind singleflight | high ratio widens radius, never two live offers | 7.2, 4.3 |
| 7.4 | batching Flow B | within detour offered, at capacity rejected, detour too large skipped | 7.2, 4.1 |
| 7.5 | batching Flow A (pair offers) | pair accept vs cancel, expiry vs accept, parallel pairing, same rider | 7.4 |

## Phase 8 Sim, docs, deploy (feature/sim-docs-deploy) M, Eng
8.1 cmd/sim (100 riders, 300 orders, 2 min, then 4.7; small CI run), 8.2 openapi.yaml + /docs, 8.3 Dockerfile, render.yaml (one always-on instance), CI (vet, -race), DISPATCH.md (Q1-Q3), ADRs.

## Schema fixes to make in migrations/0002 (before phases 1, 4, 6, 7)
1. dispatch_jobs: unique (order_id) WHERE state='QUEUED'; add last_error.
2. idempotency_keys: insert order first, key second ON CONFLICT DO NOTHING; add response_status.
3. orders: add delay_reason; index on drop_cell; pickup index (status, pickup_cell) WHERE rider_id IS NULL.
4. offers: index (rider_id) WHERE status='ACCEPTED'; index on group_id.
5. payment_events: confirm event type/status against the grader JSON.
6. store/pg maps 23514 to "rider full" (never a 500).

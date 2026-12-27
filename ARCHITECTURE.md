# Architecture

## Overview

TomatoLive is one Go binary (Gin) in front of Postgres 16 and Redis 7. Postgres is the only source of truth for order status, assignment, offers and reservations. Redis holds rider positions, pub/sub for live tracking and rate limit buckets. The entry point is `cmd/server`. `cmd/sim` is the load simulator.

Modules under `internal/`:

| Module | What it does |
|---|---|
| `auth` | JWT verification, roles, scoped stream tokens |
| `orders` | idempotent create, reads, state machine (`orders/fsm`) |
| `payments` | signed payment webhook (`payments/signature`) |
| `riders` | location pings, nearest search, presence sweeper |
| `offers` | the only writer of `offers` and `riders.reserved` |
| `dispatch` | job queue worker, offer sweeper, candidate ranking |
| `tracking` | SSE stream, ETA, pub/sub publisher |
| `support` | decision tree, FAQ search, delay classifier |
| `geo` | haversine, hex grid, detour cost |
| `ratelimit` | Redis token bucket |
| `evalhooks` | `/api/eval/*` test hooks, 404 unless `EVAL_ENABLED=true` |
| `docs` | Swagger UI and OpenAPI spec |
| `config` | environment and `.env` loading |
| `httpx` | the one error shape, request id |
| `money` | integer minor units |
| `notify` | interface services use to announce changes after commit |
| `store` | Postgres pool, migrations, tx helper (`store/pg`) |
| `invariants` | SQL consistency checks used by tests |
| `testutil` | test database, fixtures, Redis |

## Diagram

```mermaid
flowchart LR
  subgraph Clients
    CU[Customer]
    RE[Restaurant]
    RI[Rider]
    AD[Admin]
    PP[Payment provider]
  end
  subgraph Process["One Go process"]
    API["Gin API"]
    DW["Dispatcher workers"]
    OS["Offer expiry sweeper"]
    PS["Rider presence sweeper"]
  end
  PG[("Postgres 16")]
  RD[("Redis 7: GEO, presence, pub/sub, rate limit")]

  CU -->|orders, support| API
  RE -->|order status| API
  RI -->|pings, offers, status| API
  AD -->|delay report| API
  PP -->|signed webhook| API
  API -->|SSE| CU
  API --> PG
  API --> RD
  DW -->|"claim dispatch_jobs, FOR UPDATE SKIP LOCKED"| PG
  DW -->|nearest riders| RD
  OS -->|expire offers, requeue orders| PG
  PS -->|remove silent riders| RD
  PS -->|mark offline| PG
```

The dispatcher worker and the offer sweeper run in one goroutine (`Dispatcher.Run`): work every 250 ms, sweep every 1 s. The rider sweeper (`riders.Service.RunSweeper`) runs every 5 s.

### Main flow

```mermaid
sequenceDiagram
  participant C as Customer
  participant P as Payment provider
  participant R as Restaurant
  participant A as API
  participant DB as Postgres
  participant W as Dispatcher
  participant RD as Redis
  participant D as Rider

  C->>A: POST /api/orders with Idempotency-Key
  A->>DB: tx insert order PLACED, idempotency key, event
  C->>A: GET /api/orders/id/track
  A-->>C: SSE snapshot
  P->>A: POST /api/payments/webhook
  Note over A: verify HMAC on the raw body
  A->>DB: tx record event id, set paid
  R->>A: POST /api/orders/id/status ACCEPTED
  Note over A,DB: needs paid. With auto_accept on, the webhook tx does this step
  R->>A: POST /api/orders/id/status READY
  A->>DB: tx set READY and insert dispatch_job
  W->>DB: lease due jobs with SKIP LOCKED
  W->>RD: GEOSEARCH near the restaurant
  W->>DB: keep riders that are online with a free slot
  W->>DB: tx lock order, insert offer, reserve capacity
  D->>A: GET /api/riders/id/offers
  D->>A: POST accept
  A->>DB: tx lock order, accept if expires_at is after clock_timestamp
  A->>DB: set orders.rider_id
  A->>RD: PUBLISH on the order channel after commit
  RD-->>A: message to the stream handler
  A->>DB: re-read the order
  A-->>C: SSE status
  D->>A: POST location
  A->>RD: GEOADD, ZADD, HSET, PUBLISH
  RD-->>A: rider moved
  A-->>C: SSE location with ETA
```

The rider then moves the order to PICKED_UP and DELIVERED through the same status endpoint. HTTP handlers never dispatch.

## Data model

Source: `migrations/`. Money is `BIGINT` minor units. Timestamps are `TIMESTAMPTZ`.

```mermaid
erDiagram
  users ||--o| restaurants : is
  users ||--o| riders : is
  users ||--o{ orders : places
  restaurants ||--o{ orders : receives
  riders |o--o{ orders : delivers
  orders ||--o{ offers : has
  riders ||--o{ offers : gets
  orders ||--o{ dispatch_jobs : queues
  orders ||--o{ order_events : logs
  orders ||--o{ payment_events : paid_by
  orders ||--o{ idempotency_keys : created_under
```

`idempotency_keys.customer_id` has no foreign key.

**users**: `id` TEXT PK. `role` is one of customer, restaurant, rider, admin (CHECK). `created_at`.

**restaurants**: `id` PK and FK to users. `lat`, `lng` DOUBLE PRECISION. `auto_accept` BOOLEAN, default false.

**riders**: `id` PK and FK to users. `capacity` INT, default 2, CHECK > 0. `reserved` INT, default 0, CHECK `0 <= reserved <= capacity`. `online` BOOLEAN, default true.

**orders**
- `id` TEXT PK. `customer_id` FK users. `restaurant_id` FK restaurants. `rider_id` FK riders, nullable.
- `status` CHECK: PLACED, ACCEPTED, READY, PICKED_UP, DELIVERED, CANCELLED.
- `total` BIGINT CHECK >= 0. `paid` BOOLEAN, default false. `drop_lat`, `drop_lng`.
- `pickup_cell`, `drop_cell` TEXT, `delay_reason` TEXT. All nullable. `delay_reason` is unused.
- `created_at`, `updated_at`.
- Indexes: `orders_status_idx(status)`, `orders_pickup_cell_idx(pickup_cell)` where status = READY, `orders_drop_cell_idx(drop_cell)`.

**idempotency_keys**: PK `(customer_id, key)`. `request_hash`, `order_id` FK orders, `response_status` INT default 201.

**order_events**: `id` BIGSERIAL PK. `order_id` FK. `type` TEXT. `data` JSONB default `{}`. `at`. Index `(order_id, at)`.

**offers**
- `id` TEXT PK. `order_id` FK. `rider_id` FK. `group_id` TEXT nullable (unused, pair offers were dropped).
- `status` CHECK: PENDING, ACCEPTED, EXPIRED, REJECTED, CANCELLED, COMPLETED.
- `expires_at`, `created_at`.
- `offers_one_live_per_order`: unique on `(order_id)` where status is PENDING or ACCEPTED. One live offer per order.
- Indexes: `offers_rider_pending_idx(rider_id)` where PENDING, `offers_expiry_idx(expires_at)` where PENDING, `offers_rider_accepted_idx(rider_id)` where ACCEPTED, `offers_group_idx(group_id)` where not null, `offers_order_idx(order_id)`.

**dispatch_jobs**
- `id` BIGSERIAL PK. `order_id` FK. `run_at` default now(). `attempts` INT default 0. `last_error` TEXT.
- `state` CHECK: QUEUED, DONE, POISON. Default QUEUED.
- `dispatch_jobs_one_queued_per_order`: unique on `(order_id)` where QUEUED.
- Index `dispatch_jobs_due_idx(run_at)` where QUEUED.

**payment_events**: `id` TEXT PK (provider event id, so a repeat delivery does nothing). `order_id` FK. `amount` BIGINT. `received_at`. Index on `order_id`.

### Redis keys

| Key or channel | Type | Content | TTL |
|---|---|---|---|
| `riders:geo` | GEO (sorted set) | rider positions | none, sweeper removes silent riders |
| `riders:lastseen` | sorted set | rider id scored by last ping in ms | none, same sweeper |
| `rider:{id}` | hash | latest `lat`, `lng` | none, deleted by the sweeper |
| `rl:{bucket}:{user or IP}` | hash | `tokens`, `ts`. Buckets: `ip`, `api`, `support` | time to refill the bucket plus 1 s |
| `order:{id}` | pub/sub channel | "changed" | not stored |
| `rider:{id}:moved` | pub/sub channel | `{lat, lng}` | not stored |

A rider silent for `RIDER_OFFLINE_SECONDS` (default 60) is removed and marked offline.

## Concurrency guarantees

1. **Postgres decides.** Redis only suggests candidates. Postgres re-checks them.
2. **No double assignment.** The partial unique index `offers_one_live_per_order`, plus `UPDATE orders SET rider_id ... WHERE rider_id IS NULL AND status='READY'` at accept.
3. **Capacity is never exceeded.** `UPDATE riders SET reserved=reserved+1 WHERE id=$1 AND online AND reserved<capacity`, in the offer's transaction, backed by a CHECK.
4. **Released exactly once.** `reserved` goes down only for rows that a conditional offer `UPDATE` actually changed. Only `internal/offers` writes `offers` and `riders.reserved`.
5. **State changes are guarded.** Status changes lock the row with `FOR UPDATE` or use a conditional `UPDATE` and check the result.
6. **DB clock.** Expiry, `run_at` and backoff use `now()` in SQL. Accept and reject use `clock_timestamp()`, because the transaction may wait on a lock past the deadline.
7. **Lock order** is orders, then offers, then riders. Jobs that expire offers take one transaction per offer, order lock first.
8. **No network calls under contended row locks.** Publishes happen after commit. The one exception is the eval hook, which writes rider positions to Redis while its transaction holds only the rows it just inserted.
9. **Side effects.** `dispatch_jobs`, `order_events` and payment marks are written in the same transaction as the change. Pub/sub is best effort after commit.
10. **Money** is compared as int64.

## Trade-offs

| Decision | Chosen | Alternative | Why / cost |
|---|---|---|---|
| Source of truth ([ADR 1](_docs/adr/0001-postgres-source-of-truth.md)) | Postgres decides, Redis hints | Decide from Redis or app locks | Correct without depending on Redis or one process. Costs one transaction per offer. |
| Dispatch queue ([ADR 2](_docs/adr/0002-postgres-job-queue.md)) | `dispatch_jobs` table with `SKIP LOCKED` | Redis streams or outbox relay | No gap between commit and enqueue. One more table. Run one instance. |
| Time rules ([ADR 3](_docs/adr/0003-db-clock.md)) | DB clock | App server clock | A late accept loses even before the sweeper runs. Skewed app clocks cannot disagree. |
| Rider locations ([ADR 4](_docs/adr/0004-redis-for-location.md)) | Redis only | Write pings to Postgres | About 1k writes/s for 5k riders is easy for Redis. A restart loses positions until the next ping. |
| Support ([ADR 5](_docs/adr/0005-support-tree-first.md)) | Decision tree, then BM25 FAQ, then fixed refusal. Off-topic never reaches an LLM | LLM-first chat | Cheap and deterministic, states only what tools returned. Unusual phrasings can be missed. |
| Pooling and surge ([ADR 6](_docs/adr/0006-pooling-is-ranking-only.md)) | Change candidate ranking only | Pair offers accepted as a group | Cannot break the assignment guarantee. No group accept. |
| Rate limit ([ADR 7](_docs/adr/0007-rate-limit-fails-open.md)) | Redis token bucket, fails open | Fail closed | Dispatch availability matters more than strict throttling. No limits while Redis is down. |
| Live tracking | SSE | WebSocket | Updates only flow server to client. `EventSource` cannot set headers, so the route also takes `?token=`, preferably a 60 s token for one order. |
| Missed events | Snapshot on reconnect | `Last-Event-ID` replay | Pub/sub cannot replay. Events between connections are not listed, only the current state. |
| Stranger's order | 404 | 403 | Does not reveal that the order exists. |
| ETA | Haversine x 1.3 at 20 km/h | Routing engine | Enough for a one-city demo. Less accurate. |
| Delay reasons | Computed on demand | Stored in `orders.delay_reason` | A stored value goes stale while an order waits. |
| Deployment | One instance | Several instances with leader election | Dispatcher and sweepers run inside the API process. |

## Scaling limits

- **One instance.** Workers and sweepers run in the API process. There is no leader election. The stream cap (10 per user) is counted per process.
- **One Redis, one GEO key.** To grow, use one GEO key per city or zone.
- **One city.** The hex grid uses a fixed projection near latitude 12.97.
- **Location load.** 5,000 riders pinging every 5 s is about 1,000 writes/s. Pings do not touch Postgres, except a rider's first ping after being offline.
- **Offer cost.** One transaction per offer, judged fine at 50k orders/day.
- **Free tier.** A free Render web service sleeps after 15 idle minutes. While asleep nothing dispatches or sweeps.

## More detail

- [Dispatch](_docs/DISPATCH.md)
- [Tracking](_docs/TRACKING.md)
- [Support](_docs/SUPPORT.md)
- [API](_docs/API.md)
- [Decision records](_docs/adr/)

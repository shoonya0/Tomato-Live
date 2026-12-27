# Dispatch: how it stays correct

Code: `internal/offers` (the only writer of `offers` and `riders.reserved`), `internal/dispatch` (queue worker, sweeper), `internal/invariants` (SQL checks used by tests).

## 1. How double assignment is prevented
Postgres decides, never Redis or app locks.
- Partial unique index `offers_one_live_per_order ON offers(order_id) WHERE status IN ('PENDING','ACCEPTED')`: a second live offer for an order cannot exist, so two dispatchers racing on one order cannot both offer it.
- Capacity is reserved when the offer is created: `UPDATE riders SET reserved=reserved+1 WHERE id=$1 AND online AND reserved<capacity`, plus `CHECK (reserved <= capacity)`. A rider can never hold more offers/orders than capacity, even when 10 orders are offered at once.
- Accept is one transaction: lock the order `FOR UPDATE`, then `UPDATE offers ... WHERE status='PENDING' AND expires_at>clock_timestamp()`, then `UPDATE orders SET rider_id=$r WHERE rider_id IS NULL AND status='READY'`. If the order moved on (cancelled), the offer is cancelled and the reservation released.
- Reject (`POST /api/riders/:id/offers/:offerId/reject`) is the same shape as accept: lock the order, `UPDATE offers SET status='REJECTED' WHERE status='PENDING' AND rider_id=$r AND expires_at > clock_timestamp()`, and release only if that row changed. Past the deadline it is 409 `OFFER_EXPIRED` (the sweeper releases); after accept or cancel 409 `OFFER_NOT_AVAILABLE`. The sweeper re-queues the order within a second.
- Every release (expire, reject, cancel, deliver) is `UPDATE offers ... WHERE status IN (...) RETURNING rider_id`, and `reserved` is decremented only for rows that statement changed, so it is released exactly once.
- Lock order is orders, then offers, then riders, so accept, cancel and the sweeper cannot deadlock.

## 2. Accept after the 30 s timeout
The accept `UPDATE` compares `expires_at > clock_timestamp()` using the database clock, so a late accept loses even if the sweeper has not run yet. The rider gets 409 `OFFER_EXPIRED`. If the order already moved to another rider the answer is 409 `OFFER_NOT_AVAILABLE`. A repeat accept by the same rider after success is a 200 no-op. The sweeper (every 1 s) only cleans up: it marks the offer EXPIRED, frees the reservation and the order is re-queued for the next rider (earlier decliners are tried last).

## 3. How location writes scale
A ping is one pipelined Redis transaction (`GEOADD` + `ZADD GT` + `HSET`), no Postgres on the hot path (Postgres is touched only on a rider's first ping). 5,000 riders pinging every 5 s is about 1,000 writes/s. Dispatch reads with `GEOSEARCH ... ASC`. Offline detection is a Lua-claimed sweep of the last-seen ZSET. To grow past one Redis, shard the GEO key by city or zone.

## Queue and recovery
READY inserts a `dispatch_jobs` row in the same tx as the status change. Workers lease jobs with `FOR UPDATE SKIP LOCKED` (lease = `run_at` pushed 10 s out, so a crashed worker's job is retried). No rider found: jittered 2 to 5 s backoff plus a `no_rider_available` event. Real errors count attempts and end as POISON after 10. The sweeper also re-queues any READY order that has no live offer and no queued job.

## Review fixes (Opus architect + /code-review)
- Candidates are filtered in Postgres (`online AND reserved<capacity`) and the Redis window widens (50, 200, 800, 3200), so full riders nearby never starve a free rider further out; riders unknown to Postgres are skipped.
- Riders who already let the order expire or rejected it are tried last, least recently offered first, so one unresponsive rider cannot capture an order.
- Accept uses `clock_timestamp()`: a tx that waited on the order lock past the deadline still loses.
- A POISON job holds the sweeper off for 60 s; job updates are guarded by `state='QUEUED'`; one failing expiry no longer blocks the rest or the requeue.
- PICKED_UP needs an assigned rider (409 `NO_RIDER_ASSIGNED`).

## Known limits
Worker and sweepers run inside the API process (single instance, no leader election). Redis candidates are hints: a stale one simply fails the Postgres reservation and the next candidate is tried.

## Bonus: pooling and surge (ranking only)
`internal/offers` is untouched, so every guarantee above still holds; `internal/dispatch/rank.go` only reorders candidates that Postgres already says are online with a free slot.
- **1+1 pooling (OLA-style):** a rider holding exactly one READY (not yet picked up) accepted order is "fit" for a new order B if both pickups are within 1 hex cell (`internal/geo/hex.go`, ~400 m) and `geo.BatchDelay` is at most 1.5 km. During surge a fit holder looks 1 km nearer. A rider carrying an unrelated order looks 3 km farther. Nobody is excluded, so an order never waits while capacity exists.
- **Surge:** unassigned READY orders (a pending offer still counts, it may expire) within a 3-ring of the pickup, versus free slots of riders within 2 km. Surge = at least 3 waiting and at least 2 per free slot. Computed on demand from Postgres, so there are no counters to drift; a failed snapshot counts as calm. Surge also allows one wider search (15 km) when nobody is found within 10 km.
- **Cut on purpose:** pair offers (two orders to one rider in one accept). They would need group accept, two order locks and partial-cancel rules inside the code that prevents double assignment.
- **Rate limit:** `internal/ratelimit`, one Lua script per bucket on Redis TIME, per user; RATE_BURST/RATE_PER_SEC (120/60), support and admin 10 / 0.5 per s. Fails open if Redis is down.

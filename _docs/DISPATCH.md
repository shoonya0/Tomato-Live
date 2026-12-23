# Dispatch: how it stays correct

Code: `internal/offers` (the only writer of `offers` and `riders.reserved`), `internal/dispatch` (queue worker, sweeper), `internal/invariants` (SQL checks used by tests).

## 1. How double assignment is prevented
Postgres decides, never Redis or app locks.
- Partial unique index `offers_one_live_per_order ON offers(order_id) WHERE status IN ('PENDING','ACCEPTED')`: a second live offer for an order cannot exist, so two dispatchers racing on one order cannot both offer it.
- Capacity is reserved when the offer is created: `UPDATE riders SET reserved=reserved+1 WHERE id=$1 AND online AND reserved<capacity`, plus `CHECK (reserved <= capacity)`. A rider can never hold more offers/orders than capacity, even when 10 orders are offered at once.
- Accept is one transaction: lock the order `FOR UPDATE`, then `UPDATE offers ... WHERE status='PENDING' AND expires_at>now()`, then `UPDATE orders SET rider_id=$r WHERE rider_id IS NULL AND status='READY'`. If the order moved on (cancelled), the offer is cancelled and the reservation released.
- Every release (expire, cancel, deliver) is `UPDATE offers ... WHERE status IN (...) RETURNING rider_id`, and `reserved` is decremented only for rows that statement changed, so it is released exactly once.
- Lock order is orders, then offers, then riders, so accept, cancel and the sweeper cannot deadlock.

## 2. Accept after the 30 s timeout
The accept `UPDATE` compares `expires_at > now()` using the database clock, so a late accept loses even if the sweeper has not run yet. The rider gets 409 `OFFER_EXPIRED`. If the order already moved to another rider the answer is 409 `OFFER_NOT_AVAILABLE`. A repeat accept by the same rider after success is a 200 no-op. The sweeper (every 1 s) only cleans up: it marks the offer EXPIRED, frees the reservation and the order is re-queued for the next rider (earlier decliners are tried last).

## 3. How location writes scale
A ping is one pipelined Redis transaction (`GEOADD` + `ZADD GT` + `HSET`), no Postgres on the hot path (Postgres is touched only on a rider's first ping). 5,000 riders pinging every 5 s is about 1,000 writes/s. Dispatch reads with `GEOSEARCH ... ASC`. Offline detection is a Lua-claimed sweep of the last-seen ZSET. To grow past one Redis, shard the GEO key by city or zone.

## Queue and recovery
READY inserts a `dispatch_jobs` row in the same tx as the status change. Workers lease jobs with `FOR UPDATE SKIP LOCKED` (lease = `run_at` pushed 10 s out, so a crashed worker's job is retried). No rider found: jittered 2 to 5 s backoff plus a `no_rider_available` event. Real errors count attempts and end as POISON after 10. The sweeper also re-queues any READY order that has no live offer and no queued job.

## Review fixes (Opus architect + /code-review)
- Candidates are filtered in Postgres (`online AND reserved<capacity`) and the Redis window widens (50, 200, 800, 3200), so full riders nearby never starve a free rider further out; riders unknown to Postgres are skipped.
- Riders who already let the order expire are tried last, least recently offered first, so one unresponsive rider cannot capture an order.
- Accept uses `clock_timestamp()`: a tx that waited on the order lock past the deadline still loses.
- A POISON job holds the sweeper off for 60 s; job updates are guarded by `state='QUEUED'`; one failing expiry no longer blocks the rest or the requeue.
- PICKED_UP needs an assigned rider (409 `NO_RIDER_ASSIGNED`).

## Known limits
Worker and sweepers run inside the API process (single instance, no leader election). Redis candidates are hints: a stale one simply fails the Postgres reservation and the next candidate is tried.

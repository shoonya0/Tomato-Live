# 2. Dispatch jobs are a Postgres queue
Status: accepted

**Context.** READY must reliably lead to an offer, even if a worker crashes.
**Decision.** Changing an order to READY inserts a `dispatch_jobs` row in the same transaction. Workers lease jobs with `FOR UPDATE SKIP LOCKED`; a sweeper expires offers and re-queues orders with no live offer, using jittered backoff.
**Alternatives.** Redis streams or an outbox relay leave a crash window between commit and enqueue.
**Consequences.** One more table, no second timer store to drift. Worker and sweeper run inside the API process, so run one instance.

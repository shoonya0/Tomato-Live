---
name: race-test
description: Write a goroutine race test for a TomatoLive concurrency guarantee (double assignment, capacity, idempotency, late accept). Use before implementing any offer, accept, cancel, sweeper or idempotency code.
---
1. Name the guarantee in one line (e.g. "100 accepts on one offer: exactly one winner").
2. Use `internal/testutil` containers (real Postgres/Redis), build fixtures, start N goroutines released together by a `sync.WaitGroup`/closed channel.
3. Assert the outcome counts (winners, 409 codes) and then run `internal/invariants` (no double ACCEPTED, `reserved <= capacity`, `reserved` equals live offers).
4. Run `go test -race -count=5 ./<pkg>`; the test must fail first (red) before the implementation exists.
5. Never use sleeps to order events; use channels or DB-clock `expires_at` set in the past.

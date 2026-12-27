# Evidence log

| Date | Command | Result |
|---|---|---|
| 2026-12-22 | go vet ./... && go test -race ./... | all packages ok (phase 1) |
| 2026-12-22 | 50 parallel same-key POST /orders (TestCreateParallelSameKeyMakesOneOrder) | 1 order row |
| 2026-12-22 | 30 parallel PLACED->ACCEPTED (TestConcurrentSameTransitionOneWins) | 1 success, 29 ILLEGAL_TRANSITION |
| 2026-12-22 | live smoke: eval actors, create, replay, unpaid accept | 201, 201 replay, 409 PAYMENT_REQUIRED |
| 2026-12-23 | TestParallelSameEventOneEffect (30 goroutines, same webhook event id) | 1 applied, 1 payment_events row |
| 2026-12-23 | signature + webhook tests (forged, stale, future, missing, mismatch) | all rejected, none recorded |
| 2026-12-23 | riders tests: nearest order, sweep >60 s, first-ping flag, self-only ping, 404 ghost rider | pass under -race |
| 2026-12-23 | live smoke: eval rider, ping, foreign ping, GEOSEARCH | 204, 403, rider found in riders:geo |
| 2026-12-23 | TestParallelOffersOneOrderOneLiveOffer (50 riders race for one order) | 1 live offer |
| 2026-12-23 | TestParallelOffersRespectCapacity (10 orders, 1 rider, capacity 2) | exactly 2 offers, reserved=2 |
| 2026-12-23 | TestLateAcceptIsRejectedByDBClock / AfterSweeper | 409 OFFER_EXPIRED, order stays unassigned |
| 2026-12-23 | TestParallelExpireReleasesOnce (8 sweepers, 3 offers) | released once each, reserved=0 |
| 2026-12-23 | TestAcceptVsExpireVsCancelRace (20 rounds) | invariants hold every round |
| 2026-12-23 | TestParallelDispatchersNeverDoubleOffer (6 dispatchers, 40 orders) | 40 orders, 1 offer each |
| 2026-12-23 | TestSimulationNoDoubleAssignment (3 dispatchers, 40 riders, 120 orders, 1/3 offers ignored), 6 runs under -race | all DELIVERED, invariants hold |
| 2026-12-23 | live smoke: webhook, ACCEPTED, READY, GET offers, accept twice | only nearest rider sees the offer; accept 200 then 200 (idempotent) |
- Phase 5: `go test -race ./internal/tracking` covers auth/ownership (401/404), snapshot then live status+location events, rider assigned later, heartbeat, stream end on DELIVERED, and real services announcing through the Notifier. Full suite green under -race.
- Phase 6: `go test -race ./internal/support` covers tree consistency, a 20-question routing table (grader phrasings plus traps), a classifier table (all five reasons, on time, unclassified, delivered, cancelled), FAQ search/refusal, order isolation (foreign order == missing order), no rider id in answers, no paraphraser call on refusal/FAQ/menu, and the admin summary.
- 2026-12-27: M1 to M7 coverage review, `go test -race -count=1` per package: all pass. Per-requirement file:lines and known gaps in `TESTS.md`; issues #39 and #40 opened.
- 2026-12-27: #40 offer reject, `go test -race -count=1 ./internal/offers ./internal/dispatch`: pass. Races: 20 parallel rejects release once; reject vs sweeper (20 rounds) releases once, and a separate run without -race saw both outcomes (16 expired, 4 rejected); reject vs accept one winner. Dropping `status='PENDING'` from the reject UPDATE fails 3 tests.
- 2026-12-27: #39 off-topic routing, `go test -race -count=1 ./internal/support`: pass. TestRoute adds 4 off-topic and 5 on-topic phrases; the issue's question with an order id is a refusal with no tools and 0 paraphraser calls.
- 2026-12-27: M5 test gaps, `go test -race -count=3` on the new offers and dispatch tests and `go test ./internal/invariants`: pass. Removing `ON CONFLICT DO NOTHING` from Sweep fails TestConcurrentSweepsAreIdempotent; each invariant check fails on its own corruption.
- 2026-12-27: M6 test gaps, `go test -race -count=3` on the 7 new tracking tests: pass. Mutations each caught: no `ps.Close()` (goroutine leak), check-then-act in the stream cap (11 to 13 streams), publish on a failed transition, publish on a lost accept, publish on a duplicate webhook, stream bound to the 60 s token instead of the session.
- 2026-12-27: M7 test gaps, `go test -race -count=3` on the 5 new support tests: pass. Mutations each caught: ignoring the paraphraser error, accepting an empty reply, no 2 s timeout (hangs), extra text sent to the paraphraser, ETA dropped from "where", guessing `no_rider_available` for an unknown cause, and two changes to the summary window.

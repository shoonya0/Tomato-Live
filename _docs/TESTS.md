# Test coverage by milestone (M1 to M7)

Where each mandatory milestone is verified, and what is still untested. Checked on 2026-12-27 against `main` at `968a5ab`, plus rows added by later test and fix branches: every test below passes under `go test -race -count=1` with the compose Postgres and Redis. Requirements come from the brief (M1, M2) and the phase rows in `MODULES.md` (M3 = Phase 2 to M7 = Phase 6).

Run everything: `docker compose up -d postgres redis && go test -race ./...`. Paths are repo-relative; line ranges are the test function.

| Milestone | Package(s) | Tests | Result | Open issues |
|---|---|---|---|---|
| M1 Auth, roles, validation, error format | auth, httpx, handlers | 24 | pass | - |
| M2 Order state machine, idempotent create | orders, orders/fsm | 23 | pass | - |
| M3 Payments webhook | payments, payments/signature | 15 | pass | - |
| M4 Locations and presence | riders, geo | 24 | pass | - |
| M5 Dispatch | dispatch, offers, invariants, store/pg | 62 | pass | - (reject added, #40) |
| M6 Tracking (SSE, ETA) | tracking, auth | 24 | pass | - |
| M7 Support | support | 23 | pass | - (off-topic routing fixed, #39) |

## M1 Auth and roles (JWT), input validation, one error format

| File:lines | Test | Verifies |
|---|---|---|
| `internal/auth/auth_test.go:44-50` | TestValidTokenSetsPrincipal | valid HS256 token gives 200 and the principal |
| `internal/auth/auth_test.go:52-61` | TestMissingWrongSecretExpiredAndAlgNoneAre401 | missing, expired, wrong secret, `alg:none`, garbage give 401 `UNAUTHORIZED` |
| `internal/auth/auth_test.go:63-67` | TestRoleMismatchIs403 | wrong role 403; several allowed roles work |
| `internal/auth/auth_test.go:69-73` | TestQueryTokenOnlyWhenAllowed | `?token=` only on routes that allow it (SSE) |
| `internal/auth/auth_test.go:85-104` | TestScopedToken* | stream token opens only its order and is not a session |
| `internal/orders/handler_test.go:94-95` | TestCreateValidation | no token 401; restaurant creating an order 403 |
| `internal/orders/handler_test.go:110-118` | TestGetOrderOwnership | customer, restaurant, admin may view; other customer 404 |
| `internal/orders/fsm/fsm_test.go:10-44` | TestAllowed | which role may make which transition |
| `internal/riders/handler_test.go:68-78` | TestPingOtherRiderForbidden, TestPingWrongRoleForbidden | other rider or customer 403 |
| `internal/offers/handler_test.go:44-48` | TestListOffersOtherRiderForbidden | other rider or customer 403 |
| `internal/support/handler_test.go:146-165` | TestAdminDelaySummary | admin route: customer 403, no token 401, admin 200 |
| `internal/orders/handler_test.go:79-93` | TestCreateValidation | missing key or fields, negative total, bad lat, bad JSON, bad items, trailing junk 400; oversize 413 |
| `internal/riders/handler_test.go:80-85` | TestPingValidation | bad or missing lat/lng 400 |
| `internal/support/handler_test.go:137-143` | TestAskIsolationAndValidation | bad body 400 `VALIDATION_ERROR` |
| `internal/httpx/errors_test.go:28-41` | TestAPIErrorUsesStandardShape | `{"error":{"code","message","request_id"}}` |
| `internal/httpx/errors_test.go:43-55` | TestUnknownErrorBecomes500WithoutLeak | unknown error is 500 `INTERNAL`, no internals |
| `internal/httpx/errors_test.go:57-75` | TestValidationErrorHasDetails | binding error is 400 `VALIDATION_ERROR` |

Gaps: `TestValidationErrorHasDetails` never asserts `details`; no handler test asserts the 403 body is `"code":"FORBIDDEN"`.

## M2 Order state machine and idempotent create

| File:lines | Test | Verifies |
|---|---|---|
| `internal/orders/fsm/fsm_test.go:15-29` | TestAllowed | forward steps by the right role; skipping and going back refused, even for admin |
| `internal/orders/fsm/fsm_test.go:31-39` | TestAllowed | cancel: customer only while PLACED; restaurant at ACCEPTED/READY; never after PICKED_UP |
| `internal/orders/fsm/fsm_test.go:46-50` | TestUnknownStatusRejected | unknown status refused |
| `internal/orders/service_test.go:103-121` | TestIllegalAndUnauthorizedTransitions | `ILLEGAL_TRANSITION`, foreign order `NOT_FOUND`, bad status `VALIDATION_ERROR` |
| `internal/orders/service_test.go:134-156` | TestConcurrentSameTransitionOneWins | 30 goroutines: 1 wins, 29 `ILLEGAL_TRANSITION` |
| `internal/orders/service_test.go:95-101` | TestAcceptUnpaidIsPaymentRequired | unpaid accept `PAYMENT_REQUIRED` |
| `internal/orders/service_test.go:158-169, 230-240` | TestRiderMustBeAssignedToPickUp and others | only the assigned rider picks up |
| `internal/orders/service_test.go:171-184` | TestCustomerCancelOnlyOwnAndOnlyBeforeAccept | own order only, only before ACCEPTED |
| `internal/orders/service_test.go:193-228` | TestCancelFromReadyCancelsJobAndOffer, TestDeliveredReleasesRiderSlot | cancel and delivery release reservations; invariants hold |
| `internal/orders/handler_test.go:120-130` | TestStatusEndpoint | status endpoint over HTTP |
| `internal/orders/service_test.go:39-59` | TestCreateParallelSameKeyMakesOneOrder | 50 goroutines, same key: one order row |
| `internal/orders/service_test.go:63-73` | TestCreateReplayReadsStoredKeyOnly | replay returns the stored order |
| `internal/orders/service_test.go:75-81` | TestCreateSameKeyDifferentBodyIs422 | `IDEMPOTENCY_MISMATCH` |
| `internal/orders/handler_test.go:98-108` | TestReplayReturnsSameOrder | same over HTTP: same id, changed body 422 |

Gaps: allowed transitions for admin (each forward step, cancel at PLACED/ACCEPTED) and restaurant cancel at PLACED have no case; no exhaustive `(from, to, role)` table.

## M3 Payments webhook (Phase 2)

| File:lines | Test | Verifies |
|---|---|---|
| `internal/payments/signature/signature_test.go:24-55` | TestVerify | valid, forged body, wrong secret, stale and future (>300 s), edge 300 s, malformed headers |
| `internal/payments/handler_test.go:42-79` | TestWebhook* | 200 valid; 401 bad signature, stale, missing; other type ignored; missing id 400; amount mismatch 422 |
| `internal/payments/service_test.go:39-48` | TestPaymentMarksPaidManualStaysPlaced | paid, stays PLACED without auto-accept |
| `internal/payments/service_test.go:50-60` | TestAutoAcceptMovesPlacedToAccepted | auto-accept in the same tx, one status event |
| `internal/payments/service_test.go:62-70` | TestCancelledStaysCancelledButPaymentRecorded | cancelled stays cancelled |
| `internal/payments/service_test.go:72-81` | TestDuplicateEventIsNoOp | duplicate event has no effect |
| `internal/payments/service_test.go:83-99` | TestAmountMismatch*, TestUnknownOrderRejected | rejected and not recorded |
| `internal/payments/service_test.go:101-121` | TestParallelSameEventOneEffect | 30 goroutines, same event: one effect |
| `internal/evalhooks/eval_test.go:82` | - | eval restaurants default to `auto_accept=false` |

Gaps: duplicate delivery over HTTP (200 `"duplicate"`), malformed JSON with a valid signature, and the 1 MiB limit (413) are untested. Webhook amount unit is an open question (README, Assumptions).

## M4 Locations and presence (Phase 3)

| File:lines | Test | Verifies |
|---|---|---|
| `internal/geo/geo_test.go:9-17` | TestHaversineMeters | zero, 0.01 deg, Tokyo to Shinjuku, symmetric |
| `internal/riders/locations_test.go:20-38` | TestUpdateThenNearestOrderedByDistance | nearest first, limit k, radius |
| `internal/riders/locations_test.go:41-72` | TestNowIsTheRedisClock, TestUpdateReportsFirstPingOnly, TestLastReturnsLatestPosition | Redis clock, first-ping flag, latest position |
| `internal/riders/locations_test.go:74-101` | TestSweepRemovesSilentRidersOnly, TestPingAfterSweepIsFirstAgain | stale removed, fresh kept, revive |
| `internal/riders/locations_test.go:103-131` | TestConcurrentSweepsReportEachRiderOnce | 8 concurrent sweeps: each rider reported once |
| `internal/riders/locations_test.go:133-154` | TestFreshPingSurvivesSweep, TestOlderTimestampNeverMovesLastSeenBack | fresh ping kept; delayed ping cannot move last-seen back |
| `internal/riders/handler_test.go:95-123` | TestSweepMarksOfflineAndPingBringsBack, TestPingBetweenSweepClaimAndOfflineUpdateStaysOnline | Postgres `online` follows presence |
| `internal/riders/handler_test.go:59-93, 125-130` | TestPing* | 204, self only, rider role, validation, unknown rider 404, lat beyond GEO limit 400 |
| `internal/config/config_test.go:16` | - | offline after 60 s by default |

Gaps: `RunSweeper` loop (`internal/riders/service.go:84-97`) untested; ping-during-sweep is sequenced by hand, not a goroutine race.

## M5 Dispatch (Phase 4)

| File:lines | Test | Verifies |
|---|---|---|
| `internal/offers/offers_test.go:48-64` | TestParallelOffersOneOrderOneLiveOffer | 50 goroutines: one live offer |
| `internal/offers/offers_test.go:67-85` | TestParallelOffersRespectCapacity | capacity 2, 10 parallel offers: 2 |
| `internal/offers/offers_test.go:126-138, 254-269` | TestLateAcceptIsRejectedByDBClock, TestAcceptWaitingOnLockPastDeadlineLoses | late accept `OFFER_EXPIRED` by DB clock, no sweeper needed |
| `internal/offers/offers_test.go:103-123, 140-150` | TestAccept* | repeat accept ok, other rider `NOT_FOUND`, accept after expiry |
| `internal/offers/offers_test.go:164-241` | TestParallelExpireReleasesOnce, TestAcceptVsExpireVsCancelRace, TestCancel*, TestComplete* | reservation released once |
| `internal/store/pg/pg_test.go:32-51` | TestSchemaRejects* | DB rejects a second live offer and reserved over capacity |
| `internal/dispatch/dispatch_test.go:68-93, 207-229` | rider selection tests | nearest, skip full, widen search, skip Redis-only ghost |
| `internal/dispatch/dispatch_test.go:95-176, 233-262` | queue and sweeper tests | backoff, next rider after expiry, rotation, orphan requeue, crashed worker, poison hold |
| `internal/dispatch/dispatch_test.go:179-204` | TestParallelDispatchersNeverDoubleOffer | 6 dispatchers, 40 orders, 40 distinct offers |
| `internal/dispatch/sim_test.go:21-83` | TestSimulationNoDoubleAssignment | 120 orders, 40 riders: all delivered, one accepted offer each |
| `internal/offers/handler_test.go:30-70` | handler tests | list shape, `[]`, 403, accept 200, late 409, unknown 404 |
| `internal/offers/offers_test.go:309-372` | TestReject*, TestAcceptAfterRejectIsNotAvailable | reject releases once and lists the rider in PriorRiders, repeat ok, other rider `NOT_FOUND`, late `OFFER_EXPIRED` (sweeper releases), reject after accept and accept after reject `OFFER_NOT_AVAILABLE` |
| `internal/offers/offers_test.go:375-390` | TestParallelRejectReleasesOnce | 20 parallel rejects: all ok, one release, one event |
| `internal/offers/offers_test.go:393-427` | TestRejectVsExpireReleasesOnce | reject vs sweeper at the deadline, 20 rounds: exactly one releases |
| `internal/offers/offers_test.go:430-455` | TestRejectVsAcceptOneWinner | reject vs accept, 20 rounds: one winner, state matches it |
| `internal/offers/handler_test.go:72-103` | TestRejectEndpoint* | reject 200 and repeat 200, 403, 404, 409 `OFFER_EXPIRED` and `OFFER_NOT_AVAILABLE` |
| `internal/dispatch/dispatch_test.go:264-280` | TestRejectedOfferMovesToNextRider | after reject the sweeper re-offers to the next rider |
| `internal/offers/accept_gaps_test.go:15-43` | TestAcceptWhenOrderMovedOnCancelsOffer, TestAcceptCancelledOfferIsNotAvailable | order moved on: accept cancels the offer, frees the slot, `OFFER_NOT_AVAILABLE`; cancelled offer `OFFER_NOT_AVAILABLE` |
| `internal/offers/accept_gaps_test.go:47-67` | TestParallelAcceptOfOneOfferAssignsOnce | 20 parallel accepts of one offer: all ok, assigned once, one slot |
| `internal/offers/accept_gaps_test.go:71-108` | TestAcceptVsExpireVsCancelRaceChecksErrors | accept vs sweeper vs cancel, 20 rounds, every error checked: order cancelled, nothing live, slot back |
| `internal/dispatch/queue_test.go:43-87` | TestRedisErrorRequeuesJobWithBackoff, TestFailingJobBecomesPoisonAfterMaxErrors | Redis error: job stays QUEUED with 1-5 s backoff and `last_error`; POISON after MaxErrors, held 60 s, not leased or re-queued |
| `internal/dispatch/queue_test.go:91-124` | TestConcurrentSweepsAreIdempotent | 8 parallel sweeps: one queued job per order, each overdue offer expired once |
| `internal/invariants/invariants_test.go:15-70` | TestCheckDetectsEachViolation | each of the 6 invariant checks fails on its own corruption (schema constraints dropped where they would block it) |

Gaps: the original three-way race (`offers_test.go:191-213`) still ignores errors; `accept_gaps_test.go:71-108` is the checked version.

## M6 Tracking (Phase 5)

| File:lines | Test | Verifies |
|---|---|---|
| `internal/tracking/eta_test.go:14-47` | TestETA* | no rider, finished orders, two legs before pickup, shrinks, scale |
| `internal/tracking/track_test.go:104-118` | TestTrackRequiresAuthAndOwnership | 401 without token; foreign or missing order 404 |
| `internal/tracking/track_test.go:180-199` | TestStreamTokenOpensTheStreamViaQuery | stream token: 60 s, own order only |
| `internal/tracking/track_test.go:201-241` | TestTrackSnapshotThenLiveEvents | snapshot, location, status, closes on DELIVERED |
| `internal/tracking/track_test.go:243-265` | TestTrackPicksUpRiderAssignedLater, TestTrackHeartbeat | rider assigned later; heartbeat |
| `internal/tracking/track_test.go:268-285` | TestServicesAnnounceToTheStream | real services publish to the stream |
| `internal/tracking/track_test.go:287-316` | TestTrackStopsFollowingOldRiderAndClosesWhenAccessLost | follows new rider; closes when access is lost |
| `internal/tracking/track_test.go:120-161` | TestTrackClosesWhenTokenExpires, TestTrackCapsStreamsPerUser | closes at token expiry; 11th stream 429 |
| `internal/tracking/gaps_test.go:42-52` | TestETAIsZeroAtDestination | ETA 0 at the drop; at the restaurant only the delivery leg is left |
| `internal/tracking/gaps_test.go:54-83` | TestRolledBackTransitionDoesNotPublish | a tx that fails after its UPDATE rolls back and announces nothing; an illegal transition announces nothing |
| `internal/tracking/gaps_test.go:85-129` | TestAcceptPublishesOnlyWhenItAssigns, TestPaymentPublishesOnlyWhenApplied | late accept, amount mismatch and duplicate webhook announce nothing; success announces once |
| `internal/tracking/gaps_test.go:131-170` | TestParallelStreamsRespectCap | 20 parallel opens by one user: exactly 10 streams, 10 get 429 |
| `internal/tracking/gaps_test.go:172-193` | TestScopedStreamEndsAtSessionExpiry | a 60 s stream token still ends with its 2 s session |
| `internal/tracking/gaps_test.go:195-235` | TestClosedStreamsLeakNoGoroutines | 10 closed streams return their goroutines |

Gaps: none of the recorded ones remain. A stranger gets 404 (intended, see `TRACKING.md`), where `MODULES.md` 5.3 says 403.

## M7 Support (Phase 6)

| File:lines | Test | Verifies |
|---|---|---|
| `internal/support/tree_test.go:10-78` | TestTreeIsConsistent, TestRoute | tree consistent; 30 phrases routed, including off-topic ones with "food", "long" or "slow" (#39) |
| `internal/support/handler_test.go:73-98` | TestAskGraderPhrasings, TestAskMenuPickAndOrderMissing | grader phrasings, menu, asks for order id |
| `internal/support/tools_test.go:17-108` | tools tests | owner-scoped, foreign == missing, no rider id leak, cancel and payment answers |
| `internal/support/delay_test.go:20-81` | TestClassify (16 cases) and others | delay reasons, elapsed vs budget, wording |
| `internal/support/faq_test.go:10-41` | TestFAQSectionsParse, TestSearchFAQ | FAQ parses; off-topic refused |
| `internal/support/handler_test.go:100-116` | TestAskRefusalAndFAQMakeNoModelCall | refusal, FAQ, menu: 0 LLM calls (rule 10) |
| `internal/support/handler_test.go:118-144` | TestAskIsolationAndValidation | foreign order 404, validation 400 |
| `internal/support/handler_test.go:146-177` | TestAdminDelaySummary | admin summary and its access rules |
| `internal/support/handler_test.go:181-188` | TestAskOffTopicWithOrderWordsIsRefused | "how long does food last in the fridge" with an order id: refusal, no tools, 0 LLM calls (#39) |
| `internal/support/gaps_test.go:67-83` | TestParaphraserSeesOnlyTheToolAnswer | the paraphraser gets exactly the tool answer, none of the question (which tries to steer it) |
| `internal/support/gaps_test.go:85-110` | TestParaphraserFailureFallsBackToToolText | model error, empty reply and a hanging call (cut at 2 s) all return the tool text |
| `internal/support/gaps_test.go:112-131` | TestWhereWithRiderPositionGivesETA | with a rider position "where" adds the ETA, and `get_rider_eta` is listed |
| `internal/support/gaps_test.go:133-149` | TestLateWithoutKnownCauseSaysDataDoesNotShowWhy | late with no known cause: "the data does not show why", counted as unclassified |
| `internal/support/gaps_test.go:151-169` | TestDelaySummaryWindow | finished orders count only inside the window; active ones always |

Gaps: none of the recorded ones remain. No production paraphraser exists yet (`Para` is nil by default), so these tests use a fake.

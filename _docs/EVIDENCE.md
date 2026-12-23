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

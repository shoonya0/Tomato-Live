# Progress log

| Phase | Branch | Status |
|---|---|---|
| 0 Scaffold | chore/scaffold | merged (PR #1) |
| 1 Auth + orders | feature/auth-orders | done: pg store, JWT roles, FSM, idempotent create, transitions, eval actors. Redis GEO for eval riders comes in phase 3 |
| 2 Payments | feature/payments | done: HMAC verifier, idempotent webhook, auto-accept, amount check |
| 3 Locations | feature/locations | done: haversine, Redis GEO+last-seen ingest (one pipeline), Nearest, 60 s offline sweeper, POST /riders/:id/location (self only), eval riders placed in GEO |
| 4 Dispatch | feature/dispatch | done: offers (reserve at offer time, accept with DB-clock expiry), leased SKIP LOCKED job worker, 1 s expiry/requeue sweeper, cancel/delivery release, invariants checker, e2e simulation. Opus architect review of the dispatch design still to do |
| 5 Tracking | feature/tracking | done: SSE snapshot/status/location events, ETA, Redis pub/sub after commit, ?token= on the stream route only |
| 6 Support | feature/support | done: decision tree + keyword routing, read-only tools, delay classifier, FAQ with BM25 and refusal, POST /support/ask, GET /admin/delays (see SUPPORT.md) |
| 7 Bonus | feature/bonus-ratelimit | done: Redis Lua token bucket (per user, tighter on support/admin), pure-Go hex grid, 1+1 pooling and surge as dispatch ranking (see DISPATCH.md). Flow A pair offers dropped on Opus advice |
| 8 Sim, docs, deploy | feature/openapi-docs, feature/sim | in progress: /docs (PR #21) and cmd/sim done; deploy files (feature/deploy) done; ADRs, API.md, README done (feature/final-docs); deploy: render.yaml, applied by the user |

Method: TDD (failing test first), code-review-graph for navigation and review.
Design: see the approved plan summarized in ARCHITECTURE.md.

## State (2026-12-23)
- main at 1c5c6e7. Merged: phase 0 scaffold (#1), phase 1 auth+orders (#3), lean skills (#4), phase 2 payments (#5), CI workflow (#6).
- CI (.github/workflows/ci.yml): gofmt, vet, build, `go test -race` against Postgres 16 + Redis 7 service containers on every PR and push to main. Deploys come from Render Blueprint auto-deploy.
- /security-review of phase 2: no high-confidence issues. Note: default webhook secret `whsec_aiopen_r2_test` is brief-mandated; set WEBHOOK_SECRET on any public deploy.
- Open questions for graders: exact POST /api/orders body; webhook `amount` unit (currently compared as major units to the order total).
- Phase 3 merged (#8). Phase 4 on feature/dispatch (see DISPATCH.md).
- Phase 4 merged (#9). Phase 5 on feature/tracking (see TRACKING.md).
- Phase 5 merged (#15). Phase 6 on feature/support (see SUPPORT.md).
- Phase 6 merged (#19). Phase 7 on feature/bonus-ratelimit.
- Phase 7 merged (#20). Phase 8 in slices: /docs (feature/openapi-docs), then cmd/sim, Fly.io deploy, ADRs.
- cmd/sim: `go run ./cmd/sim -riders 100 -orders 300 -duration 2m` against a server with EVAL_ENABLED=true. Last run: 300/300 delivered, 0 double assignments, 0 over capacity, accept latency p50 0.6 s, p95 1.6 s.
- Found by the sim: the pre-auth per-IP bucket (100/s) throttled 100 riders sharing one IP (9790 x 429, 45 orders unassigned). Defaults are now RATE_IP_BURST=3000, RATE_IP_PER_SEC=1500.
- Deploy: nonroot distroless image, .dockerignore, DEPLOY.md. Compose image verified with the sim (20 orders, 0 double). Fly dropped (not free); render.yaml Blueprint added, not yet applied (needs the user's Render account).
- The server loads a `.env` file (cwd or up to three parents) via config.LoadDotEnv; real env vars win; Load() itself stays file-free so tests are hermetic. The Docker image has no .env.
- Eval actors now also return one admin token. Open grader questions answered as documented assumptions in the README.
- Fixed issues #11 (unknown user on create is 401, not 500) and #10 (a ping racing the offline sweep no longer leaves a rider offline).
- Final /code-review found: MarkOffline stopped at the first error (fixed). /security-review of the fix branch: nothing high-confidence.
- Deployed on Render free tier (https://tomato-live-thg1.onrender.com); sim 100 riders / 300 orders on it: 300 delivered, 0 double, 0 over capacity. README documents the 15-minute sleep; _docs/API.md is the evaluator guide.
- Issues #12-#14 and #16-#18 fixed, one branch each: replay reads before writing; presence uses Redis TIME; eval actors place riders inside the tx; SSE ends at token expiry, is capped at 10 per user, and has a 60 s single-order stream token (POST /orders/:id/track-token; ?token= still accepts the session JWT for compatibility).
- Fixed #40: POST /api/riders/:id/offers/:offerId/reject (conditional UPDATE, releases once, sweeper re-offers to the next rider).
- Fixed #39: off-topic questions with "food"/"meal"/"package" or "long"/"slow" are refused (no tools, no LLM call).
- Next: submit. Optional: starter plan for the graded run, the one ~33 s accept outlier.
- Deferred review items: a failed offline UPDATE after a sweep leaves online=true (harmless, Redis is the presence source).

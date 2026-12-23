# Progress log

| Phase | Branch | Status |
|---|---|---|
| 0 Scaffold | chore/scaffold | merged (PR #1) |
| 1 Auth + orders | feature/auth-orders | done: pg store, JWT roles, FSM, idempotent create, transitions, eval actors. Redis GEO for eval riders comes in phase 3 |
| 2 Payments | feature/payments | done: HMAC verifier, idempotent webhook, auto-accept, amount check |
| 3 Locations | feature/locations | todo |
| 4 Dispatch | feature/dispatch | todo |
| 5 Tracking | feature/tracking | todo |
| 6 Support | feature/support | todo |
| 7 Bonus | feature/bonus | todo |
| 8 Sim, docs, deploy | feature/sim-docs-deploy | todo |

Method: TDD (failing test first), code-review-graph for navigation and review.
Design: see the approved plan summarized in ARCHITECTURE.md.

## State (2026-12-23)
- main at c7a8bc5 (phases 0-1 merged). PR #5 (phase 2 payments) open, not merged; /security-review found no high-confidence issues.
- Open questions for graders: exact POST /api/orders body; webhook `amount` unit (currently compared as major units to order total).
- Next: phase 3 (feature/locations): Redis GEO ingest, 60 s offline sweeper, nearest query, eval riders into GEO.
- Deferred review items: wasted INSERT on idempotent replay; valid token for unknown user returns 500 (FK 23503); cancel of READY order must release job/offers/reservation (phase 4).

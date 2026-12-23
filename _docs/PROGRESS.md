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

# Architecture

One Go binary (Gin) with modules under `internal/`. Postgres is the source of truth; Redis holds rider GEO, pub/sub for live tracking and rate limits.

- Dispatch is asynchronous: READY inserts a `dispatch_jobs` row in the same transaction; workers claim jobs with `FOR UPDATE SKIP LOCKED`. HTTP handlers never dispatch.
- No double assignment: partial unique index `offers_one_live_per_order` plus atomic capacity reservation (`riders.reserved`). See DISPATCH.md (written with phase 4).
- Money is integer minor units.

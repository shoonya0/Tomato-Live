---
name: dispatch-review
description: Checklist for reviewing offers, accept, cancel, sweeper and pair-offer code in TomatoLive before a PR.
---
Check each item against the diff and report violations with file:line:
- Only `internal/offers` touches `offers` or `riders.reserved`.
- Each release uses `UPDATE ... RETURNING` and decrements only for changed rows.
- Accept path: lock order (`FOR UPDATE`), offer UPDATE with `status='PENDING' AND expires_at>now()`, order UPDATE with `rider_id IS NULL AND status='READY'`; on 0 rows the offer is cancelled and released.
- Expiry, backoff and `run_at` use the DB clock.
- Lock order is orders (ascending id), offers, riders; no network I/O under locks.
- Cancel from READY releases pending and accepted offers; DELIVERED releases once.
- Pair offers: one row per order sharing `group_id`; all-or-nothing accept; sibling accept is idempotent.
- Race tests exist for every claim, run with `-race`.
Opus at high effort is recommended for this review only after asking the user.

Scope the review to the branch diff (`git diff origin/main...HEAD`). Triage findings as Critical, Important or Minor, then follow `apply-review`. Suggest `/code-review` (and `/security-review` for auth or webhook code) before the PR.

---
name: debug-race
description: Root-cause process for flaky, racing or deadlocking tests and double-assignment bugs in TomatoLive.
---
1. Reproduce with `go test -race -count=20 ./<pkg>`; keep the failing output.
2. Check the project concurrency rules 1-6 in CLAUDE.md against the code path first (single writer of offers, conditional UPDATE, DB clock, lock order, no I/O under locks).
3. Form one hypothesis, test it minimally (log the SQL, check RowsAffected, inspect `pg_locks`), change one thing at a time.
4. Fix at the source and add the failing race test first. No sleeps as fixes.
5. After 3 failed fixes stop: the design is suspect. Tell the user, and propose an Opus review at xhigh (ask first).

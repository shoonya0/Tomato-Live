---
name: tdd
description: Test-first loop for every TomatoLive submodule. Use before writing any production code.
---
1. Pick the submodule from _docs/MODULES.md and write its listed first failing tests.
2. Run them and confirm they fail for the right reason (not a compile error you typo'd).
3. Write the minimum code to pass; run the full package, then `go test ./...`.
4. Refactor with tests green. Scaffold code (config, wiring) may be tested right after, but behaviour code never.
5. Concurrency tests use real Postgres/Redis under `go test -race`; do not mock the DB there (see `race-test`).
6. Commit only when `go vet ./...` and the tests pass.

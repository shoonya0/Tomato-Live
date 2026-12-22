---
name: verify
description: Verify before saying done, fixed or passing. Use before every completion claim, commit or PR.
---
Run these in the same turn and read the output and exit codes. Never claim success from memory or from a subagent's report:
1. `go vet ./...` and `go test -race ./...` (or the package under change).
2. `internal/invariants` check after integration tests: no double ACCEPTED, `reserved <= capacity`, `reserved` equals live offers.
3. `git diff --stat` and `git status --short`: only intended files, nothing left behind.
4. Append one line per guarantee to _docs/EVIDENCE.md: command, result, date. The walkthrough answers cite this log.
If a check could not run (for example Docker is down), say so; do not call it verified.

---
name: right-size
description: Keep code the right size: no over-engineering, no sprawl. Use while writing code and before every commit or PR.
---
Build exactly what the current submodule's failing tests and _docs/MODULES.md require, nothing more, nothing less.

Do not over-engineer:
- No interface, generic, factory or config knob without a second real user or a test that needs the seam (the LLM client and the clock-free pure packages are the planned seams).
- No cache, queue, counter or abstraction layer that the plan marks "not built now" (cache stampede protection, Redis pool sets, INCR counters).
- No bonus code (Phase 7) before the mandatory phases pass; cut bonus from the bottom first.
- Prefer a plain function and a SQL statement over a framework or pattern.

Do not over-expand:
- One package per submodule in MODULES.md; no new top-level packages or files for a single function.
- No speculative fields, endpoints, env vars or error codes; add them when a test needs them.
- No drive-by refactors or formatting churn in unrelated files; unrelated bugs go to an issue draft.
- Docs stay short: update the existing file (PROGRESS, MODULES, DISPATCH) instead of adding new ones.

Never trade away safety to stay small: the concurrency rules in CLAUDE.md (single writer of offers, conditional UPDATEs, DB clock, lock order) are the minimum, not extras.

Before a commit: re-read the diff and delete anything no test or requirement needs; then run `/simplify` for a reuse and efficiency pass and re-run `verify`.

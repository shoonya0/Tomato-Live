---
name: apply-review
description: Handle code-review findings (from /code-review, subagents or humans) without breaking invariants.
---
1. For each finding, check it against the actual code first; note if it is wrong.
2. Push back with evidence (test, SQL, file:line) when a "fix" would break CLAUDE.md rules 1-7.
3. Fix Critical and Important findings with a test first; list Minor ones.
4. Re-run `verify` after applying.

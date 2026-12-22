---
name: lean-review
description: Review a TomatoLive change (branch or diff) for correctness, safety, load, tests and unneeded code. Reports only. Use before a PR next to /code-review. (Adapted from the MIT-licensed DietrichGebert/ponytail ponytail-review idea.)
---
1. Understand first: read the diff plus its callers (`git diff origin/main...HEAD`); grep callers when a signature changes; use `code-review-graph impact` for blast radius.
2. Check: logic and boundary values, safety (auth, ownership, input), behaviour under load and concurrency (CLAUDE.md rules 1-7), risky code without a test, speed, and every line needed (no code that no test or MODULES.md item requires).
3. Report only what you can show with a failing case or file:line.
4. Output: "What this change does", findings as Must fix / Should fix / Nice to have, each with What / Problem / Fix / If we skip it, then "Verdict: Ship." or "Verdict: fix N first." and "Not checked:".
Then follow `apply-review` for fixes.

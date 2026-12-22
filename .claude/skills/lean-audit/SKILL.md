---
name: lean-audit
description: Whole-repo audit for bloat and risk in TomatoLive. Use before a phase PR or when the code feels bigger than the plan. Reports only; changes no code. (Adapted from the MIT-licensed DietrichGebert/ponytail ponytail-audit idea.)
---
1. Map first: read README, CLAUDE.md, _docs/MODULES.md, entry points and tests. State the assumed load (about 10 orders/s peak, 3-5k riders pinging every 5 s).
2. Look for, in this order: Bug, Risk (concurrency rules 1-7 in CLAUDE.md), Scale, Missing test, Speed, Lean (delete, reuse stdlib or an existing package, YAGNI, merge, split).
3. Before reporting: each finding needs a concrete failing case or a file:line; grep before calling code unused; propose the smallest fix, preferring deletion; no style opinions.
4. Output in plain English: "What this repo does", then Must fix / Should fix / Nice to have (numbered, max 20), then "Verdict:", an optional "Lean:" line and "Not checked:".
Use `right-size` rules to judge what is bloat; never recommend removing a concurrency safeguard.

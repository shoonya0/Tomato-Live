---
name: phase-plan
description: Turn one phase of _docs/MODULES.md into a short task list before coding it.
---
1. Create _docs/plans/<phase>.md from the phase's submodule table.
2. One task per submodule: files, signatures, the failing tests to write, the check to run. Each task is one action: test, run (red), implement, run (green).
3. Order by the Deps column. Note the branch name and the PR title. No commit steps in the plan; commits follow the global git rules.
4. Keep it under about 60 lines; update _docs/PROGRESS.md when the phase ends.

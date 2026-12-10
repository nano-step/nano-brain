# Harness override (R7)

Pre-merge gate 3.12 fails on docs/evidence/fix-embedding-insert-race/smoke-e2e-fix-embedding-insert-race.md (no curl command or HTTP response). That file belongs to an earlier, unrelated change and is not touched by this PR, which only adds a test and its evidence. The PR is created with an [HARNESS-OVERRIDE] reason for that single pre-existing failure; every other pre-merge check that ran passed or was skipped.

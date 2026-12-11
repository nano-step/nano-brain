# Self-review: #764 multi-cwd segmentation

## Actions Taken

- Read the full diff for wrong-workspace paths: boundary windows, cwd-less records, duplicate roots, relative cwds, deleted directories, symlinked roots.
- Found and fixed a regression in my own attributor refactor (deleted cwd under a symlinked temp root stopped resolving); ancestors are canonicalized one by one.
- Replaced a per-ancestor scan of every registered workspace with a case-folded root index after estimating the cost against a database with hundreds of workspaces.
- Ran the unit, integration and smoke:e2e suites on nanobrain_test and port 3199, then had a separate reviewer agent review the commit (review-764-multi-cwd-segmentation.md).

## Files Changed

internal/harvest/claudecode.go, claudecode_discovery.go, claudecode_segments.go, AGENTS.md, tests under internal/harvest, openspec/changes/feat-764-multi-cwd-segmentation, docs/evidence/feat-764-multi-cwd-segmentation.

## Findings Summary

- No critical or major finding open. The independent review found four MEDIUM cache and performance issues, all fixed with tests.
- Privacy: provenance metadata and logs carry counts and line ranges only; an integration test asserts alpha's metadata contains no beta path, name or hash.

## Resolution Status

All findings resolved or accepted with a recorded reason (design.md section 9).

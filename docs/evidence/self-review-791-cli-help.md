# CLI help (#791)

## Actions Taken

Checked the dispatch order, argument handling, error streams and calls
to stateful commands. Verified the six reviewed Go files before staging.

## Files Changed

`main.go` routes help before logger setup. `help.go` resolves topics and
prints usage. `bench.go` accepts an output writer and `ops.go` lists the
help forms. `help_test.go` and `help_resolve_test.go` cover dispatch and
argument parsing.

## Findings Summary

`init --help` used to enter the handler and fail. The new binary prints
usage without touching the workspace. A loopback counter saw no requests
even with `init --root "$ROOT" --force --help`.

## Resolution Status

No blocking findings. See the [CLI smoke report](smoke-e2e-791-cli-help.md)
for results and limitations.

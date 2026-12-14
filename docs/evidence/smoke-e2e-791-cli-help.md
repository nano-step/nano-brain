# CLI help without running commands (#791)

Before the change, `init --help` returned `unknown flag: --help` and
`init -h` returned `unexpected argument: -h`. Both logged command startup
and exited 1. `help init` and `help collection add` printed global usage.

The rebuilt CLI passed 180 isolated black-box checks: three help forms
for 34 commands and 21 nested paths (including aliases), six root forms
and nine invalid topics. The sandbox blocked network access, writes
outside the temporary directory and signals to unrelated processes.
The checks also failed on action logs, temporary home or working directory
changes, external tool calls and surviving child processes.

```console
$ nano-brain init --help
Usage: nano-brain init [--root <path> [--workspace <name>] [--force] [--json]]
       nano-brain init --yes
       nano-brain init -- <agent>
```

The CLI returned 0. `stop -h` and `help collection add` also returned
their own usage and exited 0. No application server was needed. The
subprocess tests use a loopback HTTP test server to detect unwanted calls.

I also pointed the standalone binary at a local request counter. I checked
that it was listening before testing help:

```console
curl -sS -i http://127.0.0.1:3199/api/status
HTTP/1.0 418 I'm a Teapot
```

The 418 was the counter's deliberate response to the control request.
`init --root "$ROOT" --force --help`, `status -h` and `help workspaces remove`
all exited 0 with empty stderr. Together they sent zero additional requests
and left the temporary directory empty.

`go build ./...` and `go vet ./cmd/nano-brain` succeeded. The uncached
short race suite passed in 35 packages and the integration race suite
passed in 37 packages using `nanobrain_test`.

## Independent review

The reviewer recommended MERGE for the six CLI files at fingerprint
`c34bd4e1`. The additional 41 resolver cases and 11 isolated subprocess
checks passed. The reviewer confirmed that help runs before logging,
configuration and dispatch. This is a local review, not a release.

Use `-h` or `--help`, not `-help`, after a command. For workspace
subcommands put the verb before flags, e.g. `workspaces current --json`.
The existing workspace dispatcher treats a leading `--json` as list mode.

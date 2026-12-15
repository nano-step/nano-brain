# Migration startup smoke (#793)

I built the CLI and started it with an isolated home and a fresh schema
in `nanobrain_test` with its own Goose version table. The server logged
eight `00030:` progress messages and reached schema version 34.

```console
curl -sfi --max-time 3 http://127.0.0.1:3199/api/status
HTTP/1.1 200 OK
```

I stopped the test process after the check. See the [data and locking
tests](issue-793-normalization.md) for the populated upgrade.

# CLI help review (#791)

Reviewer: independent CLI verifier A8C8381C
Review Verdict: PASS

The reviewer compared the six Go files against the command parsers and
ran 41 additional resolver cases and 11 isolated subprocess checks.
All passed. The review found no blocking issues. The supported command
flags are `-h` and `--help`, not `-help`. Workspace verbs precede flags.

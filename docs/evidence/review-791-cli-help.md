# CLI help review (#791)

Reviewer: independent CLI verifier A8C8381C
Review Verdict: PASS

The reviewer compared the six Go files against the command parsers and
ran 41 additional resolver cases and 11 isolated subprocess checks.
All passed. The review found no blocking issues. The supported command
flags are `-h` and `--help`, not `-help`. Workspace verbs precede flags.

## PR #794 follow-up

Independent reviewer a6139571 passed the literal argument diff `4f19f2f5`
on `927b452`. The 32 focused subprocess cases passed, including comparison
of the hash against the literal input and exact HTTP request content.
The rebuilt CLI also passed all 180 sandbox cases and both uncached race
suites (35 short and 37 integration packages). `auth hash` now rejects
extra arguments rather than silently using only the first one.

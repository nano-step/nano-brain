# Migration 30 review

Reviewer: independent storage reviewer b905495d
Review Verdict: PASS

Static comparison found no blocking differences in the final schema,
deduplication, views or triggers. Readers can delay the final swap and
transactions that upgrade from reading to writing can require a retry.
The reviewer did not run the integration tests. See the separate
[validation results](issue-793-normalization.md).

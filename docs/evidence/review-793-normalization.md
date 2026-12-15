# Migration 30 review

Reviewer: independent storage reviewer b905495d
Review Verdict: PASS

Static comparison found no blocking differences in the final schema,
deduplication, views or triggers. Readers can delay the final swap and
transactions that upgrade from reading to writing can require a retry.
The reviewer did not run the integration tests. See the separate
[validation results](issue-793-normalization.md).

## Cutover follow-up

The PR review identified an opposite-order read deadlock. The regression
test hit SQLSTATE 55P03 reading chunks on the original PR, then passed
three times under the race detector with the retry loop. Independent
reviewer 2411d8d2 found no blocking defects. A separate lock probe measured
55P03 after 153 ms with a 150 ms lock timeout and after 5.002 seconds with
the default. A 200 ms statement timeout interrupted the retry with 57014.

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
three times under the race detector with the retry loop. A second review
found the initial NOWAIT solution let later readers jump the queue.
The queued version passed both read orders and the incoming reader test
three times under the race detector. A 325 ms lock timeout raised 55P03
after 329 ms. The default now has a five-minute upper bound to cover
indirect wait cycles identified by independent review. The full five
minutes were not timed.

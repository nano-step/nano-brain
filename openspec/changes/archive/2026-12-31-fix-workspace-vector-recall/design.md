## Context

Measured read-only on a database with 1.2M vectors and 14 workspaces, 18 questions per workspace, recall@20 against an exact scan. Latencies are medians and come from a busy machine.

| Embeddings | Before | Iterative index scan | Exact query (prepared, automatic plan) |
|---|---|---|---|
| 339k | 0.32 | 0.86, 9 ms | not measured |
| 150k | 0.14 | 0.91, 15 ms | not measured |
| 113k | 0.49 | 0.89, 10 ms | 1.00, 709 ms |
| 34k | 0.04 | 0.86, 37 ms | 1.00, 213 ms |
| 32k | 0.18 | 0.93, 115 ms | 0.99, 165 ms |
| 27k | 0.17 | 0.89, 91 ms | 1.00, 147 ms |
| 19k | 0.07 | 0.28, 166 ms | 0.99, 79 ms |
| 15k | 0.05 | 0.85, 46 ms | 0.97, 48 ms |

## Decisions

1. **`relaxed_order` over `strict_order`.** It found more rows in every workspace measured, at equal or lower latency. The outer sort restores the order.
2. **Exact scan up to 30,000 embeddings.** The 19k workspace stays at 0.28 with iterative scans. Raising `max_scan_tuples` and `scan_mem_multiplier` reached 0.81 but took almost 5 seconds.
3. **Go picks the query.** One SQL statement with both branches took 14 seconds under a generic plan, because the planner dropped the HNSW index.
4. **Correlated subquery and `LATERAL ... LIMIT 1` in the exact query.** With plain joins the planner misjudged the workspace size and took 2 to 8 seconds.
5. **`AfterConnect` instead of a startup parameter.** PgBouncer rejects unknown startup parameters. With PgBouncer in transaction mode the setting may not reach the connection that runs the search, so it needs a direct connection or session pooling. If the `SET` fails, the server logs a warning and starts anyway.

## Risks

- The setting needs pgvector 0.8. On older versions it has no effect, and workspaces above 30,000 embeddings behave as before.
- Every workspace search runs one extra count, capped at 30,001 index entries (median 2 to 7 ms with a cap of 50,001).
- Searches in all workspaces also skip orphaned vectors (#722) better, but those still take space.

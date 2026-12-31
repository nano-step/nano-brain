# Embedding model benchmark on Vietnamese sessions (2026-12-30, updated 2026-12-31)

**Decision proposed:** switch `nomic-embed-text` to `embeddinggemma` (local Ollama, 768-d, no schema change), then re-embed. Do not re-embed with the current model.

## Measured
Pool: 1,244 real session chunks, one per document. 32 hand-written paraphrased Vietnamese questions, 400 English sentences. Hybrid = BM25 (AND, then OR fallback) + vector, RRF k=60. Input cut at 3,000 chars. Pool simulation, not the live server.

| Model | Dim | VI hybrid @5 | VI vector @5 | VI no-diacritics hybrid @5 | EN vector @5 | docs/s |
|---|---|---|---|---|---|---|
| nomic-embed-text (current) | 768 | 0.41 | 0.19 | 0.41 | 0.51 | 21.4 |
| embeddinggemma | 768 | 0.88 | 0.78 | 0.59 | 0.58 | 15.1 |
| embeddinggemma + task prefix | 768 | 0.84 | 0.94 | 0.59 | 0.61 | 15.7 |
| nomic-embed-text-v2-moe | 768 | 0.91 | 0.81 | 0.47 | 0.57 | 17.7 |
| bge-m3 | 1024 | 0.88 | 0.84 | 0.25 | 0.57 | 8.3 |

Rows without "task prefix" send plain text, as the server does. nomic-embed-text with its task prefixes scored 0.44 (VI hybrid @5), so the prefixes don't explain the gap.

BM25 alone: 0.53 with diacritics, 0.19 without. n=32. With diacritics, the gaps between the three new models are within noise and the gap to the current model is not. Without diacritics, bge-m3 does worse than the current model, and embeddinggemma does best.

## Other findings
- 575,617 of ~1.2M stored vectors are referenced by no chunk, and no code deletes them (#722).
- `search.bm25_language` is parsed but never applied.
- Vector search does not filter by model, so a half-finished switch mixes vector spaces.
- Ollama Cloud: no embedding model in its public model list; no free cloud tier on the pricing page. Not tested with an account.

## Live vector recall (2026-12-31)
Main cause is not the orphans: HNSW returns 40 candidates (default `hnsw.ef_search`) from all workspaces, and the workspace filter runs afterwards. No code set `ef_search` or `iterative_scan`. Fixed in #812, released as v2026.12.3101.

- Live `/api/v1/vsearch`, 8 workspaces x 10 queries, 20 requested: 77 of 80 returned fewer than 20, 44 returned none.
- Of 720 HNSW candidates (18 queries), 125 (17%) were orphans.

Recall@20 against an exact scan, 18 queries, read-only SQL:

| Embeddings in workspace | Before #812 | iterative relaxed | p50 before / relaxed / exact |
|---|---|---|---|
| 339k | 0.32 | 0.86 | 9 / 9 / not measured |
| 150k | 0.14 | 0.91 | 6 / 15 / not measured |
| 113k | 0.49 | 0.89 | 6 / 10 / 709 ms |
| 34k | 0.04 | 0.86 | 6 / 37 / 213 ms |
| 32k | 0.18 | 0.93 | 9 / 115 / 165 ms |
| 27k | 0.17 | 0.89 | not measured / 91 / 147 ms |
| 19k | 0.07 | 0.28 | 5 / 166 / 79 ms |
| 15k | 0.05 | 0.85 | 4 / 46 / 48 ms |

The exact times are for the prepared query that #812 ships.
Workspaces with at most 30,000 embeddings now use the exact scan. After installing v2026.12.3101, 65 of 65 live searches in the 13 workspaces that have enough data returned all 20 rows.

Orphans still cost space: 591,184 unreferenced blobs hold 6.3 GB of raw text.

The model benchmark above used brute-force search, so it does not include this problem.

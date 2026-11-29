# Real-data E2E evidence — Claude/CCS harvesting

Date: 2026-11-29  
Code: branch `kokorolx/feat-harvest-ccs-claude-codex-switch-support-ses`, commit `fba0de124551b17a19f19c64bebfb329f889ac3d`  
Labels: **W1** and **W2** are the two real registered workspace roots. Real workspace names, paths, and hashes are intentionally omitted.

## Verdict

**PASS for the exercised scope.** Zero-config detection found the real Claude/CCS inventory through read-only symlinks, the four symlinked CCS profile `projects` paths were deduplicated to one physical projects directory, cwd-bearing multi-directory transcripts were skipped fail-closed, exact-root single-cwd transcripts were ingested into the correct workspace, and harvested content was visible through BM25. No cross-workspace attribution violations were found.

Important caveats are listed in [Findings and limitations](#findings-and-limitations): nested subagent transcripts are outside the harvester's direct-file scan, the single-cwd-mismatch branch had no candidate in the current real inventory, and a non-fatal startup backfill SQL error exists.

## Isolation and setup

- Binary built with `CGO_ENABLED=0 go build -o /tmp/nb-e2e-real/nano-brain ./cmd/nano-brain`.
- Isolated `HOME`: `/tmp/nb-e2e-real/home`.
- `<isolated-HOME>/.ccs` and `<isolated-HOME>/.claude` were symlinks to the real stores. No files were written beneath either symlinked store by the test setup.
- Isolated PostgreSQL database: `nb_e2e_real` (dropped/recreated before the run; intentionally left in place after the run).
- Test server port: **3199**. The pre-existing real daemon on port **3101** was only observed and remained listening.
- Effective harvester config: `harvester.claudecode.enabled: true`, `session_dir: ""`, `session_dirs: []` — the zero-config path.
- Embeddings and summarization were disabled, so this exercised raw fallback persistence plus BM25.
- The schema has no independent `watcher.enabled` switch. `server.serve_only` could not be used because it also disables harvesting. The nearest effective isolation was `watcher.exclude_patterns: ["*"]`; registration returned quickly and the final database contained only harvested `sessions` documents, no code-file documents. The watcher process itself still ran and attached root watches.
- CLI adaptation: the global config flag must precede the subcommand in this binary. Working form: `nano-brain --config /tmp/nb-e2e-real/config.yaml serve`. Putting `--config` after `serve` is rejected as an unknown serve flag.

## A. Detection and symlink dedupe

Startup logged three raw zero-config patterns:

1. `<isolated-HOME>/.claude/projects`
2. `<isolated-HOME>/.ccs/instances/*/projects`
3. `<isolated-HOME>/Library/Application Support/Claude/projects`

`/api/status` expanded the CCS glob to six concrete spelling entries: the normal Claude projects dir, four CCS profile projects paths, and the non-existent macOS application-support candidate. Resolving those entries independently showed:

- the four CCS profile `projects` entries all resolved to **one shared physical projects directory**;
- the normal Claude projects entry resolved to a **separate physical projects directory**;
- the application-support candidate did not exist;
- therefore there were exactly **two existing physical base directories**, not five spelling entries.

Manual-harvest leaf cycles numbered exactly **4** per run: two workspaces × two physical base directories. Without CCS symlink dedupe there would have been **10** leaf cycles: two normal-Claude leaves plus two workspaces × four profile spellings.

The outcome count also proves single scanning: first manual harvest processed `86 + 123 + 0 = 209` files. The measured unique top-level inventory was 209 files. Scanning four duplicate CCS spellings as independent roots would have produced 740 outcomes (708 CCS outcomes plus 32 normal-Claude outcomes).

## B. Point-in-time inventory and harvest counters

The scan-time top-level inventory in the two real workspace leaves was 209 direct `.jsonl` files / 961,513,016 bytes. The transcripts are live/mutable; byte totals can shift while the test runs.

| Source leaf | Exact-root single-cwd | Multi-cwd | No cwd | Total files |
|---|---:|---:|---:|---:|
| CCS / W1 | 50 | 100 | 2 | 152 |
| CCS / W2 | 10 | 13 | 2 | 25 |
| normal Claude / W1 | 14 | 10 | 0 | 24 |
| normal Claude / W2 | 8 | 0 | 0 | 8 |
| **Total** | **82** | **123** | **4** | **209** |

Harvest cycles:

| Cycle | Harvested | Skipped | Errors | Measured duration |
|---|---:|---:|---:|---:|
| startup, before workspace registration | 0 | 0 | 0 | immediate |
| first manual `POST /api/harvest` | 86 | 123 | 0 | **14.149 s** |
| second manual `POST /api/harvest` | 0 | 209 | 0 | **7.180 s** |

First-manual leaf-cycle breakdown:

| Leaf cycle | Fallback harvested | Skipped | Errors | Interpretation |
|---|---:|---:|---:|---|
| 1 | 52 | 100 | 0 | CCS / W1: 50 exact + 2 cwd-less harvested |
| 2 | 12 | 13 | 0 | CCS / W2: 10 exact + 2 cwd-less harvested |
| 3 | 14 | 10 | 0 | normal Claude / W1 |
| 4 | 8 | 0 | 0 | normal Claude / W2 |
| **Total** | **86** | **123** | **0** | 209 total outcomes |

The second run's `0 harvested / 209 skipped` confirms presence-based dedupe for the 86 already-ingested sessions. The 123 multi-cwd files are reconsidered and skipped again because there is no persistent negative cache.

## C. Multi-cwd fail-closed proof

Three real W1 CCS sessions were independently verified by scanning their first 400 lines. Each had at least two distinct top-level `cwd` values in those first 400 lines:

| Session ID | Distinct cwds in first 400 lines | Distinct cwds in full file | Harvest log result | DB rows in either workspace |
|---|---:|---:|---|---:|
| `02f4baa4-b094-4a40-b54b-fd8f6647d741` | 2 | 2 | skipped as multi-cwd | 0 |
| `504614ac-8bc0-4397-931f-da013c163f91` | 2 | 2 | skipped as multi-cwd | 0 |
| `f6ab00b7-ef99-4eac-a18a-55b782f8b147` | 2 | 2 | skipped as multi-cwd | 0 |

The server log contains the warning `skipping session spanning multiple distinct working directories` for all three IDs. A post-harvest database join found none of the three source paths in either workspace.

## D. Positive ingestion and BM25 proof

| Workspace | Session ID | Transcript cwd proof | Correct workspace? | Wrong workspace? | BM25 query string | BM25 result |
|---|---|---|---|---|---|---|
| W1 | `c06115bc-4efc-4600-9673-f4d83db6d5f7` | exactly one cwd, equal to W1 root | yes | no | `giftcardmarkuppercent` | target present; 6 chunk hits; cross-workspace query returned 0 |
| W2 | `4f3b5594-787a-4f0b-91a5-34dd4d270fa5` | exactly one cwd, equal to W2 root | yes | no | `opendesign` | target present; 1 chunk hit; cross-workspace query returned 0 |

Both documents are in collection `sessions`, tagged `claude_code`, `session`, `fallback`, with metadata `fallback: true`.

## E. Cross-contamination check

All 86 ingested Claude session IDs were mapped back to the independently scanned transcripts:

| Workspace | Exact-root single-cwd docs | cwd-less legacy docs | Total ingested | Attribution violations |
|---|---:|---:|---:|---:|
| W1 | 64 | 2 | 66 | 0 |
| W2 | 18 | 2 | 20 | 0 |
| **Total** | **82** | **4** | **86** | **0** |

For every cwd-bearing ingested document, the transcript's single canonical cwd was exactly the root of the workspace that received it. No W1 document came from a W2 cwd and no W2 document came from a W1 cwd. The two BM25 cross-checks also returned zero hits for the other workspace.

## F. Totals, duration, errors, and process state

- Claude documents: **86**
- Distinct Claude `source_path` values: **86**
- Duplicate Claude `source_path` rows: **0**
- Documents per workspace: W1 **66**, W2 **20**
- Chunks per workspace: W1 **1,885**, W2 **1,900**; total **3,785**
- Document content bytes (rendered markdown, not raw transcript bytes): W1 **2,217,858**, W2 **1,977,026**
- Chunk content bytes: W1 **2,707,473**, W2 **2,675,595**
- Database size after harvest: **31 MB** (`32,372,403` bytes in the final PostgreSQL measurement)
- Harvest errors: **0** on both manual runs
- Log entries at error/fatal/panic level: **0**
- Process RSS examples: about 15.6 MiB before harvest, about 15.0 MiB in the final idle sample; transient post-harvest RSS noise was higher but not sustained. This is not a formal memory-leak proof, but no monotonic resident-memory growth was observed.
- Test server was left running as requested: PID `67370`, port `3199`.
- Real daemon check at the end: port `3101` still had its original listener.
- Database `nb_e2e_real` was left intact as requested.

## Findings and limitations

1. **Nested subagent transcripts are not harvested.** The real leaves contained approximately 332 nested `.jsonl` files / 901 MB under session subdirectories (mostly `subagents/`), in addition to the 209 direct top-level files. `internal/harvest/claudecode.go` uses `os.ReadDir` on the leaf and skips directories, so these nested transcripts are never considered. If the product expectation is “all Claude/CCS session transcripts,” this is a real coverage gap; if subagents are intentionally out of scope, that boundary should be documented.

2. **The single-cwd-mismatch branch had no real candidate in these leaves.** In the current top-level inventory there were zero `mismatch_single_cwd` files: every non-exact cwd appeared in a multi-cwd transcript. No transcript in these two leaves carried a `/home/team/...` cwd; a recursive filename-only grep across the leaf trees also found zero `/home/team` occurrences. Therefore the run strongly proved multi-cwd fail-closed behavior and exact-root positive validation, but did **not** exercise the separate branch `len(cwds)==1 && cwd != workspace` with real data.

3. **Non-fatal startup backfill bug observed.** On a freshly migrated schema, startup logged `session ticket tag backfill failed — continuing without backfill` with `ERROR: column "content" does not exist (SQLSTATE 42703)`. `internal/harvest/migration.go` queries `SELECT id, content, tags FROM documents`, but the normalized schema stores document content through `content_blobs`/`blob_id`. This did not affect harvest counts or search visibility, but it is a real runtime bug outside the Claude attribution logic.

4. **Watcher cannot be independently disabled.** The only global worker kill switch is `server.serve_only`, and it disables harvesting too. The test used a universal exclude pattern as an effective no-index configuration, but the watcher goroutine and fsnotify root watches still existed.

5. **Repeated skipped multi-cwd work is measurable.** The second harvest still re-read/re-processed all 209 outcomes and reported every previously valid document plus every invalid multi-cwd transcript as skipped. The 7.18 s second runtime was small here because the positive documents are presence-skipped before parsing; nevertheless, invalid multi-cwd transcripts have no persistent negative cache and will be reparsed every cycle.

6. **CLI flag shape is easy to get wrong.** `nano-brain serve --config <path>` fails because `serve` accepts only `-d`, `--unsafe-no-auth`, and `--serve-only`; the config flag must precede the subcommand.

## Artifact locations

Scratch artifacts are under `/tmp/nb-e2e-real/`, including the unredacted server log, scan data, validation outputs, and this redacted evidence file. The test server was later stopped before reusing port `3199` for the complementary non-shared multi-profile E2E below.

---

# Complementary E2E — non-shared multi-profile CCS stores

Date: 2026-11-29  
Scope: real server on port `3199`, isolated HOME `/tmp/nb-e2e-nonshared/home`, isolated PostgreSQL database `nb_e2e_nonshared`, physically separate (non-symlinked) CCS profile directories (`profile_a`, `profile_b`, and post-startup `profile_c`) plus real workspaces `ws1`/`ws2` under `/tmp/nb-e2e-nonshared/workspaces/`.

## Verified scenarios

1. **Separate physical stores (distinct inodes):** `profile_a/projects` (inode `628170889`) and `profile_b/projects` (inode `628170891`) both resolved in `GET /api/status` under zero-config auto-detection (`session_dir: ""`, `session_dirs: []`).
2. **Union merge + cross-profile same-session-ID + single-cwd mismatch + multi-cwd (Cycle 1):**
   - `POST /api/harvest` returned `{"harvested":5,"skipped":3,"errors":0}` in `60.8 ms`.
   - Harvested: `ses-a1`, `ses-a2`, `ses-b1`, `ses-b2` into `ws1`; `ses-a-ws2` into `ws2`.
   - Skipped: `ses-mismatch` (`len(cwds)==1 && cwd != workspace`, exercising the branch absent from the real-data run above), `ses-multicwd` (fail-closed across workspaces), and divergent duplicate `ses-a1` in `profile_b` (deterministic lexical first-copy-wins preserved `profile_a`'s content).
   - BM25 validation: 15/15 checks passed (zero cross-workspace hits, zero hits for mismatch/multi-cwd/override tokens).
3. **Dynamic post-startup non-shared profile (Cycle 2):**
   - Created `profile_c/projects/<encoded-ws1>/ses-c1.jsonl` while the server stayed running.
   - `POST /api/harvest` returned `{"harvested":1,"skipped":8,"errors":0}` in `28.9 ms`; `GET /api/status` resolved all three profiles; BM25 found `ses-c1` only in `ws1`.
4. **Logs & cleanup:** 0 error/fatal/panic entries; expected warn messages logged for both `ses-mismatch` and `ses-multicwd`; test server cleanly stopped and port `3199` released; pre-existing daemon on port `3101` untouched.

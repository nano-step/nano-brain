# harvest package

Session harvesting — ingests OpenCode, Claude Code, Pi, omp and Codex sessions into nano-brain storage.

## Files

| File | Role |
|------|------|
| `runner.go` | `Runner` — owns the tick loop, serializes harvest cycles via mutex, fans out to all registered `Harvester` impls |
| `harvest.go` | Shared types: `Harvester` interface, `ChunkEnqueuer`, `SessionSummarizer`, `SummaryMeta` |
| `opencode_sqlite.go` | `OpenCodeSQLiteHarvester` — opens OpenCode's SQLite DB read-only, renders sessions to markdown, upserts into PG; filters by registered workspace paths before ingesting. Also exports `ScanOpenCodeDBRoot` (multi-DB discovery helper). |
| `opencode.go` | Legacy OpenCode JSON session format reader |
| `claudecode.go` | `ClaudeCodeHarvester` — scans a leaf directory for Claude Code JSONL files, renders each session to markdown, upserts into PG; production instances attribute every record's `cwd` to the deepest registered workspace root containing it and persist each segment only to its owner (K=2 conversational records dropped around cross-workspace moves), and fail closed on cwd-less transcripts in multi-workspace encoded-leaf collisions. Malformed transcript lines: a complete line that is not valid JSON or has no `type` becomes an unattributed placeholder acting as a segment boundary in both directions (never rendered, never counted); an unterminated trailing line is left pending and retried once the file grows; a transcript with no real cwd and any placeholder is skipped wholesale. A line over 10 MB counts as malformed. A stored raw document follows its transcript: it is rewritten only when the rendering for the same owner got longer, and its chunks are reconciled by content hash, so unchanged chunks keep their id and embedding. An LLM summary is never refreshed on growth |
| `claudecode_segments.go` | `cwdAttributor` (cwd to owning workspace), transcript segmentation, boundary drop, per-owner plans with provenance, ownership signatures (segment ranges plus content digests) that decide when a stored document is replaced in place, and the processed-file cache that spares unchanged transcripts a re-parse |
| `claudecode_discovery.go` | `ClaudeCodeDiscoveryHarvester` — re-expands configured projects-root globs and re-reads registered workspaces on every harvest cycle, then runs one `ClaudeCodeHarvester` per matching leaf dir with the full registered workspace list. When several leaves hold the same session id, only the longest readable file is harvested. Documents record their source file, size and cwds (`source_file` metadata), so a shorter copy never deletes or shortens what a longer one stored |
| `claudecode_subagents.go` | Subagent transcript discovery and parent cwd inheritance. The parent is read only when a subagent has a conversational record without a cwd or no cwd at all; while it cannot be read, a stored subagent document is kept unless its workspace lost one of the recorded cwds |
| `session_files.go` | `SessionFileHarvester`, shared by pi, omp and codex (one JSONL file per session). Gives each session to the registered workspace that contains its header `cwd` (deepest root wins), rewrites a raw document when its file changes (no LLM call, unchanged chunks keep their ids, a summary is never overwritten), stores subagent runs raw with `parent-session:` and `agent:` tags, removes the session's documents in other workspaces, sets `updated_at` to the file time, takes the newest files first with a 2000-chunk budget per harvester per cycle. What differs per agent is a `sessionFormat`. All three are off by default (`harvester.<name>.enabled`) |
| `pi.go` | pi format: header on the first line, roles `user`/`assistant`/`toolResult`, block types `text`/`toolCall`/`thinking`/`image`. Its stored text must not change, or every pi session is rewritten on upgrade |
| `omp.go` | omp format: pi records with the header within the first 5 lines, only the three conversation roles, content may be a plain string, long tool results are cut |
| `codex.go` | Codex rollouts under `sessions/` and `archived_sessions/`: skips history copied from a parent session, injected user blocks, developer messages and reasoning, replaces ciphertext with `[encrypted]`, and cuts long tool output |
| `exports.go` | Export lock order and removal of replaced disk exports, shared by the Claude and Pi writers |
| `raw_fallback.go` | `writeRawDocumentTx`: upsert of a raw session document that reconciles chunks by content hash |
| `sanitize.go` | `sanitizeText` (strip NUL, replace invalid UTF-8) and the helpers every writer applies at the persistence boundary: `sanitizeDocParams`, `sanitizeMetadata`, `sanitizeSummaryMeta`. Session ids are sanitized once, before the dedup lookup, so lookup and write share one source path |
| `automemory.go` | `AutoMemoryExtractor` — regex-scans harvested session content for `DECISION:` / `LESSON:` markers and heading patterns; writes extracted items as discrete memory documents |

## Key Pattern

```
External DB / files
  └─ Harvester.HarvestAll()
       ├─ render session → markdown string
       ├─ SHA-256 content hash → skip if unchanged
       ├─ ChunkEnqueuer.Enqueue() → PG upsert
       └─ SessionSummarizer.SummarizeAndPersist() (optional, async)
```

All harvesters are registered with `Runner.AddHarvester()`. `Runner.Run()` fires immediately then ticks at the configured interval. `RunOnce()` is the serialized entry point — used by both the ticker and `POST /api/harvest`.

## Workspace Filtering

`OpenCodeSQLiteHarvester` queries registered nano-brain workspaces from PG, then filters SQLite sessions by matching the session's `project.worktree` against those workspace root paths. Worktree is normalized via `filepath.Clean` before lookup so trailing-slash variants still match (preserving empty-string semantics — Gemini review on PR #200 caught that `filepath.Clean("")` returns `"."`). Sessions from unregistered workspaces are counted as skipped, not ingested.

## Multi-DB Discovery (db_root mode)

OpenCode harvesters are selected at startup in priority order:

| Priority | Mode | Config key | Env override |
|----------|------|-----------|--------------|
| 1 | `db_root` | `harvester.opencode.db_root` | `OPENCODE_DB_ROOT` |
| 2 | `db_path` | `harvester.opencode.db_path` | `OPENCODE_DB_PATH` |
| 3 | `session_dir` | `harvester.opencode.session_dir` | `OPENCODE_STORAGE_DIR` |
| — | disabled | (none set) | — |

### db_root mode

`ScanOpenCodeDBRoot(ctx, root, registered, logger)` globs `<root>/*/opencode.db`, opens each read-only, reads `project.worktree`, normalizes via `filepath.Clean`, and matches against the registered workspace map (path → hash). One `OpenCodeSQLiteHarvester` is instantiated per match. Zero matches falls through to the next priority.

Auto-detected at `~/.ai-sandbox/opencode-dbs` on linux/darwin when not set.

OpenCode db_root discovery is startup-only; new per-project DBs require daemon restart (live rescan deferred — see `docs/HARNESS_BACKLOG.md`). Claude Code projects-root discovery is dynamic per harvest cycle, although YAML config edits still require restart.

## SQLite Access

Uses `modernc.org/sqlite` (pure Go, `CGO_ENABLED=0`). Opens external DBs with `?mode=ro` to avoid write-lock conflicts. `openSQLite()` accepts an injected `*sql.DB` for tests; falls back to opening `dbPath` otherwise.

## Summarizer Integration

`SessionSummarizer` is optional. When set via `Runner.WithSummarizer()`, it's propagated to every harvester that implements `summarizerSettable`. Harvesters call `SummarizeAndPersist` after a successful upsert. On error or nil summarizer, they fall back to raw markdown storage.

## AutoMemory

`AutoMemoryExtractor` runs post-harvest on session markdown. Regex patterns target:
- Heading-level: `## Decisions`, `## Lessons Learned` (and variants)
- Inline: `DECISION: ...` and `LESSON: ...` lines

Each extracted item is written as a separate document with `collection=auto-memory`.

## Testing

- Unit tests use `NewOpenCodeSQLiteHarvesterFromDB(sqdb, pgDB)` with in-memory SQLite fixtures — no file I/O.
- Integration tests (`//go:build integration`) call `testutil.SetupTestDB` for a real PG schema.
- `claudecode_test.go` mocks `ChunkEnqueuer` with an inline struct.

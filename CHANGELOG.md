# Changelog

All notable changes to nano-brain are documented here.

---

## [Unreleased]

### Added
- **nano-brain can remember omp and Codex sessions** (#832, #739). Turn them on with `harvester.omp.enabled` and `harvester.codex.enabled`; both are off by default.
- **Passwords and tokens inside JSON or code are masked before text goes to an embedding or LLM provider** (#832). Before, a quoted password or a token right after an escaped line break could be missed.
- **`nano-brain install` sets up every agent with one command, and `nano-brain uninstall` removes it** (#818). It finds Claude Code, Codex, Pi and omp, shows what it will change and asks once. It adds the `nano-brain` skill and the MCP server to their user settings, and keeps the URL of a server you already have. It never deletes a skill you changed: `install` moves a `nano-brain` skill folder that differs from the shipped one to `~/.nano-brain/backup/skills/`, and so does `uninstall` for one it installed. `uninstall` also removes the rules block in the current project, and leaves the database and the nano-brain config alone. The skill is now short and built around the MCP tools; the CLI and HTTP recipes moved to `references/`.
- **`nano-brain init` writes agent rules and sets up Pi and omp** (#816). After asking, it adds a short marked block to `AGENTS.md` and `CLAUDE.md` that tells agents when to use nano-brain. The offer of a new version now comes first in the MCP instructions, so Codex sees it too, and `update --check` prints the install and skip commands. `agents_snippet` in the `/api/v1/init` response holds the same rules and no longer contains the workspace hash. In `init`, answers such as `no` now mean no; before, only `n` did.
- **`nano-brain cleanup-orphan-storage` deletes stored text and vectors that nothing uses any more** (#722). They stay behind when files or sessions change. `--dry-run` only counts them. The server can keep running, and it never runs the cleanup by itself. Migration `00036` runs on start, adds an index on `embeddings.vector_id` and needs no preparation. See "Upgrading" in the README.
- **nano-brain tells you about new releases.** The server asks npm once a day for a newer version, and agents offer it at the start of a session with its changelog. `nano-brain update` shows the changelog and, after a yes, installs the version and restarts a server that launchd runs; `--check` only shows it and `--skip` stops the offer for that version. `updates.check: false` turns the daily check off.
- **Unified read-only multi-workspace capability, token-efficiency, and observe-replay evaluation suite (`nano-brain bench eval`)** (#529). Adds `internal/evalbench` and `nano-brain bench eval` to evaluate live or isolated `nano-brain` servers with mathematically enforced zero mutation (`ReadOnlyTransport` blocking every non-read-only HTTP method, REST route, and MCP tool with `ErrForbiddenMutation` prior to network transmission, paired with pre/post workspace `(doc_count, chunk_count)` snapshot diffing under `--strict-immutable`). Supports Tier 1 multi-workspace capability suites (`go`, `ts`/`typescript`, `vue` with in-memory `__PROJECT__` substitution via `--var` or gitignored `.omc/bench-eval.local.json` `--profiles`, and `rails`) over MCP Streamable HTTP (JSON and SSE framing) or REST, reporting `FixedRecall`, `AgentRecall`, `RecallAt5`, `MRR`, per-tool `p50`/`p95` latency, search collection distribution (`code`/`memory`/`sessions`), and context-gathering token savings vs a cached read-only grep + ground-truth file read baseline (#529); plus Tier 2 privacy-preserving read-only replay of `nano-brain-observe` `calls-*.jsonl` traffic (`EmptyRate`, `ErrorRate`, `p50`/`p95` latency, `Top5Overlap` Jaccard similarity, and `skipped_mutations`) and `--compare` baseline regression gates.

### Changed
- **Removed the PageRank boost and the entity boost** (#826). Both were off by default, so default search results don't change. The endpoint `POST /api/v1/graph/pagerank/compute` is gone, and so are the settings `search.pagerank_enabled`, `search.pagerank_weight`, `search.pagerank_edge_threshold`, `search.entity_boost_enabled` and `search.entity_boost_factor`. The server no longer collects entities while it indexes.

  **Upgrade note:** stop any older server that uses the same database first; `nano-brain update` does this when launchd runs the server. Migration `00037` runs on start and deletes the tables that only these two features used. They held data derived from your files and code graph. Your documents, chunks and embeddings stay. If you go back to an older version it still works, but Postgres logs an error for every entity it tries to store. Old config files still load. If one sets a removed key to something other than its old default, the server warns once at start and `nano-brain config check` lists it.
- **HyDE and query preprocessing wait up to 10 seconds for the LLM** (#822). The default was 500 ms, shorter than most models need, so turning them on had almost no effect. If both are on and the LLM hangs, a search waits up to 20 seconds.

  **Upgrade note:** config files written by `nano-brain init` contain `max_latency_ms: 500` under `search.query_preprocessing`. If you use that feature, raise the value or delete the line, then restart the server. Reloading the config does not apply it.
- **`NANO_BRAIN_DATABASE_URL` now wins over `DATABASE_URL`** (#820). Before, a `DATABASE_URL` exported for another project could point nano-brain at that database. `DATABASE_URL` still works as a fallback and still beats the config file.

  **Upgrade note:** if you set both variables, nano-brain now connects to the one in `NANO_BRAIN_DATABASE_URL`.
- **Removed 16 settings that did nothing** (#820): `embedding.dimension`, `harvester.claudecode.ticket_patterns`, `harvester.git.enabled`, `watcher.chunk_overlap`, `storage.max_size`, `search.bm25_language`, `code_summarization.concurrency`, `code_summarization.max_output_tokens`, `code_summarization.fallback_model` and all of `intelligence.*`.

  **Upgrade note:** old config files still load. If one sets a removed key to something other than its old default, the server warns once at start and `nano-brain config check` lists it. The config API no longer returns these keys or accepts them in a patch, and `/api/v1/stats` reports the stored vector size, 768, as the embedding dimension.
- **Normalized PostgreSQL storage schema, cutting database disk usage by ~45%–77%** (#663). Document and chunk text payloads are now deduplicated by SHA-256 in `content_blobs`; embeddings are deduplicated per `(blob_id, provider, model)` in `embedding_vectors` using `halfvec(768)` (inline heap storage with zero TOAST amplification and ~50% smaller HNSW index, plus cross-worktree vector cache reuse in the embed queue); `graph_edges` and `chunk_entities` intern repeated file/symbol paths and entity names into `graph_nodes` and `entity_dictionary` with compact 4-byte workspace IDs.

  **Upgrade notes for existing databases (migration `00030`):**
  - Requires **`pgvector >= 0.7.0`** (`halfvec` type). The default `pgvector/pgvector:pg17` image includes `0.8.2`; on custom/managed PostgreSQL, run `ALTER EXTENSION vector UPDATE;` before upgrading if on `< 0.7.0`.
  - Stop the running `nano-brain` daemon (`nano-brain stop`) before upgrading, back up large databases (`pg_dump -Fc`), ensure ~30% temporary free disk headroom for the atomic table rewrite, then run `nano-brain db:migrate` (or start the new `nano-brain serve`, which migrates automatically).
- **MCP SDK upgraded to `go-sdk` v1.7.0**, adding support for MCP protocol revision `2026-07-28` (#630). nano-brain previously implemented `2025-06-18`, which modern clients refuse to talk to. All five revisions (`2024-11-05` → `2026-07-28`) are now supported with backward negotiation, so existing clients keep working.

  Three behavior changes come from the SDK and are worth knowing about:
  - `Content-Type: application/json` is now **required** on MCP requests; a request without it gets `415`.
  - `GET`/`DELETE /mcp` now return `405` in stateless mode. The `DELETE /mcp` route was removed, since the SDK can no longer serve it.
  - Request bodies are capped. nano-brain sets this explicitly to 32 MiB rather than inheriting the SDK's 4 MiB default, which would have rejected large `memory_write` calls.

### Fixed
- **Pi sessions stay in sync with their files** (#829). The stored text used to stop at the first harvest, so another agent only saw the beginning of a session that was still running. A session without an LLM summary is now rewritten when its file grows. Only new chunks are embedded, and no LLM call is made for the update. Stored summaries are not changed. Sessions are now matched to a workspace by the directory recorded in each session, including subfolders of a workspace and of the sessions directory. A workspace registered while the server runs is picked up without a restart. Subagent runs are stored without an LLM summary and are tagged with their parent session. A session has one owner: when it moves to another workspace, the old copy and its exported file are removed. A session's update time is the time its file last changed, so old sessions don't show up as new. Each cycle takes the newest files first and stops after 2000 new chunks, and the rest follow in later cycles. Symlinked folders directly under the sessions directory are still followed.
- **`POST /api/v1/vsearch` now searches every workspace when `workspace` is `all`** (#813). It used to return an empty list.
- **Vector search in one workspace no longer misses results when other workspaces fill the shared index** (#811). pgvector looked at about 40 candidates from all workspaces before the workspace filter ran, so `vsearch` and the vector half of `query` often came back short or empty. The index now keeps scanning until enough rows match or pgvector's scan limit is reached (needs pgvector 0.8), and workspaces with at most 30,000 embeddings are scanned exactly. Nothing needs to be embedded again.
- **All CLI commands now apply strict config path resolution, trim `--config` whitespace, propagate `--config` to local/client helpers, and fail `doctor` when an explicit config file is missing** (#233). Previously only `serve` called `ResolveConfigPathStrict`, leaving other commands (`config show`, `doctor`, `config check`, `init`, `bench`, `db:migrate`, `logs`, `reset-embeddings`, `backfill-summaries`, `cleanup-stale-raw`, `cleanup-orphan-workspaces`, and HTTP client commands) bypassing whitespace trimming when `--config` was set, ignoring `--config` altogether where `ResolveConfigPath("")` was hardcoded, or silently falling back to defaults without a `WARNING:` on stderr when `--config` or `NANO_BRAIN_CONFIG` pointed to a non-existent file. `doctor` and `config check` also now report `Config ... FAIL` ("file does not exist") instead of `OK` when an explicit config path is missing, while continuing to report `OK` with no warning when neither `--config` nor `NANO_BRAIN_CONFIG` is set and `~/.nano-brain/config.yml` has not been created yet.
- **Updated distributed `nano-brain` skill cold-workspace diagnostics and reference docs to match current server contracts** (#614). Synced `.opencode/skills/nano-brain/` and `skills/nano-brain/` (`SKILL.md`, `references/http-api.md`, `references/code-intelligence.md`, `AGENTS_SNIPPET.md`) with verified server behavior: unregistered workspaces return explicit errors (`workspace_not_found` HTTP 404 / `workspace_not_registered` MCP `isError` with `"workspace %q is not registered; use POST /api/v1/init to register it first"`, plus `registered: false` and `covered_by` on `memory_workspaces_resolve`, #309/#565); `POST /api/v1/init` registers default collections (`code`, `memory`, `sessions`) and attaches the async watcher while incremental `POST /api/v1/reindex` returns HTTP 202 with `files_pending_ingest` and `watcher_triggered: true` (`chunks_enqueued: 0` / `embedded: 0` at response time while watcher ingestion runs asynchronously — verified via `GET /api/v1/stats?workspace=<hash>`, #161/#622); `POST /api/v1/update` asynchronously re-extracts symbols, graph edges, and flowcharts on already-indexed files without wiping `memory`/`sessions` or re-embedding (#584/#703); `memory_impact` and `POST /api/v1/graph/impact` always return `impacted: []` (never `null`) with `node_found: true|false` (#304/#625); and CLI examples now use space-separated `--root <path>` (#623).
- **`nano-brain query`, `search`, and `vsearch` `--help` and usage output now document `--tags` and all supported flags** (#236). Passing `--help` or `-h` to `query`, `search`, or `vsearch` previously errored with `unknown flag: --help` (or treated `-h` as the search query), and both the per-command usage output and the top-level `nano-brain help` summary omitted `--tags` (`--tags t1,t2,...` / `--tags=t1,t2,...`) while per-command usage also omitted the `--created-after`, `--created-before`, `--updated-after`, and `--updated-before` time-range flags. `-h`/`--help` now prints complete per-command help to stdout and exits `0`, missing-argument usage on stderr lists all supported flags, and `nano-brain help` includes `[--tags t1,t2,...]` on `query`, `search`, and `vsearch`.
- **TypeScript, JavaScript, and Vue symbol extraction now ranks top-level declarations over nested/assigned duplicates, unwraps `satisfies`/`as`/parenthesized and nested/curried/builder HOF initializers without callback false positives, and extracts class-field arrows** (#704). Four remaining TS/JS/Vue extractor gaps after #703 are now closed: (1) `kind:name` deduplication ranks exported module-scope declarations and exported module-scope class members (including module-scope class expressions and TypeScript `namespace` blocks) above unexported module-scope declarations, nested declarations, object-literal properties, and member assignments (`this.foo = …`, `exports.foo = …`), so an earlier one-line nested `const foo = () => 1`, `{ handle: () => 0 }`, or internal `class noopAdapter` no longer shadows a later multi-line exported declaration or class member (including across `<script>` + `<script setup>` blocks in `.vue` SFCs) while standalone `module.exports.bar = …` exports are preserved; (2) function initializers wrapped in `satisfies`, `as`, angle-bracket type assertions, non-null assertions, or parentheses (including inline `/*#__PURE__*/` and line comments) are unwrapped and extracted; (3) HOF call wrappers on `const`/`let`/`var` declarations — including nested (`memo(forwardRef(…))`, `React.memo(…)`), curried (`connect(mapState)(…)`, `create<T>()(…)`), builder-chained (`protectedProcedure.input(…).query(…)`), and Vue/Pinia (`computed`, `defineStore`) wrappers — are extracted while eager collection, promise, timer (`setTimeout`, `window.setTimeout`), event-registration (`bus.on`), grouping (`Object.groupBy`), and test-runner (`describe`, `it`, `test`) callbacks are excluded; and (4) class-field arrows and function expressions (`public_field_definition` in TS/TSX/Vue and `field_definition` in JS/JSX) are extracted as `method` symbols with their full `Line..EndLine` spans and clean per-declarator / post-decorator `Signature` lines. For already-indexed workspaces, `POST /api/v1/update` upserts new and updated symbol documents on unchanged files without touching `memory` or `sessions`; pruning prior false-positive symbol documents requires editing the affected file or running a force reindex.
- **Non-async TypeScript, TSX and Vue arrow functions with a typed first parameter and large JavaScript files are no longer dropped during parsing, and concurrent Vue SFC extraction is now race-free and bounded** (#703). `gotreesitter` v0.19.1 parsed any non-async arrow function whose first parameter carried a type annotation (`const Foo = (p: P) => …`, `({ a }: P) => …`, or an inner `items.map((x: Item) => x.id)`) as an `ERROR` root node — dropping symbols, `contains`/`calls` graph edges, control-flow graphs, and symbol-aware chunks in `.ts`, `.tsx`, and `.vue` `<script setup lang="ts">` files, including enclosing functions corrupted by an inner typed callback — and hit early `memory_budget` stops on multi-thousand-line `.js` files. Upgrading `gotreesitter` to `v0.57.0` parses all of these cleanly, and `symbol.VueExtractor` and `graph.VueSFCExtractor` now construct a per-call timeout-bounded `InjectionParser` via `tsparse.NewInjectionParser` instead of sharing an unguarded, unbounded instance across goroutines. For already-indexed workspaces, `POST /api/v1/update` safely backfills symbol documents (`?symbol=...`), `graph_edges`, and `function_flowcharts` on unchanged files without touching `memory`/`sessions` or re-embedding; parent-file symbol chunks (`symbol` vs `raw` fallback) refresh naturally as files are edited on disk.
- **`memory_get` on `file::Symbol` no longer returns only the declaration line for symbols indexed before #539** (#584). Symbol documents written before they carried line spans are never re-extracted — unchanged files exit at the content-hash check — so their metadata stayed empty forever; files whose symbol docs lack spans are now re-extracted at watcher start, stale docs for symbols no longer present or files no longer indexed are dropped, and transient failures keep the docs for the next start instead of losing them. Same-name symbol lookups are also deterministic now: functions win, then types, then consts/vars, and methods last, so a same-file object-property `foo:` no longer shadows `const foo`. Workaround for older binaries: `POST /api/v1/update`.
- **`memory_get` and `memory_delete` now accept workspace-relative paths** (#685). Agents naturally pass paths like `internal/search/rrf.go`, but lookup was an exact match against absolute `source_path`s, so every relative call errored and the agent had to retry with the absolute form. A relative path (or the file part of a `file::Symbol` graph node) that misses the exact match is now retried joined to the workspace's registered root; scheme paths such as `summary://` are exempt.
- **MCP tool calls are now recorded in `telemetry_logs`** (#678). Only the three REST search endpoints wrote telemetry, so calls made over `/mcp` — the interface agents actually use — left no trace. Every `tools/call` now writes one row with `event_type = 'mcp_tool'`: the resolved workspace, latency, and a `payload` holding the tool name, an `is_error` flag, the arguments and a `result_count` when the response carries a result list. Arguments are sanitized before storage — every string (values and keys, at any depth) is capped at 500 bytes, nesting and array lengths are bounded, and the whole `args` object is dropped (`args_omitted: true`) if it still exceeds 8 KiB — and concurrent telemetry writes are capped so a burst of calls cannot pile up behind the database pool. `workspace_hash` only ever holds a resolved hash, `all`, or empty; an unresolvable workspace name stays visible in `payload.args`. Rows are written after the call returns, so tool latency is unchanged, and they are removed by the existing `telemetry.retention_days` cleanup. REST `search` rows and the recent-queries list are unaffected.
- **An empty `server.host` no longer binds every network interface without requiring auth** (#635). `server.host: "0.0.0.0"` was correctly refused unless auth was configured, but an empty value — or a bare `host:`, which is what commenting out the value produces — took a different path: it rendered as `":<port>"`, a wildcard bind, while the safety check treated it as `localhost` and let it through. An empty host now resolves to the `localhost` default at config load, and the bind-safety check no longer treats an empty host as loopback, so the control is correct regardless of how the value arrives.
- **Auth hardening** (#271). Basic auth now spends one bcrypt comparison on an unknown username, as it does on a wrong password, so response time no longer reveals which usernames exist. `NANO_BRAIN_AUTH_TOKENS` is split on commas as documented (it was read as a single token), and a blank value no longer counts as a configured credential. With auth enabled, startup now rejects an empty bearer token and a `server.auth.realm` containing anything other than letters, digits, spaces, `.`, `_` and `-`.
- **A session containing a NUL character is no longer dropped by the harvesters** (#648). Tool output can carry `\u0000`, which decodes to a real `0x00` that Postgres `TEXT` rejects, so the upsert failed with `invalid byte sequence for encoding "UTF8": 0x00` and the whole session was re-read and re-failed on every harvest cycle. NUL characters are now removed from rendered session content in the Pi, Claude Code and legacy OpenCode JSON harvesters, as the OpenCode SQLite harvester already did.
- **`GET /api/v1/config` no longer returns provider API keys** (#651). Only `embedding.voyage_api_key` and `summarization.api_key` were redacted; the keys for code summarization, intelligence, bench, HyDE, reranking and query preprocessing were returned in clear. All of them are now redacted and rejected as secret paths by the config PATCH endpoint.
- **Removed a provider API key that was committed in `config.test.yml`** (#650). Code summarization is now disabled in the test config; to exercise it, enable it locally and supply the key through `NANO_BRAIN_CODE_SUMMARIZE_API_KEY`. The old key remains in git history and must be treated as compromised.
- **`git log` no longer receives a stored marker that is not a commit id** (#656). The git harvester passed the content of its last-harvested marker document straight to `git log`; a value starting with `-` was parsed as an option (`--output=<path>` writes a file). The marker is now used only when it is a hex object id; otherwise it is ignored with a warning and history is harvested from the start.
- **Auth user entries are validated at startup** (#654). With auth enabled, startup now rejects an empty, padded or duplicate username, a username containing `:`, a `password_hash` that is not a complete bcrypt hash, and users whose hashes have different bcrypt costs. A malformed hash used to load silently, lock that user out and, as the first entry, undo the timing protection from #271; mixed costs let response time tell a cheaper user apart from an unknown username. If your users were hashed at different costs, re-hash them with `nano-brain auth hash`.
- **Dependencies and the Go toolchain updated for known vulnerabilities** (#657). `govulncheck` reported 36 vulnerabilities reachable from nano-brain's code; 34 are fixed by moving to echo v4.16.4, pgx v5.9.2, kin-openapi v0.148.0, `golang.org/x/net` v0.60.0, `golang.org/x/text` v0.42.0 and Go 1.26.11 for CI, release and Docker builds. The two that remain (GO-2026-6875, GO-2026-6872) have no fixed version recorded and concern echo's Proxy and rate-limiter middleware, which nano-brain does not use. Building from source now requires Go 1.26. Behind a reverse proxy, the client IP in auth-failure log lines is now the proxy's address, because echo no longer trusts `X-Forwarded-For` by default. Request bodies are now parsed as JSON only when the media type is exactly `application/json` (parameters such as `; charset=utf-8` are still fine); a look-alike type such as `application/json-patch+json` used to be accepted and now gets `400 invalid request body`.
- **The watcher no longer indexes files outside the workspace or well-known credential files** (#655). A symlink inside a watched root that resolved outside it (for example `notes.md -> ~/.aws/credentials`) was read, stored, made searchable and sent to the embedding provider; such files are now skipped. A built-in deny list also skips `.env`, `.env.*` and `*.env` (except `.example`, `.sample`, `.template`, `.dist` variants), `.envrc`, SSH private keys (`id_rsa*`, `id_dsa*`, `id_ecdsa*`, `id_ed25519*`, except `*.pub`), `*.pem`, `*.key`, `*.p12`, `*.pfx`, `*.jks`, `*.keystore`, `*.ppk`, `*.kdbx`, `*.ovpn`, `.npmrc`, `.netrc`, `.pgpass`, `.htpasswd`, `.git-credentials`, `.pypirc`, `.dockercfg`, `.vault-token`, `.my.cnf`, `.s3cfg`, `.boto`, `kubeconfig`, `credentials`, `credentials.json`, `secrets.{yml,yaml,json}`, `*.tfvars` and Terraform state. The list cannot be overridden by `allowed_extensions` or ignore-file negations, and a symlink is judged by its target as well as its own name, so an alias such as `docs/setup.md -> ../.env` or a link to a gitignored file is not indexed either. Documents already indexed from such files are deleted on the next scan. Note that `*.pem` and `*.key` also exclude public certificates and Keynote files. If you rely on a symlink to shared docs outside the root, register the target directory as its own collection.
- **Postgres, Ollama and the API are no longer published to the network by the shipped docker-compose files or by `nano-brain init`** (#658). Ports were published on all interfaces with the default `nanobrain` database password and no API auth; they are now published on `127.0.0.1` only, including the Postgres container that `nano-brain init` provisions and the `docker run` example in `docs/SETUP_AGENT.md`. The compose app service passes `--unsafe-no-auth` explicitly, so it is no longer refused by the bind-safety check; that is acceptable only because its port is loopback-published. Things to know when upgrading: containers are recreated on the next `docker compose up -d` (named volumes are kept); the services are no longer reachable from other machines; and on Linux a container outside the compose network cannot reach a loopback-published port through `host.docker.internal` — attach it to the compose network, or publish on the bridge gateway address together with `server.auth`. An already-provisioned `nano-brain init` Postgres container keeps its old binding until it is recreated.
- **A web page can no longer drive the daemon through DNS rebinding or cross-site requests** (#652). The `Host`-header allowlist that guarded `/mcp` and `/sse` now covers every route, and it also applies to any connection while auth is disabled (previously only to loopback connections, which missed a daemon running in Docker with a published port). The cross-origin check that covered only the write routes now covers every `POST`, `PUT`, `PATCH` and `DELETE`, including `/api/v1/init`, `/api/v1/config`, `/api/v1/reset-workspace`, workspace/collection/document deletion, `/api/harvest`, `/api/reload-config`, `/mcp` and `/sse`. A request whose `Origin` matches its own `Host` is accepted, so a same-origin page works against a `0.0.0.0`-bound daemon. The CLI now connects to `localhost` when `server.host` is a wildcard address.

  **Action needed** if any of these applies; otherwise nothing changes for the CLI, MCP clients, or a dashboard on `localhost`:
  - *Auth disabled and the daemon is reached by a name outside the built-in set* (`localhost`, `127.0.0.1`, `::1`, `host.docker.internal`) — a compose service or container name, a container or LAN IP: every route answers `403`. List the name in `server.allowed_hosts` (the list replaces the defaults, so re-list those you still need), or enable auth. The shipped compose files already list their own service and container names.
  - *A reverse proxy or tunnel on the same machine forwards the public `Host`* to the loopback listener: REST routes now answer `403` as `/mcp` and `/sse` already did. Add the public hostname to `server.allowed_hosts`, or have the proxy rewrite `Host` to `localhost`.
  - *HTTP health probes that send an unlisted `Host`* (a container name or pod IP while auth is off); `/health` is not exempt. Probe via `localhost` or list the name.
  - *A browser page on a non-loopback origin that calls the daemon on a different host or port*, a proxy that rewrites `Host` while the browser's `Origin` keeps the public name, a page on `localhost` whose proxy forwards to a remote daemon under a rewritten `Host`, or a page with `Origin: null` (`file://`): state-changing requests answer `403`. Serve the page and the API from one origin, or send `X-Requested-With: nano-brain-ui`.
- **Install and release hardening** (#659). The npm wrapper now refuses to install a binary it cannot verify: a missing `SHA256SUMS` file or a missing entry for the binary used to print a warning and continue, and is now a `SECURITY:` failure that deletes the download (`install.sh` already behaved this way; `NANO_BRAIN_SKIP_SHA_VERIFY=1` remains the explicit opt-out). Download redirects are followed only to `https://github.com` and `https://*.githubusercontent.com`, at most five times. The release workflow validates the tag format and passes the tag to the build through the environment instead of interpolating it into the shell command. New session summary files are written `0600` in `0700` directories instead of world-readable; existing files are not changed.
- **Request bodies are limited to 32 MiB** (#653). The workspace middleware read the whole body into memory before any size check, so one large `POST` could exhaust the daemon's memory without authentication. A body with a declared length over the limit gets `413` before anything is read. A body without a declared length is cut off at the limit; most routes then answer `413`, while the few that parse the body in the handler (`/api/v1/init`, `/api/v1/config`, `/api/v1/reset-workspace`, `/api/v1/workspaces/resolve`) answer `400 invalid request body`. Memory use is bounded either way.
- **CI and release hardening** (#676). CI now runs the npm wrapper's tests and a `govulncheck` job that fails on any reachable vulnerability with a fix available. `kin-openapi` v0.149.0 and `golang.org/x/net` v0.62.0 clear four advisories in required modules (one in an imported package). The release workflow anchors its publish gate, passes step outputs to scripts through the environment, and refuses a manual npm publish for a release that has no `SHA256SUMS` asset. Dependabot is configured for Go modules, GitHub Actions and Docker images.
- **Install and file-permission hardening** (#676). The npm wrapper now downloads the binary to a unique per-attempt staging file (`<binary>.<pid>.<random>.partial`, opened exclusively with mode `0600`) and only renames it into place after it is complete and — unless `NANO_BRAIN_SKIP_SHA_VERIFY` is set — its SHA-256 matches the release's `SHA256SUMS`, so the install path never holds a truncated or unverified file even when two installers run at once (a `NANO_BRAIN_SKIP_SHA_VERIFY` download truncated without `Content-Length` is the one exception — it cannot be detected); the staging file is deleted on any failure. Download redirects are followed only to the exact hosts a release uses — `github.com`, `release-assets.githubusercontent.com` and `objects.githubusercontent.com` — so other `*.githubusercontent.com` hosts are refused too. A failed `SHA256SUMS` fetch is retried once before failing closed; a fetched file that lacks the asset's entry is not retried. Summary-file writes now go to a uniquely named hidden temp file (`os.CreateTemp`, mode `0600`) before the atomic rename, so a pre-planted `<path>.tmp` symlink can no longer be truncated through. New config and log directories are created `0700` instead of `0755`; existing directories are not changed. The root compose file's Ollama healthcheck uses `ollama list` instead of `wget`, which the image does not guarantee, and every published port in the shipped compose files, the benchmark comparison setup and the docs' `docker run` examples is bound to `127.0.0.1`. Documentation now reflects Go 1.26 and describes the optional `server.auth` bearer/basic auth and the `Host` allowlist instead of claiming there is no auth.
- **HTTP surface hardening** (#673). REST request bodies are now limited to 4 MiB (the MCP endpoints keep 32 MiB), and an over-limit body gets `413` on every route. The server sets header-read and idle timeouts. `multi-get` accepts at most 200 paths and ids per request. The per-IP SSE connection cap uses the connection's address instead of a client-supplied `X-Forwarded-For`, so it can no longer be evaded or used to lock out another address; behind a same-host reverse proxy all clients now share one bucket. Request bodies must be exactly `application/json` (`415` otherwise). `POST /api/harvest` and `POST /api/reload-config` reject requests from another origin, including another local port, unless they carry `X-Requested-With: nano-brain-ui` or `nano-brain-dashboard` (the value the standalone dashboard sends through its proxy). Startup prints a warning for each non-default `server.auth.bypass_paths` entry when the daemon is bound to a non-loopback address.
- **Watcher hardening** (#675). A symlink whose target is ignored by a `.gitignore` or `.nano-brainignore` in a subdirectory is no longer indexed. Non-regular files considered for indexing and non-regular ignore files are skipped; framework manifests (`go.mod`, `package.json`, `Gemfile`), JS alias configs (`tsconfig.json`, `jsconfig.json`), every `.gitignore` / `.nano-brainignore` in the scanned tree and the global `~/.nano-brain/.nano-brainignore` are read only when they resolve to a regular file of at most 4 MiB, so a FIFO cannot block a scan, a symlink to a device cannot exhaust memory, and a committed symlink to a regular-but-unbounded pseudo file such as `/proc/self/pagemap` is treated as absent. Incremental reindex applies its 10 MiB size limit to a symlink's target and bounds the hash read itself. On case-insensitive filesystems, a root registered in different casing than on disk no longer causes in-root files and symlinks to be treated as outside the root; symlink targets whose spelling differs from the on-disk directory entry — different casing or a different Unicode normalisation form (NFC vs NFD) — are refused to avoid bypassing ignore patterns, which means a legitimate link is skipped rather than indexed when its spelling does not match the disk entry. The credential deny list gained `.env-*` / `.env_*`, `client_secret*.json`, `service-account*.json`, `credentials.yml`, `kubeconfig.yaml`, `*.tfvars.json`, `htpasswd`, `*.pem.bak` and `*.key.bak`, and no longer drops source files whose name merely starts with an SSH key name (`id_rsa_test.go`). Residual gaps: the stat-then-open window for files swapped between the check and the read, and hard links to files outside the root.
- **Harvest hardening** (#675). Every session-derived string a harvester hands Postgres is sanitized at the persistence boundary — NUL bytes are removed and invalid UTF-8 becomes U+FFFD — covering the document title, content, source path, tags and JSONB metadata string values, and the `SummaryMeta` fields the summarizer persists from them. A session id or title carrying a `\u0000` or invalid UTF-8 — an OpenCode SQLite `title` is a plain TEXT column, and a file name or JSON `\u0000` escape can carry the same — used to fail the upsert with `invalid byte sequence for encoding "UTF8"` and the session was re-read and re-failed on every cycle. Session ids are sanitized before the dedup lookup, so the lookup and the write use one source path; sanitizing only at write would leave the lookup on the raw id and re-harvest the session forever. Whole rendered documents are sanitized — header fields such as the session id, role, branch, cwd and title sit outside the message bodies #648 covered — and the same boundary pass guards the raw-fallback writers, auto-memory documents and the git commit document. Already-clean input is returned unchanged and without allocating, so stored rows and content hashes of clean sessions are byte-identical and nothing is re-harvested. `titleFromContent` now cuts a long title on a rune boundary instead of slicing a multi-byte rune in half. In the git harvester, a stored last-harvested marker that is a well-formed object id but names no commit in the repository — rewritten history or a hand-edited marker — made `git log <id>..HEAD` fail on every cycle; the harvest now restarts from the beginning and skips already-stored commits by content hash. And when a commit limit applies, each batch advances along the ancestry path from the marker — with `--ancestry-path` the batch end is always a descendant of the marker, so on merge history it only moves forward instead of regressing onto a side branch and livelocking — though a batch may exceed the limit when a side branch merges into it. A marker that still exists but is not an ancestor of HEAD — after a force-push, rebase, amend or a switch to a branch that forked before it — falls back to the plain `marker..HEAD` walk for that cycle, and since the batch end is an ancestor of HEAD the next cycle is back on the ancestry path. HEAD is resolved once per cycle and that id bounds the batch walk, the record filter and the stored marker, so a commit landing mid-cycle is harvested on the next one instead of being skipped. The stored marker is the batch end git itself reported (`rev-list`/`rev-parse`), never a hash parsed out of the log body, and a parsed record whose hash is not a real commit of the range — a commit message can embed the `\x1e`/`\x1f` record separators and forge one — is dropped, as is any hash listed twice, so a forged record cannot overwrite another commit's document. Session and source ids that would sanitize to the same value are suffixed with `~` plus eight hex digits of the raw id's SHA-256, so accidentally colliding ids no longer shadow each other's document.
- **Auth and config hardening** (#674). `GET /api/v1/config` and `nano-brain config show` now redact credentials embedded in URLs (userinfo and common credential query parameters, matched case-insensitively) in `embedding.url` and every `provider_url`; `config show` parses YAML to mask `password_hash`, API keys and token entries even in flow collections, block scalars, quoted keys, alias keys and keys whose letter case differs from the loaded name (koanf matches keys case-insensitively), every `!!binary` scalar prints as `<redacted>`, and a `!!binary` mapping key is base64-decoded before the secret-key check — an undecodable one is treated as secret (the displayed YAML may be reformatted and comments are omitted). Config text that does not parse as YAML prints `<redacted: invalid YAML>` — nothing of it is echoed. The redacted copy no longer shares slices or maps with the live config. Log lines and `config show` mask the embedding URL and every `*password=` value in a database DSN (`sslpassword=` included). Whether a scalar is treated as a URL or as keyword/value is decided by the same case-sensitive `postgres://` / `postgresql://` prefix test pgx applies to the untrimmed string. A URL-form DSN masks the userinfo password — the authority up to the last `@` before the first `/`, `?` or `#`, so an `@` inside a query parameter is left alone — and the value of each query parameter whose URL-decoded name ends in `password`; a keyword DSN is tokenized the same way pgx parses it — all six ASCII separators including vertical tab, spaces around `=`, single-quoted values and backslash escapes, and no whitespace needed after a closing quote — so the masked byte span is the value pgx itself would load, including values containing `&`, `"` or `&key=`, and malformed input masks everything from the first `password=` onward. With auth enabled, startup rejects usernames containing control or invisible characters and password hashes with a bcrypt cost above 14. `POST /api/v1/config` rejects a value of the wrong JSON type — including a non-integral number or one outside the destination integer's range for an integer field — and rolls the file back when the patched config would not load; concurrent API patches are serialized within the process. `nano-brain serve -d` waits up to about 3 seconds for the server to answer on `localhost:$NANO_BRAIN_PORT` (default 3100); when the child dies during startup it removes the PID file and exits non-zero with the log tail, instead of printing "started".

### Added
- **`server.allowed_hosts`** — `Host`-header allowlist guarding against DNS rebinding (#630, extended to every route by #652; see the entry under Fixed for when it applies and what needs action). Defaults to `localhost`, `127.0.0.1`, `::1`, and `host.docker.internal`; a configured list replaces the defaults. `NANO_BRAIN_SERVER_ALLOWED_HOSTS` takes a comma-separated list. Like `server.host` and `server.port`, changing it requires a restart.
- **Pi CLI agent session harvesting** (opt-in, disabled by default). A new `PiHarvester` ingests session transcripts from the Pi CLI coding agent (`~/.pi/agent/sessions/<encoded-cwd>/*.jsonl`), following the existing `Harvester` extension point alongside Claude Code and OpenCode. Enable with `harvester.pi.enabled: true` and `harvester.pi.session_dir` set to your Pi sessions directory.

## [2026.6.22] — 2026-06-22

### Added
- **Ruby/Rails Enhancement** (PR #482)
  - Node format: `file.rb::ClassName#methodName` (was `file.rb::method`)
  - Cross-file resolver rewritten: regex → tree-sitter AST scanning
  - CFG extractor: singleton_method support for class methods/scopes
  - RailsDSLEdgeExtractor: associations, callbacks, concerns, Sidekiq detection
  - Convention paths: Service, Job, Worker, Mailer, Policy, Serializer
- **Ruby/Rails Support** (PRs #467, #469, #471, #473)
  - Ruby CFG extraction (if/else, loops, begin/rescue, method defs)
  - Ruby call graph extractor (class/module capture, unresolved edges)
  - Rails route extraction (resources, get/post/patch/put/delete, namespace)
  - Ruby class→file index with namespace preference
  - Cross-file resolver with reconcile edge builder
  - Flows reach 20-34 nodes (entry → handler → func → calls chain)

- **Agent Memory Benchmarking**
  - Benchmark framework (20 queries, ground truth, 6 tool runners)
  - Competitor comparison (LlamaIndex, Qdrant/Mem0)
  - Fair comparison with same raw source files
  - Workspace-specific queries (gaming-platform, nano-brain, rails-project)
  - Results: nano-brain P@5=80%, MRR=100%

- **Search Quality Improvements**
  - BM25 OR fallback — retries with OR semantics when AND returns 0 results
  - Incoming edges symbol fallback — falls back to symbol name when target_node lookup fails
  - Debugging-aware search — parallel search mode for debugging queries

- **Code symbol summarization** (`internal/codesummarize/`): LLM-generated 2-4 sentence summaries for code symbols (functions, types, structs) at index time. Batches 30 symbols per request to minimize API calls. Summaries stored as searchable documents and participate in BM25 + vector search. (#397)
- New config section `code_summarization` with fields: `enabled`, `provider_url`, `api_key`, `model`, `batch_size`, `max_output_tokens`, `concurrency`, `max_requests_per_day`, `max_symbol_lines`, `poll_interval_seconds`, `max_summaries_per_cycle`.
- New endpoint `POST /api/v1/code/summarize` — manual trigger for code summarization on a workspace.
- New migration `00017_code_summarization_usage` — DB-persisted daily budget counter.
- Stateless cursor-based pagination for all three MCP search tools. Each response includes a `next_cursor` field when more results exist; pass it back in the next call's `cursor` parameter. Cursors are opaque base64url(JSON) and bound to the query text. (#358)
- New `include_content` boolean parameter on all three search tools (default `false`). Set to `true` to include full chunk content alongside the snippet. (#358)
- New top-level response fields `total` (count of fused results) and `query_ms` (server-measured latency) on all three search tools. (#358)

### Changed
- **`memory_query` / `memory_search` / `memory_vsearch`** now return a 500-char `snippet` by default and OMIT the full `content` field. Agents needing full text must either pass `include_content: true` or call `memory_get` for one full document. HTTP API (`/api/v1/search`, `/api/v1/query`, `/api/v1/vsearch`) is unchanged. (#358)
- Updated README with visual architecture diagrams (Mermaid)
- Updated roadmap with deployment, auth, and RBAC sections
- Stable result-ordering tiebreaker (`id ASC`) in RRF fusion and recency boost. Equal-score results now have deterministic order across paginated calls. (#358)

### Fixed
- Watcher real-time cleanup for deleted/renamed files — document + chunks now cleaned up immediately instead of orphaned until manual reindex (#478, #479)
- Ruby class index namespace fix (controllers resolve to correct files)
- Emit unresolved cross-file calls (controllers emit call edges)
- Watcher runs resolver after ReextractEdgesForWorkspace
- Rails association reconciliation now preserves association call edges, keeps association metadata through DB reloads, and bridges bare DSL targets like `Order` to file-qualified model nodes for downstream graph/flow traversal

### Internal
- Extracted `TruncateSnippet` helper from `internal/server/handlers/search.go` to `internal/search/snippet.go` so HTTP and MCP layers share the same rune-aware truncation.

## [2026.6.0] — 2026-05-30

### Added
- feat(cli): add cleanup-stale-raw command (closes #190)
- feat(config): bump summarization.max_tokens default 4096 → 8000 (closes #191)
- feat(harvest): multi-DB OpenCode discovery via db_root (#199, #200)
- feat(openspec): archive completed changes and lock new specs
- feat(graph): add TypeScript, JavaScript, Python graph extractors and CLI commands (#197)
- feat(harvest): filter OpenCode sessions by registered workspaces (#195)
- feat(harvest): summary-only ingestion with unified-path fallback (#189) (#192)
- feat: real migration_version in /api/status + init --force prints harvest result
- feat(init): add --force flag to reset workspace + remove CWD auto-detect
- feat(summarize): add POST /api/v1/summarize endpoint
- feat(init): full onboarding for all config sections
- feat(summarize,init): add debug logs + summarization onboarding
- feat(summarize): add token-bucket rate limiter for LLM calls
- feat(summarize): session summarization pipeline v2026.5.267
- feat(watcher): config-based filter - global + per-workspace exclude/extensions
- feat(watcher): file filtering - gitignore, exclude patterns, allowed extensions
- feat(memory): auto-extract decisions/lessons from sessions (Pillar 3)
- feat(graph): call chain tracing - memory_trace tool + POST /graph/trace (Pillar 1d)
- feat(graph): impact analytics - memory_impact tool + POST /graph/impact (Pillar 1c)
- feat(harvester): add OpenCode SQLite harvester (Pillar 2a)
- feat(graph): add knowledge graph (Pillar 1b)
- feat(cli): add doctor command tests + mark tasks complete
- feat: nano-brain v2 — complete greenfield rewrite (Go + PostgreSQL + pgvector)
- feat(code-intel): symbol extraction with gotreesitter (Pillar 1, issue #174)
- feat(ux): auto-trigger reindex + harvest after init --root
- feat(cli): add reindex command — wire CLI to POST /api/v1/reindex (#159)
- feat(cli+server): comprehensive structured logging (#144) (#148)
- feat(cli): auto-detect opencode session_dir at startup (#147)
- feat(cli): add workspaces list command + real health workspace count (#146)
- feat(npm): migrate to @nano-step/nano-brain + CI auto-publish (#139) (#140)
- feat(cli): add container server guard with port check and auto-config (#137) (#138)
- feat(cli): add daemon management (serve -d, stop, restart) (#135) (#136)
- feat: enhance interactive init wizard (#134)
- feat: config show/check commands
- feat: add version command
- feat: interactive init wizard for first-time setup
- feat: add doctor command for prerequisite checking
- feat: add npx nano-brain support via npm package wrapper
- feat: search telemetry with 90-day retention (Story 8.6)
- feat: tags endpoint, reindex API, enhanced workspaces (Story 8.5)
- feat: CLI operations commands — logs, docker, status, db:migrate goose (Story 8.4)
- feat: config hot-reload endpoint POST /api/reload-config (Story 8.3)
- feat: v1 SQLite to PostgreSQL migration command (Story 8.1)
- feat: bench --help and JSON round-trip validation (Story 7.5) (#115)
- feat: bench stress command for concurrent write testing (Story 7.4) (#113)
- feat: bench compare command for regression detection (Story 7.3) (#111)
- feat: bench run command with quality metrics and latency (Story 7.2) (#109)
- feat: bench generate command and dataset generator (Story 7.1) (#107)
- feat: CLI harvest command and POST /api/harvest (Story 6.5) (#105)
- feat: add harvester config to GET /api/status (Story 6.4) (#103)
- feat: implement Claude Code session harvester (Story 6.2) (#99)
- feat: implement OpenCode session harvester (Story 6.1) (#97)
- feat: implement memory_get and supersedes for memory_write (Story 5.6) (#95)
- feat: configure 30s KeepAlive on MCP server (Story 5.5) (#93)
- feat: enforce workspace on all MCP tools + cross-workspace 'all' (Story 5.3) (#89)
- feat: register all 9 MCP tools on both transports (Story 5.2) (#87)
- feat: mount MCP SSE and Streamable HTTP transports (Story 5.1) (#85)
- feat: add wake-up briefing endpoint (Story 4.6) (#83)
- feat(search): thread-safe config updates + validation tests (#80)
- feat(search): POST /api/query hybrid search pipeline (#75)
- feat(search): POST /api/v1/search BM25 full-text search (#71)
- feat(embed): POST /api/v1/embed trigger + status observability (#69)
- feat(search): POST /api/v1/vsearch vector search endpoint (#67)
- feat(embed): backpressure + retry/failure handling (#65)
- feat(embed): async embedding queue with backoff + concurrency (#63)
- feat(embed): embedding provider interface + Ollama/VoyageAI implementations (#61)
- feat(embed): HNSW migration, embed_status column, embedding sqlc queries (#59)
- feat(cli): init, write, query/search/vsearch commands + env/JSON flags (#57)
- feat(collections): collection management CLI + live watcher attach (#55)
- feat(watcher): implement file watcher with debounced reindex (#53)
- feat(ingestion): integrate chunker into WriteDocument handler (#51)
- feat: Story 2.3 — document write endpoint (POST /api/write)
- feat: Story 2.2 — API middleware (workspace validation, content-type enforcement)
- feat(harness): add b-main base branch rule + PR target check
- feat: nano-brain v2 greenfield — Epic 1 foundation + Epic 2 progress
- feat: interactive first-run setup wizard (closes #43)
- feat(graph): auto-zoom to selected node + neighbors on focus mode
- feat(graph): focus mode on node click + fix node overlap (#37)
- feat(obsidian,db): excludeFolders, frontmatter tags, db:clean --list-only (closes #34)
- feat(obsidian): Obsidian vault integration + fix entity API limit 100→2000 (closes #34)
- feat(kg): scheduled entity extraction job for memory documents (closes #30)
- feat(docs): extend Three.js neural graph to full-page background on all docs pages (closes #28)
- feat(docs): Three.js neural graph animation in hero — nodes + edges + pulse (closes #27)
- feat(docs): custom hover tooltips on MCP tools grid (closes #26)
- feat(docs): CHANGELOG.md + changelog page renders it via marked.js (closes #24)
- feat(docs): add setup guide page — Docker, config, Ollama, MCP connect, verify steps
- feat: add GitHub Pages site — landing, features, changelog, docs (closes #23)

### Fixed
- fix(embed): scope queue scan to registered workspaces only (#187) (#188)
- fix: drop incorrect content_hash unique constraint on documents
- fix: recursive watcher scan + tilde expansion for memory/sessions paths
- fix: register watcher immediately on POST /api/v1/init
- fix(harvest): scope OpenCodeSQLiteHarvester sessions to per-project workspace
- fix(summarize): expand tilde in output_dir and fail-fast on mkdir
- fix(init): default log file path in onboarding prompt
- fix(status): expose actual embedding provider in active_provider field
- fix(embed): reduce maxEmbedChars to 4000 for nomic-embed-text 2048-token limit
- fix(embed,harvest): truncate oversized chunks + strip null bytes
- fix(ci): reset package.json version to 0.0.0-dev for CI version bump
- fix(harvest): enqueue chunk IDs after tx.Commit, not before
- fix(harvest): align SQLite queries to actual OpenCode schema
- fix(harvest): auto-detect opencode.db at ~/.local/share/opencode on macOS
- fix(watcher): move processing file log after IsDir check to reduce noise
- fix(embed): wire watcher+reindex to embed queue, add file-level logs
- fix(mcp): populate kind/language/signature in memory_symbols tool response
- fix(review): post-commit self-review fixes + harness lessons
- fix(watcher): skip directories in processFile
- fix(init): always use factory defaults on overwrite, drop stale config loading
- fix(init): always prompt for harvester session_dir, add Claude Code detection
- fix(reindex): resolve collection by path, not treat root as collection name
- fix(ux): treat harvest 503 as info, not warn on init
- fix(watcher): skip non-existent collection paths silently
- fix(embed): recover embed_failed chunks in periodic scan
- fix(cli): reindex auto-derives workspace hash from --root path
- fix(server): implement POST /api/v1/reindex — replace no-op stub (#162)
- fix(init): register default code collection at workspace root (#161)
- fix(cli): smart recovery on 'cannot connect to nano-brain server' (#141) (#145)
- fix(test): fix integration test build + harness 3.10 branch slug extraction
- fix(lint): resolve all golangci-lint errcheck/unused/ineffassign issues
- fix: use version --json for binary cache check in postinstall
- fix: skip watcher for non-existent collection paths
- fix: help command and unknown command handling
- fix(ci): use nanobrain_dev DB to match default config
- fix: prevent nil pointer panic in WriteDocument when embedding disabled (#82)
- fix: address all PR #45 review findings + add self-review harness gate
- fix(graph): allow dragging focused nodes — add pointerEvents:none to dimmed dots
- fix(graph): hide edge labels ('call') when edges dimmed in focus mode
- fix(graph): hide edge labels when edges are dimmed in focus mode
- fix(graph): Symbol Call Graph — default individual mode + fix cluster edge filter (closes #38)
- fix(graph): collapse unrelated nodes to dots on focus — no label overlap
- fix(watcher): address Gemini review — streaming body, yaml parser, async fs, ready event
- fix(db): eliminate SQLite corruption root causes — readonly check + RESTART checkpoint
- fix(db): add db:clean command and bootstrap orphan/corruption guards (closes #32, #33)
- fix(kg): raise entity API limit 100→2000 so all entities appear in graph
- fix(kg): start extraction cycle 30s after startup instead of 30min
- fix(kg): startup reindex + fast drain for entity extraction queue
- fix(ci,web): web deps install in CI + fix graph node overlap
- fix(web): favicon 404, search mark rendering, missing CI web build (closes #29)
- fix(docs): Three.js — use r128 UMD CDN, fix overflow, fix init timing
- fix(docs): npx nano-brain mcp + add ai-sandbox-wrapper container setup section (closes #25)
- fix(pages): redirect root index.html → docs/index.html
- fix(docs): correct codebase facts — 30 tools, 32 CLI, 11-stage pipeline, 5 languages, accurate MCP config
- fix(ci): skip GitHub release creation if tag already exists (closes #22)
- fix(ci): skip npm publish if version already exists on registry
- fix(ci): use --legacy-peer-deps for npm ci (tree-sitter peer conflict)

### Changed
- refactor(search): normalize SearchResult schema across all endpoints (#73)
- refactor(graph): consolidate 3 useEffects into 1 — address Gemini review
- refactor(graph): shared GraphShell + node cap + truncation banner on all graphs (closes #41)

### Documentation
- docs(harness): add 3 anti-footgun rules to prevent recent merge mistakes (#202)
- docs(agents): origin now HTTPS, simplify git push workflow
- docs(evidence): cleanup-stale-raw end-to-end test (#190)
- docs: clarify summarization no longer writes .md to disk (closes #198)
- docs(agents): refine AGENTS.md/CLAUDE.md/ROADMAP and ignore .sisyphus runtime
- docs(agents): add per-package AGENTS.md files for AI context
- docs: fix container API URL in AGENTS.md — use host.docker.internal:3100
- docs(agents): add git push workflow for container environment (SSH blocked, use HTTPS kokorolx token)
- docs(agents): update harness block with full validation ladder and rules
- docs(roadmap): update status - Pillar 1 complete, Pillar 2a/2b done
- docs(harness): add response-shape + staged-files gates, forbidden practice #14
- docs: add ROADMAP.md with Pillar 1-4 vision
- docs: add per-branch self-review stubs for harness 3.10 gate (#146 #147 #148)
- docs: add self-review evidence for PRs #146 #147 #148
- docs: add npx quick start, doctor command, and npx caveats
- docs: add README.md and landing page for v2
- docs: add npm, CI, license badges to README (closes #21)
- docs(claude): add rule to create GitHub issue before starting any task

### Other
- chore(npm): manual publish 2026.5.2903 (#206)
- chore(npm): commit package-lock.json for shared-workflows compat (#204)
- chore(gitignore): exclude .sisyphus/ orchestrator state
- chore(openspec): archive opencode-multi-db-discovery (#199)
- chore(openspec): mark extend-code-intelligence tasks as complete
- chore(config): add project opencode.json to disable unused MCPs
- chore(skills): remove unused BMad skill bundles
- chore(openspec): archive harvest-summary-only
- chore(openspec): archive 7 completed changes
- chore(openspec): archive embed-queue-workspace-isolation
- chore(openspec): archive fix-harvester-per-project-workspace change
- chore(openspec): archive opencode-sqlite-harvester
- chore(openspec): archive knowledge-graph (implemented + tested)
- chore(openspec): archive reindex-real-impl (already implemented + tested)
- chore(openspec): archive init-default-collections (already implemented + tested)
- chore(openspec): archive doctor-command (complete)
- chore(openspec): archive 4 completed changes (logging, connect-error-ux, harvester-autodetect, workspaces-list-cli)
- chore(ci): upgrade Node.js 20 → 24 in release workflow
- chore: archive npm-scoped-publish OpenSpec
- chore: archive container-server-guard OpenSpec
- chore: archive daemon-management OpenSpec
- chore: bump npm version to 2.0.0-beta.5
- chore: archive OpenSpec enhanced-init
- chore: archive OpenSpec config-commands
- chore: bump npm version to 2.0.0-beta.4
- chore: archive OpenSpec interactive-init
- chore: bump npm version to 2.0.0-beta.3
- chore: bump npm version to 2.0.0-beta.2
- chore: update harness state — ALL 8 EPICS COMPLETE
- chore: update harness state — Epic 7 complete, position 8.1
- chore: update harness state — Story 7.4 done, position 7.5
- chore: update harness state — Story 7.3 done, position 7.4
- chore: update harness state — Story 7.2 done, position 7.3
- chore: update harness state — Story 7.1 done, position 7.2
- chore: update harness state - Epic 6 complete, position Epic 7
- chore: update harness state — Epic 5 complete, advance to Epic 6
- chore: update harness state — Story 5.5 done, advance to 5.6
- chore: update harness state — Story 5.4 done, position 5.5
- chore: update harness state — Story 5.3 done, position 5.4
- chore: update harness state — Story 5.2 done, position 5.3
- chore: update harness state — Story 5.1 done, position 5.2
- chore: Epic 4 complete; advance to Epic 5, Story 5.1
- chore: add smoke:e2e to harness rules and harness-check skill
- chore: update harness state - Story 4.3 done, position 4.4
- chore: update harness-state for Story 4.2 completion
- chore: update harness-state for Story 4.1 completion
- chore: update harness-state for Epic 3 completion
- chore: update harness state — Epic 2 complete, position → 3.1
- chore(bmad): install BMad Builder module
- chore(b-main): greenfield baseline
- chore: migrate workflows to kokorolx/shared-workflows@v1
- chore: fix homepage URL to GitHub Pages docs site
- chore: add repository, homepage, and bugs URLs to package.json

**Install:** `npm install @nano-step/nano-brain@2026.6.0`

---

## [0.0.0] — 2026-05-30

### Added
- feat(cli): add cleanup-stale-raw command (closes #190)
- feat(config): bump summarization.max_tokens default 4096 → 8000 (closes #191)
- feat(harvest): multi-DB OpenCode discovery via db_root (#199, #200)
- feat(openspec): archive completed changes and lock new specs
- feat(graph): add TypeScript, JavaScript, Python graph extractors and CLI commands (#197)
- feat(harvest): filter OpenCode sessions by registered workspaces (#195)
- feat(harvest): summary-only ingestion with unified-path fallback (#189) (#192)
- feat: real migration_version in /api/status + init --force prints harvest result
- feat(init): add --force flag to reset workspace + remove CWD auto-detect
- feat(summarize): add POST /api/v1/summarize endpoint
- feat(init): full onboarding for all config sections
- feat(summarize,init): add debug logs + summarization onboarding
- feat(summarize): add token-bucket rate limiter for LLM calls
- feat(summarize): session summarization pipeline v2026.5.267
- feat(watcher): config-based filter - global + per-workspace exclude/extensions
- feat(watcher): file filtering - gitignore, exclude patterns, allowed extensions
- feat(memory): auto-extract decisions/lessons from sessions (Pillar 3)
- feat(graph): call chain tracing - memory_trace tool + POST /graph/trace (Pillar 1d)
- feat(graph): impact analytics - memory_impact tool + POST /graph/impact (Pillar 1c)
- feat(harvester): add OpenCode SQLite harvester (Pillar 2a)
- feat(graph): add knowledge graph (Pillar 1b)
- feat(cli): add doctor command tests + mark tasks complete
- feat: nano-brain v2 — complete greenfield rewrite (Go + PostgreSQL + pgvector)
- feat(code-intel): symbol extraction with gotreesitter (Pillar 1, issue #174)
- feat(ux): auto-trigger reindex + harvest after init --root
- feat(cli): add reindex command — wire CLI to POST /api/v1/reindex (#159)
- feat(cli+server): comprehensive structured logging (#144) (#148)
- feat(cli): auto-detect opencode session_dir at startup (#147)
- feat(cli): add workspaces list command + real health workspace count (#146)
- feat(npm): migrate to @nano-step/nano-brain + CI auto-publish (#139) (#140)
- feat(cli): add container server guard with port check and auto-config (#137) (#138)
- feat(cli): add daemon management (serve -d, stop, restart) (#135) (#136)
- feat: enhance interactive init wizard (#134)
- feat: config show/check commands
- feat: add version command
- feat: interactive init wizard for first-time setup
- feat: add doctor command for prerequisite checking
- feat: add npx nano-brain support via npm package wrapper
- feat: search telemetry with 90-day retention (Story 8.6)
- feat: tags endpoint, reindex API, enhanced workspaces (Story 8.5)
- feat: CLI operations commands — logs, docker, status, db:migrate goose (Story 8.4)
- feat: config hot-reload endpoint POST /api/reload-config (Story 8.3)
- feat: v1 SQLite to PostgreSQL migration command (Story 8.1)
- feat: bench --help and JSON round-trip validation (Story 7.5) (#115)
- feat: bench stress command for concurrent write testing (Story 7.4) (#113)
- feat: bench compare command for regression detection (Story 7.3) (#111)
- feat: bench run command with quality metrics and latency (Story 7.2) (#109)
- feat: bench generate command and dataset generator (Story 7.1) (#107)
- feat: CLI harvest command and POST /api/harvest (Story 6.5) (#105)
- feat: add harvester config to GET /api/status (Story 6.4) (#103)
- feat: implement Claude Code session harvester (Story 6.2) (#99)
- feat: implement OpenCode session harvester (Story 6.1) (#97)
- feat: implement memory_get and supersedes for memory_write (Story 5.6) (#95)
- feat: configure 30s KeepAlive on MCP server (Story 5.5) (#93)
- feat: enforce workspace on all MCP tools + cross-workspace 'all' (Story 5.3) (#89)
- feat: register all 9 MCP tools on both transports (Story 5.2) (#87)
- feat: mount MCP SSE and Streamable HTTP transports (Story 5.1) (#85)
- feat: add wake-up briefing endpoint (Story 4.6) (#83)
- feat(search): thread-safe config updates + validation tests (#80)
- feat(search): POST /api/query hybrid search pipeline (#75)
- feat(search): POST /api/v1/search BM25 full-text search (#71)
- feat(embed): POST /api/v1/embed trigger + status observability (#69)
- feat(search): POST /api/v1/vsearch vector search endpoint (#67)
- feat(embed): backpressure + retry/failure handling (#65)
- feat(embed): async embedding queue with backoff + concurrency (#63)
- feat(embed): embedding provider interface + Ollama/VoyageAI implementations (#61)
- feat(embed): HNSW migration, embed_status column, embedding sqlc queries (#59)
- feat(cli): init, write, query/search/vsearch commands + env/JSON flags (#57)
- feat(collections): collection management CLI + live watcher attach (#55)
- feat(watcher): implement file watcher with debounced reindex (#53)
- feat(ingestion): integrate chunker into WriteDocument handler (#51)
- feat: Story 2.3 — document write endpoint (POST /api/write)
- feat: Story 2.2 — API middleware (workspace validation, content-type enforcement)
- feat(harness): add b-main base branch rule + PR target check
- feat: nano-brain v2 greenfield — Epic 1 foundation + Epic 2 progress
- feat: interactive first-run setup wizard (closes #43)
- feat(graph): auto-zoom to selected node + neighbors on focus mode
- feat(graph): focus mode on node click + fix node overlap (#37)
- feat(obsidian,db): excludeFolders, frontmatter tags, db:clean --list-only (closes #34)
- feat(obsidian): Obsidian vault integration + fix entity API limit 100→2000 (closes #34)
- feat(kg): scheduled entity extraction job for memory documents (closes #30)
- feat(docs): extend Three.js neural graph to full-page background on all docs pages (closes #28)
- feat(docs): Three.js neural graph animation in hero — nodes + edges + pulse (closes #27)
- feat(docs): custom hover tooltips on MCP tools grid (closes #26)
- feat(docs): CHANGELOG.md + changelog page renders it via marked.js (closes #24)
- feat(docs): add setup guide page — Docker, config, Ollama, MCP connect, verify steps
- feat: add GitHub Pages site — landing, features, changelog, docs (closes #23)

### Fixed
- fix(embed): scope queue scan to registered workspaces only (#187) (#188)
- fix: drop incorrect content_hash unique constraint on documents
- fix: recursive watcher scan + tilde expansion for memory/sessions paths
- fix: register watcher immediately on POST /api/v1/init
- fix(harvest): scope OpenCodeSQLiteHarvester sessions to per-project workspace
- fix(summarize): expand tilde in output_dir and fail-fast on mkdir
- fix(init): default log file path in onboarding prompt
- fix(status): expose actual embedding provider in active_provider field
- fix(embed): reduce maxEmbedChars to 4000 for nomic-embed-text 2048-token limit
- fix(embed,harvest): truncate oversized chunks + strip null bytes
- fix(ci): reset package.json version to 0.0.0-dev for CI version bump
- fix(harvest): enqueue chunk IDs after tx.Commit, not before
- fix(harvest): align SQLite queries to actual OpenCode schema
- fix(harvest): auto-detect opencode.db at ~/.local/share/opencode on macOS
- fix(watcher): move processing file log after IsDir check to reduce noise
- fix(embed): wire watcher+reindex to embed queue, add file-level logs
- fix(mcp): populate kind/language/signature in memory_symbols tool response
- fix(review): post-commit self-review fixes + harness lessons
- fix(watcher): skip directories in processFile
- fix(init): always use factory defaults on overwrite, drop stale config loading
- fix(init): always prompt for harvester session_dir, add Claude Code detection
- fix(reindex): resolve collection by path, not treat root as collection name
- fix(ux): treat harvest 503 as info, not warn on init
- fix(watcher): skip non-existent collection paths silently
- fix(embed): recover embed_failed chunks in periodic scan
- fix(cli): reindex auto-derives workspace hash from --root path
- fix(server): implement POST /api/v1/reindex — replace no-op stub (#162)
- fix(init): register default code collection at workspace root (#161)
- fix(cli): smart recovery on 'cannot connect to nano-brain server' (#141) (#145)
- fix(test): fix integration test build + harness 3.10 branch slug extraction
- fix(lint): resolve all golangci-lint errcheck/unused/ineffassign issues
- fix: use version --json for binary cache check in postinstall
- fix: skip watcher for non-existent collection paths
- fix: help command and unknown command handling
- fix(ci): use nanobrain_dev DB to match default config
- fix: prevent nil pointer panic in WriteDocument when embedding disabled (#82)
- fix: address all PR #45 review findings + add self-review harness gate
- fix(graph): allow dragging focused nodes — add pointerEvents:none to dimmed dots
- fix(graph): hide edge labels ('call') when edges dimmed in focus mode
- fix(graph): hide edge labels when edges are dimmed in focus mode
- fix(graph): Symbol Call Graph — default individual mode + fix cluster edge filter (closes #38)
- fix(graph): collapse unrelated nodes to dots on focus — no label overlap
- fix(watcher): address Gemini review — streaming body, yaml parser, async fs, ready event
- fix(db): eliminate SQLite corruption root causes — readonly check + RESTART checkpoint
- fix(db): add db:clean command and bootstrap orphan/corruption guards (closes #32, #33)
- fix(kg): raise entity API limit 100→2000 so all entities appear in graph
- fix(kg): start extraction cycle 30s after startup instead of 30min
- fix(kg): startup reindex + fast drain for entity extraction queue
- fix(ci,web): web deps install in CI + fix graph node overlap
- fix(web): favicon 404, search mark rendering, missing CI web build (closes #29)
- fix(docs): Three.js — use r128 UMD CDN, fix overflow, fix init timing
- fix(docs): npx nano-brain mcp + add ai-sandbox-wrapper container setup section (closes #25)
- fix(pages): redirect root index.html → docs/index.html
- fix(docs): correct codebase facts — 30 tools, 32 CLI, 11-stage pipeline, 5 languages, accurate MCP config
- fix(ci): skip GitHub release creation if tag already exists (closes #22)
- fix(ci): skip npm publish if version already exists on registry
- fix(ci): use --legacy-peer-deps for npm ci (tree-sitter peer conflict)

### Changed
- refactor(search): normalize SearchResult schema across all endpoints (#73)
- refactor(graph): consolidate 3 useEffects into 1 — address Gemini review
- refactor(graph): shared GraphShell + node cap + truncation banner on all graphs (closes #41)

### Documentation
- docs(harness): add 3 anti-footgun rules to prevent recent merge mistakes (#202)
- docs(agents): origin now HTTPS, simplify git push workflow
- docs(evidence): cleanup-stale-raw end-to-end test (#190)
- docs: clarify summarization no longer writes .md to disk (closes #198)
- docs(agents): refine AGENTS.md/CLAUDE.md/ROADMAP and ignore .sisyphus runtime
- docs(agents): add per-package AGENTS.md files for AI context
- docs: fix container API URL in AGENTS.md — use host.docker.internal:3100
- docs(agents): add git push workflow for container environment (SSH blocked, use HTTPS kokorolx token)
- docs(agents): update harness block with full validation ladder and rules
- docs(roadmap): update status - Pillar 1 complete, Pillar 2a/2b done
- docs(harness): add response-shape + staged-files gates, forbidden practice #14
- docs: add ROADMAP.md with Pillar 1-4 vision
- docs: add per-branch self-review stubs for harness 3.10 gate (#146 #147 #148)
- docs: add self-review evidence for PRs #146 #147 #148
- docs: add npx quick start, doctor command, and npx caveats
- docs: add README.md and landing page for v2
- docs: add npm, CI, license badges to README (closes #21)
- docs(claude): add rule to create GitHub issue before starting any task

### Other
- chore(npm): commit package-lock.json for shared-workflows compat (#204)
- chore(gitignore): exclude .sisyphus/ orchestrator state
- chore(openspec): archive opencode-multi-db-discovery (#199)
- chore(openspec): mark extend-code-intelligence tasks as complete
- chore(config): add project opencode.json to disable unused MCPs
- chore(skills): remove unused BMad skill bundles
- chore(openspec): archive harvest-summary-only
- chore(openspec): archive 7 completed changes
- chore(openspec): archive embed-queue-workspace-isolation
- chore(openspec): archive fix-harvester-per-project-workspace change
- chore(openspec): archive opencode-sqlite-harvester
- chore(openspec): archive knowledge-graph (implemented + tested)
- chore(openspec): archive reindex-real-impl (already implemented + tested)
- chore(openspec): archive init-default-collections (already implemented + tested)
- chore(openspec): archive doctor-command (complete)
- chore(openspec): archive 4 completed changes (logging, connect-error-ux, harvester-autodetect, workspaces-list-cli)
- chore(ci): upgrade Node.js 20 → 24 in release workflow
- chore: archive npm-scoped-publish OpenSpec
- chore: archive container-server-guard OpenSpec
- chore: archive daemon-management OpenSpec
- chore: bump npm version to 2.0.0-beta.5
- chore: archive OpenSpec enhanced-init
- chore: archive OpenSpec config-commands
- chore: bump npm version to 2.0.0-beta.4
- chore: archive OpenSpec interactive-init
- chore: bump npm version to 2.0.0-beta.3
- chore: bump npm version to 2.0.0-beta.2
- chore: update harness state — ALL 8 EPICS COMPLETE
- chore: update harness state — Epic 7 complete, position 8.1
- chore: update harness state — Story 7.4 done, position 7.5
- chore: update harness state — Story 7.3 done, position 7.4
- chore: update harness state — Story 7.2 done, position 7.3
- chore: update harness state — Story 7.1 done, position 7.2
- chore: update harness state - Epic 6 complete, position Epic 7
- chore: update harness state — Epic 5 complete, advance to Epic 6
- chore: update harness state — Story 5.5 done, advance to 5.6
- chore: update harness state — Story 5.4 done, position 5.5
- chore: update harness state — Story 5.3 done, position 5.4
- chore: update harness state — Story 5.2 done, position 5.3
- chore: update harness state — Story 5.1 done, position 5.2
- chore: Epic 4 complete; advance to Epic 5, Story 5.1
- chore: add smoke:e2e to harness rules and harness-check skill
- chore: update harness state - Story 4.3 done, position 4.4
- chore: update harness-state for Story 4.2 completion
- chore: update harness-state for Story 4.1 completion
- chore: update harness-state for Epic 3 completion
- chore: update harness state — Epic 2 complete, position → 3.1
- chore(bmad): install BMad Builder module
- chore(b-main): greenfield baseline
- chore: migrate workflows to kokorolx/shared-workflows@v1
- chore: fix homepage URL to GitHub Pages docs site
- chore: add repository, homepage, and bugs URLs to package.json

**Install:** `npm install @nano-step/nano-brain@0.0.0`

---

Format follows [Keep a Changelog](https://keepachangelog.com/en/1.0.0/).

---

## [2026.6.0] — 2026-05-30

### Added

  # 4. START the NEW binary (do NOT start the old one — it would auto-register orphans again)
  nano-brain
  ```

  **Notes:**
  - Orphan summary documents are LLM-generated and cannot be regenerated by the new code (the underlying sessions are now skipped). Save the `--dry-run` output as your record.
  - **V1 migration users:** if you previously imported data with `nano-brain db:migrate --from-v1` using the default `workspace_hash = "default"` (the implicit workspace when `--workspace` is not supplied), those documents are orphans and will block migration 00011 with error 23503. They will appear in `cleanup-orphan-workspaces --dry-run` output. Register the target workspace with `nano-brain init --root=<path>` before running cleanup, or let cleanup delete them and re-import post-migration with the new binary.
  - On large tables (>1M documents), migration 00011 validates every row and acquires a `ShareRowExclusiveLock`. Expect 30-60s of blocked writes. For very large deployments, consider applying `ADD CONSTRAINT ... NOT VALID` + `VALIDATE CONSTRAINT` manually.
  - Full test cycle artifacts at `ai/test-case/rri-t/summary/` (RRI-T), `openspec/changes/fix-summary-workspace-registration-leaks/` (proposal + spec deltas), and `docs/evidence/fix-summary-workspace-registration-leaks/` (Phase G user-flow evidence).

### Fixes
- fix(config): `NANO_BRAIN_CONFIG` (and `--config`) now strip leading/trailing whitespace, and a `WARNING:` is printed to stderr when the explicitly-set path does not exist (previously silently fell back to defaults — a production footgun for typos in container env values) (#224)
- fix(handler): wrap `ResetWorkspace` document+workspace deletion in a single transaction with rollback — matches the pattern already shipped in `RemoveWorkspace` (#155). Prevents orphaned documents if the workspace delete fails after docs are already removed (#225)

### Features

- **feat(summary): restore disk persistence for summaries (#258).** Session summaries are now written to disk as `.md` files in addition to PostgreSQL, enabling integration with Obsidian and other filesystem-based markdown tools. Disk writes are **enabled by default**.

  **File layout:**
  ```
  <output_dir>/<workspace_name>/<source>_<slug-title>_<YYYY-MM-DD>.md
  ```
  Default `output_dir`: `~/.nano-brain/summaries`. Tilde is expanded at config load time.

  **Opt out** (DB-only persistence, matching previous behavior since #192):
  ```yaml
  summarization:
    write_to_disk: false
  ```

  **Backfill existing summaries** to disk:
  ```bash
  # Preview
  nano-brain backfill-summaries --dry-run

  # Apply
  nano-brain backfill-summaries

  # Optional filters
  nano-brain backfill-summaries --workspace=nano-brain --since=2026-05-01
  ```

  **Safety properties:**
  - Disk write is atomic (`.tmp` + `os.Rename` on POSIX) — no partial files on crash
  - Disk failure (permissions, disk full) logs a WARN but does NOT roll back the DB transaction (DB is source of truth)
  - Idempotent: re-persisting the same session overwrites the same file
  - Collision-safe: if two sessions produce the same path with different content, the second gets a `_<sha8-of-session-id>` suffix

  **Note for upgrading operators**: After upgrade, summaries will start appearing in `~/.nano-brain/summaries/` automatically. To preserve the previous DB-only behavior, set `write_to_disk: false`. Pre-existing 167 summaries in the DB are not auto-backfilled — run `backfill-summaries` manually if you want them on disk.

- feat(cli): `get`, `tags`, `multi-get` commands — fetch a single document by source_path or UUID, list all tags with counts, and batch-fetch multiple documents in one round-trip; backed by `POST /api/v1/get`, `GET /api/v1/tags` (existing), and `POST /api/v1/multi-get` REST endpoints (#152)
- feat(cli): `--tags=t1,t2,t3` filter on query/search/vsearch — filters results to docs whose tags overlap (PostgreSQL `&&` array op) with the given set; works in --workspace= or --scope=all mode (#160)
- feat(cli): `workspaces remove --workspace=<hash>` — destructive workspace deletion with `--dry-run` preview and `--force` safety gate; backed by `DELETE /api/v1/workspaces/:hash` REST endpoint wrapped in a single transaction (#155)
- feat(cli): wake-up command — pretty/JSON workspace briefing at session start (#151, PR #216)
- feat(cli): `--scope=all` flag on query/search/vsearch for cross-workspace search (#156, PR #217)
- feat(config): `NANO_BRAIN_CONFIG` env var support — precedence `--config` flag > env var > `~/.nano-brain/config.yml`. Enables Docker/k8s deployments to point at a container-specific config without mounting over the host's default.

### Documentation
- docs(roadmap): reconcile ROADMAP.md status with actually shipped features (#214, PR #215)
- docs(readme): document `NANO_BRAIN_CONFIG` env var + Docker example

---

## [2026.5.267] — 2026-05-26

### Features
- feat(cli): `--tags=t1,t2,t3` filter on query/search/vsearch — filters results to docs whose tags overlap (PostgreSQL `&&` array op) with the given set; works in --workspace= or --scope=all mode (#160)
- feat(summarize): session summarization pipeline — LLM-powered structured summaries for harvested sessions
- feat(summarize): map-reduce pipeline with strip, parallel map, hierarchical reduce for sessions up to 1M tokens
- feat(summarize): OpenAI-compatible LLM client with SSE streaming, retry (3x backoff for 429/5xx)
- feat(summarize): persist summaries as `.md` files + embed in vector DB under `session-summary` collection
- feat(summarize): idempotent upsert via `summary://opencode/{id}` source path — unchanged sessions skipped
- feat(summarize): cross-session relationship links (parent/child/sibling) in summary header
- feat(harvest): wire summarizer into OpenCode SQLite + Claude Code harvesters — runs after successful harvest
- feat(config): `summarization` config block — provider_url, api_key, model, max_tokens, concurrency

### Documentation
- docs: add `summarization` config section to README with ai-proxy setup example
- docs: document `NANO_BRAIN_SUMMARIZE_API_KEY` env var

**Install:** `npm install nano-brain@2026.5.267` · `npx nano-brain@latest`

---

## [2026.8.19] — 2026-05-25

### Features
- feat(cli): `--tags=t1,t2,t3` filter on query/search/vsearch — filters results to docs whose tags overlap (PostgreSQL `&&` array op) with the given set; works in --workspace= or --scope=all mode (#160)
- feat: nano-brain v2 — complete greenfield rewrite (Go + PostgreSQL + pgvector)
- feat: interactive first-run setup wizard (closes #43)
- feat(graph): auto-zoom to selected node + neighbors on focus mode
- feat(graph): focus mode on node click + fix node overlap (#37)
- feat(obsidian,db): excludeFolders, frontmatter tags, db:clean --list-only (closes #34)
- feat(obsidian): Obsidian vault integration + fix entity API limit 100→2000 (closes #34)
- feat(kg): scheduled entity extraction job for memory documents (closes #30)
- feat(docs): extend Three.js neural graph to full-page background on all docs pages (closes #28)
- feat(docs): Three.js neural graph animation in hero — nodes + edges + pulse (closes #27)
- feat(docs): custom hover tooltips on MCP tools grid (closes #26)
- feat(docs): CHANGELOG.md + changelog page renders it via marked.js (closes #24)
- feat(docs): add setup guide page — Docker, config, Ollama, MCP connect, verify steps
- feat: add GitHub Pages site — landing, features, changelog, docs (closes #23)

### Bug Fixes
- fix(graph): allow dragging focused nodes — add pointerEvents:none to dimmed dots
- fix(graph): hide edge labels ('call') when edges dimmed in focus mode
- fix(graph): hide edge labels when edges are dimmed in focus mode
- fix(graph): Symbol Call Graph — default individual mode + fix cluster edge filter (closes #38)
- fix(graph): collapse unrelated nodes to dots on focus — no label overlap
- fix(watcher): address Gemini review — streaming body, yaml parser, async fs, ready event
- fix(db): eliminate SQLite corruption root causes — readonly check + RESTART checkpoint
- fix(db): add db:clean command and bootstrap orphan/corruption guards (closes #32, #33)
- fix(kg): raise entity API limit 100→2000 so all entities appear in graph
- fix(kg): start extraction cycle 30s after startup instead of 30min
- fix(kg): startup reindex + fast drain for entity extraction queue
- fix(ci,web): web deps install in CI + fix graph node overlap
- fix(web): favicon 404, search mark rendering, missing CI web build (closes #29)
- fix(docs): Three.js — use r128 UMD CDN, fix overflow, fix init timing
- fix(docs): npx nano-brain mcp + add ai-sandbox-wrapper container setup section (closes #25)
- fix(pages): redirect root index.html → docs/index.html
- fix(docs): correct codebase facts — 30 tools, 32 CLI, 11-stage pipeline, 5 languages, accurate MCP config
- fix(ci): skip GitHub release creation if tag already exists (closes #22)
- fix(ci): skip npm publish if version already exists on registry
- fix(ci): use --legacy-peer-deps for npm ci (tree-sitter peer conflict)

### Documentation
- docs: add npm, CI, license badges to README (closes #21)
- docs(claude): add rule to create GitHub issue before starting any task

### Other
- chore: update CHANGELOG.md for v2026.8.19 [skip ci]
- chore: update CHANGELOG.md for v2026.8.19 [skip ci]
- chore: fix homepage URL to GitHub Pages docs site
- chore: add repository, homepage, and bugs URLs to package.json
- chore: update CHANGELOG.md for v2026.8.19 [skip ci]

**Install:** `npm install nano-brain@2026.8.19` · `npx nano-brain@latest`

---

## [2026.8.19] — 2026-05-16

### Features
- feat(cli): `--tags=t1,t2,t3` filter on query/search/vsearch — filters results to docs whose tags overlap (PostgreSQL `&&` array op) with the given set; works in --workspace= or --scope=all mode (#160)
- feat: interactive first-run setup wizard (closes #43)
- feat(graph): auto-zoom to selected node + neighbors on focus mode
- feat(graph): focus mode on node click + fix node overlap (#37)
- feat(obsidian,db): excludeFolders, frontmatter tags, db:clean --list-only (closes #34)
- feat(obsidian): Obsidian vault integration + fix entity API limit 100→2000 (closes #34)
- feat(kg): scheduled entity extraction job for memory documents (closes #30)
- feat(docs): extend Three.js neural graph to full-page background on all docs pages (closes #28)
- feat(docs): Three.js neural graph animation in hero — nodes + edges + pulse (closes #27)
- feat(docs): custom hover tooltips on MCP tools grid (closes #26)
- feat(docs): CHANGELOG.md + changelog page renders it via marked.js (closes #24)
- feat(docs): add setup guide page — Docker, config, Ollama, MCP connect, verify steps
- feat: add GitHub Pages site — landing, features, changelog, docs (closes #23)

### Bug Fixes
- fix(graph): allow dragging focused nodes — add pointerEvents:none to dimmed dots
- fix(graph): hide edge labels ('call') when edges dimmed in focus mode
- fix(graph): hide edge labels when edges are dimmed in focus mode
- fix(graph): Symbol Call Graph — default individual mode + fix cluster edge filter (closes #38)
- fix(graph): collapse unrelated nodes to dots on focus — no label overlap
- fix(watcher): address Gemini review — streaming body, yaml parser, async fs, ready event
- fix(db): eliminate SQLite corruption root causes — readonly check + RESTART checkpoint
- fix(db): add db:clean command and bootstrap orphan/corruption guards (closes #32, #33)
- fix(kg): raise entity API limit 100→2000 so all entities appear in graph
- fix(kg): start extraction cycle 30s after startup instead of 30min
- fix(kg): startup reindex + fast drain for entity extraction queue
- fix(ci,web): web deps install in CI + fix graph node overlap
- fix(web): favicon 404, search mark rendering, missing CI web build (closes #29)
- fix(docs): Three.js — use r128 UMD CDN, fix overflow, fix init timing
- fix(docs): npx nano-brain mcp + add ai-sandbox-wrapper container setup section (closes #25)
- fix(pages): redirect root index.html → docs/index.html
- fix(docs): correct codebase facts — 30 tools, 32 CLI, 11-stage pipeline, 5 languages, accurate MCP config
- fix(ci): skip GitHub release creation if tag already exists (closes #22)
- fix(ci): skip npm publish if version already exists on registry
- fix(ci): use --legacy-peer-deps for npm ci (tree-sitter peer conflict)

### Documentation
- docs: add npm, CI, license badges to README (closes #21)
- docs(claude): add rule to create GitHub issue before starting any task

### Other
- chore: update CHANGELOG.md for v2026.8.19 [skip ci]
- chore: fix homepage URL to GitHub Pages docs site
- chore: add repository, homepage, and bugs URLs to package.json
- chore: update CHANGELOG.md for v2026.8.19 [skip ci]

**Install:** `npm install nano-brain@2026.8.19` · `npx nano-brain@latest`

---

## [2026.8.19] — 2026-05-16

### Features
- feat(cli): `--tags=t1,t2,t3` filter on query/search/vsearch — filters results to docs whose tags overlap (PostgreSQL `&&` array op) with the given set; works in --workspace= or --scope=all mode (#160)
- feat(graph): auto-zoom to selected node + neighbors on focus mode
- feat(graph): focus mode on node click + fix node overlap (#37)
- feat(obsidian,db): excludeFolders, frontmatter tags, db:clean --list-only (closes #34)
- feat(obsidian): Obsidian vault integration + fix entity API limit 100→2000 (closes #34)
- feat(kg): scheduled entity extraction job for memory documents (closes #30)
- feat(docs): extend Three.js neural graph to full-page background on all docs pages (closes #28)
- feat(docs): Three.js neural graph animation in hero — nodes + edges + pulse (closes #27)
- feat(docs): custom hover tooltips on MCP tools grid (closes #26)
- feat(docs): CHANGELOG.md + changelog page renders it via marked.js (closes #24)
- feat(docs): add setup guide page — Docker, config, Ollama, MCP connect, verify steps
- feat: add GitHub Pages site — landing, features, changelog, docs (closes #23)

### Bug Fixes
- fix(graph): allow dragging focused nodes — add pointerEvents:none to dimmed dots
- fix(graph): hide edge labels ('call') when edges dimmed in focus mode
- fix(graph): hide edge labels when edges are dimmed in focus mode
- fix(graph): Symbol Call Graph — default individual mode + fix cluster edge filter (closes #38)
- fix(graph): collapse unrelated nodes to dots on focus — no label overlap
- fix(watcher): address Gemini review — streaming body, yaml parser, async fs, ready event
- fix(db): eliminate SQLite corruption root causes — readonly check + RESTART checkpoint
- fix(db): add db:clean command and bootstrap orphan/corruption guards (closes #32, #33)
- fix(kg): raise entity API limit 100→2000 so all entities appear in graph
- fix(kg): start extraction cycle 30s after startup instead of 30min
- fix(kg): startup reindex + fast drain for entity extraction queue
- fix(ci,web): web deps install in CI + fix graph node overlap
- fix(web): favicon 404, search mark rendering, missing CI web build (closes #29)
- fix(docs): Three.js — use r128 UMD CDN, fix overflow, fix init timing
- fix(docs): npx nano-brain mcp + add ai-sandbox-wrapper container setup section (closes #25)
- fix(pages): redirect root index.html → docs/index.html
- fix(docs): correct codebase facts — 30 tools, 32 CLI, 11-stage pipeline, 5 languages, accurate MCP config
- fix(ci): skip GitHub release creation if tag already exists (closes #22)
- fix(ci): skip npm publish if version already exists on registry
- fix(ci): use --legacy-peer-deps for npm ci (tree-sitter peer conflict)

### Documentation
- docs: add npm, CI, license badges to README (closes #21)
- docs(claude): add rule to create GitHub issue before starting any task

### Other
- chore: fix homepage URL to GitHub Pages docs site
- chore: add repository, homepage, and bugs URLs to package.json
- chore: update CHANGELOG.md for v2026.8.19 [skip ci]

**Install:** `npm install nano-brain@2026.8.19` · `npx nano-brain@latest`

---

## [2026.8.19] — 2026-05-16

### Features
- feat(cli): `--tags=t1,t2,t3` filter on query/search/vsearch — filters results to docs whose tags overlap (PostgreSQL `&&` array op) with the given set; works in --workspace= or --scope=all mode (#160)
- feat(graph): auto-zoom to selected node + neighbors on focus mode
- feat(graph): focus mode on node click + fix node overlap (#37)
- feat(obsidian,db): excludeFolders, frontmatter tags, db:clean --list-only (closes #34)
- feat(obsidian): Obsidian vault integration + fix entity API limit 100→2000 (closes #34)
- feat(kg): scheduled entity extraction job for memory documents (closes #30)
- feat(docs): extend Three.js neural graph to full-page background on all docs pages (closes #28)
- feat(docs): Three.js neural graph animation in hero — nodes + edges + pulse (closes #27)
- feat(docs): custom hover tooltips on MCP tools grid (closes #26)
- feat(docs): CHANGELOG.md + changelog page renders it via marked.js (closes #24)
- feat(docs): add setup guide page — Docker, config, Ollama, MCP connect, verify steps
- feat: add GitHub Pages site — landing, features, changelog, docs (closes #23)

### Bug Fixes
- fix(graph): allow dragging focused nodes — add pointerEvents:none to dimmed dots
- fix(graph): hide edge labels ('call') when edges dimmed in focus mode
- fix(graph): hide edge labels when edges are dimmed in focus mode
- fix(graph): Symbol Call Graph — default individual mode + fix cluster edge filter (closes #38)
- fix(graph): collapse unrelated nodes to dots on focus — no label overlap
- fix(watcher): address Gemini review — streaming body, yaml parser, async fs, ready event
- fix(db): eliminate SQLite corruption root causes — readonly check + RESTART checkpoint
- fix(db): add db:clean command and bootstrap orphan/corruption guards (closes #32, #33)
- fix(kg): raise entity API limit 100→2000 so all entities appear in graph
- fix(kg): start extraction cycle 30s after startup instead of 30min
- fix(kg): startup reindex + fast drain for entity extraction queue
- fix(ci,web): web deps install in CI + fix graph node overlap
- fix(web): favicon 404, search mark rendering, missing CI web build (closes #29)
- fix(docs): Three.js — use r128 UMD CDN, fix overflow, fix init timing
- fix(docs): npx nano-brain mcp + add ai-sandbox-wrapper container setup section (closes #25)
- fix(pages): redirect root index.html → docs/index.html
- fix(docs): correct codebase facts — 30 tools, 32 CLI, 11-stage pipeline, 5 languages, accurate MCP config
- fix(ci): skip GitHub release creation if tag already exists (closes #22)
- fix(ci): skip npm publish if version already exists on registry
- fix(ci): use --legacy-peer-deps for npm ci (tree-sitter peer conflict)

### Documentation
- docs: add npm, CI, license badges to README (closes #21)
- docs(claude): add rule to create GitHub issue before starting any task

**Install:** `npm install nano-brain@2026.8.19` · `npx nano-brain@latest`

---

## [2026.8.19] — 2026-05-15

### Bug Fixes

- **Workspace guard** — server no longer creates a database for `--root` paths not declared in `config.workspaces`. Falls back to closest configured workspace via longest-prefix match, then first workspace. Prevents orphaned DB accumulation. Closes [#19](https://github.com/nano-step/nano-brain/issues/19).
- **CLI pre-resolution** — `cli/index.ts` no longer pre-resolves the DB path from `process.cwd()` for the `mcp` command, which was bypassing the workspace guard entirely.
- **CI: skip existing release** — `Publish Stable` workflow no longer fails when the GitHub release tag already exists. Closes [#22](https://github.com/nano-step/nano-brain/issues/22).
- **CI: peer deps** — use `--legacy-peer-deps` in GitHub Actions to resolve `tree-sitter` peer conflict.

### Infrastructure

- Added `develop` branch → `npm publish --tag beta` + GitHub pre-release on every push.
- Added `master` branch → `npm publish --tag latest` + GitHub release with auto-generated changelog.
- Added npm, CI, and license badges to README.
- CLAUDE.md: every npm publish must have a changelog; create GitHub issue before starting any task.

**Install:** `npm install nano-brain@2026.8.19` · `npx nano-brain@latest`

---

## [2026.6.2] — 2026-03-17

### Features — Memory Intelligence v2

- **Entity Pruning** — background job (6h interval) soft-deletes contradicted entities after 30 days and orphan entities after 90 days; hard-deletes after 30-day retention.
- **LLM Categorization** — async fire-and-forget assigns `llm:` category tags after every `memory_write`.
- **Preference Learning** — Thompson Sampling bandits track which content types the agent retrieves most; RRF blend weights adapt over time.
- **Schema v7** — `pruned_at` column on `memory_entities`.

### Features — Search Quality

- **Query Expansion** — LLM generates 2–3 query variants before search for better recall.
- **Tag Display** — `auto:` and `llm:` tags now visible in search results (verbose + compact modes).
- **Backfill CLI** — `nano-brain categorize-backfill` to LLM-categorize existing documents.
- Wave 7: recency boost for sessions/memory collections.
- Wave 6: length normalization penalty using `charLength`.
- Wave 5: temporal metadata (`createdAt`) in `SearchResult`.
- Wave 4: Qdrant `project_hash` payload filter and backfill.
- Wave 3: FTS workspace isolation (strict filter).
- Wave 2: fix `supersedeDocument` bug.
- Wave 1: `domain_type` and `last_reinforced_at` schema columns.

### Features — Token Reduction

- **MCP Response Caps** — hard limits on all unbounded tools: `memory_get` (200 lines), `code_impact` (depth 3, 50 entries), `code_context` (20 callers/callees).
- **Compact mode default** — search tools return compact format (~60% fewer tokens).
- Heading-aware chunking (900 tokens, 15% overlap).

### Infrastructure

- Replaced sqlite-vec with Qdrant as sole vector store.
- Added benchmark suite — data generator, runner, compare CLI.
- Consolidation decisions now reconciled automatically in the background.

**Install:** `npm install nano-brain@2026.6.2`

---

## Earlier releases

Full history available on [GitHub Releases](https://github.com/nano-step/nano-brain/releases).

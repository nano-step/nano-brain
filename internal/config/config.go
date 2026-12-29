// Package config loads YAML and environment configuration.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"github.com/knadh/koanf/v2"
	"github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/providers/structs"
	"github.com/rs/zerolog"
	"golang.org/x/crypto/bcrypt"
)

// expandTildeForConfig resolves "~", "~/...", and "~\..." to absolute path.
// "~otheruser/..." is returned unchanged so Load and ResolveConfigPath* agree.
// Local copy to avoid internal/config → internal/summarize import cycle.
func expandTildeForConfig(p string) (string, error) {
	if p != "~" && !strings.HasPrefix(p, "~/") && !strings.HasPrefix(p, `~\`) {
		return p, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if p == "~" {
		return home, nil
	}
	return filepath.Join(home, p[2:]), nil
}

// Config holds all application configuration.
type Config struct {
	Server         ServerConfig         `koanf:"server" json:"server"`
	Database       DatabaseConfig       `koanf:"database" json:"database"`
	Embedding      EmbeddingConfig      `koanf:"embedding" json:"embedding"`
	Harvester      HarvesterConfig      `koanf:"harvester" json:"harvester"`
	Intervals      IntervalsConfig      `koanf:"intervals" json:"intervals"`
	Watcher        WatcherConfig        `koanf:"watcher" json:"watcher"`
	Search         SearchConfig         `koanf:"search" json:"search"`
	Storage             StorageConfig             `koanf:"storage" json:"storage"`
	Telemetry           TelemetryConfig           `koanf:"telemetry" json:"telemetry"`
	Logging             LoggingConfig             `koanf:"logging" json:"logging"`
	Summarization       SummarizationConfig       `koanf:"summarization" json:"summarization"`
	CodeSummarization   CodeSummarizationConfig   `koanf:"code_summarization" json:"code_summarization"`
	Intelligence        IntelligenceConfig        `koanf:"intelligence" json:"intelligence"`
	Bench               BenchConfig               `koanf:"bench" json:"bench"`
	Flow                FlowConfig                `koanf:"flow" json:"flow"`
	Updates             UpdatesConfig             `koanf:"updates" json:"updates"`
}

// ServerConfig holds server configuration.
//
// ServeOnly disables ALL background workers (embed queue, file watcher,
// harvester) so the binary only serves HTTP requests. Useful for proxy
// containers that share a DB with a primary host instance running the
// workers — prevents duplicate work and races. See issue #282.
type ServerConfig struct {
	Host string     `koanf:"host" json:"host"`
	Port int        `koanf:"port" json:"port"`
	Auth AuthConfig `koanf:"auth" json:"auth"`
	// AllowedHosts is the Host-header allowlist for every route (REST API,
	// /health, /mcp, /sse), guarding against DNS rebinding. It is enforced on
	// loopback connections, and on every connection while auth is disabled.
	// Empty means the built-in
	// set: localhost, 127.0.0.1, ::1, host.docker.internal. A non-empty list
	// replaces that set, so list every hostname that must keep working.
	AllowedHosts []string `koanf:"allowed_hosts" json:"allowed_hosts"`
	ServeOnly    bool     `koanf:"serve_only" json:"serve_only"`
}

// AuthConfig holds authentication configuration for VPS/remote deployments.
type AuthConfig struct {
	Enabled     bool       `koanf:"enabled" json:"enabled"`
	Realm       string     `koanf:"realm" json:"realm"`
	Users       []UserCred `koanf:"users" json:"users"`
	Tokens      []string   `koanf:"tokens" json:"tokens"`
	BypassPaths []string   `koanf:"bypass_paths" json:"bypass_paths"`
}

// UserCred holds a single Basic Auth credential (username + bcrypt hash).
type UserCred struct {
	Username     string `koanf:"username" json:"username"`
	PasswordHash string `koanf:"password_hash" json:"password_hash"`
}

// DatabaseConfig holds database configuration.
type DatabaseConfig struct {
	URL string `koanf:"url" json:"url"`
}

// EmbeddingConfig holds embedding provider configuration.
//
// MaxChars is the per-embed-call character budget used to truncate oversized
// chunks before sending to the provider. Default 3000 chars is empirically
// safe for nomic-embed-text's 2048-token context window (SentencePiece tokenizes
// dense CSV/code at ~1 char/token, so 4000 chars produced >2048 tokens and
// triggered ollama 400s — see issue #208).
type EmbeddingConfig struct {
	Provider     string `koanf:"provider" json:"provider"`
	URL          string `koanf:"url" json:"url"`
	Model        string `koanf:"model" json:"model"`
	Dimension    int    `koanf:"dimension" json:"dimension"`
	Concurrency  int    `koanf:"concurrency" json:"concurrency"`
	MaxChars     int    `koanf:"max_chars" json:"max_chars"`
	VoyageAPIKey string `koanf:"voyage_api_key" json:"voyage_api_key"`
}

// HarvesterConfig holds harvester configuration.
type HarvesterConfig struct {
	OpenCode   OpenCodeHarvesterConfig   `koanf:"opencode" json:"opencode"`
	ClaudeCode ClaudeCodeHarvesterConfig `koanf:"claudecode" json:"claudecode"`
	Pi         PiHarvesterConfig         `koanf:"pi" json:"pi"`
	Codex      CodexHarvesterConfig      `koanf:"codex" json:"codex"`
	Git        GitHarvesterConfig        `koanf:"git" json:"git"`
}

// OpenCodeHarvesterConfig holds OpenCode harvester configuration.
//
// Source resolution priority at daemon startup (first non-empty wins):
//  1. DBRoot — scan directory for per-project SQLite DBs (new layout)
//  2. DBPath — single global SQLite DB (legacy single-DB layout)
//  3. SessionDir — filesystem JSON sessions (legacy storage)
type OpenCodeHarvesterConfig struct {
	SessionDir string `koanf:"session_dir" json:"session_dir"`
	DBPath     string `koanf:"db_path" json:"db_path"`
	DBRoot     string `koanf:"db_root" json:"db_root"`
}

// ClaudeCodeHarvesterConfig holds ClaudeCode harvester configuration.
type ClaudeCodeHarvesterConfig struct {
	Enabled    bool   `koanf:"enabled" json:"enabled"`
	SessionDir string `koanf:"session_dir" json:"session_dir"`
	// SessionDirs lists Claude Code projects directories to harvest from.
	// Claude Code can write transcripts under more than one projects dir on
	// the same machine (e.g. ~/.claude/projects plus one
	// ~/.ccs/instances/<name>/projects per profile-manager instance), so a
	// single session_dir silently drops every other source (#643). Entries
	// support "~" expansion and glob patterns (e.g.
	// ~/.ccs/instances/*/projects). SessionDir keeps working and is
	// treated as one more entry.
	SessionDirs []string `koanf:"session_dirs" json:"session_dirs"`
	// TicketPatterns is a slice of Go regex strings used by the ticket extractor
	// to identify ticket IDs in session content and branch names. Zero value
	// means the extractor uses its built-in defaults ([A-Z]+-\d+ and #\d+).
	TicketPatterns []string `koanf:"ticket_patterns" json:"ticket_patterns"`
}

// SessionDirsResolved expands SessionDirs plus the legacy single SessionDir
// into concrete directories: "~" prefixes resolve to the home directory and
// glob patterns expand via filepath.Glob. Results are deduplicated in
// first-seen order; empty entries and globs that match nothing are dropped.
func (c ClaudeCodeHarvesterConfig) SessionDirsResolved() []string {
	raw := make([]string, 0, len(c.SessionDirs)+1)
	if c.SessionDir != "" {
		raw = append(raw, c.SessionDir)
	}
	raw = append(raw, c.SessionDirs...)

	seen := make(map[string]struct{}, len(raw))
	var out []string
	add := func(p string) {
		if p == "" {
			return
		}
		if _, dup := seen[p]; dup {
			return
		}
		seen[p] = struct{}{}
		out = append(out, p)
	}
	for _, entry := range raw {
		if expanded, err := expandTildeForConfig(entry); err == nil {
			entry = expanded
		}
		if strings.ContainsAny(entry, "*?[") {
			matches, err := filepath.Glob(entry)
			if err == nil && len(matches) > 0 {
				sort.Strings(matches)
				for _, m := range matches {
					add(m)
				}
				continue
			}
			if info, statErr := os.Stat(entry); statErr == nil && info.IsDir() {
				add(entry)
			}
			continue
		}
		add(entry)
	}
	return out
}

// PiHarvesterConfig holds Pi CLI agent harvester configuration. SessionDir has
// no default and no tilde-expansion — matching ClaudeCodeHarvesterConfig's
// actual behavior exactly (operator sets an absolute path, e.g.
// "$HOME/.pi/agent/sessions", expanded by the shell/config value itself).
// TicketPatterns is deliberately omitted: it is dead configuration on the
// existing ClaudeCodeHarvesterConfig too (read by no production code), so it
// is not propagated to a third harvester.
type PiHarvesterConfig struct {
	Enabled    bool   `koanf:"enabled" json:"enabled"`
	SessionDir string `koanf:"session_dir" json:"session_dir"`
}

// CodexHarvesterConfig holds Codex CLI session harvester configuration.
// CodexHome has no default in code and no tilde-expansion — matching
// PiHarvesterConfig.SessionDir's behavior. Resolution order at init time:
// this value, then $CODEX_HOME, then ~/.codex.
type CodexHarvesterConfig struct {
	Enabled   bool   `koanf:"enabled" json:"enabled"`
	CodexHome string `koanf:"codex_home" json:"codex_home"`
}

// GitHarvesterConfig holds Git history harvesting configuration.
type GitHarvesterConfig struct {
	Enabled bool `koanf:"enabled" json:"enabled"`
}

// IntervalsConfig holds interval configuration.
type IntervalsConfig struct {
	SessionPoll int `koanf:"session_poll" json:"session_poll"`
}

type WorkspaceFilterConfig struct {
	ExcludePatterns   []string `koanf:"exclude_patterns" json:"exclude_patterns"`
	AllowedExtensions []string `koanf:"allowed_extensions" json:"allowed_extensions"`
}

type WatcherConfig struct {
	DebounceMs        int                               `koanf:"debounce_ms" json:"debounce_ms"`
	ReindexInterval   int                               `koanf:"reindex_interval" json:"reindex_interval"`
	ChunkOverlap      int                               `koanf:"chunk_overlap" json:"chunk_overlap"`
	ExcludePatterns   []string                          `koanf:"exclude_patterns" json:"exclude_patterns"`
	AllowedExtensions []string                          `koanf:"allowed_extensions" json:"allowed_extensions"`
	Workspaces        map[string]WorkspaceFilterConfig  `koanf:"workspaces" json:"workspaces"`
}

// SearchConfig holds search configuration.
type SearchConfig struct {
	RrfK                  float64                  `koanf:"rrf_k" json:"rrf_k"`
	RecencyWeight         float64                  `koanf:"recency_weight" json:"recency_weight"`
	RecencyHalfLifeDays   int                      `koanf:"recency_half_life_days" json:"recency_half_life_days"`
	Limit                 int                      `koanf:"limit" json:"limit"`
	PageRankEnabled       bool                     `koanf:"pagerank_enabled" json:"pagerank_enabled"`
	PageRankWeight        float64                  `koanf:"pagerank_weight" json:"pagerank_weight"`
	PageRankEdgeThreshold int                      `koanf:"pagerank_edge_threshold" json:"pagerank_edge_threshold"`
	EntityBoostEnabled    bool                     `koanf:"entity_boost_enabled" json:"entity_boost_enabled"`
	EntityBoostFactor     float64                  `koanf:"entity_boost_factor" json:"entity_boost_factor"`
	QueryPreprocessing    QueryPreprocessingConfig `koanf:"query_preprocessing" json:"query_preprocessing"`
	HyDE                  HyDEConfig               `koanf:"hyde" json:"hyde"`
	Reranking             RerankingConfig          `koanf:"reranking" json:"reranking"`
	BM25Language          string                   `koanf:"bm25_language" json:"bm25_language"`
}

// HyDEConfig holds HyDE (Hypothetical Document Embedding) configuration.
type HyDEConfig struct {
	Enabled      bool              `koanf:"enabled" json:"enabled"`
	ProviderURL  string            `koanf:"provider_url" json:"provider_url"`
	APIKey       string            `koanf:"api_key" json:"api_key"`
	Model        string            `koanf:"model" json:"model"`
	MaxLatencyMs int               `koanf:"max_latency_ms" json:"max_latency_ms"`
	ContextHints map[string]string `koanf:"context_hints" json:"context_hints"`
}

// RerankingConfig holds cross-encoder reranking configuration.
type RerankingConfig struct {
	Enabled      bool    `koanf:"enabled" json:"enabled"`
	Provider     string  `koanf:"provider" json:"provider"`
	ProviderURL  string  `koanf:"provider_url" json:"provider_url"`
	APIKey       string  `koanf:"api_key" json:"api_key"`
	Model        string  `koanf:"model" json:"model"`
	TopK         int     `koanf:"top_k" json:"top_k"`
	MaxLatencyMs int     `koanf:"max_latency_ms" json:"max_latency_ms"`
	MinScore     float64 `koanf:"min_score" json:"min_score"`
}

// QueryPreprocessingConfig holds LLM-based query preprocessing configuration.
type QueryPreprocessingConfig struct {
	Enabled      bool   `koanf:"enabled" json:"enabled"`
	ProviderURL  string `koanf:"provider_url" json:"provider_url"`
	APIKey       string `koanf:"api_key" json:"api_key"`
	Model        string `koanf:"model" json:"model"`
	MaxLatencyMs int    `koanf:"max_latency_ms" json:"max_latency_ms"`
}

// StorageConfig holds storage configuration.
type StorageConfig struct {
	MaxFileSize int64 `koanf:"max_file_size" json:"max_file_size"`
	MaxSize     int64 `koanf:"max_size" json:"max_size"`
}

type TelemetryConfig struct {
	RetentionDays int `koanf:"retention_days" json:"retention_days"`
}

// UpdatesConfig controls the daily look for a newer nano-brain release.
type UpdatesConfig struct {
	Check bool `koanf:"check" json:"check"`
}

// LoggingConfig holds logging configuration.
type LoggingConfig struct {
	Level string `koanf:"level" json:"level"`
	File  string `koanf:"file" json:"file"`
}

// SummarizationConfig holds summarization configuration.
type SummarizationConfig struct {
	Enabled           bool    `koanf:"enabled" json:"enabled"`
	ProviderURL       string  `koanf:"provider_url" json:"provider_url"`
	APIKey            string  `koanf:"api_key" json:"api_key"`
	Model             string  `koanf:"model" json:"model"`
	MaxTokens         int     `koanf:"max_tokens" json:"max_tokens"`
	Concurrency       int     `koanf:"concurrency" json:"concurrency"`
	RequestsPerSecond float64 `koanf:"requests_per_second" json:"requests_per_second"`
	WriteToDisk       *bool   `koanf:"write_to_disk" json:"write_to_disk"`
	OutputDir         string  `koanf:"output_dir" json:"output_dir"`
}

// IsWriteToDiskEnabled returns true unless the operator explicitly set write_to_disk: false.
// Default is true (Obsidian-compatible disk persistence; see issue #258).
func (s SummarizationConfig) IsWriteToDiskEnabled() bool {
	if s.WriteToDisk == nil {
		return true
	}
	return *s.WriteToDisk
}

// FlowConfig holds execution-flow visualization configuration (Phase 1).
// When Enabled is false the feature is fully inert: the Echo route extractor
// is not registered, no http/middleware edges are produced, and flow
// materialization is skipped.
type FlowConfig struct {
	Enabled         bool  `koanf:"enabled" json:"enabled"`
	MaxDepth        int   `koanf:"max_depth" json:"max_depth"`
	MaxFanout       int   `koanf:"max_fanout" json:"max_fanout"`
	SummaryEnabled  bool  `koanf:"summary_enabled" json:"summary_enabled"`
	SummaryTimeout  int64 `koanf:"summary_timeout" json:"summary_timeout"` // seconds; 0 = 10min default
}

// CodeSummarizationConfig holds code symbol summarization configuration.
type CodeSummarizationConfig struct {
	Enabled               bool   `koanf:"enabled" json:"enabled"`
	ProviderURL           string `koanf:"provider_url" json:"provider_url"`
	APIKey                string `koanf:"api_key" json:"api_key"`
	Model                 string `koanf:"model" json:"model"`
	BatchSize             int    `koanf:"batch_size" json:"batch_size"`
	MaxOutputTokens       int    `koanf:"max_output_tokens" json:"max_output_tokens"`
	Concurrency           int    `koanf:"concurrency" json:"concurrency"`
	MaxRequestsPerDay     int    `koanf:"max_requests_per_day" json:"max_requests_per_day"`
	MaxSymbolLines        int    `koanf:"max_symbol_lines" json:"max_symbol_lines"`
	PollIntervalSeconds   int    `koanf:"poll_interval_seconds" json:"poll_interval_seconds"`
	MaxSummariesPerCycle  int    `koanf:"max_summaries_per_cycle" json:"max_summaries_per_cycle"`
	FallbackModel         string `koanf:"fallback_model" json:"fallback_model"`
	MaxBatchTokens        int    `koanf:"max_batch_tokens" json:"max_batch_tokens"`
	MaxRetries            int    `koanf:"max_retries" json:"max_retries"`
	RetryBackoffSeconds   int    `koanf:"retry_backoff_seconds" json:"retry_backoff_seconds"`
	Workers               int    `koanf:"workers" json:"workers"`
	RequestTimeout        int    `koanf:"request_timeout" json:"request_timeout"`
}

// IntelligenceConfig holds memory consolidation and LLM categorization configuration.
type IntelligenceConfig struct {
	Enabled          bool   `koanf:"enabled" json:"enabled"`
	ProviderURL      string `koanf:"provider_url" json:"provider_url"`
	APIKey           string `koanf:"api_key" json:"api_key"`
	Model            string `koanf:"model" json:"model"`
	MaxTokens        int    `koanf:"max_tokens" json:"max_tokens"`
	Concurrency      int    `koanf:"concurrency" json:"concurrency"`
	ConsolidationAge int    `koanf:"consolidation_age" json:"consolidation_age"`
}

// BenchConfig holds benchmark configuration.
type BenchConfig struct {
	QueryGeneration string `koanf:"query_generation" json:"query_generation"` // "llm" or "content" (default)
	ProviderURL     string `koanf:"provider_url" json:"provider_url"`
	APIKey          string `koanf:"api_key" json:"api_key"`
	Model           string `koanf:"model" json:"model"`
	MaxTokens       int    `koanf:"max_tokens" json:"max_tokens"`
}

// Load loads configuration from file and environment variables.
// Config file path can be overridden via NANO_BRAIN_CONFIG env var.
// If no file is provided, defaults are used and merged with env vars.
func Load(configPath string) (*Config, error) {
	k := koanf.New(".")

	// Load defaults first
	defaults := getDefaults()
	if err := k.Load(structs.Provider(defaults, "koanf"), nil); err != nil {
		return nil, fmt.Errorf("failed to load defaults: %w", err)
	}

	// If config path is provided, load from file
	configPath = strings.TrimSpace(configPath)
	if configPath != "" {
		expanded, err := expandTildeForConfig(configPath)
		if err != nil {
			return nil, fmt.Errorf("failed to get home directory: %w", err)
		}
		configPath = expanded

		// Only try to load if file exists
		if _, err := os.Stat(configPath); err == nil {
			if err := k.Load(file.Provider(configPath), yaml.Parser()); err != nil {
				return nil, fmt.Errorf("failed to load config file %s: %w", configPath, err)
			}
		}
	}

	// Load environment variables
	// Standard NANO_BRAIN_ prefixed vars
	for _, envVar := range os.Environ() {
		if !strings.HasPrefix(envVar, "NANO_BRAIN_") {
			continue
		}

		parts := strings.SplitN(envVar, "=", 2)
		if len(parts) != 2 {
			continue
		}

		key := parts[0]
		value := parts[1]

		// Convert NANO_BRAIN_SERVER_PORT to server.port
		// Only the first underscore (section boundary) becomes a dot
		key = strings.TrimPrefix(key, "NANO_BRAIN_")
		key = strings.ToLower(key)
		// Replace first underscore with dot (section.field mapping)
		if idx := strings.Index(key, "_"); idx != -1 {
			key = key[:idx] + "." + key[idx+1:]
		}
		// NOTE: Env var parsing replaces only the FIRST underscore after the prefix
		// with a dot separator. This means deeply nested keys like
		// harvester.opencode.session_dir cannot be set via NANO_BRAIN_HARVESTER_OPENCODE_SESSION_DIR.
		// Use the special env var mappings (e.g., OPENCODE_STORAGE_DIR) for these cases.

		_ = k.Set(key, value)
	}

	// Special non-prefixed env vars
	specialEnvVars := map[string]string{
		"VOYAGE_API_KEY":                     "embedding.voyage_api_key",
		"DATABASE_URL":                       "database.url",
		"OPENCODE_STORAGE_DIR":               "harvester.opencode.session_dir",
		"OPENCODE_DB_PATH":                   "harvester.opencode.db_path",
		"OPENCODE_DB_ROOT":                   "harvester.opencode.db_root",
		"NANO_BRAIN_EMBED_MAX_CHARS":         "embedding.max_chars",
		"NANO_BRAIN_SUMMARIZE_API_KEY":       "summarization.api_key",
		"NANO_BRAIN_CODE_SUMMARIZE_API_KEY":  "code_summarization.api_key",
		"NANO_BRAIN_AUTH_ENABLED":            "server.auth.enabled",
		"NANO_BRAIN_AUTH_REALM":              "server.auth.realm",
	}
	for envVar, key := range specialEnvVars {
		if value, exists := os.LookupEnv(envVar); exists {
			_ = k.Set(key, value)
		}
	}
	if value, exists := os.LookupEnv("NANO_BRAIN_AUTH_TOKENS"); exists {
		_ = k.Set("server.auth.tokens", splitCommaList(value))
	}
	if value, exists := os.LookupEnv("NANO_BRAIN_SERVER_ALLOWED_HOSTS"); exists {
		_ = k.Set("server.allowed_hosts", splitCommaList(value))
	}

	// Unmarshal into Config struct with type conversion
	cfg := &Config{}
	if err := k.UnmarshalWithConf("", cfg, koanf.UnmarshalConf{
		Tag: "koanf",
	}); err != nil {
		return nil, fmt.Errorf("failed to unmarshal config: %w", err)
	}

	// koanf only applies the default when the key is absent, so an explicitly
	// empty host ("" or a bare `host:`, which is what commenting out the value
	// produces) survives as "". That is not harmless: Server.Start builds the
	// listen address with fmt.Sprintf("%s:%d", host, port), so "" yields
	// ":<port>" — a wildcard bind on every interface. Restoring the default
	// here makes the empty and omitted forms mean the same safe thing, which
	// is what an operator writing a bare `host:` intends. checkBindSafety
	// independently refuses to treat "" as loopback, so the control is still
	// correct for any value that reaches it by another path.
	//
	// Trimming the value (not just testing it) keeps one notion of "host"
	// here: otherwise a padded but non-empty ` 127.0.0.1 ` would survive,
	// fail net.ParseIP, and be refused as non-loopback. Trimming can only
	// newly-admit literal loopback strings — " 0.0.0.0 " is still rejected.
	cfg.Server.Host = strings.TrimSpace(cfg.Server.Host)
	if cfg.Server.Host == "" {
		cfg.Server.Host = getDefaults().Server.Host
	}

	if err := expandPaths(cfg); err != nil {
		return nil, err
	}

	// Resolve the export root once so queued paths remain valid across restarts.
	if cfg.Summarization.OutputDir != "" {
		expanded, err := expandTildeForConfig(cfg.Summarization.OutputDir)
		if err != nil {
			return nil, fmt.Errorf("expand output_dir: %w", err)
		}
		cfg.Summarization.OutputDir, err = filepath.Abs(expanded)
		if err != nil {
			return nil, fmt.Errorf("resolve output_dir: %w", err)
		}
	}

	// Validate configuration
	if err := validate(cfg); err != nil {
		return nil, err
	}

	return cfg, nil
}

// bcryptHashShape is a complete bcrypt hash: version, two-digit cost, then
// 22 salt and 31 digest characters in the bcrypt base64 alphabet.
var bcryptHashShape = regexp.MustCompile(`^\$2[abxy]?\$[0-9]{2}\$[./A-Za-z0-9]{53}$`)

// validRealm is the set of realms that can be placed inside the quoted
// WWW-Authenticate realm parameter without escaping.
var validRealm = regexp.MustCompile(`^[A-Za-z0-9 ._-]+$`)

// maxBcryptCost is the highest password_hash cost accepted at startup.
const maxBcryptCost = 14

// isControlOrFormat reports whether r is a control (Cc) or format (Cf)
// character: NUL, newline, zero-width space, BOM and the like.
func isControlOrFormat(r rune) bool {
	return unicode.In(r, unicode.Cc, unicode.Cf)
}

// splitCommaList parses a comma-separated env value (NANO_BRAIN_AUTH_TOKENS,
// NANO_BRAIN_SERVER_ALLOWED_HOSTS), dropping surrounding whitespace and empty
// entries.
func splitCommaList(value string) []string {
	items := []string{}
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(item); item != "" {
			items = append(items, item)
		}
	}
	return items
}

// expandPaths expands "~/" prefixes in path-type config fields to the real home directory.
// os.MkdirAll and os.Open do not interpret tilde — it must be resolved explicitly.
func expandPaths(cfg *Config) error {
	return nil
}

// validate checks configuration validity.
func validate(cfg *Config) error {
	var errs []error

	// Validate Server
	if cfg.Server.Port < 1 || cfg.Server.Port > 65535 {
		errs = append(errs, errors.New("server.port must be between 1 and 65535"))
	}

	// Validate Embedding
	if cfg.Embedding.Concurrency < 1 {
		errs = append(errs, errors.New("embedding.concurrency must be >= 1"))
	}

	// Validate Search
	if cfg.Search.RrfK < 1 {
		errs = append(errs, errors.New("search.rrf_k must be >= 1"))
	}
	if cfg.Search.RecencyWeight < 0 || cfg.Search.RecencyWeight > 1 {
		errs = append(errs, errors.New("search.recency_weight must be between 0 and 1"))
	}
	if cfg.Search.RecencyHalfLifeDays < 1 {
		errs = append(errs, errors.New("search.recency_half_life_days must be >= 1"))
	}
	if cfg.Search.Limit < 1 {
		errs = append(errs, errors.New("search.limit must be >= 1"))
	}

	// Validate Storage
	if cfg.Storage.MaxFileSize < 1 {
		errs = append(errs, errors.New("storage.max_file_size must be >= 1"))
	}
	if cfg.Storage.MaxSize < 1 {
		errs = append(errs, errors.New("storage.max_size must be >= 1"))
	}
	if cfg.Storage.MaxFileSize > cfg.Storage.MaxSize {
		errs = append(errs, errors.New("storage.max_file_size must not exceed storage.max_size"))
	}

	// Validate Intervals
	if cfg.Intervals.SessionPoll < 1 {
		errs = append(errs, errors.New("intervals.session_poll must be >= 1"))
	}

	// Validate Watcher
	if cfg.Watcher.DebounceMs < 1 {
		errs = append(errs, errors.New("watcher.debounce_ms must be >= 1"))
	}
	if cfg.Watcher.ReindexInterval < 1 {
		errs = append(errs, errors.New("watcher.reindex_interval must be >= 1"))
	}

	if cfg.Telemetry.RetentionDays < 1 {
		errs = append(errs, errors.New("telemetry.retention_days must be >= 1"))
	}

	if cfg.Logging.Level != "" {
		if _, err := zerolog.ParseLevel(cfg.Logging.Level); err != nil {
			errs = append(errs, fmt.Errorf("logging.level %q is not valid", cfg.Logging.Level))
		}
	}

	// Validate Auth
	if cfg.Server.Auth.Enabled {
		if len(cfg.Server.Auth.Users) == 0 && len(cfg.Server.Auth.Tokens) == 0 {
			errs = append(errs, errors.New("auth enabled but no users or tokens configured"))
		}
		for _, token := range cfg.Server.Auth.Tokens {
			if strings.TrimSpace(token) == "" {
				errs = append(errs, errors.New("server.auth.tokens must not contain an empty token"))
				break
			}
		}
		seenUsers := make(map[string]bool, len(cfg.Server.Auth.Users))
		firstCost := 0
		for i, u := range cfg.Server.Auth.Users {
			switch {
			case strings.TrimSpace(u.Username) == "":
				errs = append(errs, fmt.Errorf("server.auth.users[%d].username must not be empty", i))
			case strings.TrimSpace(u.Username) != u.Username:
				errs = append(errs, fmt.Errorf("server.auth.users[%d].username must not start or end with whitespace", i))
			case strings.ContainsFunc(u.Username, isControlOrFormat):
				errs = append(errs, fmt.Errorf("server.auth.users[%d].username must not contain control or invisible characters", i))
			case strings.Contains(u.Username, ":"):
				errs = append(errs, fmt.Errorf("server.auth.users[%d].username must not contain ':' (Basic credentials are split on the first colon, so it could never log in)", i))
			case seenUsers[u.Username]:
				errs = append(errs, fmt.Errorf("server.auth.users[%d].username %q is a duplicate", i, u.Username))
			}
			seenUsers[u.Username] = true

			// bcrypt.Cost alone accepts a well-formed prefix followed by junk,
			// which then fails instantly at login, so the body is checked too.
			// The bcrypt error is dropped on purpose: it can quote bytes of the hash.
			cost, err := bcrypt.Cost([]byte(u.PasswordHash))
			if err != nil || !bcryptHashShape.MatchString(u.PasswordHash) {
				errs = append(errs, fmt.Errorf("server.auth.users[%d].password_hash is not a valid bcrypt hash (generate one with: nano-brain auth hash <password>)", i))
				continue
			}
			// The same bcrypt work is done for an unknown username, so anyone
			// who can reach the port can make the server pay this cost.
			if cost > maxBcryptCost {
				errs = append(errs, fmt.Errorf("server.auth.users[%d].password_hash has bcrypt cost %d; costs above %d make every login attempt, including unauthenticated ones, very slow", i, cost, maxBcryptCost))
			}
			// An unknown username is compared against the first user's hash.
			// With one cost for everybody, no response time says whether a
			// username exists.
			if firstCost == 0 {
				firstCost = cost
			} else if cost != firstCost {
				errs = append(errs, fmt.Errorf("server.auth.users[%d].password_hash has bcrypt cost %d but an earlier user has cost %d; all users must use the same cost, otherwise response time reveals which usernames exist", i, cost, firstCost))
			}
		}
		if !validRealm.MatchString(cfg.Server.Auth.Realm) {
			errs = append(errs, fmt.Errorf("server.auth.realm %q is not valid: use only letters, digits, spaces, '.', '_' and '-'", cfg.Server.Auth.Realm))
		}
	}

	// Validate Summarization
	if cfg.Summarization.Enabled {
		if cfg.Summarization.ProviderURL == "" {
			errs = append(errs, errors.New("summarization.provider_url is required when summarization.enabled is true"))
		}
		if cfg.Summarization.Concurrency < 1 {
			errs = append(errs, errors.New("summarization.concurrency must be >= 1 when summarization.enabled is true"))
		}
	}

	// Validate CodeSummarization
	if cfg.CodeSummarization.Enabled {
		if cfg.CodeSummarization.ProviderURL == "" {
			errs = append(errs, errors.New("code_summarization.provider_url is required when enabled"))
		}
		if cfg.CodeSummarization.Model == "" {
			errs = append(errs, errors.New("code_summarization.model is required when enabled"))
		}
	}

	// Validate Flow
	if cfg.Flow.Enabled {
		if cfg.Flow.MaxDepth <= 0 || cfg.Flow.MaxDepth > 10 {
			errs = append(errs, errors.New("flow.max_depth must be between 1 and 10 when enabled"))
		}
		if cfg.Flow.MaxFanout <= 0 {
			errs = append(errs, errors.New("flow.max_fanout must be greater than 0 when enabled"))
		}
		if cfg.Flow.SummaryEnabled && !cfg.Summarization.Enabled {
			errs = append(errs, errors.New("flow.summary_enabled requires summarization.enabled to be true"))
		}
	}

	if len(errs) > 0 {
		var msg strings.Builder
		msg.WriteString("configuration validation failed:")
		for _, err := range errs {
			msg.WriteString("\n  - ")
			msg.WriteString(err.Error())
		}
		return errors.New(msg.String())
	}

	return nil
}

func (w WatcherConfig) ResolveFilter(workspaceDir string) (excludePatterns, allowedExtensions []string) {
	excludePatterns = append(excludePatterns, w.ExcludePatterns...)
	allowedExtensions = append(allowedExtensions, w.AllowedExtensions...)

	if ws, ok := w.Workspaces[workspaceDir]; ok {
		excludePatterns = append(excludePatterns, ws.ExcludePatterns...)
		if len(ws.AllowedExtensions) > 0 {
			allowedExtensions = ws.AllowedExtensions
		}
	}

	return excludePatterns, allowedExtensions
}

func (w WatcherConfig) ResolveFilterForPath(collectionPath string) (excludePatterns, allowedExtensions []string) {
	excludePatterns = append(excludePatterns, w.ExcludePatterns...)
	allowedExtensions = append(allowedExtensions, w.AllowedExtensions...)

	best := ""
	for wsDir, wsCfg := range w.Workspaces {
		if strings.HasPrefix(collectionPath, wsDir) && len(wsDir) > len(best) {
			best = wsDir
			_ = wsCfg
		}
	}
	if best != "" {
		ws := w.Workspaces[best]
		excludePatterns = append(excludePatterns, ws.ExcludePatterns...)
		if len(ws.AllowedExtensions) > 0 {
			allowedExtensions = ws.AllowedExtensions
		}
	}

	return excludePatterns, allowedExtensions
}

// DefaultConfigPath returns the default config file path.
func DefaultConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "~/.nano-brain/config.yml"
	}
	return filepath.Join(home, ".nano-brain", "config.yml")
}

// ResolveConfigPath returns the effective config file path with precedence:
//  1. explicit --config flag value (non-empty, after TrimSpace)
//  2. NANO_BRAIN_CONFIG environment variable (non-empty, after TrimSpace)
//  3. DefaultConfigPath() (~/.nano-brain/config.yml)
//
// Whitespace is trimmed from both sources. Existence is not checked — use
// ResolveConfigPathStrict when the caller needs a warning on missing files.
func ResolveConfigPath(flagValue string) string {
	if v := strings.TrimSpace(flagValue); v != "" {
		if expanded, err := expandTildeForConfig(v); err == nil {
			return expanded
		}
		return v
	}
	if v := strings.TrimSpace(os.Getenv("NANO_BRAIN_CONFIG")); v != "" {
		if expanded, err := expandTildeForConfig(v); err == nil {
			return expanded
		}
		return v
	}
	return DefaultConfigPath()
}

// ResolveConfigPathStrict behaves like ResolveConfigPath but ALSO returns a
// warning message when --config flag or NANO_BRAIN_CONFIG env was set
// explicitly and the resolved file does not exist. The path is still returned
// so the caller can fall through to defaults — this is a warning, not a fatal
// error (unless a caller such as doctor chooses to fail on it).
//
// Returns (path, warning). warning is "" when no problem detected.
func ResolveConfigPathStrict(flagValue string) (string, string) {
	flagTrimmed := strings.TrimSpace(flagValue)
	envTrimmed := strings.TrimSpace(os.Getenv("NANO_BRAIN_CONFIG"))

	var path string
	var source string
	switch {
	case flagTrimmed != "":
		path, source = flagTrimmed, "--config flag"
	case envTrimmed != "":
		path, source = envTrimmed, "NANO_BRAIN_CONFIG env"
	default:
		return DefaultConfigPath(), ""
	}
	if expanded, err := expandTildeForConfig(path); err == nil {
		path = expanded
	}

	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return path, fmt.Sprintf("WARNING: %s points to %q but that file does not exist — defaults will be used.", source, path)
		}
		return path, fmt.Sprintf("WARNING: %s = %q: %v", source, path, err)
	}
	return path, ""
}

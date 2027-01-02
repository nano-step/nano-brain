package config

import (
	"fmt"
	"slices"
)

// ReloadResult describes which settings changed and how.
type ReloadResult struct {
	Reloaded        []string `json:"reloaded"`
	Unchanged       []string `json:"unchanged"`
	RequiresRestart []string `json:"requires_restart"`
}

// Reload re-reads the config file, validates it, and classifies changes
// into reloaded, unchanged, or requires_restart.
//
// The two baselines differ on purpose. Reloadable fields are diffed against
// current — the running state, which tracks every applied reload — so a
// field is reported once and then goes quiet. Restart-required fields are
// diffed against restartBaseline, the config the process started with: the
// running process stays bound to those startup values no matter how many
// reloads land, so "pending restart" is a property of "file differs from
// startup", not of "file differs from current". Diffing them against
// current would launder the warning away after the first mixed reload,
// because applying the reloadable half replaces current wholesale. It also
// reconciles for free: editing the file back to the startup values clears
// the warning because nothing actually differs anymore. A nil
// restartBaseline falls back to current (single-baseline behavior).
func Reload(configPath string, current, restartBaseline *Config) (*Config, *ReloadResult, error) {
	newCfg, err := Load(configPath)
	if err != nil {
		return nil, nil, fmt.Errorf("reload failed: %w", err)
	}

	if restartBaseline == nil {
		restartBaseline = current
	}

	result := &ReloadResult{}

	type field struct {
		name       string
		reloadable bool
		changed    bool
	}

	fields := []field{
		{"server.host", false, newCfg.Server.Host != restartBaseline.Server.Host},
		{"server.port", false, newCfg.Server.Port != restartBaseline.Server.Port},
		// HostGuard is wired once at startup, so a change here needs a
		// restart — and the operator must be told so, not left wondering why
		// their new allowed host still 403s.
		{"server.allowed_hosts", false, !slices.Equal(newCfg.Server.AllowedHosts, restartBaseline.Server.AllowedHosts)},
		{"database.url", false, newCfg.Database.URL != restartBaseline.Database.URL},
		{"embedding.provider", false, newCfg.Embedding.Provider != restartBaseline.Embedding.Provider},
		{"embedding.url", false, newCfg.Embedding.URL != restartBaseline.Embedding.URL},
		{"embedding.model", false, newCfg.Embedding.Model != restartBaseline.Embedding.Model},
		{"embedding.voyage_api_key", false, newCfg.Embedding.VoyageAPIKey != restartBaseline.Embedding.VoyageAPIKey},
		{"embedding.concurrency", false, newCfg.Embedding.Concurrency != restartBaseline.Embedding.Concurrency},
		{"logging.level", true, newCfg.Logging.Level != current.Logging.Level},
		{"logging.file", false, newCfg.Logging.File != restartBaseline.Logging.File},
		{"search.rrf_k", true, newCfg.Search.RrfK != current.Search.RrfK},
		{"search.recency_weight", true, newCfg.Search.RecencyWeight != current.Search.RecencyWeight},
		{"search.recency_half_life_days", true, newCfg.Search.RecencyHalfLifeDays != current.Search.RecencyHalfLifeDays},
		{"search.limit", true, newCfg.Search.Limit != current.Search.Limit},
		{"storage.max_file_size", false, newCfg.Storage.MaxFileSize != restartBaseline.Storage.MaxFileSize},
		{"updates.check", false, newCfg.Updates.Check != restartBaseline.Updates.Check},
		{"watcher.debounce_ms", false, newCfg.Watcher.DebounceMs != restartBaseline.Watcher.DebounceMs},
		{"watcher.reindex_interval", false, newCfg.Watcher.ReindexInterval != restartBaseline.Watcher.ReindexInterval},
		{"intervals.session_poll", false, newCfg.Intervals.SessionPoll != restartBaseline.Intervals.SessionPoll},
		{"harvester.opencode.session_dir", false, newCfg.Harvester.OpenCode.SessionDir != restartBaseline.Harvester.OpenCode.SessionDir},
		{"harvester.claudecode.enabled", false, newCfg.Harvester.ClaudeCode.Enabled != restartBaseline.Harvester.ClaudeCode.Enabled},
		{"harvester.claudecode.session_dir", false, newCfg.Harvester.ClaudeCode.SessionDir != restartBaseline.Harvester.ClaudeCode.SessionDir},
		{"harvester.claudecode.session_dirs", false, !slices.Equal(newCfg.Harvester.ClaudeCode.SessionDirs, restartBaseline.Harvester.ClaudeCode.SessionDirs)},
		{"harvester.pi.enabled", false, newCfg.Harvester.Pi.Enabled != restartBaseline.Harvester.Pi.Enabled},
		{"harvester.omp.enabled", false, newCfg.Harvester.Omp.Enabled != restartBaseline.Harvester.Omp.Enabled},
		{"harvester.codex.enabled", false, newCfg.Harvester.Codex.Enabled != restartBaseline.Harvester.Codex.Enabled},
	}

	for _, f := range fields {
		if !f.changed {
			result.Unchanged = append(result.Unchanged, f.name)
			continue
		}
		if f.reloadable {
			result.Reloaded = append(result.Reloaded, f.name)
		} else {
			result.RequiresRestart = append(result.RequiresRestart, f.name)
		}
	}

	return newCfg, result, nil
}

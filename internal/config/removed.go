package config

import (
	"fmt"

	"github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/v2"
)

// removedKeys are settings nothing reads any more, with the default that
// "nano-brain init" wrote into existing config files.
var removedKeys = []struct{ path, oldDefault string }{
	{"embedding.dimension", "0"},
	{"harvester.claudecode.ticket_patterns", ""},
	{"harvester.git.enabled", "false"},
	{"watcher.chunk_overlap", "600"},
	{"storage.max_size", "10737418240"},
	{"search.bm25_language", "english"},
	{"search.pagerank_enabled", "false"},
	{"search.pagerank_weight", "0.2"},
	{"search.pagerank_edge_threshold", "100"},
	{"search.entity_boost_enabled", "false"},
	{"search.entity_boost_factor", "0.3"},
	{"code_summarization.concurrency", "2"},
	{"code_summarization.max_output_tokens", "8000"},
	{"code_summarization.fallback_model", ""},
	{"intelligence.enabled", "false"},
	{"intelligence.provider_url", ""},
	{"intelligence.api_key", ""},
	{"intelligence.model", "claude-sonnet-4-5"},
	{"intelligence.max_tokens", "8000"},
	{"intelligence.concurrency", "3"},
	{"intelligence.consolidation_age", "7"},
}

// RemovedKeyWarnings names each removed key the file at configPath sets to
// something other than empty or its old default. Values are never included:
// some are credentials. A missing or unreadable file yields nothing, because
// Load reports that itself.
func RemovedKeyWarnings(configPath string) []string {
	path, err := expandTildeForConfig(configPath)
	if err != nil || path == "" {
		return nil
	}
	k := koanf.New(".")
	if err := k.Load(file.Provider(path), yaml.Parser()); err != nil {
		return nil
	}
	var warnings []string
	for _, key := range removedKeys {
		value := k.Get(key.path)
		if list, ok := value.([]interface{}); ok && len(list) == 0 {
			continue
		}
		if value == nil || value == "" || fmt.Sprint(value) == key.oldDefault {
			continue
		}
		warnings = append(warnings, fmt.Sprintf("config key %s no longer does anything and can be removed", key.path))
	}
	return warnings
}

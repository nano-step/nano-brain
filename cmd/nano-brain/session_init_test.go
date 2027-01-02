package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nano-brain/nano-brain/internal/config"
	"github.com/rs/zerolog"
)

func TestInitSessionHarvesters(t *testing.T) {
	home := t.TempDir()
	for _, dir := range []string{".omp/agent/sessions", ".codex"} {
		if err := os.MkdirAll(filepath.Join(home, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	missing := filepath.Join(t.TempDir(), "missing")
	all := config.HarvesterConfig{
		Pi:    config.PiHarvesterConfig{Enabled: true, SessionDir: t.TempDir()},
		Omp:   config.AgentHarvesterConfig{Enabled: true},
		Codex: config.AgentHarvesterConfig{Enabled: true},
	}
	for name, tc := range map[string]struct {
		cfg       config.HarvesterConfig
		home      string
		codexHome string
		want      int
	}{
		"disabled":             {config.HarvesterConfig{Pi: config.PiHarvesterConfig{SessionDir: home}}, home, "", 0},
		"all folders exist":    {all, home, "", 3},
		"pi folder missing":    {config.HarvesterConfig{Pi: config.PiHarvesterConfig{Enabled: true, SessionDir: missing}}, home, "", 0},
		"agent folders absent": {all, missing, "", 1},
		"CODEX_HOME wins":      {all, missing, t.TempDir(), 2},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("HOME", tc.home)
			t.Setenv("CODEX_HOME", tc.codexHome)
			if got := len(initSessionHarvesters(tc.cfg, nil, zerolog.Nop())); got != tc.want {
				t.Errorf("harvesters = %d, want %d", got, tc.want)
			}
		})
	}
}

package main

import (
	"path/filepath"
	"testing"

	"github.com/nano-brain/nano-brain/internal/config"
	"github.com/rs/zerolog"
)

func TestInitPiHarvester(t *testing.T) {
	for name, tc := range map[string]struct {
		cfg  config.PiHarvesterConfig
		want bool
	}{
		"disabled":            {config.PiHarvesterConfig{SessionDir: t.TempDir()}, false},
		"session dir missing": {config.PiHarvesterConfig{Enabled: true, SessionDir: filepath.Join(t.TempDir(), "missing")}, false},
		"session dir exists":  {config.PiHarvesterConfig{Enabled: true, SessionDir: t.TempDir()}, true},
	} {
		t.Run(name, func(t *testing.T) {
			if got := initPiHarvester(tc.cfg, nil, zerolog.Nop()) != nil; got != tc.want {
				t.Errorf("harvester built = %v, want %v", got, tc.want)
			}
		})
	}
}

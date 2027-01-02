package main

import (
	"database/sql"
	"os"
	"path/filepath"

	"github.com/nano-brain/nano-brain/internal/config"
	"github.com/nano-brain/nano-brain/internal/harvest"
	"github.com/rs/zerolog"
)

// initSessionHarvesters returns a harvester for each enabled agent whose session
// folder exists.
func initSessionHarvesters(cfg config.HarvesterConfig, db *sql.DB, logger zerolog.Logger) []*harvest.SessionFileHarvester {
	home, homeErr := os.UserHomeDir()
	if homeErr != nil && (cfg.Omp.Enabled || cfg.Codex.Enabled) {
		logger.Warn().Err(homeErr).Msg("no home directory, omp and codex session folders may not be found")
	}
	inHome := func(elem ...string) string {
		if homeErr != nil {
			return ""
		}
		return filepath.Join(append([]string{home}, elem...)...)
	}
	codexHome := os.Getenv("CODEX_HOME")
	if codexHome == "" {
		codexHome = inHome(".codex")
	}

	var harvesters []*harvest.SessionFileHarvester
	for _, a := range []struct {
		name    string
		enabled bool
		dir     string
		build   func(*sql.DB, zerolog.Logger, string) *harvest.SessionFileHarvester
	}{
		{"pi", cfg.Pi.Enabled, cfg.Pi.SessionDir, harvest.NewPiHarvester},
		{"omp", cfg.Omp.Enabled, inHome(".omp", "agent", "sessions"), harvest.NewOmpHarvester},
		{"codex", cfg.Codex.Enabled, codexHome, harvest.NewCodexHarvester},
	} {
		if !a.enabled {
			continue
		}
		if _, err := os.Stat(a.dir); err != nil {
			logger.Warn().Err(err).Str("session_dir", a.dir).
				Msg(a.name + " harvester enabled but session_dir does not exist, skipping")
			continue
		}
		logger.Info().Str("session_dir", a.dir).Msg(a.name + " session harvester enabled")
		harvesters = append(harvesters, a.build(db, logger, a.dir))
	}
	return harvesters
}

package main

import (
	"database/sql"
	"os"

	"github.com/nano-brain/nano-brain/internal/config"
	"github.com/nano-brain/nano-brain/internal/harvest"
	"github.com/rs/zerolog"
)

// initPiHarvester returns the harvester for cfg.SessionDir (typically
// ~/.pi/agent/sessions/), or nil when Pi harvesting is disabled or the
// directory does not exist.
func initPiHarvester(cfg config.PiHarvesterConfig, db *sql.DB, logger zerolog.Logger) *harvest.PiHarvester {
	if !cfg.Enabled {
		return nil
	}

	if _, err := os.Stat(cfg.SessionDir); os.IsNotExist(err) {
		logger.Warn().
			Str("session_dir", cfg.SessionDir).
			Msg("pi harvester enabled but session_dir does not exist, skipping")
		return nil
	}

	return harvest.NewPiHarvester(db, logger, cfg.SessionDir)
}

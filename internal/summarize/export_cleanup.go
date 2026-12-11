package summarize

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/lib/pq"
	"github.com/rs/zerolog"
)

const exportCleanupMaxAttempts = 10

type ExportCleanup struct {
	db        *sql.DB
	outputDir string
	logger    zerolog.Logger
}

func NewExportCleanup(db *sql.DB, outputDir string, logger zerolog.Logger) *ExportCleanup {
	return &ExportCleanup{db: db, outputDir: outputDir, logger: logger.With().Str("component", "export-cleanup").Logger()}
}

// QueueInTx records exports before the document reconciliation commits.
func (s *ExportCleanup) QueueInTx(ctx context.Context, tx *sql.Tx, workspace, sessionID, content string) error {
	if s.outputDir == "" {
		return nil
	}
	var name string
	if err := tx.QueryRowContext(ctx, `SELECT name FROM workspaces WHERE hash = $1`, workspace).Scan(&name); err != nil {
		return fmt.Errorf("lookup export workspace: %w", err)
	}
	folder := filepath.Join(s.outputDir, WorkspaceFolderName(name, workspace))
	marker := "--claude-" + Slugify("Claude Code Session "+sessionID) + "--" + hashPrefix(workspace, 12)
	sum := sha256.Sum256([]byte(content))
	digest := hex.EncodeToString(sum[:])
	entries, err := os.ReadDir(folder)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return queueExport(ctx, tx, folder, marker, workspace, sessionID, digest)
	}
	for _, entry := range entries {
		if entry.IsDir() || !matchesExport(entry.Name(), marker) {
			continue
		}
		path := filepath.Join(folder, entry.Name())
		data, readErr := os.ReadFile(path)
		if errors.Is(readErr, os.ErrNotExist) {
			continue
		}
		if readErr == nil {
			hash := sha256.Sum256(data)
			if hex.EncodeToString(hash[:]) != digest {
				continue
			}
		}
		if err := queueExport(ctx, tx, path, "", workspace, sessionID, digest); err != nil {
			return err
		}
	}
	return nil
}

func matchesExport(name, marker string) bool {
	if !strings.HasSuffix(name, ".md") {
		return false
	}
	base := strings.TrimSuffix(name, ".md")
	i := strings.Index(base, marker)
	if i < 0 {
		return false
	}
	rest := base[i+len(marker):]
	return rest == "" || (len(rest) == 9 && rest[0] == '_')
}

func queueExport(ctx context.Context, tx *sql.Tx, path, marker, workspace, sessionID, digest string) error {
	result, err := tx.ExecContext(ctx, `INSERT INTO pending_export_removals (path, filename_marker, workspace_hash, session_id, content_sha256)
		VALUES ($1, $2, $3, $4, ARRAY[$5]::text[])
		ON CONFLICT (path, filename_marker) DO UPDATE SET
		content_sha256 = CASE WHEN $5 = ANY(pending_export_removals.content_sha256) THEN pending_export_removals.content_sha256
		ELSE array_append(pending_export_removals.content_sha256, $5) END,
		attempts = CASE WHEN $5 = ANY(pending_export_removals.content_sha256) THEN pending_export_removals.attempts ELSE 0 END,
		stuck = CASE WHEN $5 = ANY(pending_export_removals.content_sha256) THEN pending_export_removals.stuck ELSE false END,
		next_attempt_at = CASE WHEN $5 = ANY(pending_export_removals.content_sha256) THEN pending_export_removals.next_attempt_at ELSE now() END,
		last_error = CASE WHEN $5 = ANY(pending_export_removals.content_sha256) THEN pending_export_removals.last_error ELSE '' END
		WHERE pending_export_removals.workspace_hash = $3 AND pending_export_removals.session_id = $4`, path, marker, workspace, sessionID, digest)
	if err != nil {
		return fmt.Errorf("queue export cleanup: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return fmt.Errorf("export path already queued for another session: %s", path)
	}
	return nil
}

// Run retries due removals independently of harvesting and summarization.
func (s *ExportCleanup) Run(ctx context.Context) error {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		if err := s.Drain(ctx); err != nil && ctx.Err() == nil {
			s.logger.Warn().Err(err).Msg("export cleanup scan failed")
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

// Drain processes a bounded batch of due entries.
func (s *ExportCleanup) Drain(ctx context.Context) error {
	for i := 0; i < 100; i++ {
		found, err := s.processOne(ctx)
		if err != nil || !found {
			return err
		}
	}
	return nil
}

func (s *ExportCleanup) processOne(ctx context.Context) (bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	var path, marker, workspace, sessionID string
	var hashes []string
	var attempts int
	err = tx.QueryRowContext(ctx, `SELECT path, filename_marker, workspace_hash, session_id, content_sha256, attempts
		FROM pending_export_removals WHERE NOT stuck AND next_attempt_at <= now()
		ORDER BY next_attempt_at, path FOR UPDATE SKIP LOCKED LIMIT 1`).Scan(&path, &marker, &workspace, &sessionID, pq.Array(&hashes), &attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var locked bool
	if err := tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(hashtext($1), hashtext($2))`, workspace, sessionID).Scan(&locked); err != nil {
		return false, err
	}
	if !locked {
		return false, nil
	}
	var currentHash string
	err = tx.QueryRowContext(ctx, `SELECT content_hash FROM document_views WHERE workspace_hash=$1 AND source_path=$2`, workspace, "summary://claude/"+sessionID).Scan(&currentHash)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	err = removeQueuedExport(path, marker, hashes, currentHash)
	if err == nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM pending_export_removals WHERE path=$1 AND filename_marker=$2`, path, marker); err != nil {
			return false, err
		}
	} else {
		attempts++
		delay := time.Minute * time.Duration(1<<min(attempts-1, 10))
		_, updateErr := tx.ExecContext(ctx, `UPDATE pending_export_removals SET attempts=$3, next_attempt_at=now()+($4 * interval '1 second'), stuck=$5, last_error=$6 WHERE path=$1 AND filename_marker=$2`, path, marker, attempts, int64(delay.Seconds()), attempts >= exportCleanupMaxAttempts, err.Error())
		if updateErr != nil {
			return false, updateErr
		}
		s.logger.Warn().Err(err).Str("path", path).Str("workspace_hash", workspace).Int("attempts", attempts).Msg("obsolete summary export cleanup failed")
	}
	if err != nil && ctx.Err() != nil {
		return false, ctx.Err()
	}
	if commitErr := tx.Commit(); commitErr != nil {
		return false, commitErr
	}
	return true, nil
}

func removeQueuedExport(path, marker string, hashes []string, currentHash string) error {
	if marker == "" {
		return removeMatchingExport(path, hashes, currentHash, false)
	}
	entries, err := os.ReadDir(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read export directory: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !matchesExport(entry.Name(), marker) {
			continue
		}
		if err := removeMatchingExport(filepath.Join(path, entry.Name()), hashes, currentHash, true); err != nil {
			return err
		}
	}
	return nil
}

func removeMatchingExport(path string, hashes []string, currentHash string, skipDifferent bool) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read export: %w", err)
	}
	sum := sha256.Sum256(data)
	actual := hex.EncodeToString(sum[:])
	if actual == currentHash {
		return fmt.Errorf("export belongs to current session content")
	}
	for _, hash := range hashes {
		if actual == hash {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return fmt.Errorf("remove export: %w", err)
			}
			return nil
		}
	}
	if skipDifferent {
		return nil
	}
	return fmt.Errorf("export content changed")
}

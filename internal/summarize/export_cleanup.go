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
	"github.com/nano-brain/nano-brain/internal/harvest"
	"github.com/rs/zerolog"
)

const exportCleanupMaxAttempts = 10

type ExportCleanup struct {
	db           *sql.DB
	outputDir    string
	logger       zerolog.Logger
	beforeRemove func(string)
}

func NewExportCleanup(db *sql.DB, outputDir string, logger zerolog.Logger) *ExportCleanup {
	return &ExportCleanup{db: db, outputDir: outputDir, logger: logger.With().Str("component", "export-cleanup").Logger()}
}

// QueueInTx records exports before the document reconciliation commits.
func (s *ExportCleanup) QueueInTx(ctx context.Context, tx *sql.Tx, meta harvest.SummaryMeta, content string) error {
	if s.outputDir == "" {
		return nil
	}
	workspace, sessionID := meta.WorkspaceHash, meta.SessionID
	marker := "--" + Slugify(meta.Source) + "-" + Slugify(meta.Title) + "--" + hashPrefix(workspace, 12)
	sum := sha256.Sum256([]byte(content))
	digest := hex.EncodeToString(sum[:])
	entries, err := os.ReadDir(s.outputDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return queueExport(ctx, tx, s.outputDir, "root:"+workspace+":"+marker, workspace, sessionID, digest)
	}
	var collisions int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM workspaces WHERE left(hash, $1) = $2 AND hash <> $3`, len(hashPrefix(workspace, 12)), hashPrefix(workspace, 12), workspace).Scan(&collisions); err != nil {
		return fmt.Errorf("check export workspace identity: %w", err)
	}
	if collisions > 0 {
		return queueExport(ctx, tx, s.outputDir, "root:"+workspace+":"+marker, workspace, sessionID, digest)
	}
	for _, entry := range entries {
		if !matchesWorkspaceFolder(entry.Name(), workspace) || !mayBeExportFolder(entry) {
			continue
		}
		if err := queueFolderExports(ctx, tx, filepath.Join(s.outputDir, entry.Name()), marker, workspace, sessionID, digest); err != nil {
			return err
		}
	}
	return nil
}

func matchesWorkspaceFolder(name, workspace string) bool {
	suffix := "-" + hashPrefix(workspace, 12)
	return len(name) > len(suffix) && strings.HasSuffix(name, suffix)
}

func mayBeExportFolder(entry os.DirEntry) bool {
	if entry.IsDir() || entry.Type()&os.ModeSymlink != 0 {
		return true
	}
	if entry.Type() != 0 {
		return false
	}
	info, err := entry.Info()
	return err != nil || info.IsDir()
}

func queueFolderExports(ctx context.Context, tx *sql.Tx, folder, marker, workspace, sessionID, digest string) error {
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
		WHERE pending_export_removals.workspace_hash = $3`, path, marker, workspace, sessionID, digest)
	if err != nil {
		return fmt.Errorf("queue export cleanup: %w", err)
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return fmt.Errorf("export path already queued for another workspace: %s", path)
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
	unlock, acquired := acquireExportMutex(workspace, true)
	if !acquired {
		return false, nil
	}
	defer unlock()
	var locked bool
	if err := tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(hashtext($1), hashtext('summary-export-workspace'))`, workspace).Scan(&locked); err != nil {
		return false, err
	}
	if !locked {
		return false, nil
	}
	if err := tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock(hashtext($1), hashtext($2))`, workspace, sessionID).Scan(&locked); err != nil {
		return false, err
	}
	if !locked {
		return false, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT content_hash, source_path FROM document_views WHERE workspace_hash=$1 AND content_hash = ANY($2::text[])`, workspace, pq.Array(hashes))
	if err != nil {
		return false, err
	}
	currentHashes := make(map[string][]string)
	for rows.Next() {
		var hash, sourcePath string
		if err := rows.Scan(&hash, &sourcePath); err != nil {
			rows.Close()
			return false, err
		}
		currentHashes[hash] = append(currentHashes[hash], sourcePath)
	}
	if err := rows.Close(); err != nil {
		return false, err
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	var collisions int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM workspaces WHERE left(hash, $1) = $2 AND hash <> $3`, len(hashPrefix(workspace, 12)), hashPrefix(workspace, 12), workspace).Scan(&collisions); err != nil {
		return false, err
	}
	if collisions > 0 {
		err = fmt.Errorf("workspace export suffix is ambiguous")
	} else if strings.HasPrefix(marker, "root:"+workspace+":") {
		err = removeQueuedRoot(path, strings.TrimPrefix(marker, "root:"+workspace+":"), workspace, hashes, currentHashes, s.beforeRemove)
	} else {
		err = removeQueuedExport(path, marker, hashes, currentHashes, s.beforeRemove)
	}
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

func removeQueuedRoot(root, marker, workspace string, hashes []string, currentHashes map[string][]string, beforeRemove func(string)) error {
	entries, err := os.ReadDir(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read export root: %w", err)
	}
	var failures []error
	for _, entry := range entries {
		if matchesWorkspaceFolder(entry.Name(), workspace) && mayBeExportFolder(entry) {
			if err := removeQueuedExport(filepath.Join(root, entry.Name()), marker, hashes, currentHashes, beforeRemove); err != nil {
				failures = append(failures, err)
			}
		}
	}
	return errors.Join(failures...)
}

func removeQueuedExport(path, marker string, hashes []string, currentHashes map[string][]string, beforeRemove func(string)) error {
	if marker == "" {
		return removeMatchingExport(path, hashes, currentHashes, false, beforeRemove)
	}
	entries, err := os.ReadDir(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read export directory: %w", err)
	}
	var failures []error
	for _, entry := range entries {
		if entry.IsDir() || !matchesExport(entry.Name(), marker) {
			continue
		}
		if err := removeMatchingExport(filepath.Join(path, entry.Name()), hashes, currentHashes, true, beforeRemove); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

func removeMatchingExport(path string, hashes []string, currentHashes map[string][]string, skipDifferent bool, beforeRemove func(string)) error {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read export: %w", err)
	}
	sum := sha256.Sum256(data)
	actual := hex.EncodeToString(sum[:])
	for _, sourcePath := range currentHashes[actual] {
		if !filepath.IsAbs(sourcePath) || filepath.Clean(sourcePath) != filepath.Clean(path) {
			return fmt.Errorf("export content is referenced by a current workspace document: %s", path)
		}
	}
	for _, hash := range hashes {
		if actual == hash {
			if beforeRemove != nil {
				beforeRemove(path)
			}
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

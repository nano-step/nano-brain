package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nano-brain/nano-brain/internal/config"
	"github.com/nano-brain/nano-brain/internal/storage"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/summarize"
)

func runBackfillSummariesCmd(args []string, configPath string) {
	var outputDir, workspace, sinceStr string
	var dryRun bool

	for _, arg := range args {
		switch {
		case arg == "--dry-run":
			dryRun = true
		case arg == "-h" || arg == "--help":
			printBackfillSummariesUsage()
			return
		case strings.HasPrefix(arg, "--output-dir="):
			outputDir = strings.TrimPrefix(arg, "--output-dir=")
		case strings.HasPrefix(arg, "--workspace="):
			workspace = strings.TrimPrefix(arg, "--workspace=")
		case strings.HasPrefix(arg, "--since="):
			sinceStr = strings.TrimPrefix(arg, "--since=")
		default:
			fmt.Fprintf(os.Stderr, "Unknown flag: %s\n\n", arg)
			printBackfillSummariesUsage()
			os.Exit(2)
		}
	}

	warnIfBackfillServerRunning()

	configPath, _ = resolveCLIConfigPath(configPath)
	cfg, err := config.Load(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error loading config: %v\n", err)
		os.Exit(1)
	}

	effectiveDir := outputDir
	if effectiveDir == "" {
		effectiveDir = cfg.Summarization.OutputDir
	}
	if effectiveDir == "" {
		fmt.Fprintln(os.Stderr, "No output directory configured (set summarization.output_dir or --output-dir).")
		os.Exit(1)
	}
	expanded, err := summarize.ExpandTilde(effectiveDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error expanding output dir path: %v\n", err)
		os.Exit(1)
	}
	effectiveDir = expanded

	var sinceTime time.Time
	if sinceStr != "" {
		sinceTime, err = time.Parse(time.RFC3339, sinceStr)
		if err != nil {
			sinceTime, err = time.Parse("2006-01-02", sinceStr)
			if err != nil {
				fmt.Fprintf(os.Stderr, "Invalid --since (use RFC3339 or YYYY-MM-DD): %v\n", err)
				os.Exit(1)
			}
		}
	}

	ctx := context.Background()
	pool, err := pgxpool.New(ctx, cfg.Database.URL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error connecting to database: %s\n", storage.RedactError(err))
		os.Exit(1)
	}
	defer pool.Close()
	db := stdlib.OpenDBFromPool(pool)
	defer db.Close()
	q := sqlc.New(db)

	wsHashFilter := ""
	if workspace != "" {
		wsHashFilter = resolveBackfillWorkspaceFilter(ctx, q, workspace)
		if wsHashFilter == "" {
			fmt.Fprintf(os.Stderr, "Workspace %q not found.\n", workspace)
			os.Exit(1)
		}
	}

	docs, err := q.ListSummaryDocumentsForBackfill(ctx, sqlc.ListSummaryDocumentsForBackfillParams{
		Column1: wsHashFilter,
		Column2: sinceTime,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error querying summaries: %v\n", err)
		os.Exit(1)
	}

	if len(docs) == 0 {
		fmt.Println("No summary documents found matching filters.")
		return
	}

	wsList, err := q.ListWorkspaces(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error listing workspaces: %v\n", err)
		os.Exit(1)
	}
	wsNames := make(map[string]string, len(wsList))
	for _, ws := range wsList {
		wsNames[ws.Hash] = ws.Name
	}

	var written, skipped, overwritten, failed int

	for _, doc := range docs {
		wsName := wsNames[doc.WorkspaceHash]

		sessionID := extractBackfillSessionID(doc.Metadata.RawMessage, doc.SourcePath)
		source := extractBackfillSource(doc.Tags)

		titleWithoutPrefix := strings.TrimPrefix(doc.Title, "Summary: ")

		targetPath := summarize.BuildDiskPath(effectiveDir, wsName, doc.WorkspaceHash, source, titleWithoutPrefix, doc.CreatedAt)

		if dryRun {
			fmt.Println(targetPath)
			written++
			continue
		}

		result, err := writeBackfillSummary(ctx, db, doc, targetPath, sessionID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "backfill %s: %v\n", targetPath, err)
			failed++
			continue
		}
		switch result {
		case "written":
			written++
		case "overwritten":
			overwritten++
		default:
			skipped++
		}
	}

	if dryRun {
		fmt.Printf("\n[dry-run] Would write %d files. Run without --dry-run to apply.\n", written)
	} else {
		fmt.Printf("Found %d summaries. Written %d files (%d skipped — identical content, %d overwritten as new path, %d failed).\n",
			len(docs), written, skipped, overwritten, failed)
	}
}

func writeBackfillSummary(ctx context.Context, db *sql.DB, doc sqlc.ListSummaryDocumentsForBackfillRow, targetPath, sessionID string) (string, error) {
	result := "skipped"
	err := summarize.WithExportWriteLock(ctx, db, doc.WorkspaceHash, func(tx *sql.Tx) error {
		current, err := sqlc.New(tx).GetDocumentByID(ctx, sqlc.GetDocumentByIDParams{ID: doc.ID, WorkspaceHash: doc.WorkspaceHash})
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read current summary: %w", err)
		}
		if current.ContentHash != doc.ContentHash || current.Title != doc.Title || current.SourcePath != doc.SourcePath {
			return nil
		}
		if err := summarize.EnsureDir(targetPath); err != nil {
			return fmt.Errorf("ensure directory: %w", err)
		}
		existing, err := os.ReadFile(targetPath)
		if err == nil && string(existing) == doc.Content {
			return nil
		}
		if err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("read export: %w", err)
		}
		path := targetPath
		if err == nil {
			path, err = summarize.ResolveCollision(targetPath, []byte(doc.Content), sessionID)
			if err != nil {
				return fmt.Errorf("resolve collision: %w", err)
			}
			result = "overwritten"
		} else {
			result = "written"
		}
		if err := summarize.WriteFileAtomic(path, []byte(doc.Content)); err != nil {
			return fmt.Errorf("write export: %w", err)
		}
		return nil
	})
	return result, err
}

func resolveBackfillWorkspaceFilter(ctx context.Context, q *sqlc.Queries, workspace string) string {
	wsList, err := q.ListWorkspaces(ctx)
	if err != nil {
		return ""
	}
	for _, ws := range wsList {
		if ws.Name == workspace || ws.Hash == workspace {
			return ws.Hash
		}
	}
	return ""
}

func extractBackfillSessionID(metaJSON []byte, sourcePath string) string {
	if len(metaJSON) > 0 {
		var m map[string]any
		if err := json.Unmarshal(metaJSON, &m); err == nil {
			if v, ok := m["session_id"].(string); ok && v != "" {
				return v
			}
		}
	}
	base := filepath.Base(sourcePath)
	return base
}

func extractBackfillSource(tags []string) string {
	for _, t := range tags {
		if t == "opencode" || t == "claude" || t == "pi" || t == "omp" || t == "codex" {
			return t
		}
	}
	return "opencode"
}

func warnIfBackfillServerRunning() {
	for _, port := range []int{3100, 8899} {
		url := fmt.Sprintf("http://localhost:%d/health", port)
		client := http.Client{Timeout: 500 * time.Millisecond}
		resp, err := client.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				fmt.Fprintf(os.Stderr, "WARNING: nano-brain server appears to be running on port %d. Concurrent writes could conflict. Consider stopping the server before backfill.\n\n", port)
				return
			}
		}
	}
}

func printBackfillSummariesUsage() {
	fmt.Println(`Usage: nano-brain backfill-summaries [--dry-run] [--output-dir=<path>] [--workspace=<name|hash>] [--since=<RFC3339|YYYY-MM-DD>]

Export existing summary documents from PostgreSQL to disk as .md files.
Used to populate ~/.nano-brain/summaries/ with summaries that predate
the disk-persistence feature.

Flags:
  --output-dir=<path>      Override summarization.output_dir from config.
  --workspace=<name|hash>  Filter by workspace name or hash (default: all).
  --since=<date>           Only summaries created at or after this date
                           (RFC3339 or YYYY-MM-DD format).
  --dry-run                List file paths without writing anything.`)
}

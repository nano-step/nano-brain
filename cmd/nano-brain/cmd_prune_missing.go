package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nano-brain/nano-brain/internal/config"
	"github.com/nano-brain/nano-brain/internal/storage"
)

// Issue #768: one-off reconciliation for workspaces whose index accumulated
// documents of long-deleted files (the pre-fix watcher never removed them).
// For every filesystem-backed collection of the workspace, each document's
// backing file is stat'ed; only a definitive ENOENT marks the document for
// deletion. A collection whose root is missing or unreachable is skipped
// wholesale — an unmounted volume must never wipe the index.

type pruneMissingDoc struct {
	id   uuid.UUID
	path string
	base string
}

func runPruneMissingCmd(args []string, configPath string) {
	cliLog.Info().Str("cmd", "prune-missing").Msg("cli command started")

	var workspaceArg string
	var dryRun bool
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--dry-run":
			dryRun = true
		case "--workspace":
			if i+1 >= len(args) {
				fmt.Fprintf(os.Stderr, "--workspace requires a value\n\n")
				printPruneMissingUsage()
				os.Exit(2)
			}
			i++
			workspaceArg = args[i]
		case "-h", "--help":
			printPruneMissingUsage()
			return
		default:
			fmt.Fprintf(os.Stderr, "Unknown flag: %s\n\n", args[i])
			printPruneMissingUsage()
			os.Exit(2)
		}
	}
	if workspaceArg == "" {
		fmt.Fprintf(os.Stderr, "--workspace <hash|name|prefix> is required\n\n")
		printPruneMissingUsage()
		os.Exit(2)
	}

	configPath, _ = resolveCLIConfigPath(configPath)
	cfg, err := config.Load(configPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error loading config: %v\n", err)
		os.Exit(1)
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

	wsHash, err := resolvePruneWorkspace(ctx, db, workspaceArg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error resolving workspace: %v\n", err)
		os.Exit(1)
	}
	if wsHash == "" {
		fmt.Fprintf(os.Stderr, "No workspace matches %q\n", workspaceArg)
		os.Exit(1)
	}

	total := 0
	collectionRows, err := db.QueryContext(ctx,
		`SELECT name, path FROM collections WHERE workspace_hash = $1 ORDER BY name`, wsHash)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error listing collections: %v\n", err)
		os.Exit(1)
	}
	type colRef struct{ name, path string }
	var cols []colRef
	for collectionRows.Next() {
		var c colRef
		if err := collectionRows.Scan(&c.name, &c.path); err != nil {
			fmt.Fprintf(os.Stderr, "Error scanning collection row: %v\n", err)
			os.Exit(1)
		}
		cols = append(cols, c)
	}
	collectionRows.Close()
	if len(cols) == 0 {
		fmt.Printf("Workspace %s has no collections. Nothing to do.\n", wsHash)
		return
	}

	for _, col := range cols {
		n := pruneMissingCollection(ctx, db, wsHash, col.name, col.path, dryRun)
		if n > 0 {
			total += n
		}
	}

	if dryRun {
		fmt.Printf("\nDry run: %d document(s) would be deleted. No changes written.\n", total)
	} else {
		fmt.Printf("\nDeleted %d document(s) of missing files.\n", total)
	}
	cliLog.Info().Str("cmd", "prune-missing").Int("count", total).Bool("dry_run", dryRun).Msg("cli command completed")
}

// resolvePruneWorkspace matches arg against hash, unique hash prefix, or name.
func resolvePruneWorkspace(ctx context.Context, db *sql.DB, arg string) (string, error) {
	rows, err := db.QueryContext(ctx,
		`SELECT hash FROM workspaces WHERE hash = $1 OR name = $1 OR starts_with(hash, $1) ORDER BY hash`, arg)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var matches []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return "", err
		}
		matches = append(matches, h)
	}
	if len(matches) == 0 {
		return "", nil
	}
	if len(matches) > 1 {
		return "", fmt.Errorf("%q matches %d workspaces — pass a longer hash prefix", arg, len(matches))
	}
	return matches[0], nil
}

// pruneMissingCollection reports (and, unless dryRun, deletes) documents of
// missing files for one collection. Returns the number of affected documents.
func pruneMissingCollection(ctx context.Context, db *sql.DB, wsHash, colName, colPath string, dryRun bool) int {
	if colPath == "" {
		return 0
	}
	root := filepath.Clean(colPath)
	st, err := os.Stat(root)
	if err != nil || !st.IsDir() {
		fmt.Printf("collection %q (%s): SKIPPED — root not accessible, deleting nothing\n", colName, root)
		return 0
	}

	rows, err := db.QueryContext(ctx,
		`SELECT id, source_path FROM documents WHERE workspace_hash = $1 AND collection = $2`,
		wsHash, colName)
	if err != nil {
		fmt.Fprintf(os.Stderr, "collection %q: error listing documents: %v\n", colName, err)
		return 0
	}

	rootPrefix := root + string(os.PathSeparator)
	var missing []pruneMissingDoc
	missingFiles := make(map[string]bool)
	for rows.Next() {
		var id uuid.UUID
		var sp string
		if err := rows.Scan(&id, &sp); err != nil {
			fmt.Fprintf(os.Stderr, "collection %q: error scanning row: %v\n", colName, err)
			rows.Close()
			return 0
		}
		if sp == "" || strings.Contains(sp, "://") {
			continue
		}
		base := sp
		if i := strings.IndexByte(sp, '?'); i >= 0 {
			base = sp[:i]
		}
		if base != root && !strings.HasPrefix(base, rootPrefix) {
			continue
		}
		if _, statErr := os.Stat(base); statErr == nil {
			continue
		} else if !errors.Is(statErr, fs.ErrNotExist) {
			// Permission or transient I/O errors are not proof of deletion.
			continue
		}
		missing = append(missing, pruneMissingDoc{id: id, path: sp, base: base})
		missingFiles[base] = true
	}
	rows.Close()

	if len(missing) == 0 {
		fmt.Printf("collection %q (%s): clean — no missing files\n", colName, root)
		return 0
	}

	// Report counts per top-level directory relative to the collection root,
	// so a huge stale set stays readable (issue #768's real case was ~51k).
	byTopDir := make(map[string]int)
	for _, m := range missing {
		rel := strings.TrimPrefix(m.base, rootPrefix)
		top := rel
		if i := strings.IndexByte(rel, os.PathSeparator); i >= 0 {
			top = rel[:i] + string(os.PathSeparator) + "…"
		} else if i := strings.IndexByte(rel, '/'); i >= 0 {
			top = rel[:i] + "/…"
		}
		byTopDir[top]++
	}
	tops := make([]string, 0, len(byTopDir))
	for k := range byTopDir {
		tops = append(tops, k)
	}
	sort.Strings(tops)

	verb := "missing"
	if dryRun {
		verb = "would delete"
	}
	fmt.Printf("collection %q (%s): %d document(s) %s across %d file(s):\n", colName, root, len(missing), verb, len(missingFiles))
	for _, top := range tops {
		fmt.Printf("  %-40s %d\n", top, byTopDir[top])
	}

	if dryRun {
		return len(missing)
	}

	const batchSize = 1000
	var deleted int64
	for start := 0; start < len(missing); start += batchSize {
		end := start + batchSize
		if end > len(missing) {
			end = len(missing)
		}
		ids := make([]uuid.UUID, 0, end-start)
		for _, m := range missing[start:end] {
			ids = append(ids, m.id)
		}
		if _, err := db.ExecContext(ctx,
			`DELETE FROM chunks WHERE document_id = ANY($1::uuid[])`, ids); err != nil {
			fmt.Fprintf(os.Stderr, "collection %q: error deleting chunks: %v\n", colName, err)
			continue
		}
		res, err := db.ExecContext(ctx,
			`DELETE FROM documents WHERE id = ANY($1::uuid[]) AND workspace_hash = $2`, ids, wsHash)
		if err != nil {
			fmt.Fprintf(os.Stderr, "collection %q: error deleting documents: %v\n", colName, err)
			continue
		}
		n, _ := res.RowsAffected()
		deleted += n
	}

	// Graph rows have no FK to documents (issue #535): sweep source_file rows
	// in both stored forms (workspace-relative and absolute).
	forms := make([]string, 0, len(missingFiles)*2)
	for f := range missingFiles {
		rel, relErr := filepath.Rel(root, f)
		if relErr == nil {
			forms = append(forms, filepath.ToSlash(rel))
		}
		forms = append(forms, f)
	}
	if len(forms) > 0 {
		if _, err := db.ExecContext(ctx,
			`DELETE FROM graph_edges ge
			 USING graph_nodes sf
			 WHERE ge.workspace_id = resolve_workspace_short_id($1)
			   AND ge.source_file_id = sf.id
			   AND sf.node_key = ANY($2::text[])`, wsHash, forms); err != nil {
			fmt.Fprintf(os.Stderr, "collection %q: error deleting graph edges: %v\n", colName, err)
		}
		if _, err := db.ExecContext(ctx,
			`DELETE FROM function_flowcharts WHERE workspace_hash = $1 AND source_file = ANY($2::text[])`, wsHash, forms); err != nil {
			fmt.Fprintf(os.Stderr, "collection %q: error deleting flowcharts: %v\n", colName, err)
		}
	}

	fmt.Printf("  -> deleted %d document(s)\n", deleted)
	return int(deleted)
}

func printPruneMissingUsage() {
	fmt.Println(`Usage: nano-brain prune-missing --workspace <hash|name|prefix> [--dry-run]

Delete documents (and their chunks, synthetic symbol documents, and graph
rows) whose backing files no longer exist on disk. Reconciles the stale index
left behind by deleted directories, removed git worktrees, or files deleted
while the server was stopped (issue #768).

A collection whose root directory is not accessible is skipped wholesale —
an unmounted volume never causes deletions. Documents are removed only when
os.Stat definitively reports the file does not exist.

Flags:
  --workspace <hash|name|prefix>   Workspace to prune (required)
  --dry-run                        Report counts per top-level directory only`)
}

package main

import (
	"context"
	"fmt"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nano-brain/nano-brain/internal/config"
	"github.com/nano-brain/nano-brain/internal/storage"
)

// orphanStorageMigration adds the index and the lock that deleting relies on.
const orphanStorageMigration = 36

func runCleanupOrphanStorageCmd(args []string, configPath string) {
	cliLog.Info().Str("cmd", "cleanup-orphan-storage").Msg("cli command started")

	var dryRun bool
	for _, arg := range args {
		switch arg {
		case "--dry-run":
			dryRun = true
		case "-h", "--help":
			printCleanupOrphanStorageUsage()
			return
		default:
			fmt.Fprintf(os.Stderr, "Unknown flag: %s\n\n", arg)
			printCleanupOrphanStorageUsage()
			os.Exit(2)
		}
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

	found, err := storage.CountOrphans(ctx, db)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %s\n", storage.RedactError(err))
		os.Exit(1)
	}
	fmt.Printf("Unused: %d vectors, %d content blobs (%d MB).\n", found.Vectors, found.Blobs, found.BlobBytes>>20)
	if dryRun {
		fmt.Println("Dry run: nothing deleted. Run without --dry-run to apply.")
		return
	}

	version, err := storage.GetCurrentVersion(ctx, pool)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error reading the database version: %s\n", storage.RedactError(err))
		os.Exit(1)
	}
	if version < orphanStorageMigration {
		fmt.Fprintf(os.Stderr, "Nothing deleted: the database is at migration %d and this needs %d. Restart the server or run 'nano-brain db:migrate' first.\n", version, orphanStorageMigration)
		os.Exit(1)
	}

	vectors, err := storage.DeleteOrphanVectors(ctx, db, func(n int64) { fmt.Printf("\rVectors deleted: %d", n) })
	fmt.Println()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %s\n", storage.RedactError(err))
		os.Exit(1)
	}
	blobs, err := storage.DeleteOrphanBlobs(ctx, db, func(n int64) { fmt.Printf("\rContent blobs deleted: %d", n) })
	fmt.Println()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %s\n", storage.RedactError(err))
		os.Exit(1)
	}

	fmt.Printf("Deleted %d vectors and %d content blobs.\n", vectors, blobs)
	fmt.Println("Postgres reuses the freed space after its next vacuum. The files on disk don't shrink by themselves.")
	fmt.Println(`After a large cleanup, rebuilding the vector index is usually faster than letting vacuum repair it.
Give the build enough memory for the vectors that are left, in one psql session:
  SET maintenance_work_mem = '2GB';
  SET max_parallel_maintenance_workers = 0;
  REINDEX INDEX CONCURRENTLY idx_embedding_vectors_hnsw;
If that fails, drop idx_embedding_vectors_hnsw_ccnew before you try again.`)
	cliLog.Info().Str("cmd", "cleanup-orphan-storage").Int64("vectors", vectors).Int64("blobs", blobs).Msg("cli command completed")
}

func printCleanupOrphanStorageUsage() {
	fmt.Println(`Usage: nano-brain cleanup-orphan-storage [--dry-run]

Delete stored text and vectors that no document or chunk uses any more.
They stay behind when files or sessions change, or when a workspace is removed.

This can't be undone. The server can keep running. If you stop the command,
run it again to continue.

Flags:
  --dry-run    Report counts only; do not delete anything.`)
}

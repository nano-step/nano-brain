//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nano-brain/nano-brain/internal/testutil"
	"github.com/pressly/goose/v3"
)

func TestExportCleanupMigrationUpDownUp(t *testing.T) {
	ctx := context.Background()
	db := stdlib.OpenDBFromPool(testutil.SetupTestDB(t))
	t.Cleanup(func() { _ = db.Close() })
	version, err := goose.GetDBVersionContext(ctx, db)
	if err != nil || version != 34 {
		t.Fatalf("initial up version=%d err=%v", version, err)
	}
	if err := goose.DownContext(ctx, db, "."); err != nil {
		t.Fatal(err)
	}
	version, err = goose.GetDBVersionContext(ctx, db)
	if err != nil || version != 33 {
		t.Fatalf("down version=%d err=%v", version, err)
	}
	if err := goose.UpContext(ctx, db, "."); err != nil {
		t.Fatal(err)
	}
	version, err = goose.GetDBVersionContext(ctx, db)
	if err != nil || version != 34 {
		t.Fatalf("second up version=%d err=%v", version, err)
	}
	t.Log("migration versions: up 34, down 33, up 34")
}

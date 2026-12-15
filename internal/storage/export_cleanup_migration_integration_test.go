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
	migs, err := goose.CollectMigrations(".", 0, goose.MaxVersion)
	if err != nil {
		t.Fatal(err)
	}
	if len(migs) == 0 {
		t.Fatal("no migrations collected")
	}
	head := migs[len(migs)-1].Version

	version, err := goose.GetDBVersionContext(ctx, db)
	if err != nil || version != head {
		t.Fatalf("initial up version=%d err=%v, want head %d", version, err, head)
	}
	if err := goose.DownToContext(ctx, db, ".", 33); err != nil {
		t.Fatal(err)
	}
	version, err = goose.GetDBVersionContext(ctx, db)
	if err != nil || version != 33 {
		t.Fatalf("down version=%d err=%v, want 33", version, err)
	}
	if err := goose.UpContext(ctx, db, "."); err != nil {
		t.Fatal(err)
	}
	version, err = goose.GetDBVersionContext(ctx, db)
	if err != nil || version != head {
		t.Fatalf("second up version=%d err=%v, want head %d", version, err, head)
	}
	t.Logf("migration versions: up %d, down 33, up %d", head, head)
}

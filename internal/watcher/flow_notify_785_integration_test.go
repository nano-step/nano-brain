//go:build integration

package watcher

import (
	"context"
	"sync"
	"testing"

	"github.com/fsnotify/fsnotify"
	"github.com/nano-brain/nano-brain/internal/graph"
	"github.com/rs/zerolog"
)

// flowNotify785Files mounts one router at /api/v1 whose GET /items/data
// composes to GET /api/v1/items/data (#785).
var flowNotify785Files = map[string]string{
	"api/package.json":    `{"dependencies":{"express":"^4.18.0"}}`,
	"api/app.js":          "import express from 'express';\nimport itemsRouter from './routes/items';\nconst app = express();\napp.use('/api/v1', itemsRouter);\n",
	"api/routes/items.js": "import express from 'express';\nconst router = express.Router();\nfunction getItemsData(req, res) { res.json([]); }\nrouter.get('/items/data', getItemsData);\nexport default router;\n",
}

type flowNotifyRecorder struct {
	mu       sync.Mutex
	calls    int
	composed []bool
}

func (r *flowNotifyRecorder) add(composed bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	r.composed = append(r.composed, composed)
}

func (r *flowNotifyRecorder) snapshot() (int, []bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.calls, append([]bool(nil), r.composed...)
}

func composedRouteExists(edges []graph.Edge, key string) bool {
	for _, e := range edges {
		if e.Kind == graph.EdgeHTTP && e.SourceNode == key {
			return true
		}
	}
	return false
}

func TestFlowNotifyRunsAfterExpressMountCommit(t *testing.T) {
	f := newMountFixture(t, flowNotify785Files, zerolog.Nop())
	ctx := context.Background()
	const composedKey = "GET /api/v1/items/data"
	rec := &flowNotifyRecorder{}
	f.w.WithFlowNotify(func(ws string) {
		rec.add(composedRouteExists(workspaceEdges(t, f.q, ws), composedKey))
	})

	f.w.processAll(ctx)
	calls, composed := rec.snapshot()
	if calls != 1 {
		t.Fatalf("fresh-index tick notified %d times, want exactly 1", calls)
	}
	if !composed[0] {
		t.Error("the notification ran before the mount pass committed: composed route edge missing")
	}

	if err := f.w.ResetWorkspace(ctx, f.ws, wipeWorkspace(f.q, f.ws)); err != nil {
		t.Fatal(err)
	}
	f.w.processAll(ctx)
	calls, composed = rec.snapshot()
	if calls != 2 {
		t.Fatalf("reindex tick notified %d times in total, want exactly 2", calls)
	}
	if !composed[1] {
		t.Error("the reindex notification ran before the mount pass committed: composed route edge missing")
	}
}

func TestFlowNotifyOncePerTick(t *testing.T) {
	f := newMountFixture(t, map[string]string{
		"src/a.js": "export function a() { return 1; }\n",
		"src/b.js": "export function b() { return 2; }\n",
		"src/c.js": "export function c() { return 3; }\n",
	}, zerolog.Nop())
	ctx := context.Background()
	rec := &flowNotifyRecorder{}
	f.w.WithFlowNotify(func(string) { rec.add(false) })

	f.w.processAll(ctx)
	before, _ := rec.snapshot()

	writeFixture(t, f.root, map[string]string{
		"src/a.js": "export function a() { return 10; }\n",
		"src/b.js": "export function b() { return 20; }\n",
		"src/c.js": "export function c() { return 30; }\n",
	})
	f.w.handleFSEventForTest(ctx, f.root+"/src/a.js", fsnotify.Write)
	calls, _ := rec.snapshot()
	if got := calls - before; got != 1 {
		t.Fatalf("one tick with 3 changed files notified %d times, want exactly 1", got)
	}

	f.w.handleFSEventForTest(ctx, f.root+"/src/a.js", fsnotify.Write)
	calls, _ = rec.snapshot()
	if got := calls - before - 1; got != 0 {
		t.Fatalf("an unchanged tick notified %d times, want 0", got)
	}
}

func TestFlowNotifyAfterFailedMountCommit(t *testing.T) {
	f := newMountFixture(t, flowNotify785Files, zerolog.Nop())
	ctx := context.Background()
	const composedKey = "GET /api/v1/items/data"
	rec := &flowNotifyRecorder{}
	f.w.WithFlowNotify(func(ws string) {
		rec.add(composedRouteExists(workspaceEdges(t, f.q, ws), composedKey))
	})

	if _, err := f.db.ExecContext(ctx, `
		CREATE OR REPLACE FUNCTION raise_derived_insert() RETURNS trigger AS $$
		BEGIN
			IF NEW.metadata->>'derived' = 'express-mount' THEN
				RAISE EXCEPTION 'blocked derived insert';
			END IF;
			RETURN NEW;
		END $$ LANGUAGE plpgsql;
		CREATE TRIGGER block_derived BEFORE INSERT ON graph_edges
			FOR EACH ROW EXECUTE FUNCTION raise_derived_insert()`); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.db.ExecContext(context.Background(), `DROP TRIGGER IF EXISTS block_derived ON graph_edges; DROP FUNCTION IF EXISTS raise_derived_insert()`)
	})

	f.w.processAll(ctx)
	calls, _ := rec.snapshot()
	if calls != 1 {
		t.Fatalf("a tick whose mount transaction failed notified %d times, want exactly 1", calls)
	}
	if got := flowHandlers(t, workspaceEdges(t, f.q, f.ws), composedKey); len(got) != 0 {
		t.Fatalf("setup: the blocked insert should leave no composed route, got %v", got)
	}

	if _, err := f.db.ExecContext(ctx, `DROP TRIGGER block_derived ON graph_edges`); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, f.root, map[string]string{
		"api/routes/items.js": "import express from 'express';\nconst router = express.Router();\nfunction getItemsData(req, res) { res.json([]); }\nrouter.get('/items/data', getItemsData);\nrouter.get('/items/more', getItemsData);\nexport default router;\n",
	})
	f.w.handleFSEventForTest(ctx, f.root+"/api/routes/items.js", fsnotify.Write)
	calls, composed := rec.snapshot()
	if calls != 2 {
		t.Fatalf("the recovery tick notified %d times in total, want exactly 2", calls)
	}
	if !composed[1] {
		t.Error("the recovery notification ran before the composed route edge existed")
	}
}

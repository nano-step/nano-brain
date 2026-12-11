//go:build integration

package watcher

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nano-brain/nano-brain/internal/config"
	"github.com/nano-brain/nano-brain/internal/flow"
	"github.com/nano-brain/nano-brain/internal/graph"
	"github.com/nano-brain/nano-brain/internal/storage"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/symbol"
	"github.com/nano-brain/nano-brain/internal/testutil"
	"github.com/rs/zerolog"
)

func writeFixture(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func workspaceEdges(t *testing.T, q *sqlc.Queries, ws string) []graph.Edge {
	t.Helper()
	rows, err := q.ListAllEdgesByWorkspace(context.Background(), ws)
	if err != nil {
		t.Fatal(err)
	}
	edges := make([]graph.Edge, 0, len(rows))
	for _, r := range rows {
		edges = append(edges, sqlcGraphEdgeToGraphEdge(r))
	}
	return edges
}

func flowHandlers(t *testing.T, edges []graph.Edge, entry string) []string {
	t.Helper()
	var out []string
	for _, n := range flow.BuildFlow(edges, entry, 4, 10).Nodes {
		if n.Role == flow.RoleHandler {
			out = append(out, n.ID)
		}
	}
	return out
}

func impactNodes(t *testing.T, q *sqlc.Queries, ws, node string, maxDepth int) []string {
	t.Helper()
	seen := map[string]bool{node: true}
	var out []string
	frontier := symbol.ExpandImpactFrontier([]string{node})
	for depth := 1; depth <= maxDepth && len(frontier) > 0; depth++ {
		rows, err := q.GetImpactorsByTargets(context.Background(), sqlc.GetImpactorsByTargetsParams{WorkspaceHash: ws, Column2: frontier})
		if err != nil {
			t.Fatal(err)
		}
		var next []string
		for _, r := range rows {
			if !seen[r.SourceNode] {
				seen[r.SourceNode] = true
				out = append(out, r.SourceNode)
				next = append(next, r.SourceNode)
			}
		}
		frontier = symbol.ExpandImpactFrontier(next)
	}
	return out
}

func containsNode(nodes []string, sub string) bool {
	for _, n := range nodes {
		if strings.Contains(n, sub) {
			return true
		}
	}
	return false
}

// deleteMountState puts a workspace back into its pre-upgrade shape: derived
// rows and the extraction version are gone, and so are the registration
// aggregates of the files matching aggFilter (an SQL condition on sf.node_key).
func deleteMountState(t *testing.T, db *sql.DB, ws, aggFilter string) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), `DELETE FROM graph_edges ge USING graph_nodes sf
		WHERE ge.workspace_id = resolve_workspace_short_id($1) AND ge.source_file_id = sf.id
		  AND (ge.metadata->>'derived' = 'express-mount'
		    OR ge.metadata->>'kind' = 'express_extraction_version'
		    OR (ge.metadata->>'kind' = 'express_registrations' AND (`+aggFilter+`)))`, ws); err != nil {
		t.Fatal(err)
	}
}

func TestExpressMountPrefixResolution(t *testing.T) {
	ctx := context.Background()
	pool := testutil.SetupTestDB(t)
	db := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = db.Close() })
	q := sqlc.New(db)
	root := t.TempDir()
	writeFixture(t, root, map[string]string{
		"api/package.json":      `{"dependencies":{"express":"^4.18.0"}}`,
		"api/app.js":            "import express from 'express';\nimport itemsRouter from './routes/items';\nimport usersRouter from './routes/users';\nconst app = express();\napp.use('/api/v1/items', itemsRouter);\napp.use('/api/v1/users', usersRouter);\nimport ordersRouter from './routes/orders';\nimport billingRouter from './routes/billing';\napp.use('/api/v1/orders', ordersRouter);\napp.use('/api/v1/billing', billingRouter);\n",
		"api/routes/items.js":   "import express from 'express';\nconst router = express.Router();\nfunction getItemsData(req, res) { res.json([]); }\nfunction getItem(req, res) { res.json({}); }\nrouter.get('/data', getItemsData);\nrouter.get('/:id', getItem);\nexport default router;\n",
		"api/routes/users.js":   "import express from 'express';\nconst router = express.Router();\nfunction getUserData(req, res) { res.json([]); }\nrouter.get('/data', getUserData);\nexport default router;\n",
		"api/routes/orders.js":  "import express from 'express';\nimport ctrl from '../ctrl';\nconst router = express.Router();\nrouter.get('/summary', ctrl.summary);\nrouter.get('/', ctrl.list);\nexport default router;\n",
		"api/routes/billing.js": "import express from 'express';\nimport ctrl from '../ctrl';\nconst router = express.Router();\nrouter.get('/summary', ctrl.summary);\nexport default router;\n",
		"web/network/items.js":  "import axios from 'axios';\nexport function getItems() { return axios.get('/api/v1/items/data'); }\nexport function getItem(id) { return axios.get(`/api/v1/items/${id}?expand=1`); }\n",
	})
	ws, err := storage.WorkspaceHash(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.UpsertWorkspace(ctx, sqlc.UpsertWorkspaceParams{Hash: ws, Path: root, Name: "express-mounts-fixture"}); err != nil {
		t.Fatal(err)
	}
	expressEx, err := graph.NewExpressExtractor(zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	integEx, err := graph.NewJSIntegrationExtractor()
	if err != nil {
		t.Fatal(err)
	}
	w := New(db, q, zerolog.Nop(), config.Config{Storage: config.StorageConfig{MaxFileSize: 1 << 20}}).
		WithGraphRegistry(graph.NewRegistry(expressEx, integEx), q).
		WithFrameworkDetector(graph.NewFrameworkDetector(graph.DefaultRules))
	if err := w.WatchWithFilter("code", root, ws, "**/*", nil, []string{".js"}); err != nil {
		t.Fatal(err)
	}
	w.ReextractEdgesForWorkspace(ctx, ws)
	edges := workspaceEdges(t, q, ws)

	t.Run("distinct routes, own handler only", func(t *testing.T) {
		if got := flowHandlers(t, edges, "GET /api/v1/items/data"); len(got) != 1 || got[0] != "api/routes/items.js::getItemsData" {
			t.Errorf("items flow handlers = %v", got)
		}
		if got := flowHandlers(t, edges, "GET /api/v1/users/data"); len(got) != 1 || got[0] != "api/routes/users.js::getUserData" {
			t.Errorf("users flow handlers = %v", got)
		}
	})

	t.Run("impact from handler reaches the frontend caller", func(t *testing.T) {
		got := impactNodes(t, q, ws, "api/routes/items.js::getItemsData", 3)
		if !containsNode(got, "web/network/items.js") {
			t.Errorf("static caller not in impact: %v", got)
		}
	})

	t.Run("impact from the handler file reaches the frontend caller", func(t *testing.T) {
		got := impactNodes(t, q, ws, "api/routes/items.js", 3)
		if !containsNode(got, "web/network/items.js::getItems") || !containsNode(got, "web/network/items.js::getItem") {
			t.Errorf("file-level impact misses callers: %v", got)
		}
	})

	t.Run("param route matches template caller", func(t *testing.T) {
		got := impactNodes(t, q, ws, "api/routes/items.js::getItem", 3)
		if !containsNode(got, "web/network/items.js") || !containsNode(got, "${id}") {
			t.Errorf("template caller not in impact: %v", got)
		}
	})

	t.Run("flow from caller continues into handler", func(t *testing.T) {
		var entry string
		for _, e := range edges {
			if e.Kind == graph.EdgeIntegration && e.TargetNode == "GET /api/v1/items/data" {
				entry = e.SourceNode
			}
		}
		if entry == "" {
			t.Fatal("no integration edge for the static caller")
		}
		got := flowHandlers(t, edges, entry)
		if len(got) != 1 || got[0] != "api/routes/items.js::getItemsData" {
			t.Errorf("caller flow handlers = %v", got)
		}
	})

	t.Run("same local key and handler name in two routers keeps both", func(t *testing.T) {
		for _, key := range []string{"GET /api/v1/orders/summary", "GET /api/v1/billing/summary", "GET /api/v1/orders"} {
			if got := flowHandlers(t, edges, key); len(got) != 1 {
				t.Errorf("%s handlers = %v", key, got)
			}
		}
	})

	t.Run("router-local key still resolves and rerun is idempotent", func(t *testing.T) {
		if got := flowHandlers(t, edges, "GET /data"); len(got) != 2 {
			t.Errorf("legacy local key handlers = %v, want both (unchanged behavior)", got)
		}
		w.ReextractEdgesForWorkspace(ctx, ws)
		if again := workspaceEdges(t, q, ws); len(again) != len(edges) {
			t.Errorf("edge count changed on rerun: %d vs %d", len(edges), len(again))
		}
	})

	t.Run("workspace indexed before registrations existed is backfilled once", func(t *testing.T) {
		deleteMountState(t, db, ws, "TRUE")
		w.resolveExpressMounts(ctx, ws)
		if got := flowHandlers(t, workspaceEdges(t, q, ws), "GET /api/v1/items/data"); len(got) != 1 {
			t.Errorf("backfill did not restore mounted routes: %v", got)
		}
	})

	t.Run("endpoint listing hides aliased router-local keys", func(t *testing.T) {
		rows, err := q.ListHTTPEndpointsByWorkspace(ctx, ws)
		if err != nil {
			t.Fatal(err)
		}
		var keys []string
		for _, r := range rows {
			keys = append(keys, r.SourceNode)
		}
		if containsNode(keys, "GET /data") && !containsNode(keys, "GET /api/v1/items/data") {
			t.Fatalf("setup: mounted keys missing from %v", keys)
		}
		for _, k := range keys {
			if k == "GET /data" || k == "GET /:id" || k == "GET /summary" || k == "GET /" {
				t.Errorf("aliased router-local key %q is still listed: %v", k, keys)
			}
		}
		for _, want := range []string{"GET /api/v1/items/data", "GET /api/v1/users/data", "GET /api/v1/orders/summary"} {
			if !containsNode(keys, want) {
				t.Errorf("full mounted key %q missing: %v", want, keys)
			}
		}
	})

	t.Run("changed prefix in app file is picked up live", func(t *testing.T) {
		writeFixture(t, root, map[string]string{
			"api/app.js": "import express from 'express';\nimport itemsRouter from './routes/items';\nimport usersRouter from './routes/users';\nconst app = express();\napp.use('/api/v2/items', itemsRouter);\napp.use('/api/v1/users', usersRouter);\n",
		})
		w.handleFSEventForTest(ctx, filepath.Join(root, "api/app.js"), fsnotify.Write)
		live := workspaceEdges(t, q, ws)
		if got := flowHandlers(t, live, "GET /api/v2/items/data"); len(got) != 1 {
			t.Errorf("v2 key missing: %v", got)
		}
		for _, e := range live {
			if e.Kind == graph.EdgeHTTP && e.SourceNode == "GET /api/v1/items/data" {
				t.Errorf("stale derived key survived: %+v", e)
			}
		}
	})
}

type mountFixture struct {
	w    *Watcher
	q    *sqlc.Queries
	db   *sql.DB
	ws   string
	root string
}

func newMountFixture(t *testing.T, files map[string]string, logger zerolog.Logger) mountFixture {
	t.Helper()
	pool := testutil.SetupTestDB(t)
	db := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = db.Close() })
	q := sqlc.New(db)
	root := t.TempDir()
	writeFixture(t, root, files)
	ws, err := storage.WorkspaceHash(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.UpsertWorkspace(context.Background(), sqlc.UpsertWorkspaceParams{Hash: ws, Path: root, Name: "express-mounts-fixture"}); err != nil {
		t.Fatal(err)
	}
	expressEx, err := graph.NewExpressExtractor(zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	integEx, err := graph.NewJSIntegrationExtractor()
	if err != nil {
		t.Fatal(err)
	}
	w := New(db, q, logger, config.Config{Storage: config.StorageConfig{MaxFileSize: 1 << 20}}).
		WithGraphRegistry(graph.NewRegistry(expressEx, integEx), q).
		WithFrameworkDetector(graph.NewFrameworkDetector(graph.DefaultRules))
	if err := w.WatchWithFilter("code", root, ws, "**/*", nil, []string{".js"}); err != nil {
		t.Fatal(err)
	}
	return mountFixture{w, q, db, ws, root}
}

const mountLogMsg = "express mount resolution complete"

func TestExpressMountPassRunsOncePerTick(t *testing.T) {
	var buf bytes.Buffer
	f := newMountFixture(t, map[string]string{
		"api/package.json":    `{"dependencies":{"express":"^4.18.0"}}`,
		"api/app.js":          "import express from 'express';\nimport itemsRouter from './routes/items';\nconst app = express();\napp.use('/api/v1/items', itemsRouter);\n",
		"api/routes/items.js": "import express from 'express';\nconst router = express.Router();\nrouter.get('/data', getData);\nexport default router;\n",
	}, zerolog.New(&buf))
	ctx := context.Background()
	f.w.ReextractEdgesForWorkspace(ctx, f.ws)
	buf.Reset()

	writeFixture(t, f.root, map[string]string{"api/routes/items.js": "import express from 'express';\nconst router = express.Router();\nrouter.get('/data', getData);\nrouter.get('/more', getMore);\nexport default router;\n"})
	f.w.handleFSEventForTest(ctx, filepath.Join(f.root, "api/routes/items.js"), fsnotify.Write)

	if n := strings.Count(buf.String(), mountLogMsg); n != 1 {
		t.Fatalf("mount pass ran %d times in one tick (scan + contextual re-extract), want 1:\n%s", n, buf.String())
	}
	if got := flowHandlers(t, workspaceEdges(t, f.q, f.ws), "GET /api/v1/items/more"); len(got) != 1 {
		t.Errorf("tick did not compose the new route: %v", got)
	}
}

// mountOnlyFixture has a prefixless mount-only router (index.js: just
// router.use(child)), which leaves no legacy http edge behind.
var mountOnlyFiles = map[string]string{
	"api/package.json":    `{"dependencies":{"express":"^4.18.0"}}`,
	"api/app.js":          "import express from 'express';\nimport index from './routes';\nconst app = express();\napp.use('/api', index);\n",
	"api/routes/index.js": "import express from 'express';\nconst child = require('./items');\nconst router = express.Router();\nrouter.use(child);\nexport default router;\n",
	"api/routes/items.js": "import express from 'express';\nconst router = express.Router();\nfunction getX(req, res) {}\nrouter.get('/x', getX);\nexport default router;\n",
}

func TestExpressMountBackfillsMountOnlyFile(t *testing.T) {
	f := newMountFixture(t, mountOnlyFiles, zerolog.Nop())
	ctx := context.Background()
	f.w.ReextractEdgesForWorkspace(ctx, f.ws)
	if got := flowHandlers(t, workspaceEdges(t, f.q, f.ws), "GET /api/x"); len(got) != 1 {
		t.Fatalf("setup: %v", got)
	}

	// Mixed pre-upgrade state: the parent and the child already have aggregates,
	// the unchanged mount-only file does not and owns no legacy http edge.
	deleteMountState(t, f.db, f.ws, "sf.node_key = 'api/routes/index.js'")
	f.w.resolveExpressMounts(ctx, f.ws)
	if got := flowHandlers(t, workspaceEdges(t, f.q, f.ws), "GET /api/x"); len(got) != 1 {
		t.Errorf("mount-only router file was never backfilled, child stays at the wrong URL: %v", got)
	}
}

func TestExpressMountBackfillRetriesAfterIncompleteAttempt(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("file permissions do not stop root")
	}
	old := expressBackfillRetry
	expressBackfillRetry = 0
	t.Cleanup(func() { expressBackfillRetry = old })

	f := newMountFixture(t, mountOnlyFiles, zerolog.Nop())
	ctx := context.Background()
	f.w.ReextractEdgesForWorkspace(ctx, f.ws)
	deleteMountState(t, f.db, f.ws, "sf.node_key = 'api/routes/index.js'")

	blocked := filepath.Join(f.root, "api/routes/index.js")
	if err := os.Chmod(blocked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(blocked, 0o644) })
	f.w.resolveExpressMounts(ctx, f.ws)
	if f.w.expressVersionCurrent(ctx, f.ws) {
		t.Fatal("an attempt that could not read a file must not record the extraction version")
	}
	if got := flowHandlers(t, workspaceEdges(t, f.q, f.ws), "GET /api/x"); len(got) != 0 {
		t.Fatalf("setup: the unreadable mount-only file should still be missing, got %v", got)
	}

	if err := os.Chmod(blocked, 0o644); err != nil {
		t.Fatal(err)
	}
	f.w.resolveExpressMounts(ctx, f.ws)
	if got := flowHandlers(t, workspaceEdges(t, f.q, f.ws), "GET /api/x"); len(got) != 1 {
		t.Errorf("the failed attempt was never retried: %v", got)
	}
	if !f.w.expressVersionCurrent(ctx, f.ws) {
		t.Error("a complete re-extraction must record the extraction version")
	}
}

func TestExpressMountDerivedEdgesKeepRealEdges(t *testing.T) {
	f := newMountFixture(t, map[string]string{
		"api/package.json":    `{"dependencies":{"express":"^4.18.0"}}`,
		"api/app.js":          "import express from 'express';\nimport itemsRouter from './routes/items';\nconst app = express();\napp.get('/api/v1/items/data', ctrl.list);\napp.use('/api/v1/items', itemsRouter);\n",
		"api/routes/items.js": "import express from 'express';\nconst router = express.Router();\nrouter.get('/data', ctrl.list);\nexport default router;\n",
	}, zerolog.Nop())
	ctx := context.Background()
	realEdge := func() *graph.Edge {
		for _, e := range workspaceEdges(t, f.q, f.ws) {
			e := e
			if e.Kind == graph.EdgeHTTP && e.SourceNode == "GET /api/v1/items/data" && e.TargetNode == "ctrl.list" {
				return &e
			}
		}
		return nil
	}
	check := func(when string) {
		t.Helper()
		e := realEdge()
		if e == nil {
			t.Fatalf("%s: the real app.js route edge is gone", when)
		}
		if e.Metadata["derived"] != nil || e.SourceFile != "api/app.js" {
			t.Errorf("%s: real edge was taken over by the derived pass: source_file=%s metadata=%v", when, e.SourceFile, e.Metadata)
		}
	}
	f.w.ReextractEdgesForWorkspace(ctx, f.ws)
	check("first pass")
	f.w.resolveExpressMounts(ctx, f.ws)
	f.w.resolveExpressMounts(ctx, f.ws)
	check("repeated passes")

	if err := f.q.DeleteGraphEdgesByFile(ctx, sqlc.DeleteGraphEdgesByFileParams{WorkspaceHash: f.ws, SourceFile: "api/routes/items.js"}); err != nil {
		t.Fatal(err)
	}
	f.w.resolveExpressMounts(ctx, f.ws)
	check("after the router file's edges were deleted")
	if n := derivedEdgeCount(t, f.q, f.ws); n != 0 {
		t.Errorf("%d derived rows survived deletion of the router file's edges", n)
	}
}

func derivedEdgeCount(t *testing.T, q *sqlc.Queries, ws string) int {
	t.Helper()
	n := 0
	for _, e := range workspaceEdges(t, q, ws) {
		if e.Metadata["derived"] == graph.ExpressMountMarker {
			n++
		}
	}
	return n
}

func TestExpressMountDerivedImportsEdgeKeepsRealImportsEdge(t *testing.T) {
	f := newMountFixture(t, map[string]string{
		"api/package.json":    `{"dependencies":{"express":"^4.18.0"}}`,
		"api/app.js":          "import express from 'express';\nimport itemsRouter from './routes/items';\nconst app = express();\napp.use('/api/v1/items', itemsRouter);\n",
		"api/routes/items.js": "import express from 'express';\nconst router = express.Router();\nfunction getData(req, res) {}\nrouter.get('/data', getData);\nexport default router;\n",
		"web/a.js":            "import axios from 'axios';\nexport function f() { return axios.get('/api/v1/items/data'); }\n",
	}, zerolog.Nop())
	ctx := context.Background()

	const key, handlerFile = "GET /api/v1/items/data", "api/routes/items.js"
	f.w.ReextractEdgesForWorkspace(ctx, f.ws)
	deleteMountState(t, f.db, f.ws, "FALSE")
	f.w.recordExpressExtraction(ctx, f.ws)
	real, _ := json.Marshal(map[string]any{"origin": "real"})
	if err := f.q.UpsertGraphEdge(ctx, sqlc.UpsertGraphEdgeParams{
		WorkspaceHash: f.ws, SourceNode: key, TargetNode: handlerFile, EdgeType: string(graph.EdgeImports),
		SourceFile: "api/app.js", Metadata: real,
	}); err != nil {
		t.Fatal(err)
	}
	importsEdge := func() *graph.Edge {
		for _, e := range workspaceEdges(t, f.q, f.ws) {
			e := e
			if e.Kind == graph.EdgeImports && e.SourceNode == key && e.TargetNode == handlerFile {
				return &e
			}
		}
		return nil
	}
	check := func(when string) {
		t.Helper()
		e := importsEdge()
		if e == nil {
			t.Fatalf("%s: the real imports edge is gone", when)
		}
		if e.Metadata["origin"] != "real" || e.Metadata["derived"] != nil || e.SourceFile != "api/app.js" {
			t.Errorf("%s: real imports edge was taken over: source_file=%s metadata=%v", when, e.SourceFile, e.Metadata)
		}
	}

	f.w.resolveExpressMounts(ctx, f.ws)
	if derivedEdgeCount(t, f.q, f.ws) == 0 {
		t.Fatal("setup: expected derived routes and joins for the mounted router")
	}
	check("first pass")
	f.w.resolveExpressMounts(ctx, f.ws)
	f.w.resolveExpressMounts(ctx, f.ws)
	check("repeated passes")

	if err := f.q.DeleteGraphEdgesByFile(ctx, sqlc.DeleteGraphEdgesByFileParams{WorkspaceHash: f.ws, SourceFile: handlerFile}); err != nil {
		t.Fatal(err)
	}
	f.w.resolveExpressMounts(ctx, f.ws)
	check("after the router file's edges were deleted")
	if n := derivedEdgeCount(t, f.q, f.ws); n != 0 {
		t.Errorf("%d derived rows survived deletion of the router file's edges", n)
	}
}

const failMiddlewareInserts = `
CREATE OR REPLACE FUNCTION zz_fail_middleware() RETURNS trigger AS $$
BEGIN RAISE EXCEPTION 'injected persistence failure'; END;
$$ LANGUAGE plpgsql;
CREATE TRIGGER zz_fail_middleware BEFORE INSERT ON graph_edges
FOR EACH ROW WHEN (NEW.edge_type = 'middleware') EXECUTE FUNCTION zz_fail_middleware();`

func injectPersistenceFailure(t *testing.T, db *sql.DB) (restore func()) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), failMiddlewareInserts); err != nil {
		t.Fatal(err)
	}
	return func() {
		if _, err := db.ExecContext(context.Background(), `DROP TRIGGER zz_fail_middleware ON graph_edges`); err != nil {
			t.Fatal(err)
		}
	}
}

func TestExpressMountDoesNotRecordVersionAfterPersistenceFailure(t *testing.T) {
	old := expressBackfillRetry
	expressBackfillRetry = 0
	t.Cleanup(func() { expressBackfillRetry = old })

	var buf bytes.Buffer
	f := newMountFixture(t, mountOnlyFiles, zerolog.New(&buf))
	ctx := context.Background()
	f.w.ReextractEdgesForWorkspace(ctx, f.ws)
	deleteMountState(t, f.db, f.ws, "sf.node_key = 'api/routes/index.js'")

	restore := injectPersistenceFailure(t, f.db)
	f.w.resolveExpressMounts(ctx, f.ws)
	if f.w.expressVersionCurrent(ctx, f.ws) {
		t.Fatal("a file whose edges could not be persisted must not let the upgrade record the extraction version")
	}
	if !strings.Contains(buf.String(), "graph re-extraction: some files could not be re-extracted") {
		t.Errorf("failing files were not summarised at warn level:\n%s", buf.String())
	}

	restore()
	f.w.resolveExpressMounts(ctx, f.ws)
	if !f.w.expressVersionCurrent(ctx, f.ws) {
		t.Error("the next pass must retry and record the version")
	}
	if got := flowHandlers(t, workspaceEdges(t, f.q, f.ws), "GET /api/x"); len(got) != 1 {
		t.Errorf("retry did not restore the mounted route: %v", got)
	}
}

func TestExpressMountBackfillBacksOffBetweenFailures(t *testing.T) {
	oldBase, oldMax := expressBackfillRetry, expressBackfillMax
	expressBackfillRetry, expressBackfillMax = time.Hour, 100*time.Hour
	t.Cleanup(func() { expressBackfillRetry, expressBackfillMax = oldBase, oldMax })

	var buf bytes.Buffer
	f := newMountFixture(t, mountOnlyFiles, zerolog.New(&buf))
	ctx := context.Background()
	f.w.ReextractEdgesForWorkspace(ctx, f.ws)
	deleteMountState(t, f.db, f.ws, "sf.node_key = 'api/routes/index.js'")
	injectPersistenceFailure(t, f.db)

	attempts := func() int {
		return strings.Count(buf.String(), "re-extracting graph edges for the Express extraction upgrade")
	}
	failures := func() int {
		f.w.mu.Lock()
		defer f.w.mu.Unlock()
		return f.w.expressBackfill[f.ws].failures
	}

	f.w.resolveExpressMounts(ctx, f.ws)
	f.w.resolveExpressMounts(ctx, f.ws)
	if attempts() != 1 || failures() != 1 {
		t.Fatalf("second pass inside the backoff window must not retry: attempts=%d failures=%d", attempts(), failures())
	}

	for want := 2; want <= 3; want++ {
		f.w.mu.Lock()
		f.w.expressBackfill[f.ws].last = time.Now().Add(-expressBackfillDelay(want-1) - time.Minute)
		f.w.mu.Unlock()
		f.w.resolveExpressMounts(ctx, f.ws)
		if failures() != want || attempts() != want {
			t.Fatalf("after the window elapsed: attempts=%d failures=%d, want %d", attempts(), failures(), want)
		}
	}
	if expressBackfillDelay(3) != 4*time.Hour {
		t.Errorf("delay after 3 failures = %v, want 4h", expressBackfillDelay(3))
	}
}

func TestExpressMountReextractionFailureLoggingIsBounded(t *testing.T) {
	const files = 30
	fixture := map[string]string{
		"api/package.json":    mountOnlyFiles["api/package.json"],
		"api/app.js":          mountOnlyFiles["api/app.js"],
		"api/routes/items.js": mountOnlyFiles["api/routes/items.js"],
	}
	for i := 0; i < files; i++ {
		fixture[fmt.Sprintf("api/routes/r%02d.js", i)] = mountOnlyFiles["api/routes/index.js"]
	}
	var buf bytes.Buffer
	f := newMountFixture(t, fixture, zerolog.New(&buf))
	injectPersistenceFailure(t, f.db)
	buf.Reset()

	res := f.w.reextractEdges(context.Background(), f.ws)
	if res.Complete || res.FailedCount != files {
		t.Fatalf("Complete=%v FailedCount=%d, want incomplete with %d failures", res.Complete, res.FailedCount, files)
	}
	if len(res.Failed) != maxReextractFailureSample {
		t.Errorf("kept %d failed paths in memory, want the first %d", len(res.Failed), maxReextractFailureSample)
	}
	out := buf.String()
	for _, perFile := range []string{"graph edge upsert failed", "graph edge extraction failed", "graph tx begin failed"} {
		if n := strings.Count(out, perFile); n != 0 {
			t.Errorf("%d per-file %q lines during the full pass, want 0", n, perFile)
		}
	}
	if n := strings.Count(out, "some files could not be re-extracted"); n != 1 {
		t.Errorf("%d failure summaries, want exactly 1:\n%s", n, out)
	}
	if !strings.Contains(out, fmt.Sprintf("\"failed_files\":%d", files)) {
		t.Errorf("summary does not carry the total failure count:\n%s", out)
	}
}

func TestExpressMountFreshWorkspaceSkipsUpgradePass(t *testing.T) {
	var buf bytes.Buffer
	f := newMountFixture(t, mountOnlyFiles, zerolog.New(&buf))
	ctx := context.Background()
	const upgradeMsg = "re-extracting graph edges for the Express extraction upgrade"

	f.w.processAll(ctx)
	if !f.w.expressVersionCurrent(ctx, f.ws) {
		t.Error("a fresh scan that extracted every file must record the extraction version")
	}
	if strings.Contains(buf.String(), upgradeMsg) {
		t.Errorf("fresh workspace paid an extra full re-extraction:\n%s", buf.String())
	}
	if got := flowHandlers(t, workspaceEdges(t, f.q, f.ws), "GET /api/x"); len(got) != 1 {
		t.Errorf("fresh scan did not compose the mounted route: %v", got)
	}

	deleteMountState(t, f.db, f.ws, "sf.node_key = 'api/routes/index.js'")
	f.w.processAll(ctx)
	if !strings.Contains(buf.String(), upgradeMsg) {
		t.Error("a rescan that skipped unchanged files cannot prove completeness, so the upgrade must still run")
	}
}

func TestExpressMountOversizedFileKeepsUpgradePassForStaleRoutes(t *testing.T) {
	var buf bytes.Buffer
	f := newMountFixture(t, map[string]string{
		"api/package.json": mountOnlyFiles["api/package.json"],
		"api/app.js":       "import express from 'express';\nconst app = express();\napp.get('/old', getOld);\n",
	}, zerolog.New(&buf))
	ctx := context.Background()
	hasRoute := func(key string) bool {
		for _, e := range workspaceEdges(t, f.q, f.ws) {
			if e.Kind == graph.EdgeHTTP && e.SourceNode == key {
				return true
			}
		}
		return false
	}
	f.w.processAll(ctx)
	if !hasRoute("GET /old") {
		t.Fatal("setup: the first scan must index GET /old")
	}

	deleteMountState(t, f.db, f.ws, "TRUE")
	writeFixture(t, f.root, map[string]string{
		"api/app.js":    "import express from 'express';\nconst app = express();\napp.get('/new', getNew);\n// " + strings.Repeat("x", 1<<20) + "\n",
		"api/routes.js": "import express from 'express';\nconst router = express.Router();\nrouter.get('/added', getAdded);\nexport default router;\n",
	})
	buf.Reset()
	f.w.processAll(ctx)
	if !strings.Contains(buf.String(), "re-extracting graph edges for the Express extraction upgrade") {
		t.Error("a scan that skipped an oversized file cannot prove completeness, so the upgrade pass must run")
	}
	if hasRoute("GET /old") {
		t.Error("the stale route of the file that grew past the size limit survived")
	}
}

func TestExpressMountUpgradeSkipsSymlinkToOversizedFile(t *testing.T) {
	f := newMountFixture(t, map[string]string{
		"api/package.json": mountOnlyFiles["api/package.json"],
		"api/big.js":       "import express from 'express';\nconst app = express();\napp.get('/big', getBig);\n// " + strings.Repeat("x", 1<<20) + "\n",
	}, zerolog.Nop())
	if err := os.Symlink(filepath.Join(f.root, "api/big.js"), filepath.Join(f.root, "api/link.js")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if res := f.w.reextractEdges(context.Background(), f.ws); res.Count != 0 {
		t.Errorf("re-extracted %d files, want 0: an oversized file was read through a small symlink", res.Count)
	}
}

type panicExtractor struct{}

func (panicExtractor) Supports(ext string) bool { return ext == ".js" }
func (panicExtractor) ExtractEdges(string, []byte) ([]graph.Edge, error) {
	panic("extractor panic")
}

func TestExpressMountBackfillReleasesGuardAfterPanic(t *testing.T) {
	old := expressBackfillRetry
	expressBackfillRetry = 0
	t.Cleanup(func() { expressBackfillRetry = old })

	f := newMountFixture(t, mountOnlyFiles, zerolog.Nop())
	f.w.WithGraphRegistry(graph.NewRegistry(panicExtractor{}), f.q)
	func() {
		defer func() { _ = recover() }()
		f.w.upgradeExpressExtraction(context.Background(), f.ws)
	}()
	st, ok := f.w.beginExpressBackfill(f.ws)
	if !ok {
		t.Fatal("a recovered panic left the in-flight flag set, so the backfill can never run again")
	}
	if st.failures != 1 {
		t.Errorf("the panicked run must count as a failed attempt, failures=%d", st.failures)
	}
}

func TestExpressMountNonUTF8RouteFileKeepsDocumentAndGraphRows(t *testing.T) {
	var buf bytes.Buffer
	f := newMountFixture(t, map[string]string{
		"api/package.json": mountOnlyFiles["api/package.json"],
		"api/app.js":       "import express from 'express';\nconst app = express();\napp.get('/old', getOld);\n",
	}, zerolog.New(&buf))
	ctx := context.Background()
	f.w.processAll(ctx)

	deleteMountState(t, f.db, f.ws, "TRUE")
	writeFixture(t, f.root, map[string]string{
		"api/app.js":    "import express from 'express';\nconst app = express();\napp.get('/binary', getBinary);\n\xff\n",
		"api/routes.js": "import express from 'express';\nconst router = express.Router();\nrouter.get('/added', getAdded);\nexport default router;\n",
	})
	buf.Reset()
	f.w.processAll(ctx)
	if !strings.Contains(buf.String(), "re-extracting graph edges for the Express extraction upgrade") {
		t.Error("a scan that skipped a route file as binary cannot prove completeness, so the upgrade pass must run")
	}
	if f.w.expressVersionCurrent(ctx, f.ws) {
		t.Error("the version must stay unrecorded while a non-UTF8 file may hold stale rows")
	}
	hasRoute := func(key string) bool {
		for _, e := range workspaceEdges(t, f.q, f.ws) {
			if e.Kind == graph.EdgeHTTP && e.SourceNode == key {
				return true
			}
		}
		return false
	}
	if !hasRoute("GET /old") || hasRoute("GET /binary") {
		t.Errorf("graph must keep the file's last good rows and never take the non-UTF8 content (old=%v binary=%v)", hasRoute("GET /old"), hasRoute("GET /binary"))
	}
	var storedHash string
	if err := f.db.QueryRowContext(ctx, `SELECT content_hash FROM documents WHERE workspace_hash = $1 AND source_path LIKE '%/api/app.js'`, f.ws).Scan(&storedHash); err != nil {
		t.Fatal(err)
	}
	oldSum := sha256.Sum256([]byte("import express from 'express';\nconst app = express();\napp.get('/old', getOld);\n"))
	if storedHash != hex.EncodeToString(oldSum[:]) {
		t.Error("the file's last good document must stay as it was, the graph and the documents must agree")
	}
}

const failGraphEdgeDeletes = `
CREATE OR REPLACE FUNCTION zz_fail_edge_delete() RETURNS trigger AS $$
BEGIN RAISE EXCEPTION 'injected graph delete failure'; END;
$$ LANGUAGE plpgsql;
CREATE TRIGGER zz_fail_edge_delete BEFORE DELETE ON graph_edges
FOR EACH ROW EXECUTE FUNCTION zz_fail_edge_delete();`

func TestExpressMountScanDoesNotRecordVersionAfterGraphCleanupFailure(t *testing.T) {
	route := func(path string) string {
		return "import express from 'express';\nconst app = express();\napp.get('" + path + "', h);\n"
	}
	cases := []struct {
		name   string
		files  map[string]string
		change func(t *testing.T, root string)
	}{
		{
			name:  "file that became ignored",
			files: map[string]string{"api/gone.js": route("/gone")},
			change: func(t *testing.T, root string) {
				writeFixture(t, root, map[string]string{".gitignore": "api/gone.js\n"})
			},
		},
		{
			name:  "file deleted while stopped",
			files: map[string]string{"api/gone.js": route("/gone")},
			change: func(t *testing.T, root string) {
				if err := os.Remove(filepath.Join(root, "api/gone.js")); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name:  "directory that became ignored",
			files: map[string]string{"api/sub/gone.js": route("/gone")},
			change: func(t *testing.T, root string) {
				writeFixture(t, root, map[string]string{".gitignore": "api/sub/\n"})
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"api/package.json": mountOnlyFiles["api/package.json"]}
			for k, v := range tc.files {
				files[k] = v
			}
			f := newMountFixture(t, files, zerolog.Nop())
			ctx := context.Background()
			f.w.processAll(ctx)

			deleteMountState(t, f.db, f.ws, "TRUE")
			tc.change(t, f.root)
			writeFixture(t, f.root, map[string]string{"api/fresh.js": route("/fresh")})
			if _, err := f.db.ExecContext(ctx, failGraphEdgeDeletes); err != nil {
				t.Fatal(err)
			}
			f.w.processAll(ctx)
			if f.w.expressVersionCurrent(ctx, f.ws) {
				t.Error("stale graph rows could not be removed, so the scan must not record the extraction version")
			}
		})
	}
}

const failLinkEdgeDeletes = `
CREATE OR REPLACE FUNCTION zz_fail_link_delete() RETURNS trigger AS $$
BEGIN
  IF (SELECT node_key FROM graph_nodes WHERE id = OLD.source_file_id) = 'api/link.js' THEN
    RAISE EXCEPTION 'injected graph delete failure';
  END IF;
  RETURN OLD;
END; $$ LANGUAGE plpgsql;
CREATE TRIGGER zz_fail_link_delete BEFORE DELETE ON graph_edges
FOR EACH ROW EXECUTE FUNCTION zz_fail_link_delete();`

func TestExpressMountScanDoesNotRecordVersionAfterSymlinkCleanupFailure(t *testing.T) {
	const routeFile = "import express from 'express';\nconst app = express();\napp.get('/linked', h);\n"
	f := newMountFixture(t, map[string]string{
		"api/package.json": mountOnlyFiles["api/package.json"],
		"api/z.js":         routeFile,
	}, zerolog.Nop())
	link := filepath.Join(f.root, "api/link.js")
	if err := os.Symlink(filepath.Join(f.root, "api/z.js"), link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	ctx := context.Background()
	f.w.processAll(ctx)

	deleteMountState(t, f.db, f.ws, "TRUE")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.root, "api/b.js"), link); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, f.root, map[string]string{
		".gitignore": "api/b.js\n",
		"api/b.js":   "export const b = 1;\n",
		"api/z.js":   "export const z = 1;\n",
		"api/new.js": routeFile,
	})
	if _, err := f.db.ExecContext(ctx, failLinkEdgeDeletes); err != nil {
		t.Fatal(err)
	}
	f.w.processAll(ctx)
	if f.w.expressVersionCurrent(ctx, f.ws) {
		t.Error("the symlink's stale graph rows could not be removed, so the scan must not record the extraction version")
	}
}

type blockingExtractor struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
}

func (*blockingExtractor) Supports(ext string) bool { return ext == ".js" }
func (b *blockingExtractor) ExtractEdges(string, []byte) ([]graph.Edge, error) {
	b.once.Do(func() { close(b.entered) })
	<-b.release
	return nil, nil
}

func TestExpressMountResetDuringBackfillNeverRecordsVersion(t *testing.T) {
	f := newMountFixture(t, mountOnlyFiles, zerolog.Nop())
	ex := &blockingExtractor{entered: make(chan struct{}), release: make(chan struct{})}
	f.w.WithGraphRegistry(graph.NewRegistry(ex), f.q)
	ctx := context.Background()

	runDone := make(chan struct{})
	go func() {
		f.w.upgradeExpressExtraction(ctx, f.ws)
		close(runDone)
	}()
	<-ex.entered

	resetDone := make(chan struct{})
	go func() {
		f.w.ResetWorkspaceState(ctx, f.ws)
		close(resetDone)
	}()
	for {
		f.w.mu.Lock()
		canceled := f.w.expressBackfill[f.ws].canceled
		f.w.mu.Unlock()
		if canceled {
			break
		}
		runtime.Gosched()
	}

	if _, ok := f.w.beginExpressBackfill(f.ws); ok {
		t.Fatal("a second backfill started while the reset run was still re-extracting")
	}
	close(ex.release)
	<-runDone
	<-resetDone
	if f.w.expressVersionCurrent(ctx, f.ws) {
		t.Error("a run that was reset must never record the extraction version")
	}
}

func TestExpressMountNeverIndexedBinaryFileDoesNotBlockUpgrade(t *testing.T) {
	files := map[string]string{"api/blob.js": "\x00\x01\xff not text"}
	for k, v := range mountOnlyFiles {
		files[k] = v
	}
	f := newMountFixture(t, files, zerolog.Nop())
	f.w.processAll(context.Background())
	if !f.w.expressVersionCurrent(context.Background(), f.ws) {
		t.Error("a binary file that never had graph rows cannot be stale, so it must not keep the backfill incomplete")
	}
}

func TestExpressMountResetRemovesMarkerWrittenByRacingRun(t *testing.T) {
	f := newMountFixture(t, mountOnlyFiles, zerolog.Nop())
	ctx := context.Background()

	paused, resume := make(chan struct{}), make(chan struct{})
	var once sync.Once
	beforeExpressVersionWrite = func() {
		once.Do(func() { close(paused) })
		<-resume
	}
	t.Cleanup(func() { beforeExpressVersionWrite = nil })

	runDone := make(chan struct{})
	go func() {
		f.w.upgradeExpressExtraction(ctx, f.ws)
		close(runDone)
	}()
	<-paused

	resetDone := make(chan struct{})
	go func() {
		f.w.ResetWorkspaceState(ctx, f.ws)
		close(resetDone)
	}()
	for {
		f.w.mu.Lock()
		canceled := f.w.expressBackfill[f.ws].canceled
		f.w.mu.Unlock()
		if canceled {
			break
		}
		runtime.Gosched()
	}

	close(resume)
	<-runDone
	<-resetDone
	if f.w.expressVersionCurrent(ctx, f.ws) {
		t.Error("a marker written by a run racing the reset survived it")
	}
}

func TestExpressMountMarkerWritesAreBoundedWhenDatabaseBlocks(t *testing.T) {
	f := newMountFixture(t, mountOnlyFiles, zerolog.Nop())
	ctx := context.Background()
	old := expressWriteTimeout
	expressWriteTimeout = 300 * time.Millisecond
	t.Cleanup(func() { expressWriteTimeout = old })

	lockTx, err := f.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lockTx.Rollback() }()
	if _, err := lockTx.ExecContext(ctx, "LOCK TABLE graph_edges IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}

	finished := make(chan struct{})
	go func() {
		f.w.recordExpressExtraction(ctx, f.ws)
		f.w.clearExpressExtraction(ctx, f.ws)
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(10 * time.Second):
		t.Fatal("marker writes did not return while the table was locked")
	}

	if err := lockTx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if f.w.expressVersionCurrent(ctx, f.ws) {
		t.Error("a timed out write must not record the version")
	}
	f.w.recordExpressExtraction(ctx, f.ws)
	if !f.w.expressVersionCurrent(ctx, f.ws) {
		t.Error("setup check: with the lock released the write must record the version")
	}
}

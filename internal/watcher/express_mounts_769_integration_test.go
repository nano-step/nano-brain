//go:build integration

package watcher

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
		if _, err := db.ExecContext(ctx, `DELETE FROM graph_edges
			WHERE workspace_id = resolve_workspace_short_id($1)
			  AND (metadata->>'derived' = 'express-mount' OR metadata->>'kind' = 'express_registrations')`, ws); err != nil {
			t.Fatal(err)
		}
		w.resolveExpressMounts(ctx, ws)
		if got := flowHandlers(t, workspaceEdges(t, q, ws), "GET /api/v1/items/data"); len(got) != 1 {
			t.Errorf("backfill did not restore mounted routes: %v", got)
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

func TestExpressMountBackfillsMixedWorkspace(t *testing.T) {
	f := newMountFixture(t, map[string]string{
		"api/package.json":    `{"dependencies":{"express":"^4.18.0"}}`,
		"api/app.js":          "import express from 'express';\nimport itemsRouter from './routes/items';\nconst app = express();\napp.use('/api/v1/items', itemsRouter);\n",
		"api/routes/items.js": "import express from 'express';\nconst router = express.Router();\nfunction getData(req, res) {}\nrouter.get('/data', getData);\nexport default router;\n",
	}, zerolog.Nop())
	ctx := context.Background()
	f.w.ReextractEdgesForWorkspace(ctx, f.ws)
	if got := flowHandlers(t, workspaceEdges(t, f.q, f.ws), "GET /api/v1/items/data"); len(got) != 1 {
		t.Fatalf("setup: %v", got)
	}

	// Mixed state: app.js is upgraded (has its aggregate), items.js still has only
	// its pre-upgrade http edge.
	if _, err := f.db.ExecContext(ctx, `DELETE FROM graph_edges ge USING graph_nodes sf
		WHERE ge.workspace_id = resolve_workspace_short_id($1) AND ge.source_file_id = sf.id
		  AND (ge.metadata->>'derived' = 'express-mount'
		    OR (ge.metadata->>'kind' = 'express_registrations' AND sf.node_key = 'api/routes/items.js'))`, f.ws); err != nil {
		t.Fatal(err)
	}
	f.w.mu.Lock()
	f.w.expressBackfilled = nil
	f.w.mu.Unlock()

	f.w.resolveExpressMounts(ctx, f.ws)
	if got := flowHandlers(t, workspaceEdges(t, f.q, f.ws), "GET /api/v1/items/data"); len(got) != 1 {
		t.Errorf("unchanged router file was never backfilled: %v", got)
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
}

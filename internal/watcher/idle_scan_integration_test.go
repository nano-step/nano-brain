//go:build integration

package watcher

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/nano-brain/nano-brain/internal/codesummarize"
	"github.com/nano-brain/nano-brain/internal/config"
	"github.com/nano-brain/nano-brain/internal/graph"
	"github.com/nano-brain/nano-brain/internal/storage"
	"github.com/nano-brain/nano-brain/internal/storage/sqlc"
	"github.com/nano-brain/nano-brain/internal/symbol"
	"github.com/nano-brain/nano-brain/internal/testutil"
	"github.com/rs/zerolog"
)

const ordersController = "class OrdersController\n  def index\n    Order.recent\n    Late.find\n  end\nend\n"

var railsFiles = map[string]string{
	"Gemfile":                              "source 'https://rubygems.org'\ngem 'rails'\n",
	"config/routes.rb":                     "Rails.application.routes.draw do\n  resources :orders, only: [:index]\nend\n",
	"app/controllers/orders_controller.rb": ordersController,
	"app/models/order.rb":                  "class Order\n  belongs_to :user\n  def self.recent\n    where(open: true)\n  end\nend\n",
	"app/models/user.rb":                   "class User\n  def name\n    to_s\n  end\nend\n",
	"vendor/gems/shop.rb":                  "class Shop\n  def run\n    Order.recent\n  end\nend\n",
	"generated/client.rb":                  "class Client\n  def run\n    Order.recent\n  end\nend\n",
	".gitignore":                           "/generated/\n",
}

// newRailsFixture watches a Rails app. extra files are added to railsFiles.
func newRailsFixture(t *testing.T, extra map[string]string) mountFixture {
	t.Helper()
	pool := testutil.SetupTestDB(t)
	db := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = db.Close() })
	q := sqlc.New(db)
	root := t.TempDir()
	writeFixture(t, root, railsFiles)
	writeFixture(t, root, extra)
	ws, err := storage.WorkspaceHash(root)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.UpsertWorkspace(context.Background(), sqlc.UpsertWorkspaceParams{Hash: ws, Path: root, Name: "rails-app"}); err != nil {
		t.Fatal(err)
	}
	ruby, err := graph.NewRubyGraphExtractor()
	if err != nil {
		t.Fatal(err)
	}
	rails, err := graph.NewRailsExtractor(zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	dsl, err := graph.NewRailsDSLEdgeExtractor()
	if err != nil {
		t.Fatal(err)
	}
	express, err := graph.NewExpressExtractor(zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	integration, err := graph.NewJSIntegrationExtractor()
	if err != nil {
		t.Fatal(err)
	}
	golang, err := graph.NewGoGraphExtractor()
	if err != nil {
		t.Fatal(err)
	}
	w := New(db, q, zerolog.Nop(), config.Config{Storage: config.StorageConfig{MaxFileSize: 1 << 20}}).
		WithGraphRegistry(graph.NewRegistry(ruby, rails, dsl, express, integration, golang), q).
		WithFrameworkDetector(graph.NewFrameworkDetector(graph.DefaultRules)).
		WithSymbolRegistry(symbol.NewRegistry())
	if err := w.WatchWithFilter("code", root, ws, "**/*", nil, nil); err != nil {
		t.Fatal(err)
	}
	mustExecSQL(t, db, `
		CREATE TABLE stmt_log (tbl text, op text);
		CREATE FUNCTION log_stmt() RETURNS trigger AS $$
		BEGIN INSERT INTO stmt_log VALUES (TG_TABLE_NAME, TG_OP); RETURN NULL; END $$ LANGUAGE plpgsql;
		CREATE TRIGGER log_edges AFTER INSERT OR UPDATE ON graph_edges FOR EACH ROW EXECUTE FUNCTION log_stmt();
		CREATE TRIGGER log_edge_deletes AFTER DELETE ON graph_edges FOR EACH STATEMENT EXECUTE FUNCTION log_stmt()`)
	return mountFixture{w, q, db, ws, root}
}

func mustExecSQL(t *testing.T, db *sql.DB, query string) {
	t.Helper()
	if _, err := db.ExecContext(context.Background(), query); err != nil {
		t.Fatal(err)
	}
}

// scanOps runs one tick and returns how many graph_edges rows it wrote and how
// many DELETE statements it sent.
func scanOps(t *testing.T, f mountFixture) (writes, deletes int) {
	t.Helper()
	mustExecSQL(t, f.db, "DELETE FROM stmt_log")
	f.w.processAll(context.Background())
	if err := f.db.QueryRow("SELECT count(*) FILTER (WHERE op <> 'DELETE'), count(*) FILTER (WHERE op = 'DELETE') FROM stmt_log").Scan(&writes, &deletes); err != nil {
		t.Fatal(err)
	}
	return writes, deletes
}

func hasEdge(t *testing.T, f mountFixture, kind graph.EdgeKind, sourcePart, target string) bool {
	t.Helper()
	for _, e := range workspaceEdges(t, f.q, f.ws) {
		if e.Kind == kind && strings.Contains(e.SourceNode, sourcePart) && e.TargetNode == target {
			return true
		}
	}
	return false
}

func touch(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(2 * time.Second)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
}

func TestIdleScanWritesNothing(t *testing.T) {
	f := newRailsFixture(t, nil)
	scanOps(t, f)
	if !hasEdge(t, f, graph.EdgeCalls, "orders_controller.rb", "app/models/order.rb::recent") ||
		!hasEdge(t, f, graph.EdgeReconcile, "OrdersController#index", "app/controllers/orders_controller.rb::OrdersController#index") {
		t.Fatalf("setup: the first scan resolved no cross-file edges: %+v", workspaceEdges(t, f.q, f.ws))
	}
	before := len(workspaceEdges(t, f.q, f.ws))

	writes, deletes := scanOps(t, f)
	if writes != 0 {
		t.Errorf("an unchanged scan wrote %d edges, want 0", writes)
	}
	// The remaining DELETE statements would be prefix purges of the ignored
	// directories (vendor, generated) or the Ruby pass.
	if deletes != 0 {
		t.Errorf("an unchanged scan sent %d graph_edges deletes, want 0", deletes)
	}
	if after := len(workspaceEdges(t, f.q, f.ws)); after != before {
		t.Errorf("an unchanged scan changed the edge count from %d to %d", before, after)
	}

	touch(t, filepath.Join(f.root, "README.md"), "no graph rows\n")
	if writes, _ := scanOps(t, f); writes != 0 {
		t.Errorf("a changed file without graph rows rewrote %d edges, want 0", writes)
	}
}

func TestRubyPassFollowsRubyChanges(t *testing.T) {
	// Three models outside app/models, so their association resolves to these
	// files only while the class index holds them.
	f := newRailsFixture(t, map[string]string{
		"app/models/order.rb": "class Order\n  belongs_to :user\n  belongs_to :removed\n  belongs_to :missing\n  belongs_to :hidden\n  def self.recent\n    where(open: true)\n  end\nend\n",
		"lib/removed.rb":      "class Removed\nend\n",
		"lib/missing.rb":      "class Missing\nend\n",
		"lib/sub/hidden.rb":   "class Hidden\nend\n",
	})
	scanOps(t, f)
	ctrl := filepath.Join(f.root, "app/controllers/orders_controller.rb")

	touch(t, ctrl, "class OrdersController\n  def index\n    User.active\n  end\nend\n")
	scanOps(t, f)
	if !hasEdge(t, f, graph.EdgeCalls, "orders_controller.rb", "app/models/user.rb::active") {
		t.Error("an edited .rb file did not get its cross-file calls")
	}
	if hasEdge(t, f, graph.EdgeCalls, "orders_controller.rb", "app/models/order.rb::recent") {
		t.Error("the call removed by the edit is still there")
	}

	for _, tc := range []struct {
		name, class, file string
		remove            func(path string)
	}{
		{"removed with an event", "Removed", "lib/removed.rb", func(path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			f.w.handleFSEventForTest(context.Background(), path, fsnotify.Remove)
		}},
		{"found missing by the sweep", "Missing", "lib/missing.rb", func(path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			scanOps(t, f)
		}},
		{"purged with its ignored directory", "Hidden", "lib/sub/hidden.rb", func(string) {
			writeFixture(t, f.root, map[string]string{"lib/.gitignore": "sub\n"})
			scanOps(t, f)
		}},
	} {
		if !hasEdge(t, f, graph.EdgeReconcile, tc.class, tc.file+"::"+tc.class) {
			t.Fatalf("setup: the %s association is not reconciled with %s", tc.class, tc.file)
		}
		tc.remove(filepath.Join(f.root, tc.file))
		if hasEdge(t, f, graph.EdgeReconcile, tc.class, tc.file+"::"+tc.class) {
			t.Errorf("%s: the association still points at the file", tc.name)
		}
	}
	if writes, _ := scanOps(t, f); writes != 0 {
		t.Errorf("the scan after the changes wrote %d edges, want 0", writes)
	}
}

// The class index holds classes of every language, so a type outside Ruby
// changes what a Ruby constant resolves to.
func TestRubyPassFollowsOtherLanguages(t *testing.T) {
	f := newRailsFixture(t, nil)
	scanOps(t, f)
	touch(t, filepath.Join(f.root, "svc/late.go"), "package svc\n\ntype Late struct{}\n")
	scanOps(t, f)
	if !hasEdge(t, f, graph.EdgeCalls, "orders_controller.rb", "svc/late.go::find") {
		t.Error("a type added in a Go file did not re-run the pass")
	}
	if writes, _ := scanOps(t, f); writes != 0 {
		t.Errorf("the scan after the change wrote %d edges, want 0", writes)
	}
}

func TestRubyPassFollowsOtherCollectionOfWorkspace(t *testing.T) {
	f := newRailsFixture(t, nil)
	scanOps(t, f)
	lib := t.TempDir()
	writeFixture(t, lib, map[string]string{"Gemfile": "gem 'rails'\n", "late.rb": "class Late\n  def self.find\n    1\n  end\nend\n"})
	if err := f.w.WatchWithFilter("lib", lib, f.ws, "**/*", nil, nil); err != nil {
		t.Fatal(err)
	}
	scanOps(t, f)
	scanOps(t, f)
	if !hasEdge(t, f, graph.EdgeCalls, "orders_controller.rb", "late.rb::find") {
		t.Error("a class added in another collection of the workspace did not re-run the pass")
	}
	if writes, _ := scanOps(t, f); writes != 0 {
		t.Errorf("a settled workspace with two collections wrote %d edges, want 0", writes)
	}
}

func TestFailedRubyPassRetries(t *testing.T) {
	f := newRailsFixture(t, nil)
	mustExecSQL(t, f.db, `
		CREATE FUNCTION block_reconcile() RETURNS trigger AS $$
		BEGIN RAISE EXCEPTION 'blocked'; END $$ LANGUAGE plpgsql;
		CREATE TRIGGER block_reconcile BEFORE INSERT ON graph_edges FOR EACH ROW
			WHEN (NEW.edge_type = 'reconcile') EXECUTE FUNCTION block_reconcile()`)
	scanOps(t, f)
	if hasEdge(t, f, graph.EdgeCalls, "orders_controller.rb", "app/models/order.rb::recent") {
		t.Fatal("setup: the blocked pass committed")
	}
	mustExecSQL(t, f.db, "DROP TRIGGER block_reconcile ON graph_edges")
	scanOps(t, f)
	if !hasEdge(t, f, graph.EdgeCalls, "orders_controller.rb", "app/models/order.rb::recent") {
		t.Error("the pass did not run again after a failed attempt")
	}
}

func TestRubyPassRepeatsWhileFilesAreUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file modes")
	}
	for _, tc := range []struct {
		name, blocked string
		mode          os.FileMode
		caller        string
	}{
		{"directory", "lib/deep", 0, "lib/deep/caller.rb"},
		{"directory without search permission", "lib/deep", 0o400, "lib/deep/caller.rb"},
		{"file", "lib/deep/caller.rb", 0, "lib/deep/caller.rb"},
		// The target has no .rb extension, so only the alias reports the error.
		{"symlink target", "lib/deep", 0o400, "lib/alias.rb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := tc.caller
			if tc.name == "symlink target" {
				file = "lib/deep/caller.txt"
			}
			f := newRailsFixture(t, map[string]string{file: "class Caller\n  def go\n    Late.find\n  end\nend\n"})
			if file != tc.caller {
				if err := os.Symlink("deep/caller.txt", filepath.Join(f.root, tc.caller)); err != nil {
					t.Fatal(err)
				}
			}
			scanOps(t, f)
			blocked := filepath.Join(f.root, tc.blocked)
			info, err := os.Stat(blocked)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(blocked, tc.mode); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(blocked, info.Mode()) })
			writeFixture(t, f.root, map[string]string{"lib/late.rb": "class Late\n  def self.find\n    1\n  end\nend\n"})
			var logs bytes.Buffer
			f.w.logger = zerolog.New(&logs)
			scanOps(t, f)
			f.w.logger = zerolog.Nop()
			if hasEdge(t, f, graph.EdgeCalls, tc.caller, "lib/late.rb::find") {
				t.Fatal("setup: the pass read the blocked file")
			}
			if n := strings.Count(logs.String(), "the next scan repeats the pass"); n != 1 {
				t.Errorf("the incomplete pass logged %d explanations, want 1", n)
			}
			if err := os.Chmod(blocked, info.Mode()); err != nil {
				t.Fatal(err)
			}
			scanOps(t, f)
			if !hasEdge(t, f, graph.EdgeCalls, tc.caller, "lib/late.rb::find") {
				t.Error("the pass did not run again once the file was readable")
			}
			if writes, _ := scanOps(t, f); writes != 0 {
				t.Errorf("the scan after a complete pass wrote %d edges, want 0", writes)
			}
		})
	}
}

func TestChangeDuringRubyPassIsNotLost(t *testing.T) {
	f := newRailsFixture(t, nil)
	ctx := context.Background()
	mustExecSQL(t, f.db, `
		CREATE FUNCTION wait_gate() RETURNS trigger AS $$
		BEGIN PERFORM 1 FROM pass_gate FOR UPDATE; RETURN NEW; END $$ LANGUAGE plpgsql;
		CREATE TABLE pass_gate (id int); INSERT INTO pass_gate VALUES (1);
		CREATE TRIGGER wait_gate BEFORE INSERT ON graph_edges FOR EACH ROW
			WHEN (NEW.edge_type = 'reconcile') EXECUTE FUNCTION wait_gate()`)
	gate, err := f.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Rollback() //nolint:errcheck
	var pid int
	if err := gate.QueryRow("SELECT pg_backend_pid() FROM pass_gate FOR UPDATE").Scan(&pid); err != nil {
		t.Fatal(err)
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		f.w.processAll(ctx)
	}()
	// The wait event leaves out migrations of other packages' tests, whose
	// CREATE INDEX CONCURRENTLY waits for every open transaction.
	deadline := time.Now().Add(60 * time.Second)
	for waiting := false; !waiting; time.Sleep(10 * time.Millisecond) {
		if err := f.db.QueryRow("SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE wait_event IN ('transactionid', 'tuple') AND $1 = ANY(pg_blocking_pids(pid)))", pid).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatal("the pass never reached its reconcile insert")
		}
	}

	// The pass has read its inputs; index a class it has not seen.
	writeFixture(t, f.root, map[string]string{"lib/late.rb": "class Late\n  VALUE = 1\nend\n"})
	f.w.mu.Lock()
	var col watchedCollection
	for _, c := range f.w.collections {
		col = c
	}
	f.w.mu.Unlock()
	f.w.processFile(ctx, col, filepath.Join(f.root, "lib/late.rb"))
	if err := gate.Rollback(); err != nil {
		t.Fatal(err)
	}
	<-done
	if hasEdge(t, f, graph.EdgeCalls, "orders_controller.rb", "lib/late.rb::find") {
		t.Fatal("setup: the first pass already saw the late class")
	}
	f.w.processAll(ctx)
	if !hasEdge(t, f, graph.EdgeCalls, "orders_controller.rb", "lib/late.rb::find") {
		t.Error("a class indexed while the pass ran never reached the class index")
	}
}

// An explicit re-extraction overlaps with scans, so the pass that commits last
// may be the older one. The next scan has to repeat it.
func TestRubyPassRunsOnceAfterExplicitReextract(t *testing.T) {
	f := newRailsFixture(t, nil)
	scanOps(t, f)
	f.w.ReextractEdgesForWorkspace(context.Background(), f.ws)
	if writes, _ := scanOps(t, f); writes == 0 {
		t.Error("the scan after an explicit re-extraction did not run the pass")
	}
	if writes, _ := scanOps(t, f); writes != 0 {
		t.Errorf("the second scan wrote %d edges, want 0", writes)
	}
}

func TestIgnoredRubyFilesAddNoEdges(t *testing.T) {
	f := newRailsFixture(t, nil)
	check := func(after string) {
		t.Helper()
		for _, e := range workspaceEdges(t, f.q, f.ws) {
			if strings.Contains(e.SourceFile, "vendor/") || strings.Contains(e.SourceFile, "generated/") {
				t.Errorf("after %s an ignored file has an edge: %+v", after, e)
			}
		}
	}
	scanOps(t, f)
	check("a scan")
	f.w.ReextractEdgesForWorkspace(context.Background(), f.ws)
	check("a re-extraction")
}

func TestExpressJoinsSurviveRubyPass(t *testing.T) {
	f := newRailsFixture(t, map[string]string{
		"api/package.json":     `{"dependencies":{"express":"^4.18.0"}}`,
		"api/app.js":           "import express from 'express';\nimport itemsRouter from './routes/items';\nconst app = express();\napp.use('/api/v1/items', itemsRouter);\n",
		"api/routes/items.js":  "import express from 'express';\nconst router = express.Router();\nfunction getItem(req, res) { res.json({}); }\nrouter.get('/:id', getItem);\nexport default router;\n",
		"web/network/items.js": "import axios from 'axios';\nexport function getItem(id) { return axios.get(`/api/v1/items/${id}`); }\n",
	})
	joins := func() (n int) {
		for _, e := range workspaceEdges(t, f.q, f.ws) {
			if e.Kind == graph.EdgeReconcile && e.Metadata["kind"] == "http_join" {
				n++
			}
		}
		return n
	}
	scanOps(t, f)
	want := joins()
	if want == 0 {
		t.Fatal("setup: no Express join")
	}
	scanOps(t, f)
	if got := joins(); got != want {
		t.Errorf("joins after a scan without the Ruby pass = %d, want %d", got, want)
	}
	touch(t, filepath.Join(f.root, "app/models/user.rb"), "class User\n  def name\n    inspect\n  end\nend\n")
	scanOps(t, f)
	if got := joins(); got != want {
		t.Errorf("joins after a scan with the Ruby pass = %d, want %d", got, want)
	}
}

func TestIgnoredDirectoryPurge(t *testing.T) {
	f := newRailsFixture(t, map[string]string{"pkg/tools/gen.rb": "class Gen\n  def run\n    Order.recent\n  end\nend\n"})
	inTools := func() bool {
		for _, file := range distinctSourceFiles(t, f.db, "graph_edge_views", f.ws) {
			if strings.Contains(file, "tools/") {
				return true
			}
		}
		return false
	}
	setIgnored := func(ignored bool) {
		t.Helper()
		if ignored {
			writeFixture(t, f.root, map[string]string{"pkg/.gitignore": "tools\n"})
		} else if err := os.Remove(filepath.Join(f.root, "pkg/.gitignore")); err != nil {
			t.Fatal(err)
		}
	}

	remembered := func() (n int) {
		f.w.mu.Lock()
		defer f.w.mu.Unlock()
		for _, dirs := range f.w.cleanedDirs {
			n += len(dirs)
		}
		return n
	}

	scanOps(t, f)
	if !inTools() {
		t.Fatal("setup: tools/ has no edges")
	}
	if got := remembered(); got != 2 {
		t.Fatalf("remembered %d purged directories, want vendor and generated", got)
	}
	for round := 1; round <= 2; round++ {
		setIgnored(true)
		scanOps(t, f)
		if inTools() {
			t.Fatalf("round %d: a newly ignored directory kept its edges", round)
		}
		if _, deletes := scanOps(t, f); deletes != 0 {
			t.Errorf("round %d: a purged directory was purged again (%d deletes)", round, deletes)
		}
		setIgnored(false)
		scanOps(t, f)
		if !inTools() {
			t.Fatalf("round %d: an un-ignored directory was not indexed again", round)
		}
	}
	if err := os.RemoveAll(filepath.Join(f.root, "generated")); err != nil {
		t.Fatal(err)
	}
	scanOps(t, f)
	if got := remembered(); got != 1 {
		t.Errorf("remembered %d purged directories, want only vendor", got)
	}
}

func TestIgnoredDirectoryPurgeRetriesAndForgets(t *testing.T) {
	f := newRailsFixture(t, nil)
	seedFlowchart(t, f.db, f.ws, "vendor/gems/shop.rb")
	vendorRows := func() bool {
		return containsNode(flowchartFiles(t, f.db, f.ws), "vendor/")
	}
	mustExecSQL(t, f.db, `
		CREATE FUNCTION block_delete() RETURNS trigger AS $$
		BEGIN RAISE EXCEPTION 'blocked'; END $$ LANGUAGE plpgsql;
		CREATE TRIGGER block_delete BEFORE DELETE ON function_flowcharts FOR EACH STATEMENT EXECUTE FUNCTION block_delete()`)
	scanOps(t, f)
	if !vendorRows() {
		t.Fatal("setup: the blocked purge deleted the row")
	}
	mustExecSQL(t, f.db, "DROP TRIGGER block_delete ON function_flowcharts")
	scanOps(t, f)
	if vendorRows() {
		t.Error("a failed purge was not retried")
	}

	seedFlowchart(t, f.db, f.ws, "vendor/gems/shop.rb")
	f.w.ReextractSymbolsForWorkspace(context.Background(), f.ws)
	scanOps(t, f)
	if vendorRows() {
		t.Error("an explicit re-extraction did not make the next scan purge ignored directories again")
	}
}

// A summary can be stored after its source was ignored and purged, because the
// model takes longer than a scan.
func TestLateSummaryUnderIgnoredDirectoryIsPurged(t *testing.T) {
	f := newRailsFixture(t, map[string]string{"legacy/a.rb": "class A\n  def go\n    1\n  end\nend\n"})
	ctx := context.Background()
	var file string
	whileSummarizing := func() {}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		whileSummarizing()
		content, _ := json.Marshal(map[string]any{"summaries": []any{map[string]string{"name": "go", "file": file, "summary": "Returns one"}}})
		_ = json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": string(content)}}}})
	}))
	defer provider.Close()
	cfg := config.CodeSummarizationConfig{ProviderURL: provider.URL, Model: "fixture"}
	svc := codesummarize.NewService(cfg, codesummarize.NewLLMProvider(cfg, zerolog.Nop()), codesummarize.NewBudgetTracker(f.q), f.q, nil, zerolog.Nop()).
		WithSummaryStored(f.w.ForgetCleanedDirsAbove)
	summarize := func(rel string) {
		t.Helper()
		file = filepath.Join(f.root, rel)
		doc, err := f.q.GetDocumentBySourcePath(ctx, sqlc.GetDocumentBySourcePathParams{SourcePath: file, WorkspaceHash: f.ws})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.q.UpsertChunk(ctx, sqlc.UpsertChunkParams{
			DocumentID: doc.ID, WorkspaceHash: f.ws, ContentHash: "symbol-" + rel, Content: "def go", ChunkIndex: 99,
			SymbolName: nullString("go"), SymbolKind: nullString("method"), ChunkType: "symbol", EmbeddingStrategy: "default",
		}); err != nil {
			t.Fatal(err)
		}
		if processed, _, failed, err := svc.RunOnce(ctx, f.ws); err != nil || processed != 1 || failed != 0 {
			t.Fatalf("RunOnce(%s): processed=%d failed=%d err=%v", rel, processed, failed, err)
		}
	}
	summaries := func(rel string) (n int) {
		t.Helper()
		if err := f.db.QueryRow("SELECT count(*) FROM documents WHERE workspace_hash = $1 AND source_path = $2",
			f.ws, filepath.Join(f.root, rel)+"?symbol=go&kind=method&summary=true").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	scanOps(t, f)
	summarize("app/models/user.rb")
	if _, deletes := scanOps(t, f); deletes != 0 {
		t.Errorf("a summary outside the ignored directories repeated their purge (%d deletes)", deletes)
	}
	if summaries("app/models/user.rb") != 1 {
		t.Error("the summary of an indexed file is gone")
	}

	whileSummarizing = func() {
		writeFixture(t, f.root, map[string]string{".gitignore": "/generated/\nlegacy\n"})
		f.w.processAll(ctx)
	}
	summarize("legacy/a.rb")
	if summaries("legacy/a.rb") != 1 {
		t.Fatal("setup: the late summary was not stored")
	}
	scanOps(t, f)
	if summaries("legacy/a.rb") != 0 {
		t.Error("the summary of an ignored file survived the next scan")
	}
	if _, deletes := scanOps(t, f); deletes != 0 {
		t.Errorf("the purge ran again after the summary was gone (%d deletes)", deletes)
	}
}

package graph_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/nano-brain/nano-brain/internal/graph"
	"github.com/rs/zerolog"
)

func mountFixtureEdges(t *testing.T, files map[string]string) []graph.Edge {
	t.Helper()
	exp, err := graph.NewExpressExtractor(zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	integ, err := graph.NewJSIntegrationExtractor()
	if err != nil {
		t.Fatal(err)
	}
	ic := graph.ImportContext{Exists: func(p string) bool { _, ok := files[p]; return ok }}
	var all []graph.Edge
	for name, src := range files {
		var edges []graph.Edge
		if strings.HasPrefix(name, "web/") {
			edges, err = integ.ExtractEdges(name, []byte(src))
		} else {
			edges, err = exp.ExtractEdgesWithImportContext(filepath.ToSlash(name), []byte(src), ic)
		}
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		all = append(all, edges...)
	}
	// graph_edges identity is (source, target, type): mimic the upsert so a
	// repeated local key + handler name from two files keeps only the last row.
	last := map[string]int{}
	for i, e := range all {
		if e.Kind == graph.EdgeHTTP {
			last[e.SourceNode+"\x00"+e.TargetNode] = i
		}
	}
	deduped := all[:0:0]
	for i, e := range all {
		if e.Kind == graph.EdgeHTTP && last[e.SourceNode+"\x00"+e.TargetNode] != i {
			continue
		}
		deduped = append(deduped, e)
	}
	return deduped
}

const (
	mountApp = `import express from 'express';
import itemsRouter from './routes/items';
import usersRouter from './routes/users';
const app = express();
app.use('/api/v1/items', itemsRouter);
app.use('/api/v1/users', usersRouter);
`
	mountItems = `import express from 'express';
const router = express.Router();
router.get('/data', getItemsData);
router.get('/:id', getItem);
export default router;
`
	mountUsers = `import express from 'express';
const router = express.Router();
router.get('/data', getUserData);
export default router;
`
	mountWeb = "import axios from 'axios';\n" +
		"export function getItems() { return axios.get('/api/v1/items/data'); }\n" +
		"export function getItem(id) { return axios.get(`/api/v1/items/${id}?expand=1`); }\n" +
		"export function getUsers() { return axios.get('/api/v1/users/data'); }\n"
)

func derivedHandlers(res graph.ExpressMountResult, key string) []string {
	var out []string
	for _, e := range res.Routes {
		if e.SourceNode == key {
			out = append(out, e.TargetNode)
		}
	}
	return out
}

func TestResolveExpressMounts_CollidingLocalPathsStayDistinct(t *testing.T) {
	res := graph.ResolveExpressMounts(mountFixtureEdges(t, map[string]string{
		"api/app.js": mountApp, "api/routes/items.js": mountItems, "api/routes/users.js": mountUsers,
	}))
	if got := derivedHandlers(res, "GET /api/v1/items/data"); len(got) != 1 || got[0] != "api/routes/items.js::getItemsData" {
		t.Errorf("items/data handlers = %v", got)
	}
	if got := derivedHandlers(res, "GET /api/v1/users/data"); len(got) != 1 || got[0] != "api/routes/users.js::getUserData" {
		t.Errorf("users/data handlers = %v", got)
	}
	if got := derivedHandlers(res, "GET /api/v1/items/:id"); len(got) != 1 || got[0] != "api/routes/items.js::getItem" {
		t.Errorf("items/:id handlers = %v", got)
	}
	for _, e := range res.Routes {
		if e.Metadata["local_key"] == nil || e.Metadata["derived"] != graph.ExpressMountMarker {
			t.Errorf("derived edge missing alias metadata: %+v", e)
		}
	}
}

func TestResolveExpressMounts_JoinsCallers(t *testing.T) {
	res := graph.ResolveExpressMounts(mountFixtureEdges(t, map[string]string{
		"api/app.js": mountApp, "api/routes/items.js": mountItems, "api/routes/users.js": mountUsers,
		"web/network/items.js": mountWeb,
	}))
	var joins []string
	for _, e := range res.Joins {
		if e.Kind != graph.EdgeReconcile {
			t.Errorf("join kind = %s", e.Kind)
		}
		joins = append(joins, e.SourceNode+" => "+e.TargetNode)
	}
	if len(joins) != 1 || joins[0] != "GET /api/v1/items/${id}?expand=1 => GET /api/v1/items/:id" {
		t.Fatalf("want exactly the :id template join (static callers share the route node), got %v", joins)
	}
}

func TestResolveExpressMounts_StaticRouteBeatsParam(t *testing.T) {
	res := graph.ResolveExpressMounts(mountFixtureEdges(t, map[string]string{
		"api/app.js": mountApp, "api/routes/items.js": mountItems, "api/routes/users.js": mountUsers,
		"web/a.js": "import axios from 'axios';\nexport function f(base) { return axios.get(`${base}/api/v1/items/data`); }\n",
	}))
	if len(res.Joins) != 1 || res.Joins[0].TargetNode != "GET /api/v1/items/data" {
		t.Fatalf("base-url caller must join the static route only, got %+v", res.Joins)
	}
}

func TestResolveExpressMounts_NestedMounts(t *testing.T) {
	res := graph.ResolveExpressMounts(mountFixtureEdges(t, map[string]string{
		"api/app.js": `import express from 'express';
import apiRouter from './routes';
const app = express();
app.use('/api', apiRouter);
`,
		"api/routes/index.js": `import express from 'express';
const router = express.Router();
const items = require('./items');
router.use('/v2/items', items);
export default router;
`,
		"api/routes/items.js": mountItems,
	}))
	if got := derivedHandlers(res, "GET /api/v2/items/data"); len(got) != 1 || got[0] != "api/routes/items.js::getItemsData" {
		t.Errorf("nested mount handlers = %v; routes: %+v", got, res.Routes)
	}
}

func TestResolveExpressMounts_SameFileLocalRouter(t *testing.T) {
	res := graph.ResolveExpressMounts(mountFixtureEdges(t, map[string]string{
		"api/app.js": `import express from 'express';
const app = express();
const adminRouter = express.Router();
adminRouter.get('/stats', getStats);
app.get('/health', getHealth);
app.use('/admin', adminRouter);
`,
	}))
	if got := derivedHandlers(res, "GET /admin/stats"); len(got) != 1 {
		t.Errorf("local router mount = %v", got)
	}
	if got := derivedHandlers(res, "GET /health"); len(got) != 0 {
		t.Errorf("app route must stay unmounted, got %v", got)
	}
}

func TestResolveExpressMounts_NoMountsKeepsKeys(t *testing.T) {
	edges := mountFixtureEdges(t, map[string]string{
		"api/app.js": `import express from 'express';
const app = express();
app.get('/users', listUsers);
app.put('/users/:id', updateUser);
`,
		"web/a.js": "import axios from 'axios';\nexport function f() { return axios.get('/users'); }\n",
	})
	res := graph.ResolveExpressMounts(edges)
	if len(res.Routes) != 0 || len(res.MountUpdates) != 0 || len(res.Joins) != 0 {
		t.Fatalf("single-file app must keep its keys, got %+v", res)
	}
	for _, l := range res.FileLinks {
		if l.TargetNode != "api/app.js" || l.Kind != graph.EdgeImports {
			t.Errorf("unexpected file link %+v", l)
		}
	}
}

func TestResolveExpressMounts_UnresolvedMountsFlagAndKeepLocalKey(t *testing.T) {
	res := graph.ResolveExpressMounts(mountFixtureEdges(t, map[string]string{
		"api/app.js": `import express from 'express';
import itemsRouter from './routes/items';
import usersRouter from './routes/users';
const app = express();
app.use(process.env.ITEMS_PREFIX, itemsRouter);
if (process.env.USERS) {
  app.use('/users', usersRouter);
}
`,
		"api/routes/items.js": mountItems, "api/routes/users.js": mountUsers,
	}))
	if len(res.Routes) != 0 {
		t.Fatalf("unresolved mounts must not derive keys, got %+v", res.Routes)
	}
	flagged := map[string]bool{}
	for _, e := range res.MountUpdates {
		if e.Metadata["mount"] == "unresolved" {
			flagged[e.SourceNode] = true
		}
	}
	for _, k := range []string{"GET /data", "GET /:id"} {
		if !flagged[k] {
			t.Errorf("%s not flagged unresolved: %+v", k, res.MountUpdates)
		}
	}
}

func TestResolveExpressMounts_IgnoresOwnDerivedEdgesAndCycles(t *testing.T) {
	files := map[string]string{
		"api/a.js": "import express from 'express';\nimport b from './b';\nconst router = express.Router();\nrouter.use('/b', b);\nrouter.get('/x', ax);\nexport default router;\n",
		"api/b.js": "import express from 'express';\nimport a from './a';\nconst router = express.Router();\nrouter.use('/a', a);\nrouter.get('/y', by);\nexport default router;\n",
	}
	edges := mountFixtureEdges(t, files)
	first := graph.ResolveExpressMounts(edges)
	again := graph.ResolveExpressMounts(append(edges, first.Routes...))
	if len(again.Routes) != len(first.Routes) {
		t.Errorf("not idempotent: %d vs %d", len(first.Routes), len(again.Routes))
	}
}

func TestResolveExpressMounts_CapsPrefixesPerRoute(t *testing.T) {
	files := map[string]string{"api/leaf.js": "import express from 'express';\nconst router = express.Router();\nrouter.get('/x', leafX);\nexport default router;\n"}
	var app strings.Builder
	app.WriteString("import express from 'express';\nimport leaf from './leaf';\nconst app = express();\n")
	for i := 0; i < 100; i++ {
		app.WriteString("app.use('/m" + strings.Repeat("a", i%7) + string(rune('a'+i%26)) + string(rune('a'+i/26)) + "', leaf);\n")
	}
	files["api/app.js"] = app.String()
	res := graph.ResolveExpressMounts(mountFixtureEdges(t, files))
	if len(res.Routes) > 64 {
		t.Errorf("derived routes not capped: %d", len(res.Routes))
	}
	flagged := false
	for _, e := range res.MountUpdates {
		flagged = flagged || e.Metadata["mount"] == "unresolved"
	}
	if !flagged {
		t.Error("capped route must be flagged unresolved")
	}
}

func TestResolveExpressMounts_ClearsStaleUnresolvedFlag(t *testing.T) {
	edges := mountFixtureEdges(t, map[string]string{"api/routes/items.js": mountItems})
	for i := range edges {
		if edges[i].Kind == graph.EdgeHTTP {
			edges[i].Metadata["mount"] = "unresolved"
		}
	}
	res := graph.ResolveExpressMounts(edges)
	if len(res.MountUpdates) != 2 {
		t.Fatalf("want 2 cleared flags, got %+v", res.MountUpdates)
	}
	for _, e := range res.MountUpdates {
		if _, ok := e.Metadata["mount"]; ok {
			t.Errorf("flag not cleared: %+v", e)
		}
	}
}

func TestResolveExpressMounts_SameHandlerNameInTwoRoutersKeepsBoth(t *testing.T) {
	res := graph.ResolveExpressMounts(mountFixtureEdges(t, map[string]string{
		"api/app.js":          mountApp,
		"api/routes/items.js": "import express from 'express';\nimport ctrl from '../ctrl';\nconst router = express.Router();\nrouter.get('/data', ctrl.list);\nexport default router;\n",
		"api/routes/users.js": "import express from 'express';\nimport ctrl from '../ctrl';\nconst router = express.Router();\nrouter.get('/data', ctrl.list);\nexport default router;\n",
	}))
	for _, key := range []string{"GET /api/v1/items/data", "GET /api/v1/users/data"} {
		if got := derivedHandlers(res, key); len(got) != 1 || got[0] != "ctrl.list" {
			t.Errorf("%s handlers = %v", key, got)
		}
	}
}

func TestResolveExpressMounts_RootPaths(t *testing.T) {
	res := graph.ResolveExpressMounts(mountFixtureEdges(t, map[string]string{
		"api/app.js":          "import express from 'express';\nimport index from './routes';\nconst app = express();\napp.use('/api', index);\n",
		"api/routes/index.js": "import express from 'express';\nimport items from './items';\nconst router = express.Router();\nrouter.use('/', items);\nrouter.get('/', listRoot);\nexport default router;\n",
		"api/routes/items.js": "import express from 'express';\nconst router = express.Router();\nrouter.get('/', listItems);\nrouter.get('/x', getX);\nexport default router;\n",
	}))
	has := func(got []string, want string) bool {
		for _, g := range got {
			if g == want {
				return true
			}
		}
		return false
	}
	api := derivedHandlers(res, "GET /api")
	if len(api) != 2 || !has(api, "api/routes/index.js::listRoot") || !has(api, "api/routes/items.js::listItems") {
		t.Errorf("GET /api must carry both root handlers (index and items), got %v", api)
	}
	if got := derivedHandlers(res, "GET /api/x"); len(got) != 1 || got[0] != "api/routes/items.js::getX" {
		t.Errorf("GET /api/x handlers = %v", got)
	}
}

func TestResolveExpressMounts_UnresolvedAncestorIsNotARoot(t *testing.T) {
	res := graph.ResolveExpressMounts(mountFixtureEdges(t, map[string]string{
		"api/app.js":          "import express from 'express';\nimport api from './routes';\nconst app = express();\napp.use(process.env.API_PREFIX, api);\n",
		"api/routes/index.js": "import express from 'express';\nimport items from './items';\nconst router = express.Router();\nrouter.use('/items', items);\nexport default router;\n",
		"api/routes/items.js": mountItems,
	}))
	if len(res.Routes) != 0 {
		t.Fatalf("a route under a dynamic ancestor must not get a shorter resolved URL: %+v", res.Routes)
	}
	var flagged int
	for _, e := range res.MountUpdates {
		if e.Metadata["mount"] == "unresolved" {
			flagged++
		}
	}
	if flagged != 2 {
		t.Errorf("want both items routes flagged unresolved, got %d: %+v", flagged, res.MountUpdates)
	}
}

func TestResolveExpressMounts_MountedLegacyKeysAreAliased(t *testing.T) {
	res := graph.ResolveExpressMounts(mountFixtureEdges(t, map[string]string{
		"api/app.js": mountApp + "app.get('/health', getHealth);\n", "api/routes/items.js": mountItems, "api/routes/users.js": mountUsers,
	}))
	aliased := map[string]bool{}
	for _, e := range res.MountUpdates {
		if e.Metadata["mount"] == "aliased" {
			aliased[e.SourceNode+" -> "+e.TargetNode] = true
		}
	}
	for _, k := range []string{"GET /data -> getItemsData", "GET /data -> getUserData", "GET /:id -> getItem"} {
		if !aliased[k] {
			t.Errorf("%s not flagged aliased: %v", k, aliased)
		}
	}
	if len(aliased) != 3 {
		t.Errorf("only mounted routes are aliased, got %v", aliased)
	}
}

func mountMarks(res graph.ExpressMountResult) map[string]string {
	out := map[string]string{}
	for _, e := range res.MountUpdates {
		out[e.SourceNode+" -> "+e.TargetNode] = metaOf(e, "mount")
	}
	return out
}

func metaOf(e graph.Edge, k string) string {
	s, _ := e.Metadata[k].(string)
	return s
}

func TestResolveExpressMounts_SameFileDynamicPrefixIsUnresolved(t *testing.T) {
	res := graph.ResolveExpressMounts(mountFixtureEdges(t, map[string]string{
		"api/app.js": "import express from 'express';\nconst app = express();\nconst router = express.Router();\nrouter.get('/data', getData);\napp.use(prefix, router);\n",
	}))
	if got := mountMarks(res)["GET /data -> getData"]; got != "unresolved" {
		t.Fatalf("same-file router under a dynamic prefix must be flagged unresolved, got %q (%v)", got, mountMarks(res))
	}
	if len(res.Routes) != 0 {
		t.Errorf("no derived route expected, got %+v", res.Routes)
	}
}

func TestResolveExpressMounts_PrefixlessUseKeepsParentMount(t *testing.T) {
	res := graph.ResolveExpressMounts(mountFixtureEdges(t, map[string]string{
		"api/app.js":          "import express from 'express';\nimport index from './routes';\nconst app = express();\napp.use('/api', index);\n",
		"api/routes/index.js": "import express from 'express';\nconst child = require('./items');\nconst router = express.Router();\nrouter.use(child);\nexport default router;\n",
		"api/routes/items.js": "import express from 'express';\nconst router = express.Router();\nfunction getX(req, res) {}\nrouter.get('/x', getX);\nexport default router;\n",
	}))
	if got := derivedHandlers(res, "GET /api/x"); len(got) != 1 || got[0] != "api/routes/items.js::getX" {
		t.Fatalf("use(child) must pass the parent's /api prefix down, got %v", got)
	}
}

func joinTargets(res graph.ExpressMountResult) []string {
	var out []string
	for _, e := range res.Joins {
		out = append(out, e.SourceNode+" => "+e.TargetNode)
	}
	return out
}

func TestResolveExpressMounts_TemplateSegmentLiteralsMustAgree(t *testing.T) {
	res := graph.ResolveExpressMounts(mountFixtureEdges(t, map[string]string{
		"api/app.js": "import express from 'express';\nconst app = express();\napp.get('/items/bar-123', barItem);\napp.get('/items/foo-123', fooItem);\napp.get('/files/a.png', pngFile);\napp.get('/files/a.jpg', jpgFile);\n",
		"web/a.js":   "import axios from 'axios';\nexport function f(id) { return axios.get(`/items/foo-${id}`); }\nexport function g(name) { return axios.get(`/files/${name}.png`); }\n",
	}))
	got := joinTargets(res)
	want := map[string]bool{"GET /items/foo-${id} => GET /items/foo-123": true, "GET /files/${name}.png => GET /files/a.png": true}
	if len(got) != len(want) {
		t.Fatalf("joins = %v, want only the compatible ones", got)
	}
	for _, j := range got {
		if !want[j] {
			t.Errorf("unexpected join %q (all: %v)", j, got)
		}
	}
}

func TestResolveExpressMounts_MountCycleIsUnresolved(t *testing.T) {
	res := graph.ResolveExpressMounts(mountFixtureEdges(t, map[string]string{
		"api/a.js": "import express from 'express';\nconst router = express.Router();\nconst b = require('./b');\nrouter.use('/b', b);\nexport default router;\n",
		"api/b.js": "import express from 'express';\nconst router = express.Router();\nconst a = require('./a');\nrouter.use('/a', a);\nrouter.get('/x', getX);\nexport default router;\n",
	}))
	if got := mountMarks(res)["GET /x -> getX"]; got != "unresolved" {
		t.Fatalf("a route only reachable through a cycle must be flagged unresolved, got %q", got)
	}
}

func TestResolveExpressMounts_DepthLimitIsUnresolved(t *testing.T) {
	files := map[string]string{
		"api/app.js": "import express from 'express';\nimport r0 from './r0';\nconst app = express();\napp.use('/p', r0);\n",
	}
	const levels = 10
	for i := 0; i < levels; i++ {
		body := "import express from 'express';\nconst router = express.Router();\nexport default router;\n"
		if i < levels-1 {
			body = "import express from 'express';\nimport next from './r" + string(rune('0'+i+1)) + "';\nconst router = express.Router();\nrouter.use('/n', next);\nexport default router;\n"
		} else {
			body = "import express from 'express';\nconst router = express.Router();\nrouter.get('/leaf', getLeaf);\nexport default router;\n"
		}
		files["api/r"+string(rune('0'+i))+".js"] = body
	}
	res := graph.ResolveExpressMounts(mountFixtureEdges(t, files))
	if got := mountMarks(res)["GET /leaf -> getLeaf"]; got != "unresolved" {
		t.Fatalf("a route past the depth limit must be flagged unresolved, got %q", got)
	}
}

func TestResolveExpressMounts_CycleBranchKeepsKnownMount(t *testing.T) {
	res := graph.ResolveExpressMounts(mountFixtureEdges(t, map[string]string{
		"api/app.js": "import express from 'express';\nimport b from './b';\nconst app = express();\napp.use('/root', b);\n",
		"api/b.js":   "import express from 'express';\nimport a from './a';\nconst router = express.Router();\nrouter.use('/a', a);\nrouter.get('/x', getX);\nexport default router;\n",
		"api/a.js":   "import express from 'express';\nimport b from './b';\nconst router = express.Router();\nrouter.use('/b', b);\nexport default router;\n",
	}))
	if got := derivedHandlers(res, "GET /root/x"); len(got) != 1 {
		t.Fatalf("known mount must still compose, got %v", got)
	}
	if got := mountMarks(res)["GET /x -> getX"]; got != "aliased" {
		t.Errorf("a dead cycle branch must not make the local key callable, mount = %q", got)
	}
}

func TestResolveExpressMounts_DerivedKeyEqualToLocalEdgeIsNotAliased(t *testing.T) {
	res := graph.ResolveExpressMounts(mountFixtureEdges(t, map[string]string{
		"api/app.js": "import express from 'express';\nimport a from './a';\nimport c from './c';\nconst app = express();\napp.use('/api', a);\napp.use('/data', c);\n",
		"api/a.js":   "import express from 'express';\nconst router = express.Router();\nrouter.get('/data', ctrl.list);\nexport default router;\n",
		"api/c.js":   "import express from 'express';\nconst router = express.Router();\nrouter.get('/', ctrl.list);\nexport default router;\n",
	}))
	if got := derivedHandlers(res, "GET /data"); len(got) != 1 {
		t.Fatalf("setup: router c at /data must derive GET /data, got %v", got)
	}
	if got, ok := mountMarks(res)["GET /data -> ctrl.list"]; ok && got == "aliased" {
		t.Fatalf("the local edge now is the mounted URL's edge and must not be flagged aliased")
	}
}

func TestResolveExpressMounts_DirectAndMountedSameRouteIsNotAliased(t *testing.T) {
	res := graph.ResolveExpressMounts(mountFixtureEdges(t, map[string]string{
		"api/app.js": "import express from 'express';\nconst app = express();\nconst router = express.Router();\napp.get('/health', getHealth);\nrouter.get('/health', getHealth);\napp.use('/api', router);\n",
	}))
	if got := derivedHandlers(res, "GET /api/health"); len(got) != 1 {
		t.Fatalf("setup: the mounted route must derive GET /api/health, got %v", got)
	}
	if got := mountMarks(res)["GET /health -> getHealth"]; got == "aliased" {
		t.Error("the app serves GET /health directly, so the shared edge must not be flagged aliased")
	}
}

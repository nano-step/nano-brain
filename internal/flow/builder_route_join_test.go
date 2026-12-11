package flow_test

import (
	"testing"

	"github.com/nano-brain/nano-brain/internal/flow"
	"github.com/nano-brain/nano-brain/internal/graph"
)

func TestBuildFlow_CallerContinuesIntoJoinedRouteHandler(t *testing.T) {
	const caller = "web/api.js::loadItem"
	const handler = "api/routes/items.js::getItem"
	edges := []graph.Edge{
		{SourceNode: caller, TargetNode: "GET /api/v1/items/${id}", Kind: graph.EdgeIntegration, SourceFile: "web/api.js"},
		{SourceNode: "GET /api/v1/items/${id}", TargetNode: "GET /api/v1/items/:id", Kind: graph.EdgeReconcile, SourceFile: "web/api.js", Metadata: map[string]any{"kind": "http_join"}},
		{SourceNode: "GET /api/v1/items/:id", TargetNode: handler, Kind: graph.EdgeHTTP, SourceFile: "api/routes/items.js"},
		{SourceNode: handler, TargetNode: "repo.find", Kind: graph.EdgeCalls, SourceFile: "api/routes/items.js"},
	}
	f := flow.BuildFlow(edges, caller, 4, 10)
	var gotHandler, gotLeaf bool
	for _, n := range f.Nodes {
		gotHandler = gotHandler || (n.ID == handler && n.Role == flow.RoleHandler)
		gotLeaf = gotLeaf || n.ID == "repo.find"
	}
	if !gotHandler || !gotLeaf {
		t.Fatalf("flow did not continue into the handler chain: %+v", f.Nodes)
	}
}

func TestBuildFlow_UnjoinedIntegrationStaysLeaf(t *testing.T) {
	const caller = "web/api.js::loadThing"
	edges := []graph.Edge{
		{SourceNode: caller, TargetNode: "GET /elsewhere", Kind: graph.EdgeIntegration, SourceFile: "web/api.js"},
	}
	f := flow.BuildFlow(edges, caller, 4, 10)
	for _, n := range f.Nodes {
		if n.Role == flow.RoleHandler {
			t.Fatalf("unexpected handler node %+v", n)
		}
	}
}

func TestBuildFlow_CallerSkipsAliasedLegacyRoute(t *testing.T) {
	const caller = "web/api.js::loadData"
	edges := []graph.Edge{
		{SourceNode: caller, TargetNode: "GET /data", Kind: graph.EdgeIntegration, SourceFile: "web/api.js"},
		{SourceNode: "GET /data", TargetNode: "appData", Kind: graph.EdgeHTTP, SourceFile: "api/app.js"},
		{SourceNode: "GET /data", TargetNode: "routerData", Kind: graph.EdgeHTTP, SourceFile: "api/routes/items.js", Metadata: map[string]any{"mount": "aliased"}},
	}
	f := flow.BuildFlow(edges, caller, 4, 10)
	var handlers []string
	for _, n := range f.Nodes {
		if n.Role == flow.RoleHandler {
			handlers = append(handlers, n.ID)
		}
	}
	if len(handlers) != 1 || handlers[0] != "appData" {
		t.Fatalf("caller flow handlers = %v, want only the unmounted route", handlers)
	}
}

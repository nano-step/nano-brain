package flow

import (
	"fmt"
	"reflect"
	"sort"
	"testing"

	"github.com/nano-brain/nano-brain/internal/graph"
)

// syntheticEdges returns a workspace with n HTTP entries, plus a consumer
// entry for every tenth one, and the entry points. Handlers share services and
// a logging helper, so every branch of the builder that reads the index runs.
func syntheticEdges(n, callsPerHandler int) ([]graph.Edge, []string) {
	var edges []graph.Edge
	var entries []string
	add := func(kind graph.EdgeKind, source, target, file string, line int, meta map[string]any) {
		edges = append(edges, graph.Edge{SourceNode: source, TargetNode: target, Kind: kind, SourceFile: file, Line: line, Metadata: meta})
	}
	for i := 0; i < n; i++ {
		entry := fmt.Sprintf("GET /items/%d", i)
		handler := fmt.Sprintf("handleItem%d", i)
		file := fmt.Sprintf("api/handlers/item%d.go", i)
		entries = append(entries, entry)
		add(graph.EdgeHTTP, entry, handler, "api/routes.go", i, nil)
		add(graph.EdgeMiddleware, fmt.Sprintf("auth%d", i%3), handler, "api/routes.go", i, nil)
		add(graph.EdgeContains, file, file+"::"+handler, file, 1, nil)
		for c := 0; c < callsPerHandler; c++ {
			service := fmt.Sprintf("itemService%d_%d", i, c)
			serviceFile := fmt.Sprintf("api/services/item%d.go", i)
			add(graph.EdgeCalls, file+"::"+handler, service, file, 10+c, map[string]any{"conditional": c%2 == 0, "condition_label": "ok"})
			add(graph.EdgeCalls, serviceFile+"::"+service, "saveItem", serviceFile, 20+c, nil)
		}
		add(graph.EdgeCalls, file+"::"+handler, "logger.info", file, 40, nil)
		add(graph.EdgeCalls, file+"::"+handler, "<unresolved>", file, 41, nil)
		add(graph.EdgeIntegration, file+"::"+handler, fmt.Sprintf("GET /items/%d", (i+1)%n), file, 42, nil)
		if i%10 == 0 {
			consumer := fmt.Sprintf("CONSUME item.%d", i)
			entries = append(entries, consumer)
			add(graph.EdgeIntegration, consumer, handler, file, 50, nil)
			add(graph.EdgeReconcile, handler, file+"::"+handler, file, 51, nil)
		}
	}
	add(graph.EdgeCalls, "api/repo/item.go::saveItem", "db.Exec", "api/repo/item.go", 5, nil)
	return edges, entries
}

func sortFlow(f Flow) Flow {
	sort.Slice(f.Nodes, func(i, j int) bool { return f.Nodes[i].ID < f.Nodes[j].ID })
	sort.Slice(f.Edges, func(i, j int) bool { return fmt.Sprint(f.Edges[i]) < fmt.Sprint(f.Edges[j]) })
	return f
}

func TestSharedIndexMatchesBuildFlowForEveryEntry(t *testing.T) {
	edges, entries := syntheticEdges(60, 6)
	idx := buildIndex(edges)
	for _, entry := range entries {
		got, want := sortFlow(buildFlow(idx, entry, 10, 4)), sortFlow(BuildFlow(edges, entry, 10, 4))
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: flow over the shared index differs\n got %+v\nwant %+v", entry, got, want)
		}
		if got.Method == "GET" && (len(got.Nodes) < 3 || got.ServiceName != "api") {
			t.Errorf("%s: fixture produced a trivial flow: %+v", entry, got)
		}
	}
	if fresh := buildIndex(edges); !reflect.DeepEqual(idx, fresh) {
		t.Error("building flows modified the shared index")
	}
}

func BenchmarkFlowPerEntry(b *testing.B) {
	edges, entries := syntheticEdges(400, 200)
	b.Run("index-per-entry", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			BuildFlow(edges, entries[i%len(entries)], 10, 20)
		}
	})
	b.Run("shared-index", func(b *testing.B) {
		b.ReportAllocs()
		idx := buildIndex(edges)
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			buildFlow(idx, entries[i%len(entries)], 10, 20)
		}
	})
	b.Run("build-index-once", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			buildIndex(edges)
		}
	})
}

package graph

import (
	"strconv"
	"strings"
)

// ExpressRegistrationsKind marks the per-file aggregate edge the Express
// extractor emits. Route and mount registrations live in one edge per file
// because graph_edges identity is (source, target, type) and ignores the
// file: per-route edges from two routers with the same local path and handler
// name would collapse into one row.
const ExpressRegistrationsKind = "express_registrations"

// ExpressMountResult is the output of ResolveExpressMounts.
type ExpressMountResult struct {
	// Routes are derived http edges keyed by the full mounted path.
	Routes []Edge
	// MountUpdates are router-local http edges whose "mount" flag must change:
	// "aliased" (the route is only reachable under a mount prefix),
	// "unresolved", or cleared.
	MountUpdates []Edge
	// Joins are reconcile edges from an http_call target to a route key.
	Joins []Edge
	// FileLinks are imports edges from a route key to its handler's file, so
	// memory_impact on the handler file reaches the route and its callers.
	FileLinks []Edge
}

type mountNode struct{ file, receiver string }

type expressMount struct {
	from       mountNode
	prefix     string
	toFile     string
	toLocal    string
	unresolved bool
}

type expressRoute struct {
	file, method, path, receiver, handler, ref string
	line                                       int
	language                                   string
	node                                       mountNode
}

// expressRegistrations reads the aggregate edges into routes and mounts.
func expressRegistrations(edges []Edge) (routes []expressRoute, mounts []expressMount) {
	for _, e := range edges {
		if e.Kind != EdgeContains || metaString(e.Metadata, "kind") != ExpressRegistrationsKind {
			continue
		}
		regs, _ := e.Metadata["registrations"].([]any)
		for _, raw := range regs {
			reg, _ := raw.(map[string]any)
			node := mountNode{e.SourceFile, metaString(reg, "receiver")}
			if metaString(reg, "type") == "mount" {
				mounts = append(mounts, expressMount{
					from:       node,
					prefix:     metaString(reg, "path"),
					toFile:     metaString(reg, "mount_file"),
					toLocal:    metaString(reg, "mount_local"),
					unresolved: metaBool(reg, "dynamic") || metaBool(reg, "conditional"),
				})
				continue
			}
			line, _ := reg["line"].(float64)
			routes = append(routes, expressRoute{
				file: e.SourceFile, node: node, language: e.Language, line: int(line),
				method: metaString(reg, "method"), path: metaString(reg, "path"), receiver: node.receiver,
				handler: metaString(reg, "handler"), ref: metaString(reg, "handler_ref"),
			})
		}
	}
	return routes, mounts
}

// ResolveExpressMounts composes Express mount prefixes across files and joins
// http_call integration edges to the resulting route keys. edges holds the
// workspace's http edges, http_call integration edges and Express
// registration aggregates; edges written by an earlier pass (carrying
// ExpressMountMarker) are ignored.
func ResolveExpressMounts(edges []Edge) ExpressMountResult {
	var callers []Edge
	legacy := map[string]Edge{}
	live := make([]Edge, 0, len(edges))
	for _, e := range edges {
		if metaString(e.Metadata, "derived") == ExpressMountMarker {
			continue
		}
		live = append(live, e)
		switch {
		case e.Kind == EdgeHTTP:
			legacy[e.SourceNode+"\x00"+e.TargetNode] = e
		case e.Kind == EdgeIntegration && metaString(e.Metadata, "kind") == "http_call":
			callers = append(callers, e)
		}
	}
	routes, mounts := expressRegistrations(live)

	byFile := map[string][]expressMount{}
	byLocal := map[string][]expressMount{}
	for _, m := range mounts {
		if m.toFile != "" {
			byFile[m.toFile] = append(byFile[m.toFile], m)
		}
		if m.toLocal != "" {
			k := m.from.file + "\x00" + m.toLocal
			byLocal[k] = append(byLocal[k], m)
		}
	}
	incoming := func(n mountNode, unresolved bool) []expressMount {
		var out []expressMount
		for _, list := range [][]expressMount{byFile[n.file], byLocal[n.file+"\x00"+n.receiver]} {
			for _, m := range list {
				if m.unresolved == unresolved {
					out = append(out, m)
				}
			}
		}
		return out
	}
	// walk returns the full prefixes a node is reachable under. unresolved is
	// true when some ancestor mount is dynamic or conditional (or the cap hit),
	// so the prefixes are not the whole story.
	capped := false
	var walk func(n mountNode, depth int, onPath map[mountNode]bool) (prefixes []string, unresolved bool)
	walk = func(n mountNode, depth int, onPath map[mountNode]bool) ([]string, bool) {
		in, inU := incoming(n, false), incoming(n, true)
		if len(in) == 0 {
			if len(inU) > 0 {
				return nil, true
			}
			return []string{""}, false
		}
		if depth >= maxMountDepth {
			return nil, true
		}
		if onPath[n] {
			return nil, false
		}
		onPath[n] = true
		defer delete(onPath, n)
		unresolved := len(inU) > 0
		seen := map[string]bool{}
		var out []string
		for _, m := range in {
			parents, u := walk(m.from, depth+1, onPath)
			unresolved = unresolved || u
			for _, p := range parents {
				if len(out) >= maxPrefixesPerRoute {
					capped = true
					return out, true
				}
				if !seen[p+m.prefix] {
					seen[p+m.prefix] = true
					out = append(out, p+m.prefix)
				}
			}
		}
		return out, unresolved
	}

	var res ExpressMountResult
	type routeKey struct{ key, handler string }
	var joinable []routeKey
	seenLink := map[string]bool{}
	localServed := map[string]bool{}
	type walked struct {
		prefixes   []string
		unresolved bool
	}
	walkCache := map[mountNode]walked{}
	for _, r := range routes {
		w, ok := walkCache[r.node]
		if !ok {
			capped = false
			p, u := walk(r.node, 0, map[mountNode]bool{})
			w = walked{p, u || capped}
			walkCache[r.node] = w
		}
		// No prefix at all means every path ended in a cycle or at the depth limit.
		prefixes, unresolved := w.prefixes, w.unresolved || len(w.prefixes) == 0

		linkFile := ""
		if i := strings.LastIndex(r.ref, "::"); i > 0 {
			linkFile = r.ref[:i]
		}
		link := func(key string) {
			if linkFile == "" || seenLink[key+"\x00"+linkFile] {
				return
			}
			seenLink[key+"\x00"+linkFile] = true
			res.FileLinks = append(res.FileLinks, Edge{
				SourceNode: key, TargetNode: linkFile, Kind: EdgeImports,
				SourceFile: r.file, Line: r.line, Language: r.language,
				Metadata: map[string]any{"derived": ExpressMountMarker, "kind": "route_handler"},
			})
		}

		target := r.handler
		if r.ref != "" {
			target = r.ref
		}
		localKept := unresolved || len(prefixes) == 0
		for _, p := range prefixes {
			if p == "" {
				localKept = true
				continue
			}
			key := r.method + " " + p + r.path
			res.Routes = append(res.Routes, Edge{
				SourceNode: key, TargetNode: target, Kind: EdgeHTTP,
				SourceFile: r.file, Line: r.line, Language: r.language,
				Metadata: map[string]any{
					"method": r.method, "path": p + r.path, "receiver": r.receiver,
					"local_key": r.method + " " + r.path, "mount": "resolved", "derived": ExpressMountMarker,
				},
			})
			link(key)
			joinable = append(joinable, routeKey{key, target})
		}
		if r.path == "" {
			continue
		}
		localKey := r.method + " " + r.path
		if localKept {
			joinable = append(joinable, routeKey{localKey, target})
			link(localKey)
			localServed[localKey+"\x00"+r.handler] = true
		}

		want := ""
		switch {
		case unresolved:
			want = "unresolved"
		case !localKept:
			want = "aliased"
		}
		if old, ok := legacy[localKey+"\x00"+r.handler]; ok && metaString(old.Metadata, "mount") != want {
			u := old
			u.Metadata = cloneMeta(old.Metadata)
			if want == "" {
				delete(u.Metadata, "mount")
			} else {
				u.Metadata["mount"] = want
			}
			res.MountUpdates = append(res.MountUpdates, u)
		}
	}

	// A derived route whose key and handler equal a router-local edge cannot be
	// written next to it (same identity), so that edge itself serves the
	// mounted URL and must not be flagged as an unreachable alias. The same
	// holds for an edge another registration serves at its own path, such as
	// app.get and router.get sharing one key and handler.
	servedByDerived := map[string]bool{}
	for _, e := range res.Routes {
		servedByDerived[e.SourceNode+"\x00"+e.TargetNode] = true
	}
	kept := res.MountUpdates[:0]
	for _, u := range res.MountUpdates {
		if metaString(u.Metadata, "mount") == "aliased" && (servedByDerived[u.SourceNode+"\x00"+u.TargetNode] || localServed[u.SourceNode+"\x00"+u.TargetNode]) {
			if metaString(legacy[u.SourceNode+"\x00"+u.TargetNode].Metadata, "mount") == "" {
				continue
			}
			delete(u.Metadata, "mount")
		}
		kept = append(kept, u)
	}
	res.MountUpdates = kept

	type joinRoute struct {
		key  string
		segs []string
	}
	buckets := map[string][]joinRoute{}
	for _, rk := range joinable {
		sp := strings.IndexByte(rk.key, ' ')
		segs := strings.Split(strings.Trim(rk.key[sp+1:], "/"), "/")
		b := rk.key[:sp] + "\x00" + strconv.Itoa(len(segs))
		buckets[b] = append(buckets[b], joinRoute{rk.key, segs})
	}
	seenJoin := map[string]bool{}
	for _, c := range callers {
		callSegs := splitCallerURL(metaString(c.Metadata, "url"))
		if len(callSegs) == 0 {
			continue
		}
		method := metaString(c.Metadata, "method")
		best := -1
		var matched []string
		methods := []string{method}
		if method != "ALL" {
			methods = append(methods, "ALL")
		}
		for _, m := range methods {
			for _, rk := range buckets[m+"\x00"+strconv.Itoa(len(callSegs))] {
				cost, ok := matchSegments(rk.segs, callSegs)
				if !ok {
					continue
				}
				if best == -1 || cost < best {
					best, matched = cost, nil
				}
				if cost == best {
					matched = append(matched, rk.key)
				}
			}
		}
		for _, key := range matched {
			if key == c.TargetNode || seenJoin[c.TargetNode+"\x00"+key] {
				continue
			}
			seenJoin[c.TargetNode+"\x00"+key] = true
			res.Joins = append(res.Joins, Edge{
				SourceNode: c.TargetNode, TargetNode: key, Kind: EdgeReconcile,
				SourceFile: c.SourceFile, Line: c.Line, Language: c.Language,
				Metadata: map[string]any{"derived": ExpressMountMarker, "kind": "http_join"},
			})
		}
	}
	return res
}

package graph

import (
	"regexp"
	"strings"
)

// ExpressMountMarker tags every edge written by ResolveExpressMounts so the
// watcher can delete and rebuild them on each pass.
const ExpressMountMarker = "express-mount"

const (
	maxMountDepth       = 8
	maxPrefixesPerRoute = 64
)

// ExpressMountResult is the output of ResolveExpressMounts.
type ExpressMountResult struct {
	// Routes are derived http edges keyed by the full mounted path.
	Routes []Edge
	// MountUpdates are original router-local route edges whose "mount" flag
	// must change (set to "unresolved", or cleared).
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
	edge     Edge
	method   string
	path     string
	node     mountNode
	prefixes []string
	flagged  bool
}

// ResolveExpressMounts composes Express mount prefixes across files and joins
// http_call integration edges to the resulting route keys. edges holds the
// workspace's http and integration edges, including edges written by earlier
// passes (ones carrying ExpressMountMarker are ignored).
func ResolveExpressMounts(edges []Edge) ExpressMountResult {
	var routes []*expressRoute
	var mounts []expressMount
	var callers []Edge
	for _, e := range edges {
		if metaString(e.Metadata, "derived") == ExpressMountMarker {
			continue
		}
		switch e.Kind {
		case EdgeHTTP:
			receiver := metaString(e.Metadata, "receiver")
			if receiver == "" {
				continue
			}
			method := metaString(e.Metadata, "method")
			node := mountNode{e.SourceFile, receiver}
			if method != "USE" {
				routes = append(routes, &expressRoute{edge: e, method: method, path: metaString(e.Metadata, "path"), node: node})
				continue
			}
			m := expressMount{
				from:    node,
				prefix:  metaString(e.Metadata, "path"),
				toFile:  metaString(e.Metadata, "mount_file"),
				toLocal: metaString(e.Metadata, "mount_local"),
			}
			m.unresolved = metaBool(e.Metadata, "dynamic") || metaBool(e.Metadata, "conditional")
			mounts = append(mounts, m)
		case EdgeIntegration:
			if metaString(e.Metadata, "kind") == "http_call" {
				callers = append(callers, e)
			}
		}
	}

	incoming := func(n mountNode, unresolved bool) []expressMount {
		var out []expressMount
		for _, m := range mounts {
			if m.unresolved != unresolved {
				continue
			}
			if (m.toFile != "" && m.toFile == n.file) || (m.toLocal != "" && m.from.file == n.file && m.toLocal == n.receiver) {
				out = append(out, m)
			}
		}
		return out
	}
	capped := false
	var prefixes func(n mountNode, depth int, onPath map[mountNode]bool) []string
	prefixes = func(n mountNode, depth int, onPath map[mountNode]bool) []string {
		in := incoming(n, false)
		if len(in) == 0 {
			return []string{""}
		}
		if depth >= maxMountDepth || onPath[n] {
			return nil
		}
		onPath[n] = true
		defer delete(onPath, n)
		seen := map[string]bool{}
		var out []string
		for _, m := range in {
			for _, p := range prefixes(m.from, depth+1, onPath) {
				if len(out) >= maxPrefixesPerRoute {
					capped = true
					return out
				}
				if !seen[p+m.prefix] {
					seen[p+m.prefix] = true
					out = append(out, p+m.prefix)
				}
			}
		}
		return out
	}

	var res ExpressMountResult
	type routeKey struct{ key, handler string }
	var joinable []routeKey
	seenLink := map[string]bool{}
	for _, r := range routes {
		capped = false
		r.prefixes = prefixes(r.node, 0, map[mountNode]bool{})
		r.flagged = capped || len(incoming(r.node, true)) > 0
		localKept := r.flagged
		linkFile := ""
		if ref := metaString(r.edge.Metadata, "handler_ref"); ref != "" {
			if i := strings.LastIndex(ref, "::"); i > 0 {
				linkFile = ref[:i]
			}
		}
		link := func(key string) {
			if linkFile == "" || seenLink[key+"\x00"+linkFile] {
				return
			}
			seenLink[key+"\x00"+linkFile] = true
			res.FileLinks = append(res.FileLinks, Edge{
				SourceNode: key, TargetNode: linkFile, Kind: EdgeImports,
				SourceFile: r.edge.SourceFile, Line: r.edge.Line, Language: r.edge.Language,
				Metadata: map[string]any{"derived": ExpressMountMarker, "kind": "route_handler"},
			})
		}
		for _, p := range r.prefixes {
			if p == "" {
				localKept = true
				continue
			}
			full := r.method + " " + p + r.path
			d := r.edge
			d.SourceNode = full
			if ref := metaString(r.edge.Metadata, "handler_ref"); ref != "" {
				d.TargetNode = ref
			}
			d.Metadata = map[string]any{
				"method": r.method, "path": p + r.path, "receiver": r.node.receiver,
				"local_key": r.edge.SourceNode, "mount": "resolved", "derived": ExpressMountMarker,
			}
			res.Routes = append(res.Routes, d)
			link(full)
			joinable = append(joinable, routeKey{full, r.edge.TargetNode})
		}
		if localKept || len(r.prefixes) == 0 {
			joinable = append(joinable, routeKey{r.method + " " + joinPath("", r.path), r.edge.TargetNode})
			link(r.edge.SourceNode)
		}
		want := ""
		if r.flagged {
			want = "unresolved"
		}
		if metaString(r.edge.Metadata, "mount") != want {
			u := r.edge
			u.Metadata = cloneMeta(r.edge.Metadata)
			if want == "" {
				delete(u.Metadata, "mount")
			} else {
				u.Metadata["mount"] = want
			}
			res.MountUpdates = append(res.MountUpdates, u)
		}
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
		for _, rk := range joinable {
			sp := strings.IndexByte(rk.key, ' ')
			rMethod, rPath := rk.key[:sp], rk.key[sp+1:]
			if rMethod != method && rMethod != "ALL" {
				continue
			}
			cost, ok := matchSegments(strings.Split(strings.Trim(rPath, "/"), "/"), callSegs)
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
		for _, key := range matched {
			if key == c.TargetNode || seenJoin[c.TargetNode+"\x00"+key] {
				continue
			}
			seenJoin[c.TargetNode+"\x00"+key] = true
			res.Joins = append(res.Joins, Edge{
				SourceNode: c.TargetNode,
				TargetNode: key,
				Kind:       EdgeReconcile,
				SourceFile: c.SourceFile,
				Line:       c.Line,
				Language:   c.Language,
				Metadata:   map[string]any{"derived": ExpressMountMarker, "kind": "http_join"},
			})
		}
	}
	return res
}

func joinPath(prefix, path string) string {
	if p := prefix + path; p != "" {
		return p
	}
	return "/"
}

var (
	callerTemplateExpr = regexp.MustCompile("\\$\\{[^}]*\\}|<var:[^>]*>")
	callerOrigin       = regexp.MustCompile("^[a-zA-Z][a-zA-Z0-9+.-]*://[^/]*")
)

const wildcardSeg = "\x00"

// splitCallerURL normalizes an http_call url into path segments: query and
// fragment stripped, scheme+host stripped, a leading template-only segment
// (a base-URL variable) dropped, every template expression turned into a
// wildcard segment.
func splitCallerURL(url string) []string {
	if i := strings.IndexAny(url, "?#"); i >= 0 {
		url = url[:i]
	}
	url = callerOrigin.ReplaceAllString(url, "")
	url = callerTemplateExpr.ReplaceAllString(url, wildcardSeg)
	segs := strings.Split(strings.Trim(url, "/"), "/")
	if len(segs) > 1 && segs[0] == wildcardSeg {
		segs = segs[1:]
	}
	if len(segs) == 1 && (segs[0] == "" || segs[0] == wildcardSeg) {
		return nil
	}
	return segs
}

// matchSegments compares a route (":param" segments) with a caller and
// returns a mismatch cost so the caller can keep only the best routes: 0 for
// equal literals or param-vs-template, 1 for a param taking a literal, 2 for
// a template guessing at a static segment.
func matchSegments(route, caller []string) (int, bool) {
	if len(route) != len(caller) {
		return 0, false
	}
	cost := 0
	for i, rs := range route {
		param := strings.HasPrefix(rs, ":") || rs == "*"
		tmpl := strings.Contains(caller[i], wildcardSeg)
		switch {
		case param && tmpl, rs == caller[i]:
		case param:
			cost++
		case tmpl:
			cost += 2
		default:
			return 0, false
		}
	}
	return cost, true
}

func metaString(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

func metaBool(m map[string]any, k string) bool {
	b, _ := m[k].(bool)
	return b
}

func cloneMeta(m map[string]any) map[string]any {
	out := make(map[string]any, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	return out
}

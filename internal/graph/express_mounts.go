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
		c, ok := matchSegment(rs, caller[i])
		if !ok {
			return 0, false
		}
		cost += c
	}
	return cost, true
}

// matchSegment compares one route segment with one caller segment. A caller
// segment holding wildcards ("foo-${id}") must still agree with the route on
// the literal text around them: a pure wildcard guesses at a static segment
// (cost 2), a param swallows it (0, or 1 when the segment is mixed).
func matchSegment(rs, cs string) (int, bool) {
	param := strings.HasPrefix(rs, ":") || rs == "*"
	parts := strings.Split(cs, wildcardSeg)
	if len(parts) == 1 {
		switch {
		case rs == cs:
			return 0, true
		case param:
			return 1, true
		}
		return 0, false
	}
	pure := strings.Trim(cs, wildcardSeg) == ""
	if param {
		if pure {
			return 0, true
		}
		return 1, true
	}
	if !strings.HasPrefix(rs, parts[0]) {
		return 0, false
	}
	rest := rs[len(parts[0]):]
	for _, mid := range parts[1 : len(parts)-1] {
		i := strings.Index(rest, mid)
		if i < 0 {
			return 0, false
		}
		rest = rest[i+len(mid):]
	}
	if !strings.HasSuffix(rest, parts[len(parts)-1]) {
		return 0, false
	}
	return 2, true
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

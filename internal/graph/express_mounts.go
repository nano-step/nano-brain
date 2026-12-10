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

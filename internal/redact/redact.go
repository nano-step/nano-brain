// Package redact scrubs credential-shaped substrings from text before it
// leaves the process for external providers (embedding, summarization,
// reranking, LLM calls). It is an egress-only control (#660, option c):
// content stored in the local database is left untouched so search and
// retrieval stay lossless; only what a provider would receive is masked. The
// exception is a tool output that is stored shortened (harvest.cutToolOutput).
package redact

import "regexp"

type pattern struct {
	name        string
	re          *regexp.Regexp
	replacement string
}

// Ordered from most-specific/multi-line shapes to generic assignments. Each
// match is replaced with [REDACTED:<kind>] (or `key=[REDACTED]` for
// assignments, preserving the field name so surrounding text stays readable).
// Text often holds JSON or source code, so a token may follow an escape such as
// \n, where \b does not match, and quotes may have backslashes before them.
var patterns = []pattern{
	{
		"private-key",
		regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY( BLOCK)?-----[\s\S]*?-----END [A-Z0-9 ]*PRIVATE KEY( BLOCK)?-----`),
		"[REDACTED:private-key]",
	},
	{
		"jwt",
		regexp.MustCompile(`(?:\b|\\[nrt])eyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`),
		"[REDACTED:jwt]",
	},
	{
		"aws-key",
		regexp.MustCompile(`(?:\b|\\[nrt])(?:AKIA|ASIA)[0-9A-Z]{16}\b`),
		"[REDACTED:aws-key]",
	},
	{
		"github-token",
		regexp.MustCompile(`(?:\b|\\[nrt])(?:ghp|gho|ghu|ghs|ghr|ghc)_[A-Za-z0-9]{30,}\b|(?:\b|\\[nrt])github_pat_[A-Za-z0-9_]{22,}\b`),
		"[REDACTED:github-token]",
	},
	{
		"api-key",
		regexp.MustCompile(`(?:\b|\\[nrt])sk-(?:ant-|proj-|live-|test-|or-)?[A-Za-z0-9_-]{16,}\b|(?:\b|\\[nrt])(?:sk|rk|whsec)_(?:live|test)_[A-Za-z0-9]{12,}\b|(?:\b|\\[nrt])glpat-[A-Za-z0-9_-]{16,}\b|(?:\b|\\[nrt])hf_[A-Za-z0-9]{20,}\b|(?:\b|\\[nrt])xai-[A-Za-z0-9_-]{16,}\b|(?:\b|\\[nrt])npm_[A-Za-z0-9]{30,}\b|(?:\b|\\[nrt])pypi-[A-Za-z0-9_-]{16,}\b`),
		"[REDACTED:api-key]",
	},
	{
		"slack-token",
		regexp.MustCompile(`(?:\b|\\[nrt])xox[baprs]-[A-Za-z0-9-]{10,}\b|(?:\b|\\[nrt])xapp-[A-Za-z0-9-]{10,}\b`),
		"[REDACTED:slack-token]",
	},
	{
		"google-key",
		regexp.MustCompile(`(?:\b|\\[nrt])AIza[0-9A-Za-z_-]{30,}\b`),
		"[REDACTED:google-key]",
	},
	{
		"bearer",
		regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9._~+/=-]{12,}`),
		"[REDACTED:bearer]",
	},
	{
		// The \w* affixes catch prefixed env names (DB_PASSWORD,
		// OPENAI_API_KEY) and camelCase (apiKey, accessToken — (?i) covers
		// the casing). Quoted-value branches handle JSON/YAML
		// `"key": "value"` and multi-word quoted secrets. Shape-based
		// scrubbing can over-mask near-miss names (password_reset_url=...)
		// — acceptable: it only degrades provider input, never stored data.
		"secret-assignment",
		regexp.MustCompile(`(?i)(\w*(?:api[_-]?key|api[_-]?secret|api[_-]?token|secret[_-]?key|access[_-]?key|auth[_-]?token|access[_-]?token|refresh[_-]?token|client[_-]?secret|private[_-]?key|password|passwd|pgpass|secret|token)\w*)\\*["']?\s*[:=]\s*(?:\\*"[^"]{8,}"|\\*'[^']{8,}'|[^\s"',;$}\[]{8,})`),
		"${1}=[REDACTED]",
	},
}

// Scrub replaces credential-shaped substrings in text with stable
// [REDACTED:<kind>] markers. Non-secret content is returned unchanged.
func Scrub(text string) string {
	for _, p := range patterns {
		text = p.re.ReplaceAllString(text, p.replacement)
	}
	return text
}

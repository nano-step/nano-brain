package harvest

import (
	"bufio"
	"strings"
	"testing"
)

const piGoldenInput = `{"type":"message","timestamp":"2026-01-01T10:00:00Z","message":{"role":"system","content":"prompt"}}
{"type":"message","timestamp":"2026-01-01T10:00:01Z","message":{"role":"user","content":[{"type":"text","text":"first"},{"type":"text","text":"second"},{"type":"image"}]}}
{"type":"model_change","timestamp":"2026-01-01T10:00:02Z"}
{"type":"message","timestamp":"2026-01-01T10:00:03Z","message":{"role":"assistant","content":[{"type":"thinking","text":"hm"},{"type":"toolCall","name":"bash","arguments":{"b":2,"a":"ls"}}]}}
{"type":"message","timestamp":"2026-01-01T10:00:04Z","message":{"role":"toolResult","content":[{"type":"text","text":"  out  "}]}}
{"type":"message","timestamp":"2026-01-01T10:00:05Z","message":{"role":"user","content":"plain string"}}
`

const piGoldenText = "---\nsession_id: ses_golden\nsource: pi\nmessage_count: 5\ncreated_at: 2026-01-01T10:00:00Z\n---\n\n## human (2026-01-01T10:00:01Z)\n\nfirst\nsecond\n[image omitted]\n\n\n## assistant (2026-01-01T10:00:03Z)\n\n\nThinking:\nhm\n\nTool: bash\na: ls\nb: 2\n\n\n## tool result (2026-01-01T10:00:04Z)\n\nResult: out\n\n## human (2026-01-01T10:00:05Z)\n\n\n"

// Stored pi documents are compared by hash, so any change to this text rewrites
// every one of them.
func TestPiRenderedTextIsUnchanged(t *testing.T) {
	events, err := parsePiEvents(bufio.NewScanner(strings.NewReader(piGoldenInput)))
	if err != nil {
		t.Fatal(err)
	}
	if got := renderPiMarkdown("ses_golden", events); got != piGoldenText {
		t.Errorf("rendered text changed:\n%q\nwant:\n%q", got, piGoldenText)
	}
}

package harvest

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/rs/zerolog"
)

var piFormat = sessionFormat{
	source:      "pi",
	titlePrefix: "Pi",
	folders:     []string{""},
	header:      piHeader,
	render: func(scanner *bufio.Scanner, sessionID string, _ sessionHeader) (sessionBody, error) {
		events, err := parsePiEvents(scanner)
		if err != nil {
			return sessionBody{}, err
		}
		return sessionBody{markdown: renderPiMarkdown(sessionID, events), messages: len(events), started: firstEventTime(events)}, nil
	},
	subagent: folderSubagent,
}

// NewPiHarvester creates a new Pi session harvester.
func NewPiHarvester(db *sql.DB, logger zerolog.Logger, sessionDir string) *SessionFileHarvester {
	return newSessionFileHarvester(db, logger, sessionDir, piFormat)
}

// piSessionHeader is the header line of a pi or omp JSONL session file.
type piSessionHeader struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	Timestamp string `json:"timestamp"`
	Cwd       string `json:"cwd"`
}

// piHeader reads the first line. Other tools may keep JSONL files of their own
// under the session directory.
func piHeader(scanner *bufio.Scanner) (sessionHeader, bool, error) {
	if !scanner.Scan() {
		return sessionHeader{}, false, scanner.Err()
	}
	var line piSessionHeader
	err := json.Unmarshal(scanner.Bytes(), &line)
	if json.Valid(scanner.Bytes()) && line.Type != "session" {
		return sessionHeader{}, false, nil
	}
	return sessionHeader{id: line.ID, timestamp: line.Timestamp, cwd: line.Cwd}, true, err
}

func firstEventTime(events []piEvent) time.Time {
	for _, ev := range events {
		if t := parseSessionTimestamp(ev.Timestamp); !t.IsZero() {
			return t
		}
	}
	return time.Time{}
}

// piEvent is one subsequent line. Only type=="message" lines carry rendered
// content; "model_change"/"thinking_level_change" lines are metadata and are
// filtered out by parsePiEvents before rendering ever sees them.
type piEvent struct {
	Type      string    `json:"type"`
	Timestamp string    `json:"timestamp"`
	Message   piMessage `json:"message"`
}

// piMessage is the nested envelope on a type=="message" event. Role
// differentiation lives here, NOT on the top-level Type field: "user",
// "assistant", and "toolResult" are all distinct roles Pi actually emits —
// toolResult is not a sub-part of assistant content.
type piMessage struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

// piContentBlock is one element of a message's content array. Real Pi
// transcripts carry four block types: "text", "toolCall", "thinking", and
// "image" — a parser that only handles "text" silently drops roughly half of
// real transcript content (see openspec/changes/pi-session-harvesting/design.md).
type piContentBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`      // set when Type=="text" or "thinking"
	Name      string          `json:"name"`      // set when Type=="toolCall"
	Arguments json.RawMessage `json:"arguments"` // set when Type=="toolCall"
}

// parsePiEvents reads the remaining lines of a Pi session file (the header
// line must already have been consumed by the caller). A line that fails to
// parse as JSON is skipped — matching ClaudeCodeHarvester.parseJSONLFile's
// per-line-skip behavior exactly — the rest of the session still renders.
func parsePiEvents(scanner *bufio.Scanner) ([]piEvent, error) {
	var events []piEvent
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var ev piEvent
		if err := json.Unmarshal(line, &ev); err != nil {
			continue // skip malformed (or truncated) line, keep parsing
		}
		if ev.Type != "message" {
			continue // skip model_change/thinking_level_change
		}
		events = append(events, ev)
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return events, nil
}

// renderPiMarkdown renders Pi session events into a markdown document. Tool
// calls and tool results are rendered using the same "Tool: <name>" /
// "Result: <text>" line conventions renderClaudeCodeMarkdown already uses, so
// that StripClaude's existing compaction regexes apply unchanged (see
// pipeline.go's Source switch and design.md Decision 5).
func renderPiMarkdown(sessionID string, events []piEvent) string {
	return renderEventMarkdown("pi", sessionID, events)
}

func renderEventMarkdown(source, sessionID string, events []piEvent) string {
	var b strings.Builder

	var createdAt string
	for _, ev := range events {
		if ev.Timestamp != "" {
			createdAt = ev.Timestamp
			break
		}
	}

	b.WriteString("---\n")
	fmt.Fprintf(&b, "session_id: %s\n", sessionID)
	fmt.Fprintf(&b, "source: %s\n", source)
	fmt.Fprintf(&b, "message_count: %d\n", len(events))
	if createdAt != "" {
		fmt.Fprintf(&b, "created_at: %s\n", createdAt)
	}
	b.WriteString("---\n")

	for _, ev := range events {
		ts := ev.Timestamp
		switch ev.Message.Role {
		case "user", "assistant":
			label := "human"
			if ev.Message.Role == "assistant" {
				label = "assistant"
			}
			fmt.Fprintf(&b, "\n## %s (%s)\n\n", label, ts)
			b.WriteString(renderPiContent(ev.Message.Content))
			b.WriteString("\n")

		case "toolResult":
			fmt.Fprintf(&b, "\n## tool result (%s)\n\n", ts)
			if text := strings.TrimSpace(renderPiContent(ev.Message.Content)); text != "" {
				fmt.Fprintf(&b, "Result: %s\n", text)
			}
		}
	}

	return sanitizeText(b.String())
}

// renderPiContent renders one message's content blocks to markdown.
func renderPiContent(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var blocks []piContentBlock
	if err := json.Unmarshal(raw, &blocks); err != nil {
		return ""
	}
	var b strings.Builder
	for _, blk := range blocks {
		switch blk.Type {
		case "text":
			if blk.Text != "" {
				if b.Len() > 0 {
					b.WriteString("\n")
				}
				b.WriteString(blk.Text)
			}
		case "toolCall":
			fmt.Fprintf(&b, "\nTool: %s\n", blk.Name)
			if len(blk.Arguments) > 0 {
				var argMap map[string]interface{}
				if json.Unmarshal(blk.Arguments, &argMap) == nil && argMap != nil {
					keys := make([]string, 0, len(argMap))
					for k := range argMap {
						keys = append(keys, k)
					}
					sort.Strings(keys)
					for _, k := range keys {
						fmt.Fprintf(&b, "%s: %v\n", k, argMap[k])
					}
				}
			}
		case "thinking":
			if blk.Text != "" {
				fmt.Fprintf(&b, "\nThinking:\n%s\n", blk.Text)
			}
		case "image":
			b.WriteString("\n[image omitted]\n")
		}
	}
	return b.String()
}

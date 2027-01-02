package harvest

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/rs/zerolog"
)

// Messages between agents reach the rollout encrypted. The ciphertext cannot be
// read, so it would only cost embeddings.
var codexCiphertext = regexp.MustCompile(`gAAAA[A-Za-z0-9_-]{80,}=*`)

var codexFormat = sessionFormat{
	source:      "codex",
	titlePrefix: "Codex",
	// Compressed rollouts (.jsonl.zst) are not read. Their documents stay.
	folders: []string{"sessions", "archived_sessions"},
	header:  codexHeader,
	render:  renderCodex,
	subagent: func(_, _ string, header sessionHeader) (bool, string) {
		return header.subagent, header.parentID
	},
}

// NewCodexHarvester creates a harvester for the rollout files under codexHome.
func NewCodexHarvester(db *sql.DB, logger zerolog.Logger, codexHome string) *SessionFileHarvester {
	return newSessionFileHarvester(db, logger, codexHome, codexFormat)
}

type codexRecord struct {
	Timestamp string       `json:"timestamp"`
	Type      string       `json:"type"`
	Payload   codexPayload `json:"payload"`
}

// codexPayload holds the fields read from any record. Those whose JSON type
// varies between records stay raw.
type codexPayload struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Cwd       string          `json:"cwd"`
	Timestamp string          `json:"timestamp"`
	Source    json.RawMessage `json:"source"`
	Parent    string          `json:"parent_thread_id"`
	Git       struct {
		Branch string `json:"branch"`
	} `json:"git"`
	StartedAt float64         `json:"started_at"`
	Role      string          `json:"role"`
	Content   json.RawMessage `json:"content"`
	Name      string          `json:"name"`
	Arguments string          `json:"arguments"`
	Input     string          `json:"input"`
	Output    json.RawMessage `json:"output"`
}

func codexHeader(scanner *bufio.Scanner) (sessionHeader, bool, error) {
	if !scanner.Scan() {
		return sessionHeader{}, false, scanner.Err()
	}
	var line codexRecord
	err := json.Unmarshal(scanner.Bytes(), &line)
	if json.Valid(scanner.Bytes()) && line.Type != "session_meta" {
		return sessionHeader{}, false, nil
	}
	p := line.Payload
	header := sessionHeader{id: p.ID, timestamp: p.Timestamp, cwd: p.Cwd, branch: p.Git.Branch}
	// source is a string for a session the user started.
	var source struct {
		Subagent json.RawMessage `json:"subagent"`
	}
	if json.Unmarshal(p.Source, &source) == nil && source.Subagent != nil {
		header.subagent = true
		header.parentID = sanitizeID(p.Parent)
	}
	return header, true, err
}

// renderCodex renders the conversation records of a rollout in the "## role",
// "Tool:" and "Result:" form that StripClaude compacts.
func renderCodex(scanner *bufio.Scanner, sessionID string, header sessionHeader) (sessionBody, error) {
	var (
		body      strings.Builder
		count     int
		createdAt string
		// A forked rollout starts with a copy of the parent's records, marked
		// by a second session_meta. It is skipped up to the first turn that
		// started no earlier than this session.
		copied bool
		second = true
		// undated is set when a turn in the copy carries no start time.
		undated bool
	)
	start := parseSessionTimestamp(header.timestamp)
	add := func(ts, role, text string) {
		if text == "" {
			return
		}
		if createdAt == "" {
			createdAt = ts
		}
		count++
		fmt.Fprintf(&body, "\n## %s (%s)\n\n%s\n", role, ts, text)
	}

	for scanner.Scan() {
		var line codexRecord
		// A record with an unexpected field type still fills the other fields.
		err := json.Unmarshal(codexCiphertext.ReplaceAll(scanner.Bytes(), []byte("[encrypted]")), &line)
		if second {
			copied = line.Type == "session_meta"
			second = false
		}
		p := line.Payload
		if copied {
			turn := line.Type == "event_msg" && p.Type == "task_started"
			undated = undated || turn && p.StartedAt == 0
			copied = !turn || start.IsZero() || int64(p.StartedAt) < start.Unix()
			continue
		}
		if err != nil || line.Type != "response_item" {
			continue
		}
		ts := line.Timestamp
		switch p.Type {
		case "message":
			switch p.Role {
			case "user":
				add(ts, "human", codexText(p.Content, true))
			case "assistant":
				add(ts, "assistant", codexText(p.Content, false))
			}
		case "agent_message":
			// With an encrypted body only the routing header is readable.
			if !bytes.Contains(p.Content, []byte(`"encrypted_content"`)) {
				add(ts, "human", codexText(p.Content, false))
			}
		case "function_call", "custom_tool_call":
			add(ts, "assistant", "Tool: "+p.Name+"\n"+p.Arguments+p.Input)
		case "function_call_output", "custom_tool_call_output":
			var output string
			if json.Unmarshal(p.Output, &output) != nil {
				output = codexText(p.Output, false)
			}
			if output = strings.TrimSpace(output); output != "" {
				add(ts, "tool result", "Result: "+cutToolOutput(output))
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return sessionBody{}, err
	}

	md := fmt.Sprintf("---\nsession_id: %s\nsource: codex\nmessage_count: %d\ncreated_at: %s\n---\n", sessionID, count, createdAt)
	started, _ := time.Parse(time.RFC3339, createdAt)
	res := sessionBody{markdown: sanitizeText(md + body.String()), messages: count, started: started}
	if copied && (undated || start.IsZero()) {
		res.warning = "no own turn can be told apart from the copied history yet, nothing is stored"
	}
	return res, nil
}

// codexText joins the text blocks of a content or output array. Image and
// encrypted blocks carry none. In a user turn the blocks Codex injects are left
// out.
func codexText(raw json.RawMessage, userTurn bool) string {
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var texts []string
	for _, b := range blocks {
		if b.Type != "input_text" && b.Type != "output_text" || b.Text == "" {
			continue
		}
		if userTurn {
			start := strings.TrimLeftFunc(b.Text, unicode.IsSpace)
			if strings.HasPrefix(start, "# AGENTS.md instructions") || strings.HasPrefix(start, "<environment_context") {
				continue
			}
		}
		texts = append(texts, b.Text)
	}
	return strings.Join(texts, "\n")
}

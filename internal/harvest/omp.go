package harvest

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/rs/zerolog"
)

// ompHeaderLines is how far the session header is looked for: omp writes a
// title line before it.
const ompHeaderLines = 5

var ompFormat = sessionFormat{
	source:      "omp",
	titlePrefix: "Omp",
	folders:     []string{""},
	header:      ompHeader,
	render:      renderOmp,
	subagent:    folderSubagent,
}

// NewOmpHarvester creates a new omp session harvester.
func NewOmpHarvester(db *sql.DB, logger zerolog.Logger, sessionDir string) *SessionFileHarvester {
	return newSessionFileHarvester(db, logger, sessionDir, ompFormat)
}

func ompHeader(scanner *bufio.Scanner) (sessionHeader, bool, error) {
	for i := 0; i < ompHeaderLines && scanner.Scan(); i++ {
		var line piSessionHeader
		if json.Unmarshal(scanner.Bytes(), &line) == nil && line.Type == "session" {
			return sessionHeader{id: line.ID, timestamp: line.Timestamp, cwd: line.Cwd}, true, nil
		}
	}
	return sessionHeader{}, false, scanner.Err()
}

func textContent(text string) json.RawMessage {
	raw, _ := json.Marshal([]piContentBlock{{Type: "text", Text: text}})
	return raw
}

// renderOmp renders the same records as pi. It differs in keeping only the three
// conversation roles, in accepting content that is a plain string and in cutting
// long tool results.
func renderOmp(scanner *bufio.Scanner, sessionID string, _ sessionHeader) (sessionBody, error) {
	all, err := parsePiEvents(scanner)
	if err != nil {
		return sessionBody{}, err
	}
	var events []piEvent
	for _, ev := range all {
		switch ev.Message.Role {
		case "user", "assistant", "toolResult":
		default:
			continue
		}
		var text string
		if json.Unmarshal(ev.Message.Content, &text) == nil {
			ev.Message.Content = textContent(text)
		}
		if ev.Message.Role == "toolResult" {
			ev.Message.Content = textContent(cutToolOutput(strings.TrimSpace(renderPiContent(ev.Message.Content))))
		}
		events = append(events, ev)
	}
	return sessionBody{markdown: renderEventMarkdown("omp", sessionID, events), messages: len(events), started: firstEventTime(events)}, nil
}

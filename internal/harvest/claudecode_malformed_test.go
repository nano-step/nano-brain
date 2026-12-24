package harvest

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

// malformedPlaceholder builds the placeholder record a malformed transcript
// line becomes.
func malformedPlaceholder(line int) claudeCodeMessage {
	return claudeCodeMessage{Cwd: claudeUnattributedCwd, line: line, malformed: true}
}

func writeTranscriptBytes(t *testing.T, data []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func jsonlRecord(typ, cwd string) []byte {
	if cwd == "" {
		return []byte(`{"type":"` + typ + `","timestamp":"2026-01-01T10:00:00Z","message":{"role":"` + typ + `","content":"x"}}`)
	}
	return []byte(`{"type":"` + typ + `","cwd":"` + cwd + `","timestamp":"2026-01-01T10:00:00Z","message":{"role":"` + typ + `","content":"x"}}`)
}

func joinLines(parts ...[]byte) []byte {
	return bytes.Join(parts, []byte("\n"))
}

func isPlaceholder(m claudeCodeMessage) bool {
	return m.malformed && m.Cwd == claudeUnattributedCwd
}

func TestParseClaudeTranscriptPlaceholders(t *testing.T) {
	t.Run("malformed middle line becomes a placeholder with its line number", func(t *testing.T) {
		data := append(joinLines(jsonlRecord("user", "/a"), []byte("this is not json"), jsonlRecord("assistant", "/a")), '\n')
		msgs, err := parseClaudeTranscript(writeTranscriptBytes(t, data))
		if err != nil {
			t.Fatal(err)
		}
		if len(msgs) != 3 {
			t.Fatalf("msgs = %d, want 3 (record, placeholder, record)", len(msgs))
		}
		if !isPlaceholder(msgs[1]) || msgs[1].line != 2 {
			t.Fatalf("msgs[1] = %+v, want placeholder at line 2", msgs[1])
		}
		if msgs[0].malformed || msgs[2].malformed {
			t.Fatalf("valid records must not be placeholders: %+v", msgs)
		}
		if msgs[0].line != 1 || msgs[2].line != 3 {
			t.Fatalf("line numbers = %d, %d, want 1 and 3", msgs[0].line, msgs[2].line)
		}
	})

	t.Run("valid JSON without type becomes a placeholder", func(t *testing.T) {
		data := append(joinLines(jsonlRecord("user", "/a"), []byte(`{"cwd":"/a","timestamp":"2026-01-01T10:00:00Z"}`), jsonlRecord("assistant", "/a")), '\n')
		msgs, err := parseClaudeTranscript(writeTranscriptBytes(t, data))
		if err != nil {
			t.Fatal(err)
		}
		if len(msgs) != 3 || !isPlaceholder(msgs[1]) || msgs[1].line != 2 {
			t.Fatalf("msgs = %+v, want a placeholder at line 2", msgs)
		}
	})

	t.Run("raw 0xff line is a placeholder, 0xff inside a JSON string stays a record", func(t *testing.T) {
		badLine := []byte{'{', 0xff, '}'}
		ffInString := append([]byte(`{"type":"user","cwd":"/a","message":{"role":"user","content":"`), 0xff)
		ffInString = append(ffInString, []byte(`"}}`)...)
		data := append(joinLines(jsonlRecord("user", "/a"), badLine, ffInString), '\n')
		msgs, err := parseClaudeTranscript(writeTranscriptBytes(t, data))
		if err != nil {
			t.Fatal(err)
		}
		if len(msgs) != 3 {
			t.Fatalf("msgs = %d, want 3", len(msgs))
		}
		if !isPlaceholder(msgs[1]) || msgs[1].line != 2 {
			t.Fatalf("raw 0xff line: msgs[1] = %+v, want placeholder at line 2", msgs[1])
		}
		if msgs[2].malformed || msgs[2].Type != "user" {
			t.Fatalf("0xff inside a string must stay a record: %+v", msgs[2])
		}
	})

	t.Run("malformed line followed only by blank lines and a final newline is a placeholder", func(t *testing.T) {
		var buf bytes.Buffer
		buf.Write(jsonlRecord("user", "/a"))
		buf.WriteByte('\n')
		buf.WriteString("not json at all\n")
		buf.WriteString("\n\n")
		data := buf.Bytes()
		if data[len(data)-1] != '\n' {
			t.Fatal("fixture must end with a newline")
		}
		msgs, err := parseClaudeTranscript(writeTranscriptBytes(t, data))
		if err != nil {
			t.Fatal(err)
		}
		if len(msgs) != 2 || !isPlaceholder(msgs[1]) || msgs[1].line != 2 {
			t.Fatalf("msgs = %+v, want record + placeholder at line 2", msgs)
		}
	})

	t.Run("CRLF-terminated malformed line becomes a placeholder", func(t *testing.T) {
		var buf bytes.Buffer
		buf.Write(jsonlRecord("user", "/a"))
		buf.WriteString("\r\n")
		buf.WriteString("this is not json\r\n")
		buf.Write(jsonlRecord("assistant", "/a"))
		buf.WriteString("\r\n")
		msgs, err := parseClaudeTranscript(writeTranscriptBytes(t, buf.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		if len(msgs) != 3 {
			t.Fatalf("msgs = %d, want 3 (record, placeholder, record)", len(msgs))
		}
		if !isPlaceholder(msgs[1]) || msgs[1].line != 2 {
			t.Fatalf("msgs[1] = %+v, want placeholder at line 2", msgs[1])
		}
		if msgs[0].malformed || msgs[2].malformed || msgs[0].line != 1 || msgs[2].line != 3 {
			t.Fatalf("valid CRLF records must stay records at lines 1 and 3: %+v", msgs)
		}
	})

	t.Run("whitespace-only line is itself a failed line", func(t *testing.T) {
		data := []byte("bad\n \n" + string(jsonlRecord("user", "/a")) + "\n")
		msgs, err := parseClaudeTranscript(writeTranscriptBytes(t, data))
		if err != nil {
			t.Fatal(err)
		}
		if len(msgs) != 3 {
			t.Fatalf("msgs = %d, want 3 (placeholder, placeholder, record): %+v", len(msgs), msgs)
		}
		if !isPlaceholder(msgs[0]) || msgs[0].line != 1 {
			t.Fatalf("msgs[0] = %+v, want placeholder at line 1", msgs[0])
		}
		if !isPlaceholder(msgs[1]) || msgs[1].line != 2 {
			t.Fatalf("msgs[1] = %+v, want placeholder at line 2 for the whitespace-only line", msgs[1])
		}
		if msgs[2].malformed || msgs[2].line != 3 {
			t.Fatalf("msgs[2] = %+v, want the valid record at line 3", msgs[2])
		}
	})

	t.Run("whitespace-only tail committed by the final newline", func(t *testing.T) {
		msgs, err := parseClaudeTranscript(writeTranscriptBytes(t, []byte("bad\n \n")))
		if err != nil {
			t.Fatal(err)
		}
		if len(msgs) != 2 {
			t.Fatalf("msgs = %d, want 2 placeholders: %+v", len(msgs), msgs)
		}
		if !isPlaceholder(msgs[0]) || msgs[0].line != 1 || !isPlaceholder(msgs[1]) || msgs[1].line != 2 {
			t.Fatalf("msgs = %+v, want placeholders at lines 1 and 2", msgs)
		}
	})

	t.Run("malformed unterminated last line yields no placeholder", func(t *testing.T) {
		var buf bytes.Buffer
		buf.Write(jsonlRecord("user", "/a"))
		buf.WriteByte('\n')
		buf.WriteString(`{"type":"user","cwd":"/a","mess`)
		msgs, err := parseClaudeTranscript(writeTranscriptBytes(t, buf.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		if len(msgs) != 1 || msgs[0].malformed {
			t.Fatalf("msgs = %+v, want only the first record, no placeholder", msgs)
		}
	})

	t.Run("valid unterminated last line is kept as a record", func(t *testing.T) {
		var buf bytes.Buffer
		buf.Write(jsonlRecord("user", "/a"))
		buf.WriteByte('\n')
		buf.Write(jsonlRecord("assistant", "/a"))
		msgs, err := parseClaudeTranscript(writeTranscriptBytes(t, buf.Bytes()))
		if err != nil {
			t.Fatal(err)
		}
		if len(msgs) != 2 || msgs[1].Type != "assistant" {
			t.Fatalf("msgs = %+v, want both records", msgs)
		}
	})

	t.Run("parseJSONLFile on the same fixtures still skips bad lines with no placeholder", func(t *testing.T) {
		data := append(joinLines(jsonlRecord("user", "/a"), []byte("this is not json"), jsonlRecord("assistant", "/a")), '\n')
		msgs, err := parseJSONLFile(writeTranscriptBytes(t, data))
		if err != nil {
			t.Fatal(err)
		}
		if len(msgs) != 2 {
			t.Fatalf("parseJSONLFile msgs = %d, want 2 (bad line skipped)", len(msgs))
		}
		for _, m := range msgs {
			if m.malformed || m.Cwd == claudeUnattributedCwd {
				t.Fatalf("parseJSONLFile must never emit a placeholder: %+v", m)
			}
		}

		noType := append(joinLines(jsonlRecord("user", "/a"), []byte(`{"cwd":"/a"}`), jsonlRecord("assistant", "/a")), '\n')
		msgs, err = parseJSONLFile(writeTranscriptBytes(t, noType))
		if err != nil {
			t.Fatal(err)
		}
		if len(msgs) != 2 {
			t.Fatalf("parseJSONLFile no-type msgs = %d, want 2", len(msgs))
		}
	})
}

// A line over the limit counts as malformed: a placeholder at its own line
// number, a skipped line, or a strict failure.
func TestScanClaudeJSONLOversizedLine(t *testing.T) {
	oversized := bytes.Repeat([]byte("x"), 2*claudeMaxLineBytes+5)
	body := func(tail ...[]byte) []byte {
		return joinLines(append([][]byte{jsonlRecord("user", "/a"), oversized}, tail...)...)
	}
	for _, tc := range []struct {
		name  string
		data  []byte
		lines []int // of the parsed records
		bad   int   // line of the placeholder, 0 for none
	}{
		{"in the middle", body(jsonlRecord("assistant", "/a"), nil), []int{1, 2, 3}, 2},
		{"last and terminated", body(nil), []int{1, 2}, 2},
		{"last and still being written", body(), []int{1}, 0},
		{"exact multiple of the limit, still being written", body()[:len(body())-5], []int{1}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msgs, err := scanClaudeJSONL(bytes.NewReader(tc.data), parseBoundaries)
			if err != nil {
				t.Fatal(err)
			}
			if got := lines(msgs); !slices.Equal(got, tc.lines) {
				t.Fatalf("lines = %v, want %v", got, tc.lines)
			}
			for _, m := range msgs {
				if m.malformed != (m.line == tc.bad) {
					t.Fatalf("line %d: malformed = %v", m.line, m.malformed)
				}
			}
			lenient, err := scanClaudeJSONL(bytes.NewReader(tc.data), parseLenient)
			if err != nil || len(lenient) != len(tc.lines)-min(tc.bad, 1) {
				t.Fatalf("lenient = %d records, %v", len(lenient), err)
			}
			if _, err := scanClaudeJSONL(bytes.NewReader(tc.data), parseStrict); err == nil {
				t.Fatal("the strict parent parse must fail")
			}
		})
	}
}

// eofAppendReader wraps a file: the first time the underlying read would
// return io.EOF, it appends extra bytes to the file before returning EOF. It
// reproduces a writer finishing a line while the scanner is reading.
type eofAppendReader struct {
	f      *os.File
	append []byte
	done   bool
}

func (r *eofAppendReader) Read(p []byte) (int, error) {
	n, err := r.f.Read(p)
	if err == io.EOF && !r.done {
		r.done = true
		// The read offset is at the end of the file, so this appends.
		_, _ = r.f.Write(r.append)
	}
	return n, err
}

// A newline appended to the file after the scanner already read the partial
// final token must not turn it into a placeholder.
func TestParseClaudeTranscriptNoRaceOnLateNewline(t *testing.T) {
	path := writeTranscriptBytes(t, append(joinLines(jsonlRecord("user", "/a")), '\n'))
	// Append a partial final line with no terminator.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(`{"type":"user","cwd":"/a","mess`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	r := &eofAppendReader{f: f, append: []byte("\n")}
	msgs, err := scanClaudeJSONL(r, parseBoundaries)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range msgs {
		if m.malformed {
			t.Fatalf("the partial token must not become a placeholder even though the file now ends with a newline: %+v", msgs)
		}
	}
	if len(msgs) != 1 {
		t.Fatalf("msgs = %d, want only the first complete record", len(msgs))
	}
}

func TestPlanMalformedAtWorkspaceMove(t *testing.T) {
	attr, a, _, b, _ := twoWorkspaces(t)
	h := &ClaudeCodeHarvester{workspace: "A", workspacePath: a, attributor: attr}
	msgs := concat(
		recs(1, 6, a),
		[]claudeCodeMessage{malformedPlaceholder(7)},
		[]claudeCodeMessage{rec(8, "user", ""), rec(9, "assistant", "")},
		recs(10, 6, b),
	)
	plans, _ := h.planOwners("s", msgs)
	pa, pb := planFor(plans, "A"), planFor(plans, "B")
	if pa == nil || pb == nil {
		t.Fatalf("plans = %+v, want one for A and one for B", plans)
	}
	if got := lines(pa.msgs); !reflect.DeepEqual(got, []int{1, 2, 3, 4}) {
		t.Fatalf("A kept lines = %v, want 1..4 (nothing after the placeholder)", got)
	}
	if got := lines(pb.msgs); !reflect.DeepEqual(got, []int{12, 13, 14, 15}) {
		t.Fatalf("B kept lines = %v, want 12..15 (nothing from before the placeholder)", got)
	}
	for _, plan := range plans {
		for _, m := range plan.msgs {
			if m.malformed {
				t.Fatalf("placeholder must never reach a plan: %+v", plan)
			}
			if m.line == 8 || m.line == 9 {
				t.Fatalf("cwd-less records after the placeholder must stay unattributed: %+v", plan)
			}
		}
	}
}

func TestPlanMalformedInsideSingleOwnerRun(t *testing.T) {
	attr, a, _, _, _ := twoWorkspaces(t)
	h := &ClaudeCodeHarvester{workspace: "A", workspacePath: a, attributor: attr}
	msgs := concat(
		recs(1, 5, a),
		[]claudeCodeMessage{malformedPlaceholder(6)},
		recs(7, 5, a),
	)
	plans, _ := h.planOwners("s", msgs)
	if len(plans) != 1 {
		t.Fatalf("plans = %+v, want one segmented plan for A", plans)
	}
	pa := planFor(plans, "A")
	if got := lines(pa.msgs); !reflect.DeepEqual(got, []int{1, 2, 3, 9, 10, 11}) {
		t.Fatalf("A kept lines = %v, want [1 2 3 9 10 11] (K=2 drops each side)", got)
	}
	if pa.provenance == nil {
		t.Fatal("the plan must be segmented and carry provenance")
	}
	if len(pa.provenance.Segments) != 2 {
		t.Fatalf("segments = %d, want 2", len(pa.provenance.Segments))
	}
	dropped := 0
	for _, sp := range pa.provenance.Segments {
		dropped += sp.BoundaryDropped
	}
	if dropped != 4 {
		t.Fatalf("provenance drops = %d, want 4 (2 conversational on each side)", dropped)
	}
}

func TestPlanMalformedBeforeFirstCwd(t *testing.T) {
	attr, a, _, _, _ := twoWorkspaces(t)
	h := &ClaudeCodeHarvester{workspace: "A", workspacePath: a, attributor: attr}
	msgs := concat(
		[]claudeCodeMessage{rec(1, "user", ""), rec(2, "assistant", "")},
		[]claudeCodeMessage{malformedPlaceholder(3)},
		recs(4, 4, a),
	)
	plans, _ := h.planOwners("s", msgs)
	pa := planFor(plans, "A")
	if pa == nil {
		t.Fatalf("plans = %+v, want a plan for A", plans)
	}
	for _, m := range pa.msgs {
		if m.line <= 3 {
			t.Fatalf("leading cwd-less records before the placeholder must not be persisted: line %d in %+v", m.line, pa.msgs)
		}
	}
	if len(plans) != 1 {
		t.Fatalf("plans = %+v, want exactly one plan", plans)
	}
}

func TestPlanOwnersPlaceholderEdgeCases(t *testing.T) {
	attr, a, _, _, _ := twoWorkspaces(t)
	newH := func() *ClaudeCodeHarvester {
		return &ClaudeCodeHarvester{workspace: "A", workspacePath: a, attributor: attr}
	}

	t.Run("all placeholders gives nil", func(t *testing.T) {
		msgs := []claudeCodeMessage{malformedPlaceholder(1), malformedPlaceholder(2)}
		if plans, _ := newH().planOwners("s", msgs); len(plans) != 0 {
			t.Fatalf("plans = %+v, want none for an all-placeholder transcript", plans)
		}
	})

	t.Run("cwd-less records plus a placeholder gives nil", func(t *testing.T) {
		msgs := concat(recs(1, 3, ""), []claudeCodeMessage{malformedPlaceholder(4)})
		if plans, _ := newH().planOwners("s", msgs); len(plans) != 0 {
			t.Fatalf("plans = %+v, want fail-closed nil", plans)
		}
	})

	t.Run("cwd-less records without a placeholder keep the whole plan", func(t *testing.T) {
		msgs := recs(1, 3, "")
		plans, _ := newH().planOwners("s", msgs)
		if len(plans) != 1 || len(plans[0].msgs) != 3 || plans[0].provenance != nil {
			t.Fatalf("plans = %+v, want one whole plan of 3 records", plans)
		}
	})

	t.Run("legacy whole mode excludes placeholders", func(t *testing.T) {
		h := &ClaudeCodeHarvester{workspace: "A"}
		msgs := concat(recs(1, 2, ""), []claudeCodeMessage{malformedPlaceholder(3)}, recs(4, 2, ""))
		plans, _ := h.planOwners("s", msgs)
		if len(plans) != 1 {
			t.Fatalf("plans = %+v, want one whole plan", plans)
		}
		if len(plans[0].msgs) != 4 {
			t.Fatalf("whole plan msgs = %d, want 4 (placeholder excluded)", len(plans[0].msgs))
		}
		for _, m := range plans[0].msgs {
			if m.malformed {
				t.Fatal("legacy whole plan must not contain placeholders")
			}
		}
	})
}

func TestInheritParentCwdsSkipsPlaceholder(t *testing.T) {
	attr, a, _, _, _ := twoWorkspaces(t)
	h := &ClaudeCodeHarvester{workspace: "A", workspacePath: a, attributor: attr}
	parent := recs(1, 4, a)
	for i := range parent {
		parent[i].Timestamp = "2026-01-01T10:00:00Z"
	}
	child := []claudeCodeMessage{malformedPlaceholder(1), {}}
	got := h.inheritClaudeParentCwds(child, parent)
	if got[0].Cwd != claudeUnattributedCwd || !got[0].malformed {
		t.Fatalf("placeholder must keep the sentinel cwd, got %+v", got[0])
	}
	if got[1].Cwd != claudeUnattributedCwd {
		t.Fatalf("cwd-less child record after a placeholder must stay unattributed, got %q", got[1].Cwd)
	}
}

func TestInheritParentCwdsBlockedAfterPlaceholder(t *testing.T) {
	attr, a, _, b, _ := twoWorkspaces(t)
	h := &ClaudeCodeHarvester{workspace: "A", workspacePath: a, attributor: attr}
	parent := recs(1, 4, a)
	for i := range parent {
		parent[i].Timestamp = "2026-01-01T10:00:00Z"
	}
	child := concat(
		recs(1, 4, a),
		[]claudeCodeMessage{malformedPlaceholder(5)},
		recs(6, 4, ""),
		[]claudeCodeMessage{rec(10, "user", b)},
		recs(11, 1, ""),
	)
	got := h.inheritClaudeParentCwds(child, parent)
	for i := 5; i <= 8; i++ {
		if got[i].Cwd != claudeUnattributedCwd {
			t.Fatalf("record %d after the placeholder: cwd = %q, want the sentinel", i+1, got[i].Cwd)
		}
	}
	if got[10].Cwd != a {
		t.Fatalf("cwd-less record after a later real cwd must inherit the parent cwd %q again, got %q", a, got[10].Cwd)
	}
}

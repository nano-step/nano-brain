package harvest

import (
	"bufio"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nano-brain/nano-brain/internal/redact"
)

func jsonLine(v map[string]any) string {
	raw, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

// codexMeta builds a session header. parent is the top-level parent_thread_id.
func codexMeta(id, cwd string, source, git any, parent ...string) string {
	payload := map[string]any{"id": id, "cwd": cwd, "timestamp": "2026-01-01T10:00:00.900Z", "source": source, "git": git}
	if len(parent) > 0 {
		payload["parent_thread_id"] = parent[0]
	}
	return jsonLine(map[string]any{"type": "session_meta", "payload": payload})
}

func codexItem(payload map[string]any) string {
	return jsonLine(map[string]any{"type": "response_item", "timestamp": "2026-01-01T10:00:01Z", "payload": payload})
}

func codexMessage(role string, texts ...string) string {
	kind := "input_text"
	if role == "assistant" {
		kind = "output_text"
	}
	blocks := []map[string]any{}
	for _, text := range texts {
		blocks = append(blocks, map[string]any{"type": kind, "text": text})
	}
	return codexItem(map[string]any{"type": "message", "role": role, "content": blocks})
}

func codexTurnStarted(startedAt int64) string {
	return jsonLine(map[string]any{"type": "event_msg", "payload": map[string]any{"type": "task_started", "started_at": startedAt}})
}

func renderFixture(t *testing.T, format sessionFormat, lines ...string) (sessionHeader, sessionBody) {
	t.Helper()
	scanner := bufio.NewScanner(strings.NewReader(strings.Join(lines, "\n")))
	header, ok, err := format.header(scanner)
	if err != nil || !ok {
		t.Fatalf("header: ok=%v err=%v", ok, err)
	}
	body, err := format.render(scanner, header.id, header)
	if err != nil {
		t.Fatal(err)
	}
	return header, body
}

func TestCodexHeader(t *testing.T) {
	spawn := map[string]any{"subagent": map[string]any{"thread_spawn": map[string]any{}}}
	for name, tc := range map[string]struct {
		source, git    any
		subagent       bool
		parent, branch string
	}{
		"started by the user, null git": {"cli", nil, false, "", ""},
		"spawned subagent with branch":  {spawn, map[string]any{"branch": "feat/x"}, true, "parent", "feat/x"},
		"subagent as a plain string":    {map[string]any{"subagent": "review"}, nil, true, "parent", ""},
	} {
		t.Run(name, func(t *testing.T) {
			var parent []string
			if tc.parent != "" {
				parent = []string{tc.parent}
			}
			header, _ := renderFixture(t, codexFormat, codexMeta("c1", "/data/workspaces/example-app", tc.source, tc.git, parent...))
			if header.cwd != "/data/workspaces/example-app" || header.subagent != tc.subagent || header.parentID != tc.parent || header.branch != tc.branch {
				t.Errorf("header = %+v", header)
			}
		})
	}
}

func TestCodexHeader_OtherFirstLineIsNotASession(t *testing.T) {
	scanner := bufio.NewScanner(strings.NewReader(codexMessage("user", "hello")))
	if _, ok, err := codexHeader(scanner); ok || err != nil {
		t.Errorf("ok=%v err=%v, want the file passed over", ok, err)
	}
}

func TestCodexRender(t *testing.T) {
	secret := "gAAAA" + strings.Repeat("Ab1_-", 20) + "=="
	_, body := renderFixture(t, codexFormat,
		codexMeta("c1", "/data/workspaces/example-app", "cli", nil),
		codexMessage("developer", "DEVELOPER"),
		codexMessage("user", "# AGENTS.md instructions INJECTED", "\n<environment_context>INJECTED", "fix the bug", "# AGENTS.md is out of date"),
		codexItem(map[string]any{"type": "agent_message", "content": []map[string]any{{"type": "input_text", "text": "HEADER ONLY"}, {"type": "encrypted_content", "encrypted_content": secret}}}),
		codexItem(map[string]any{"type": "agent_message", "content": []map[string]any{{"type": "input_text", "text": "the answer"}}}),
		codexItem(map[string]any{"type": "reasoning", "content": []map[string]any{{"type": "input_text", "text": "REASONING"}}}),
		codexMessage("assistant", "on it"),
		codexItem(map[string]any{"type": "function_call", "name": "send_message", "arguments": `{"target":"w1","message":"` + secret + `"}`}),
		codexItem(map[string]any{"type": "function_call_output", "output": "string output " + secret}),
		codexItem(map[string]any{"type": "custom_tool_call", "name": "apply_patch", "input": "the patch"}),
		codexItem(map[string]any{"type": "custom_tool_call_output", "output": []map[string]any{{"type": "input_text", "text": "block output"}, {"type": "input_image"}}}),
		jsonLine(map[string]any{"type": "compacted", "payload": map[string]any{"message": "COMPACTED"}}),
	)
	const ts = "2026-01-01T10:00:01Z"
	want := "---\nsession_id: c1\nsource: codex\nmessage_count: 7\ncreated_at: " + ts + "\n---\n" +
		"\n## human (" + ts + ")\n\nfix the bug\n# AGENTS.md is out of date\n" +
		"\n## human (" + ts + ")\n\nthe answer\n" +
		"\n## assistant (" + ts + ")\n\non it\n" +
		"\n## assistant (" + ts + ")\n\nTool: send_message\n{\"target\":\"w1\",\"message\":\"[encrypted]\"}\n" +
		"\n## tool result (" + ts + ")\n\nResult: string output [encrypted]\n" +
		"\n## assistant (" + ts + ")\n\nTool: apply_patch\nthe patch\n" +
		"\n## tool result (" + ts + ")\n\nResult: block output\n"
	if body.markdown != want || body.messages != 7 {
		t.Errorf("messages=%d markdown:\n%q\nwant:\n%q", body.messages, body.markdown, want)
	}
}

// A forked rollout repeats the parent's records, task_started ones included.
func TestCodexRender_CopiedHistoryIsLeftOut(t *testing.T) {
	const second = 1767261600 // the header's 2026-01-01T10:00:00.900Z
	lines := []string{
		codexMeta("child", "/data/workspaces/example-app", "cli", nil),
		codexMeta("parent", "/data/workspaces/example-app", "cli", nil),
		codexMessage("user", "PARENTWORD"),
		codexTurnStarted(second - 1),
		codexMessage("assistant", "PARENTWORD"),
	}
	if _, body := renderFixture(t, codexFormat, lines...); body.messages != 0 {
		t.Errorf("before the first own turn: messages = %d, want 0", body.messages)
	}
	_, body := renderFixture(t, codexFormat, append(lines, codexTurnStarted(second), codexMessage("assistant", "own work"))...)
	if body.messages != 1 || !strings.Contains(body.markdown, "own work") || strings.Contains(body.markdown, "PARENTWORD") {
		t.Errorf("messages=%d markdown:\n%s", body.messages, body.markdown)
	}
}

func TestCodexRender_WarnsWhenTheCopyCannotBeEnded(t *testing.T) {
	meta := codexMeta("child", "/data/workspaces/example-app", "cli", nil)
	undatedTurn := jsonLine(map[string]any{"type": "event_msg", "payload": map[string]any{"type": "task_started"}})
	noTime := jsonLine(map[string]any{"type": "session_meta", "payload": map[string]any{"id": "child"}})
	copied := codexMessage("user", "PARENTWORD")
	for name, tc := range map[string]struct {
		lines []string
		warn  bool
	}{
		"no own turn yet":       {[]string{meta, meta, copied, codexTurnStarted(1)}, false},
		"turn without a time":   {[]string{meta, meta, copied, undatedTurn}, true},
		"header without a time": {[]string{noTime, meta, copied, codexTurnStarted(1)}, true},
		"not a fork":            {[]string{noTime, codexMessage("user", "hello")}, false},
	} {
		t.Run(name, func(t *testing.T) {
			_, body := renderFixture(t, codexFormat, tc.lines...)
			if (body.warning != "") != tc.warn || strings.Contains(body.markdown, "PARENTWORD") {
				t.Errorf("warning=%q markdown:\n%s", body.warning, body.markdown)
			}
		})
	}
}

func TestCodexRender_LongOutputIsCut(t *testing.T) {
	long := strings.Repeat("ệ", 1200)
	_, body := renderFixture(t, codexFormat,
		codexMeta("c1", "/data/workspaces/example-app", "cli", nil),
		codexItem(map[string]any{"type": "function_call_output", "output": long}),
		codexMessage("assistant", long),
	)
	if !strings.Contains(body.markdown, "\n[200 characters cut]\n") {
		t.Error("the tool output was not cut")
	}
	if !strings.Contains(body.markdown, long) {
		t.Error("an assistant message was cut")
	}
}

func TestOmpRender_LongToolResultIsCut(t *testing.T) {
	head, middle, tail := strings.Repeat("ệ", 700), strings.Repeat("ữ", 5), strings.Repeat("ạ", 300)
	_, body := renderFixture(t, ompFormat,
		piHeaderLine("o1", "2026-01-01T10:00:00Z", "/data/workspaces/example-app"),
		piMessageLineAny("2026-01-01T10:00:01Z", "toolResult", []map[string]any{piTextBlock("  " + head + middle + tail + "  ")}),
		piMessageLineAny("2026-01-01T10:00:02Z", "assistant", []map[string]any{piTextBlock(head + middle + tail)}),
	)
	if !strings.Contains(body.markdown, "Result: "+head+"\n[5 characters cut]\n"+tail+"\n") {
		t.Error("the tool result was not cut")
	}
	if !strings.Contains(body.markdown, head+middle+tail) {
		t.Error("an assistant message was cut")
	}
}

func TestCutToolOutput(t *testing.T) {
	// Each rune is several bytes, so a byte cut would split one.
	head, middle, tail := strings.Repeat("ệ", 700), strings.Repeat("ữ", 5), strings.Repeat("ạ", 300)
	want := head + "\n[5 characters cut]\n" + tail
	if got := cutToolOutput(head + middle + tail); got != want {
		t.Errorf("cut output = %q", got)
	}
	if whole := strings.Repeat("ế", 1000); cutToolOutput(whole) != whole {
		t.Error("an output of exactly the limit was cut")
	}
	if got := cutToolOutput("password=" + strings.Repeat("x", 2000)); got != "password=[REDACTED]" {
		t.Errorf("output that is short once scrubbed = %q", got)
	}
}

// Text is scrubbed only when it leaves for a provider, so rendering must not hide
// a secret from that step.
func TestRenderedSecretsAreStillScrubbed(t *testing.T) {
	pem := "-----BEGIN PRIVATE KEY-----\n" + strings.Repeat("KEYMATERIAL\n", 100) + "-----END PRIVATE KEY-----\n"
	token := "ghp_" + strings.Repeat("a1", 20)
	_, body := renderFixture(t, codexFormat,
		codexMeta("c1", "/data/workspaces/example-app", "cli", nil),
		codexItem(map[string]any{"type": "function_call_output", "output": pem + strings.Repeat("after ", 200)}),
		codexItem(map[string]any{"type": "function_call", "name": "shell", "arguments": jsonLine(map[string]any{"cmd": []string{"bash", "{\"password\": \"quotedsecret\"}\n" + token}})}),
		codexItem(map[string]any{"type": "function_call", "name": "login", "arguments": `{"password":"my long phrase"}`}),
		codexItem(map[string]any{"type": "custom_tool_call", "name": "exec", "input": `exec_command({cmd:"cat x\n` + token + `"})`}),
	)
	sent := redact.Scrub(body.markdown)
	for _, secret := range []string{"KEYMATERIAL", "quotedsecret", "my long phrase", token} {
		if strings.Contains(sent, secret) {
			t.Errorf("%s would be sent to a provider:\n%s", secret, sent)
		}
	}
}

func TestOmpRender(t *testing.T) {
	message := func(role string, content any) string {
		return piMessageLineAny("2026-01-01T10:00:01Z", role, content)
	}
	header, body := renderFixture(t, ompFormat,
		jsonLine(map[string]any{"type": "title", "title": "a title"}),
		piHeaderLine("o1", "2026-01-01T10:00:00Z", "/data/workspaces/example-app"),
		message("user", "a plain string"),
		message("developer", []map[string]any{piTextBlock("DEVELOPER")}),
		message("custom", "CUSTOM"),
		message("fileMention", nil),
		message("assistant", []map[string]any{piTextBlock("answer")}),
		message("toolResult", []map[string]any{piTextBlock("first line\nsecond line"), piTextBlock("second block")}),
	)
	const ts = "2026-01-01T10:00:01Z"
	want := "---\nsession_id: o1\nsource: omp\nmessage_count: 3\ncreated_at: " + ts + "\n---\n" +
		"\n## human (" + ts + ")\n\na plain string\n" +
		"\n## assistant (" + ts + ")\n\nanswer\n" +
		"\n## tool result (" + ts + ")\n\nResult: first line\nsecond line\nsecond block\n"
	if header.id != "o1" || body.markdown != want || body.messages != 3 {
		t.Errorf("header=%+v messages=%d markdown:\n%q", header, body.messages, body.markdown)
	}
}

func piMessageLineAny(ts, role string, content any) string {
	return jsonLine(map[string]any{"type": "message", "timestamp": ts, "message": map[string]any{"role": role, "content": content}})
}

package mcp_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	mcpsdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nano-brain/nano-brain/internal/mcp"
)

func TestNewMCPServer(t *testing.T) {
	s := mcp.NewMCPServer("1.0.0")
	if s == nil {
		t.Fatal("NewMCPServer returned nil")
	}
}

func TestNewSSEHandler(t *testing.T) {
	s := mcp.NewMCPServer("1.0.0")
	h := mcp.NewSSEHandler(s)
	if h == nil {
		t.Fatal("NewSSEHandler returned nil")
	}
}

func TestNewStreamableHTTPHandler(t *testing.T) {
	s := mcp.NewMCPServer("1.0.0")
	h := mcp.NewStreamableHTTPHandler(s)
	if h == nil {
		t.Fatal("NewStreamableHTTPHandler returned nil")
	}
}

func TestServerInstructions(t *testing.T) {
	session, _ := setupTestClient(t)
	res := session.InitializeResult()
	if res == nil {
		t.Fatal("no initialize result")
	}
	if res.Instructions != mcp.ServerInstructions {
		t.Errorf("initialize instructions = %q, want ServerInstructions", res.Instructions)
	}
	if mcp.ServerInstructions == "" {
		t.Fatal("ServerInstructions is empty")
	}
	first := mcp.ServerInstructions
	if i := strings.Index(first, "\n\n"); i >= 0 {
		first = first[:i]
	}
	if len(first) > 512 {
		t.Errorf("first paragraph is %d chars, want <= 512", len(first))
	}
	for _, want := range []string{"memory_workspaces_resolve", "memory_workspaces_list", "covered_by", "nano-brain init"} {
		if !strings.Contains(first, want) {
			t.Errorf("first paragraph missing %q", want)
		}
	}
}

func TestAddNotice(t *testing.T) {
	notice := ""
	server := mcp.NewMCPServer("test")
	mcp.AddNotice(server, func() string { return notice })
	instructions := func() string {
		t.Helper()
		ct, st := mcpsdk.NewInMemoryTransports()
		if _, err := server.Connect(context.Background(), st, nil); err != nil {
			t.Fatal(err)
		}
		session, err := mcpsdk.NewClient(&mcpsdk.Implementation{Name: "c", Version: "v0"}, nil).Connect(context.Background(), ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer session.Close()
		return session.InitializeResult().Instructions
	}
	for _, text := range []string{"", "update available", ""} {
		notice = text
		want := mcp.ServerInstructions
		if text != "" {
			want = text + "\n\n" + want
		}
		if got := instructions(); got != want {
			t.Errorf("notice %q: instructions = %q", text, got)
		}

		// The SDK client uses server/discover; older clients send initialize.
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(
			`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"c","version":"0"}}}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		rec := httptest.NewRecorder()
		mcp.NewStreamableHTTPHandler(server).ServeHTTP(rec, req)
		if got := strings.Contains(rec.Body.String(), "update available"); rec.Code != http.StatusOK || got != (text != "") {
			t.Errorf("notice %q: initialize returned %d %s", text, rec.Code, rec.Body)
		}
	}
}

func TestAgentTextNamesRegisteredTools(t *testing.T) {
	session, ctx := setupTestClient(t)
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	registered := make(map[string]bool, len(tools.Tools))
	for _, tool := range tools.Tools {
		registered[tool.Name] = true
	}
	for _, name := range regexp.MustCompile(`memory_[a-z_]+`).FindAllString(mcp.ServerInstructions+mcp.AgentsSnippet, -1) {
		if !registered[name] {
			t.Errorf("the agent text names %q, which is not a registered tool", name)
		}
	}
}

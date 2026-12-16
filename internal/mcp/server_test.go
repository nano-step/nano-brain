package mcp_test

import (
	"regexp"
	"strings"
	"testing"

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

func TestServerInstructionsNameRegisteredTools(t *testing.T) {
	session, ctx := setupTestClient(t)
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	registered := make(map[string]bool, len(tools.Tools))
	for _, tool := range tools.Tools {
		registered[tool.Name] = true
	}
	for _, name := range regexp.MustCompile(`memory_[a-z_]+`).FindAllString(mcp.ServerInstructions, -1) {
		if !registered[name] {
			t.Errorf("ServerInstructions names %q, which is not a registered tool", name)
		}
	}
}

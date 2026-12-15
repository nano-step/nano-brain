package main

import (
	"strings"
	"testing"
)

func TestCLIHelp_EveryTopic(t *testing.T) {
	for _, cmd := range dispatchedCommands {
		if _, ok := helpTopics[cmd]; !ok {
			t.Errorf("no help topic for dispatched command %q", cmd)
		}
	}
	for name, topic := range helpTopics {
		path := strings.Fields(name)
		if len(path) > 0 && path[0] != "help" {
			for _, args := range [][]string{
				append(append([]string{}, path...), "-h"),
				append(append([]string{}, path...), "--help"),
				append([]string{"help"}, path...),
			} {
				if got, ok := resolveHelp(args); !ok || got != name {
					t.Errorf("resolveHelp(%q) = %q, %v; want %q, true", args, got, ok, name)
				}
			}
		}
		want := "Usage: nano-brain " + name
		switch name {
		case "", "help":
			want = "Usage: nano-brain [command]"
		case "workspaces ls":
			want = "Usage: nano-brain workspaces list"
		case "workspaces rm":
			want = "Usage: nano-brain workspaces remove"
		}
		if out := captureStdout(t, topic.print); !strings.Contains(out, want) {
			t.Errorf("help %q output missing %q:\n%s", name, want, out)
		}
	}
}

func TestResolveHelp_ValuesAndLiterals(t *testing.T) {
	tests := []struct {
		args   string
		topic  string
		wanted bool
	}{
		{"query how --json --help", "query", true},
		{"query --workspace h -h", "query", true},
		{"query --workspace -h", "", false},
		{"query --workspace=h help", "", false},
		{"write text --tags --help", "", false},
		{"write -- --help", "", false},
		{"query -- -h", "", false},
		{"auth hash -- -h", "", false},
		{"init -- --help", "", false},
		{"logs -n -h", "", false},
		{"init --root -h", "", false},
		{"init -- opencode", "", false},
		{"init -- opencode -h", "init", true},
		{"collection add --name --help", "", false},
		{"collection --help add", "collection add", true},
		{"docker --json start -h", "docker start", true},
		{"collection add extra --help", "collection add", true},
		{"collection nope -h", "collection nope", true},
		{"help collection add --help", "collection add", true},
		{"help help", "help", true},
		{"help -h", "", true},
		{"help --help", "", true},
		{"help query extra", "query extra", true},
		{"nope --help", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.args, func(t *testing.T) {
			topic, wanted := resolveHelp(strings.Fields(tc.args))
			if wanted != tc.wanted || (wanted && topic != tc.topic) {
				t.Errorf("resolveHelp = %q, %v; want %q, %v", topic, wanted, tc.topic, tc.wanted)
			}
		})
	}
}

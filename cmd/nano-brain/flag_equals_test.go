package main

import (
	"reflect"
	"strings"
	"testing"
)

func TestSplitSubcommandEquals(t *testing.T) {
	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{"equals form", []string{"init", "--root=/tmp/foo"}, []string{"init", "--root", "/tmp/foo"}},
		{"separated form unchanged", []string{"init", "--root", "/tmp/foo"}, []string{"init", "--root", "/tmp/foo"}},
		{"value keeps inner equals", []string{"write", "--tags=a=b"}, []string{"write", "--tags", "a=b"}},
		{"empty value", []string{"init", "--workspace="}, []string{"init", "--workspace", ""}},
		{"after terminator untouched", []string{"write", "--workspace=abc", "--", "--root=/x"}, []string{"write", "--workspace", "abc", "--", "--root=/x"}},
		{"positional with equals", []string{"write", "a=b"}, []string{"write", "a=b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := splitSubcommandEquals(tt.in); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("splitSubcommandEquals(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// Regression test for #717: documented "--flag=value" invocations were
// rejected with "unknown flag: --flag=value".
func TestEqualsFormFlagsAccepted(t *testing.T) {
	home := t.TempDir()
	env := map[string]string{
		"HOME":              home,
		"NANO_BRAIN_SERVER": "http://127.0.0.1:1",
	}
	for _, args := range [][]string{
		{"init", "--root=/tmp/foo"},
		{"write", "--workspace=abc", "test"},
	} {
		_, stderr, _ := invokeCLI(t, env, args...)
		if strings.Contains(stderr, "unknown flag") {
			t.Errorf("%q rejected: %s", args, strings.TrimSpace(stderr))
		}
	}
}

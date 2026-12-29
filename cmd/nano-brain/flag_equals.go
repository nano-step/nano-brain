package main

import "strings"

// splitSubcommandEquals rewrites "--flag=value" arguments into the separated
// "--flag" "value" form that the hand-rolled subcommand parsers expect.
// Arguments after a "--" terminator are left untouched, since they are
// positional values (for example the content passed to `write -- ...`).
func splitSubcommandEquals(args []string) []string {
	out := make([]string, 0, len(args))
	for i, a := range args {
		if a == "--" {
			return append(out, args[i:]...)
		}
		if k, v, ok := strings.Cut(a, "="); ok && strings.HasPrefix(k, "--") && len(k) > 2 {
			out = append(out, k, v)
			continue
		}
		out = append(out, a)
	}
	return out
}

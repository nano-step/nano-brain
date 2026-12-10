package graph

import (
	"strings"

	gotreesitter "github.com/odvcencio/gotreesitter"
)

type importBinding struct {
	spec     string
	exported string
}

// expressImportSpecifiers maps every local binding created by an import or a
// require() declaration to its raw module specifier and exported name
// ("default" for a default import or a bare require, "" for a namespace).
func expressImportSpecifiers(root *gotreesitter.Node, lang *gotreesitter.Language, bt *gotreesitter.BoundTree, content []byte) map[string]importBinding {
	specs := make(map[string]importBinding)
	walkNodes(root, lang, "import_statement", func(n *gotreesitter.Node) {
		src := n.ChildByFieldName("source", lang)
		if src == nil {
			return
		}
		spec := strings.Trim(bt.NodeText(src), "\"'")
		for i := 0; i < int(n.ChildCount()); i++ {
			if c := n.Child(i); c != nil && c.Type(lang) == "import_clause" {
				forEachImportBinding(c, lang, content, func(local, exported string, _ bool) { specs[local] = importBinding{spec, exported} })
			}
		}
	})
	walkNodes(root, lang, "variable_declarator", func(n *gotreesitter.Node) {
		spec := expressRequireSpecifier(bt, n.ChildByFieldName("value", lang), lang)
		name := n.ChildByFieldName("name", lang)
		if spec == "" || name == nil {
			return
		}
		switch name.Type(lang) {
		case "identifier":
			specs[bt.NodeText(name)] = importBinding{spec, "default"}
		case "object_pattern":
			for i := 0; i < int(name.ChildCount()); i++ {
				c := name.Child(i)
				switch c.Type(lang) {
				case "shorthand_property_identifier_pattern":
					specs[bt.NodeText(c)] = importBinding{spec, bt.NodeText(c)}
				case "pair_pattern":
					key, v := c.ChildByFieldName("key", lang), c.ChildByFieldName("value", lang)
					if key != nil && v != nil && v.Type(lang) == "identifier" {
						specs[bt.NodeText(v)] = importBinding{spec, bt.NodeText(key)}
					}
				}
			}
		}
	})
	return specs
}

func expressRequireSpecifier(bt *gotreesitter.BoundTree, call *gotreesitter.Node, lang *gotreesitter.Language) string {
	if call == nil || call.Type(lang) != "call_expression" {
		return ""
	}
	fn := call.ChildByFieldName("function", lang)
	if fn == nil || bt.NodeText(fn) != "require" {
		return ""
	}
	arg := tsArgNode(call.ChildByFieldName("arguments", lang), lang, 0)
	if arg == nil || arg.Type(lang) != "string" {
		return ""
	}
	return strings.Trim(bt.NodeText(arg), "\"'")
}

// expressMountTarget classifies the router argument of a use(prefix, ..., X)
// call: a workspace-relative file when X is an imported/required module, or
// the local binding name when X is declared in the same file.
func expressMountTarget(bt *gotreesitter.BoundTree, args *gotreesitter.Node, lang *gotreesitter.Language, imports map[string]importBinding, ic ImportContext, relFile string) (file, local string) {
	last := tsArgNode(args, lang, tsCountArgs(args, lang)-1)
	if last == nil {
		return "", ""
	}
	spec := ""
	switch last.Type(lang) {
	case "identifier":
		name := bt.NodeText(last)
		b, ok := imports[name]
		if !ok {
			return "", name
		}
		spec = b.spec
	case "call_expression":
		spec = expressRequireSpecifier(bt, last, lang)
	}
	if spec == "" {
		return "", ""
	}
	if resolved := ResolveImportTarget(spec, relFile, ic.AliasMap, ic.Exists); resolved != spec {
		return resolved, ""
	}
	return "", ""
}

// expressHandlerRef returns the source-scoped "file::symbol" identity of a
// route handler given as a bare identifier: the module it is imported from, or
// the route file itself when it is declared locally. Member, call and inline
// handlers return "" and keep the bare name.
func expressHandlerRef(bt *gotreesitter.BoundTree, args *gotreesitter.Node, lang *gotreesitter.Language, imports map[string]importBinding, ic ImportContext, relFile string) string {
	last := tsArgNode(args, lang, tsCountArgs(args, lang)-1)
	if last == nil || last.Type(lang) != "identifier" {
		return ""
	}
	name := bt.NodeText(last)
	b, ok := imports[name]
	if !ok {
		return relFile + "::" + name
	}
	if b.exported == "" {
		return ""
	}
	if resolved := ResolveImportTarget(b.spec, relFile, ic.AliasMap, ic.Exists); resolved != b.spec {
		return resolved + "::" + b.exported
	}
	return ""
}

// expressRegistration describes one route or mount call for the per-file
// aggregate. Unlike the legacy http edge it keeps a root "/" path (as "") and
// dynamic mount prefixes, since mount composition needs both.
func expressRegistration(bt *gotreesitter.BoundTree, call, args *gotreesitter.Node, lang *gotreesitter.Language, method, receiver string, imports map[string]importBinding, ic ImportContext, relFile string, conditionals [][2]uint32) map[string]any {
	first := tsArgNode(args, lang, 0)
	if first == nil {
		return nil
	}
	path, literal := "", false
	if t := first.Type(lang); t == "string" || (t == "template_string" && !strings.Contains(bt.NodeText(first), "${")) {
		path, literal = cleanRoutePath(strings.Trim(bt.NodeText(first), "\"'`")), true
	}
	handler := tsExtractHandlerName(bt, call, lang, method, path)
	if method != "USE" {
		if !literal {
			return nil
		}
		reg := map[string]any{"type": "route", "method": method, "path": path, "receiver": receiver, "handler": handler}
		if ref := expressHandlerRef(bt, args, lang, imports, ic, relFile); IsCanonicalJSCallTarget(ref) {
			reg["handler_ref"] = ref
		}
		return reg
	}
	file, local := expressMountTarget(bt, args, lang, imports, ic, relFile)
	if file == "" && local == "" {
		return nil
	}
	reg := map[string]any{"type": "mount", "path": path, "receiver": receiver}
	if !literal && tsCountArgs(args, lang) > 1 {
		if !expressDynamicPrefixArg(first, lang) {
			return nil
		}
		reg["dynamic"] = true
	}
	if file != "" {
		reg["mount_file"] = file
	}
	if local != "" {
		reg["mount_local"] = local
	}
	if expressIsConditional(call, conditionals) {
		reg["conditional"] = true
	}
	return reg
}

// expressDynamicPrefixArg reports whether the first use() argument could be a
// mount prefix held in a variable (as opposed to a middleware call or inline
// function, which would make use(mw, handler) look like a dynamic mount).
func expressDynamicPrefixArg(arg *gotreesitter.Node, lang *gotreesitter.Language) bool {
	if arg == nil {
		return false
	}
	switch arg.Type(lang) {
	case "identifier", "member_expression", "template_string", "binary_expression":
		return true
	}
	return false
}

// expressConditionalRanges returns the byte ranges of every if/ternary in the
// file; a use() call inside one may not execute at runtime. Ranges are used
// instead of Parent() because the parent chain of statement blocks is cut.
func expressConditionalRanges(root *gotreesitter.Node, lang *gotreesitter.Language) [][2]uint32 {
	var ranges [][2]uint32
	for _, t := range []string{"if_statement", "ternary_expression"} {
		walkNodes(root, lang, t, func(n *gotreesitter.Node) {
			ranges = append(ranges, [2]uint32{n.StartByte(), n.EndByte()})
		})
	}
	return ranges
}

func expressIsConditional(n *gotreesitter.Node, ranges [][2]uint32) bool {
	for _, r := range ranges {
		if n.StartByte() >= r[0] && n.EndByte() <= r[1] {
			return true
		}
	}
	return false
}

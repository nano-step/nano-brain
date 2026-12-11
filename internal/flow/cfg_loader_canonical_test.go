package flow

import "testing"

func TestResolveHandlerNameKeepsCanonicalSymbol(t *testing.T) {
	for target, want := range map[string]string{
		"api/routes/items.js::getItem": "getItem",
		"ctrl.create":                  "create",
		"Ctrl#create":                  "Ctrl#create",
		"plain":                        "plain",
	} {
		if got := resolveHandlerName(target); got != want {
			t.Errorf("resolveHandlerName(%q) = %q, want %q", target, got, want)
		}
	}
}

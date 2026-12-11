package handlers

import "testing"

func TestHandlerSymbol(t *testing.T) {
	for target, want := range map[string]string{
		"api/routes/items.js::getItem": "getItem",
		"ctrl.create":                  "create",
		"plain":                        "plain",
	} {
		if got := handlerSymbol(target); got != want {
			t.Errorf("handlerSymbol(%q) = %q, want %q", target, got, want)
		}
	}
}

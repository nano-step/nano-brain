package handlers

import "testing"

func TestLaunchdService(t *testing.T) {
	for env, want := range map[string]string{
		"":                               "",
		"0":                              "",
		"application.com.apple.Terminal": "",
		"com.example.nano-brain":         "com.example.nano-brain",
	} {
		t.Setenv("XPC_SERVICE_NAME", env)
		if got := launchdService(); got != want {
			t.Errorf("XPC_SERVICE_NAME=%q: got %q, want %q", env, got, want)
		}
	}
}

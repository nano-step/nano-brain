package config

import "testing"

func TestUpdatesCheck(t *testing.T) {
	for env, want := range map[string]bool{"": true, "false": false, "true": true} {
		t.Run("env "+env, func(t *testing.T) {
			if env != "" {
				t.Setenv("NANO_BRAIN_UPDATES_CHECK", env)
			}
			cfg, err := Load("")
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Updates.Check != want {
				t.Errorf("updates.check = %v, want %v", cfg.Updates.Check, want)
			}
		})
	}
}

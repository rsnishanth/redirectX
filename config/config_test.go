package config

import "testing"

func TestLoadDefault(t *testing.T) {
	t.Setenv("PORT", "")
	if got := Load().Port; got != "8080" {
		t.Errorf("Port = %q, want 8080", got)
	}
}

func TestLoadFromEnv(t *testing.T) {
	t.Setenv("PORT", "9090")
	if got := Load().Port; got != "9090" {
		t.Errorf("Port = %q, want 9090", got)
	}
}

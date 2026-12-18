package config

import "testing"

func TestLoadDefault(t *testing.T) {
	t.Setenv("PORT", "")
	t.Setenv("BASE_URL", "")
	cfg := Load()
	if cfg.Port != "8080" {
		t.Errorf("Port = %q, want 8080", cfg.Port)
	}
	if cfg.BaseURL != "http://localhost:8080" {
		t.Errorf("BaseURL = %q, want http://localhost:8080", cfg.BaseURL)
	}
}

func TestLoadFromEnv(t *testing.T) {
	t.Setenv("PORT", "9090")
	t.Setenv("BASE_URL", "https://rx.example.com")
	cfg := Load()
	if cfg.Port != "9090" {
		t.Errorf("Port = %q, want 9090", cfg.Port)
	}
	if cfg.BaseURL != "https://rx.example.com" {
		t.Errorf("BaseURL = %q", cfg.BaseURL)
	}
}

func TestLoadBaseURLTrimsTrailingSlash(t *testing.T) {
	t.Setenv("BASE_URL", "https://rx.example.com/")
	if got := Load().BaseURL; got != "https://rx.example.com" {
		t.Errorf("BaseURL = %q", got)
	}
}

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

func TestLoadDatabaseURLDefaultsEmpty(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	if got := Load().DatabaseURL; got != "" {
		t.Errorf("DatabaseURL = %q, want empty", got)
	}
}

func TestLoadDatabaseURLFromEnv(t *testing.T) {
	t.Setenv("DATABASE_URL", "postgres://u:p@localhost:5432/d")
	if got := Load().DatabaseURL; got != "postgres://u:p@localhost:5432/d" {
		t.Errorf("DatabaseURL = %q", got)
	}
}

func TestLoadRedisURLDefaultsEmpty(t *testing.T) {
	t.Setenv("REDIS_URL", "")
	if got := Load().RedisURL; got != "" {
		t.Errorf("RedisURL = %q, want empty", got)
	}
}

func TestLoadRedisURLFromEnv(t *testing.T) {
	t.Setenv("REDIS_URL", "redis://localhost:6379/0")
	if got := Load().RedisURL; got != "redis://localhost:6379/0" {
		t.Errorf("RedisURL = %q", got)
	}
}

func TestLoadRateLimitDefault(t *testing.T) {
	t.Setenv("RATE_LIMIT_PER_MIN", "")
	if got := Load().RateLimitPerMin; got != 100 {
		t.Errorf("RateLimitPerMin = %d, want 100", got)
	}
}

func TestLoadRateLimitFromEnv(t *testing.T) {
	t.Setenv("RATE_LIMIT_PER_MIN", "250")
	if got := Load().RateLimitPerMin; got != 250 {
		t.Errorf("RateLimitPerMin = %d, want 250", got)
	}
}

func TestLoadRateLimitInvalidUsesDefault(t *testing.T) {
	t.Setenv("RATE_LIMIT_PER_MIN", "-5")
	if got := Load().RateLimitPerMin; got != 100 {
		t.Errorf("RateLimitPerMin = %d, want 100", got)
	}
}

func TestLoadTrustedProxies(t *testing.T) {
	t.Setenv("TRUSTED_PROXIES", "")
	if got := Load().TrustedProxies; len(got) != 0 {
		t.Errorf("default TrustedProxies = %v, want empty", got)
	}
	t.Setenv("TRUSTED_PROXIES", "10.0.0.1, 10.0.0.0/8")
	got := Load().TrustedProxies
	if len(got) != 2 || got[0] != "10.0.0.1" || got[1] != "10.0.0.0/8" {
		t.Errorf("TrustedProxies = %v", got)
	}
}

func TestLoadBaseURLTrimsTrailingSlash(t *testing.T) {
	t.Setenv("BASE_URL", "https://rx.example.com/")
	if got := Load().BaseURL; got != "https://rx.example.com" {
		t.Errorf("BaseURL = %q", got)
	}
}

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

func TestLoadDBConns(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		t.Setenv("DB_MAX_CONNS", "")
		t.Setenv("DB_MIN_CONNS", "")
		cfg := Load()
		if cfg.DBMaxConns != 25 {
			t.Errorf("DBMaxConns = %d, want 25", cfg.DBMaxConns)
		}
		if cfg.DBMinConns != 2 {
			t.Errorf("DBMinConns = %d, want 2", cfg.DBMinConns)
		}
	})

	t.Run("valid values", func(t *testing.T) {
		t.Setenv("DB_MAX_CONNS", "64")
		t.Setenv("DB_MIN_CONNS", "8")
		cfg := Load()
		if cfg.DBMaxConns != 64 {
			t.Errorf("DBMaxConns = %d, want 64", cfg.DBMaxConns)
		}
		if cfg.DBMinConns != 8 {
			t.Errorf("DBMinConns = %d, want 8", cfg.DBMinConns)
		}
	})

	for _, invalid := range []string{"0", "-1", "abc", "999999999999"} {
		t.Run("invalid_"+invalid, func(t *testing.T) {
			t.Setenv("DB_MAX_CONNS", invalid)
			t.Setenv("DB_MIN_CONNS", invalid)
			cfg := Load()
			if cfg.DBMaxConns != 25 {
				t.Errorf("DBMaxConns for %q = %d, want 25", invalid, cfg.DBMaxConns)
			}
			if cfg.DBMinConns != 2 {
				t.Errorf("DBMinConns for %q = %d, want 2", invalid, cfg.DBMinConns)
			}
		})
	}
}

func TestLoadWriteRateLimitPerMin(t *testing.T) {
	t.Run("default", func(t *testing.T) {
		t.Setenv("WRITE_RATE_LIMIT_PER_MIN", "")
		if got := Load().WriteRateLimitPerMin; got != 30 {
			t.Errorf("WriteRateLimitPerMin = %d, want 30", got)
		}
	})

	t.Run("valid", func(t *testing.T) {
		t.Setenv("WRITE_RATE_LIMIT_PER_MIN", "75")
		if got := Load().WriteRateLimitPerMin; got != 75 {
			t.Errorf("WriteRateLimitPerMin = %d, want 75", got)
		}
	})

	for _, invalid := range []string{"0", "-10", "nope"} {
		t.Run("invalid_"+invalid, func(t *testing.T) {
			t.Setenv("WRITE_RATE_LIMIT_PER_MIN", invalid)
			if got := Load().WriteRateLimitPerMin; got != 30 {
				t.Errorf("WriteRateLimitPerMin for %q = %d, want 30", invalid, got)
			}
		})
	}
}

func TestLoadRateLimitMaxClients(t *testing.T) {
	t.Run("default", func(t *testing.T) {
		t.Setenv("RATE_LIMIT_MAX_CLIENTS", "")
		if got := Load().RateLimitMaxClients; got != 100000 {
			t.Errorf("RateLimitMaxClients = %d, want 100000", got)
		}
	})

	t.Run("valid", func(t *testing.T) {
		t.Setenv("RATE_LIMIT_MAX_CLIENTS", "50000")
		if got := Load().RateLimitMaxClients; got != 50000 {
			t.Errorf("RateLimitMaxClients = %d, want 50000", got)
		}
	})

	for _, invalid := range []string{"0", "-1", "invalid"} {
		t.Run("invalid_"+invalid, func(t *testing.T) {
			t.Setenv("RATE_LIMIT_MAX_CLIENTS", invalid)
			if got := Load().RateLimitMaxClients; got != 100000 {
				t.Errorf("RateLimitMaxClients for %q = %d, want 100000", invalid, got)
			}
		})
	}
}

func TestLoadAPIKey(t *testing.T) {
	t.Setenv("API_KEY", "")
	if got := Load().APIKey; got != "" {
		t.Errorf("default APIKey = %q, want empty", got)
	}
	t.Setenv("API_KEY", "super-secret-token")
	if got := Load().APIKey; got != "super-secret-token" {
		t.Errorf("APIKey = %q, want super-secret-token", got)
	}
}

func TestLoadMetricsEnabled(t *testing.T) {
	cases := []struct {
		name string
		val  string
		want bool
	}{
		{name: "default empty", val: "", want: true},
		{name: "true lowercase", val: "true", want: true},
		{name: "one", val: "1", want: true},
		{name: "false lowercase", val: "false", want: false},
		{name: "false uppercase", val: "FALSE", want: false},
		{name: "false mixed case", val: "False", want: false},
		{name: "false with whitespace", val: " false ", want: false},
		{name: "zero", val: "0", want: false},
		{name: "unknown defaults true", val: "yes", want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("METRICS_ENABLED", tc.val)
			if got := Load().MetricsEnabled; got != tc.want {
				t.Errorf("MetricsEnabled for %q = %v, want %v", tc.val, got, tc.want)
			}
		})
	}
}

func TestLoadPprofAddr(t *testing.T) {
	t.Setenv("PPROF_ADDR", "")
	if got := Load().PprofAddr; got != "" {
		t.Errorf("default PprofAddr = %q, want empty", got)
	}
	t.Setenv("PPROF_ADDR", "127.0.0.1:6060")
	if got := Load().PprofAddr; got != "127.0.0.1:6060" {
		t.Errorf("PprofAddr = %q, want 127.0.0.1:6060", got)
	}
}

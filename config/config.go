// Package config loads application configuration from environment variables.
package config

import (
	"os"
	"strconv"
	"strings"
)

const (
	defaultPort               = "8080"
	defaultBaseURL            = "http://localhost:8080"
	defaultRateLimitMin       = 100
	defaultWriteRateLimitMin  = 30
	defaultRateLimitMaxClient = 100000
	defaultAnalyticsBuf       = 10000
	defaultDBMaxConns         = 25
	defaultDBMinConns         = 2
)

// Config holds runtime settings.
type Config struct {
	Port    string
	BaseURL string // public URL, no trailing slash

	DatabaseURL string // optional; empty means in-memory store
	DBMaxConns  int32  // max PostgreSQL pool connections
	DBMinConns  int32  // min PostgreSQL pool connections
	RedisURL    string // optional; empty means no cache

	RateLimitPerMin      int      // requests per minute per client
	WriteRateLimitPerMin int      // write requests per minute per client
	RateLimitMaxClients  int      // max tracked client buckets in memory
	TrustedProxies       []string // empty means client IP is the direct peer

	APIKey string // optional; empty disables API key auth

	IPHashSalt      string // salt for IP hashing; empty means analytics is off
	AnalyticsBuffer int    // click channel capacity

	MetricsEnabled bool   // whether Prometheus metrics endpoint is enabled
	PprofAddr      string // optional pprof/debug listen address
}

// Load reads configuration from the environment, applying defaults.
func Load() Config {
	port := os.Getenv("PORT")
	if port == "" {
		port = defaultPort
	}
	baseURL := os.Getenv("BASE_URL")
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	var proxies []string
	for _, p := range strings.Split(os.Getenv("TRUSTED_PROXIES"), ",") {
		if p = strings.TrimSpace(p); p != "" {
			proxies = append(proxies, p)
		}
	}
	return Config{
		Port:                 port,
		BaseURL:              strings.TrimRight(baseURL, "/"),
		DatabaseURL:          os.Getenv("DATABASE_URL"),
		DBMaxConns:           envPositiveInt32("DB_MAX_CONNS", defaultDBMaxConns),
		DBMinConns:           envPositiveInt32("DB_MIN_CONNS", defaultDBMinConns),
		RedisURL:             os.Getenv("REDIS_URL"),
		RateLimitPerMin:      envPositiveInt("RATE_LIMIT_PER_MIN", defaultRateLimitMin),
		WriteRateLimitPerMin: envPositiveInt("WRITE_RATE_LIMIT_PER_MIN", defaultWriteRateLimitMin),
		RateLimitMaxClients:  envPositiveInt("RATE_LIMIT_MAX_CLIENTS", defaultRateLimitMaxClient),
		TrustedProxies:       proxies,
		APIKey:               os.Getenv("API_KEY"),
		IPHashSalt:           os.Getenv("IP_HASH_SALT"),
		AnalyticsBuffer:      envPositiveInt("ANALYTICS_BUFFER", defaultAnalyticsBuf),
		MetricsEnabled:       envBoolDefaultTrue("METRICS_ENABLED"),
		PprofAddr:            os.Getenv("PPROF_ADDR"),
	}
}

// AnalyticsEnabled reports whether click analytics is on. It requires IP_HASH_SALT
// and a database, because clicks are stored in PostgreSQL.
func (c Config) AnalyticsEnabled() bool {
	return c.IPHashSalt != "" && c.DatabaseURL != ""
}

func envPositiveInt(key string, fallback int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil && n > 0 {
		return n
	}
	return fallback
}

func envPositiveInt32(key string, fallback int32) int32 {
	if n, err := strconv.ParseInt(os.Getenv(key), 10, 32); err == nil && n > 0 {
		return int32(n)
	}
	return fallback
}

func envBoolDefaultTrue(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "false", "0":
		return false
	default:
		return true
	}
}

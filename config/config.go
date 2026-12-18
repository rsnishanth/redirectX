// Package config loads application configuration from environment variables.
package config

import (
	"os"
	"strconv"
	"strings"
)

const (
	defaultPort         = "8080"
	defaultBaseURL      = "http://localhost:8080"
	defaultRateLimitMin = 100
	defaultAnalyticsBuf = 10000
)

// Config holds runtime settings.
type Config struct {
	Port    string
	BaseURL string // public URL, no trailing slash

	DatabaseURL string // optional; empty means in-memory store
	RedisURL    string // optional; empty means no cache

	RateLimitPerMin int      // requests per minute per client
	TrustedProxies  []string // empty means client IP is the direct peer

	IPHashSalt      string // salt for IP hashing; empty means analytics is off
	AnalyticsBuffer int    // click channel capacity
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
	rateLimit := defaultRateLimitMin
	if n, err := strconv.Atoi(os.Getenv("RATE_LIMIT_PER_MIN")); err == nil && n > 0 {
		rateLimit = n
	}
	var proxies []string
	for _, p := range strings.Split(os.Getenv("TRUSTED_PROXIES"), ",") {
		if p = strings.TrimSpace(p); p != "" {
			proxies = append(proxies, p)
		}
	}
	buf := defaultAnalyticsBuf
	if n, err := strconv.Atoi(os.Getenv("ANALYTICS_BUFFER")); err == nil && n > 0 {
		buf = n
	}
	return Config{
		Port:            port,
		BaseURL:         strings.TrimRight(baseURL, "/"),
		DatabaseURL:     os.Getenv("DATABASE_URL"),
		RedisURL:        os.Getenv("REDIS_URL"),
		RateLimitPerMin: rateLimit,
		TrustedProxies:  proxies,
		IPHashSalt:      os.Getenv("IP_HASH_SALT"),
		AnalyticsBuffer: buf,
	}
}

// AnalyticsEnabled reports whether click analytics is on. It requires IP_HASH_SALT
// and a database, because clicks are stored in PostgreSQL.
func (c Config) AnalyticsEnabled() bool {
	return c.IPHashSalt != "" && c.DatabaseURL != ""
}

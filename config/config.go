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
)

// Config holds runtime settings.
type Config struct {
	Port    string
	BaseURL string // public URL, no trailing slash

	DatabaseURL string // optional; empty means in-memory store
	RedisURL    string // optional; empty means no cache

	RateLimitPerMin int      // requests per minute per client
	TrustedProxies  []string // empty means client IP is the direct peer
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
	return Config{
		Port:            port,
		BaseURL:         strings.TrimRight(baseURL, "/"),
		DatabaseURL:     os.Getenv("DATABASE_URL"),
		RedisURL:        os.Getenv("REDIS_URL"),
		RateLimitPerMin: rateLimit,
		TrustedProxies:  proxies,
	}
}

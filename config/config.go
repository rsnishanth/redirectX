// Package config loads application configuration from environment variables.
package config

import (
	"os"
	"strings"
)

const (
	defaultPort    = "8080"
	defaultBaseURL = "http://localhost:8080"
)

// Config holds runtime settings.
type Config struct {
	Port    string
	BaseURL string // public URL, no trailing slash

	DatabaseURL string // optional; empty means in-memory store
	RedisURL    string // optional; empty means no cache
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
	return Config{Port: port, BaseURL: strings.TrimRight(baseURL, "/"), DatabaseURL: os.Getenv("DATABASE_URL"), RedisURL: os.Getenv("REDIS_URL")}
}

// Package config loads application configuration from environment variables.
package config

import "os"

const defaultPort = "8080"

// Config holds runtime settings.
type Config struct {
	Port string
}

// Load reads configuration from the environment, applying defaults.
func Load() Config {
	port := os.Getenv("PORT")
	if port == "" {
		port = defaultPort
	}
	return Config{Port: port}
}

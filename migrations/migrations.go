// Package migrations embeds the SQL migration files.
package migrations

import _ "embed"

// CreateLinks creates the links table. It is safe to run repeatedly.
//
//go:embed 001_create_links.sql
var CreateLinks string

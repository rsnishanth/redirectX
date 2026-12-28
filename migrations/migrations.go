// Package migrations embeds the SQL migration files.
package migrations

import (
	"embed"
	"fmt"
	"io/fs"
	"sort"
	"strings"
)

// Files embeds all SQL migration files.
//
//go:embed *.sql
var Files embed.FS

// Migration represents a single versioned SQL migration.
type Migration struct {
	Version string
	SQL     string
}

// List returns all embedded SQL migration files sorted ascending by filename.
func List() ([]Migration, error) {
	entries, err := fs.ReadDir(Files, ".")
	if err != nil {
		return nil, fmt.Errorf("migrations: read embedded dir: %w", err)
	}

	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		names = append(names, entry.Name())
	}
	sort.Strings(names)

	migs := make([]Migration, 0, len(names))
	for _, name := range names {
		data, err := fs.ReadFile(Files, name)
		if err != nil {
			return nil, fmt.Errorf("migrations: read %s: %w", name, err)
		}
		migs = append(migs, Migration{
			Version: name,
			SQL:     string(data),
		})
	}
	return migs, nil
}

package migrations

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"
)

//go:embed platform/*.sql tenant/*.sql
var embeddedFS embed.FS

var (
	// ErrInvalidMigrationFilename indicates a SQL migration file does not start with a numeric version prefix.
	ErrInvalidMigrationFilename = errors.New("invalid migration filename")
	// ErrDuplicateMigrationVersion indicates two migration files share the same version number.
	ErrDuplicateMigrationVersion = errors.New("duplicate migration version")
	// ErrEmptyMigrationSQL indicates a migration file has no executable Up SQL section.
	ErrEmptyMigrationSQL = errors.New("empty migration up SQL")
)

// Migration represents a single versioned SQL migration parsed from a Goose-formatted file.
type Migration struct {
	Version  int
	Name     string
	Filename string
	UpSQL    string
	DownSQL  string
}

// Platform returns all embedded platform schema migrations in deterministic ascending version order.
func Platform() ([]Migration, error) {
	return LoadFromFS(embeddedFS, "platform")
}

// Tenant returns all embedded per-tenant schema migrations in deterministic ascending version order.
func Tenant() ([]Migration, error) {
	return LoadFromFS(embeddedFS, "tenant")
}

// LoadFromFS reads and parses all *.sql migrations from dir within fsys in deterministic version order.
func LoadFromFS(fsys fs.FS, dir string) ([]Migration, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, fmt.Errorf("read migrations dir %q: %w", dir, err)
	}

	seenVersions := make(map[int]string)
	result := make([]Migration, 0, len(entries))

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}

		version, name, err := parseFilename(entry.Name())
		if err != nil {
			return nil, err
		}
		if prev, exists := seenVersions[version]; exists {
			return nil, fmt.Errorf("%w: version %d in %q and %q", ErrDuplicateMigrationVersion, version, prev, entry.Name())
		}
		seenVersions[version] = entry.Name()

		raw, err := fs.ReadFile(fsys, path.Join(dir, entry.Name()))
		if err != nil {
			return nil, fmt.Errorf("read migration %q: %w", entry.Name(), err)
		}

		upSQL, downSQL := ParseGooseSQL(string(raw))
		if strings.TrimSpace(upSQL) == "" {
			return nil, fmt.Errorf("%w: %q", ErrEmptyMigrationSQL, entry.Name())
		}

		result = append(result, Migration{
			Version:  version,
			Name:     name,
			Filename: entry.Name(),
			UpSQL:    upSQL,
			DownSQL:  downSQL,
		})
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i].Version < result[j].Version
	})

	return result, nil
}

// LatestVersion returns the highest migration version in the slice, or 0 if empty.
func LatestVersion(migs []Migration) int {
	latest := 0
	for _, m := range migs {
		if m.Version > latest {
			latest = m.Version
		}
	}
	return latest
}

// ParseGooseSQL splits a Goose-annotated SQL file into its Up and Down sections.
// Directive lines (-- +goose ...) are stripped cleanly while preserving SQL statements.
func ParseGooseSQL(content string) (upSQL string, downSQL string) {
	var upLines []string
	var downLines []string
	section := "none"

	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "-- +goose") {
			directive := strings.TrimSpace(strings.TrimPrefix(trimmed, "-- +goose"))
			switch {
			case strings.EqualFold(directive, "Up"):
				section = "up"
			case strings.EqualFold(directive, "Down"):
				section = "down"
			}
			continue
		}

		switch section {
		case "up":
			upLines = append(upLines, line)
		case "down":
			downLines = append(downLines, line)
		}
	}

	return strings.TrimSpace(strings.Join(upLines, "\n")), strings.TrimSpace(strings.Join(downLines, "\n"))
}

func parseFilename(filename string) (int, string, error) {
	base := strings.TrimSuffix(filename, ".sql")
	idx := strings.IndexByte(base, '_')
	if idx <= 0 || idx == len(base)-1 {
		return 0, "", fmt.Errorf("%w: %q (expected <version>_<name>.sql)", ErrInvalidMigrationFilename, filename)
	}

	versionStr := base[:idx]
	name := base[idx+1:]
	version, err := strconv.Atoi(versionStr)
	if err != nil || version <= 0 {
		return 0, "", fmt.Errorf("%w: %q (version must be positive integer)", ErrInvalidMigrationFilename, filename)
	}

	return version, name, nil
}

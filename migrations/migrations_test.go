package migrations

import (
	"errors"
	"strings"
	"testing"
	"testing/fstest"
)

func TestEmbeddedPlatformMigrations(t *testing.T) {
	migs, err := Platform()
	if err != nil {
		t.Fatalf("Platform() error: %v", err)
	}
	if len(migs) < 3 {
		t.Fatalf("expected at least 3 platform migrations, got %d", len(migs))
	}

	for i, m := range migs {
		wantVersion := i + 1
		if m.Version != wantVersion {
			t.Errorf("migration[%d].Version = %d, want %d (%s)", i, m.Version, wantVersion, m.Filename)
		}
		if strings.TrimSpace(m.UpSQL) == "" {
			t.Errorf("migration %s has empty UpSQL", m.Filename)
		}
		if strings.TrimSpace(m.DownSQL) == "" {
			t.Errorf("migration %s has empty DownSQL", m.Filename)
		}
	}

	if !strings.Contains(migs[2].UpSQL, "platform.tenant_provisioning_runs") {
		t.Errorf("expected migration 3 to create platform.tenant_provisioning_runs")
	}
	if !strings.Contains(migs[2].UpSQL, "platform.schema_migrations") {
		t.Errorf("expected migration 3 to create platform.schema_migrations")
	}
	if LatestVersion(migs) != len(migs) {
		t.Errorf("LatestVersion = %d, want %d", LatestVersion(migs), len(migs))
	}
}

func TestEmbeddedTenantMigrations(t *testing.T) {
	migs, err := Tenant()
	if err != nil {
		t.Fatalf("Tenant() error: %v", err)
	}
	if len(migs) < 2 {
		t.Fatalf("expected at least 2 tenant migrations, got %d", len(migs))
	}

	for i, m := range migs {
		wantVersion := i + 1
		if m.Version != wantVersion {
			t.Errorf("tenant migration[%d].Version = %d, want %d (%s)", i, m.Version, wantVersion, m.Filename)
		}
		if strings.TrimSpace(m.UpSQL) == "" {
			t.Errorf("tenant migration %s has empty UpSQL", m.Filename)
		}
	}
}

func TestLoadFromFSErrors(t *testing.T) {
	t.Run("duplicate versions", func(t *testing.T) {
		fsys := fstest.MapFS{
			"platform/00001_first.sql":  {Data: []byte("-- +goose Up\nSELECT 1;")},
			"platform/00001_second.sql": {Data: []byte("-- +goose Up\nSELECT 2;")},
		}
		_, err := LoadFromFS(fsys, "platform")
		if !errors.Is(err, ErrDuplicateMigrationVersion) {
			t.Fatalf("expected ErrDuplicateMigrationVersion, got %v", err)
		}
	})

	t.Run("invalid filename", func(t *testing.T) {
		fsys := fstest.MapFS{
			"platform/badname.sql": {Data: []byte("-- +goose Up\nSELECT 1;")},
		}
		_, err := LoadFromFS(fsys, "platform")
		if !errors.Is(err, ErrInvalidMigrationFilename) {
			t.Fatalf("expected ErrInvalidMigrationFilename, got %v", err)
		}
	})

	t.Run("empty up sql", func(t *testing.T) {
		fsys := fstest.MapFS{
			"platform/00001_empty.sql": {Data: []byte("-- +goose Down\nDROP TABLE foo;")},
		}
		_, err := LoadFromFS(fsys, "platform")
		if !errors.Is(err, ErrEmptyMigrationSQL) {
			t.Fatalf("expected ErrEmptyMigrationSQL, got %v", err)
		}
	})
}

func TestParseGooseSQL(t *testing.T) {
	raw := "-- +goose Up\n-- +goose StatementBegin\nCREATE TABLE a (id INT);\n-- +goose StatementEnd\n\n-- +goose Down\nDROP TABLE a;\n"
	up, down := ParseGooseSQL(raw)
	if up != "CREATE TABLE a (id INT);" {
		t.Errorf("unexpected up SQL: %q", up)
	}
	if down != "DROP TABLE a;" {
		t.Errorf("unexpected down SQL: %q", down)
	}
}

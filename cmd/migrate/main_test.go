package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
)

func TestCLIValidationAndOfflineDryRun(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	t.Run("missing subcommand", func(t *testing.T) {
		err := run(context.Background(), nil, nil, &bytes.Buffer{}, logger)
		if err == nil {
			t.Fatal("expected error for missing subcommand")
		}
	})

	t.Run("unknown subcommand", func(t *testing.T) {
		err := run(context.Background(), []string{"nuke"}, nil, &bytes.Buffer{}, logger)
		if err == nil {
			t.Fatal("expected error for unknown subcommand")
		}
	})

	t.Run("offline dry-run up", func(t *testing.T) {
		var out bytes.Buffer
		if err := run(context.Background(), []string{"up", "--dry-run"}, nil, &out, logger); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var resp map[string]any
		if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
			t.Fatalf("invalid json output: %v", err)
		}
		if resp["command"] != "up" || resp["dry_run"] != true {
			t.Errorf("unexpected response: %+v", resp)
		}
	})

	t.Run("global dry-run flag before subcommand", func(t *testing.T) {
		var out bytes.Buffer
		if err := run(context.Background(), []string{"--dry-run", "platform-up"}, nil, &out, logger); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out.String(), `"platform-up"`) {
			t.Errorf("expected platform-up in output: %s", out.String())
		}
	})

	t.Run("offline status", func(t *testing.T) {
		var out bytes.Buffer
		if err := run(context.Background(), []string{"status"}, nil, &out, logger); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if !strings.Contains(out.String(), `"platform_target_version"`) {
			t.Errorf("expected platform_target_version in output: %s", out.String())
		}
	})

	t.Run("provision requires org-id", func(t *testing.T) {
		err := run(context.Background(), []string{"provision", "--dry-run"}, nil, &bytes.Buffer{}, logger)
		if err == nil {
			t.Fatal("expected error when --org-id is omitted")
		}
	})

	t.Run("provision rejects invalid schema", func(t *testing.T) {
		err := run(context.Background(), []string{"provision", "--org-id", "01945c1a-7b2e-7000-8a11-123456789abc", "--schema", "public", "--dry-run"}, nil, &bytes.Buffer{}, logger)
		if err == nil {
			t.Fatal("expected error for invalid schema name")
		}
	})

	t.Run("provision dry-run generates immutable schema", func(t *testing.T) {
		var out bytes.Buffer
		err := run(context.Background(), []string{"provision", "--org-id", "01945c1a-7b2e-7000-8a11-123456789abc", "--dry-run"}, nil, &out, logger)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var resp map[string]any
		if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
			t.Fatalf("invalid json output: %v", err)
		}
		schema, _ := resp["schema_name"].(string)
		if err := tenant.ValidateSchemaName(schema); err != nil {
			t.Errorf("expected valid generated schema, got %q (%v)", schema, err)
		}
	})
}

func TestIsDryRunArgs(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{[]string{"up"}, false},
		{[]string{"up", "--dry-run"}, true},
		{[]string{"--dry-run", "platform-up"}, true},
		{[]string{"provision", "-dry-run=true", "--org-id", "abc"}, true},
		{[]string{"provision", "--dry-run=false", "--org-id", "abc"}, false},
		{nil, false},
	}

	for _, tc := range cases {
		if got := isDryRunArgs(tc.args); got != tc.want {
			t.Errorf("isDryRunArgs(%v) = %v, want %v", tc.args, got, tc.want)
		}
	}
}

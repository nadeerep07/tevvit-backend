package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/tevvit/tevvit-backend/internal/config"
	"github.com/tevvit/tevvit-backend/internal/platform/tenant"
	"github.com/tevvit/tevvit-backend/migrations"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("migrator configuration validation failed", "error", err)
		os.Exit(1)
	}

	ctx := context.Background()
	args := os.Args[1:]

	var starter tenant.TxStarter
	if !isDryRunArgs(args) && strings.TrimSpace(cfg.DatabaseURL) != "" {
		db, err := tenant.OpenPostgresPool(ctx, cfg.DatabaseURL)
		if err != nil {
			logger.Error("failed to initialize PostgreSQL connection", "error", err)
			os.Exit(1)
		}
		defer db.Close()

		starter, err = tenant.NewSQLTxStarter(db)
		if err != nil {
			logger.Error("failed to create transaction starter", "error", err)
			os.Exit(1)
		}
	}

	if err := run(ctx, args, starter, os.Stdout, logger); err != nil {
		logger.Error("migrator command failed", "error", err)
		os.Exit(1)
	}
}

func isDryRunArgs(args []string) bool {
	for _, arg := range args {
		switch arg {
		case "--dry-run", "-dry-run", "--dry-run=true", "-dry-run=true":
			return true
		}
	}
	return false
}

func run(ctx context.Context, args []string, starter tenant.TxStarter, stdout io.Writer, logger *slog.Logger) error {
	if logger == nil {
		logger = slog.New(slog.NewJSONHandler(io.Discard, nil))
	}
	if stdout == nil {
		stdout = io.Discard
	}

	// Support optional global --dry-run before subcommand as well as after subcommand.
	globalDryRun := false
	filtered := make([]string, 0, len(args))
	cmdSeen := false
	for _, arg := range args {
		if !cmdSeen && (arg == "--dry-run" || arg == "-dry-run") {
			globalDryRun = true
			continue
		}
		if !strings.HasPrefix(arg, "-") {
			cmdSeen = true
		}
		filtered = append(filtered, arg)
	}

	if len(filtered) == 0 {
		return errors.New("missing subcommand: expected one of up, platform-up, tenants-up, provision, status")
	}

	subcmd := filtered[0]
	subArgs := filtered[1:]

	switch subcmd {
	case "up":
		return runUp(ctx, subArgs, globalDryRun, starter, stdout, logger)
	case "platform-up":
		return runPlatformUp(ctx, subArgs, globalDryRun, starter, stdout, logger)
	case "tenants-up":
		return runTenantsUp(ctx, subArgs, globalDryRun, starter, stdout, logger)
	case "provision":
		return runProvision(ctx, subArgs, globalDryRun, starter, stdout, logger)
	case "status":
		return runStatus(ctx, subArgs, starter, stdout, logger)
	default:
		return fmt.Errorf("unknown subcommand %q: expected one of up, platform-up, tenants-up, provision, status", subcmd)
	}
}

func runUp(ctx context.Context, args []string, globalDryRun bool, starter tenant.TxStarter, stdout io.Writer, logger *slog.Logger) error {
	fs := flag.NewFlagSet("up", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dryRun := fs.Bool("dry-run", globalDryRun, "preview pending platform and tenant migrations without executing DDL")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if starter == nil {
		if *dryRun {
			return writeOfflineDryRunPlan("up", stdout, logger)
		}
		return errors.New("DATABASE_URL is required to execute 'up' without --dry-run")
	}

	migrator, err := tenant.NewFleetMigrator(starter, tenant.FleetMigratorConfig{Logger: logger})
	if err != nil {
		return err
	}

	platReport, fleetReport, err := migrator.MigrateAll(ctx, *dryRun)
	_ = writeJSON(stdout, map[string]any{
		"command":  "up",
		"dry_run":  *dryRun,
		"platform": platReport,
		"tenants":  fleetReport,
	})
	return err
}

func runPlatformUp(ctx context.Context, args []string, globalDryRun bool, starter tenant.TxStarter, stdout io.Writer, logger *slog.Logger) error {
	fs := flag.NewFlagSet("platform-up", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dryRun := fs.Bool("dry-run", globalDryRun, "preview pending platform migrations without executing DDL")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if starter == nil {
		if *dryRun {
			return writeOfflineDryRunPlan("platform-up", stdout, logger)
		}
		return errors.New("DATABASE_URL is required to execute 'platform-up' without --dry-run")
	}

	migrator, err := tenant.NewFleetMigrator(starter, tenant.FleetMigratorConfig{Logger: logger})
	if err != nil {
		return err
	}

	report, err := migrator.MigratePlatform(ctx, *dryRun)
	_ = writeJSON(stdout, map[string]any{
		"command":  "platform-up",
		"dry_run":  *dryRun,
		"platform": report,
	})
	return err
}

func runTenantsUp(ctx context.Context, args []string, globalDryRun bool, starter tenant.TxStarter, stdout io.Writer, logger *slog.Logger) error {
	fs := flag.NewFlagSet("tenants-up", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	dryRun := fs.Bool("dry-run", globalDryRun, "preview pending tenant migrations without executing DDL")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if starter == nil {
		if *dryRun {
			return writeOfflineDryRunPlan("tenants-up", stdout, logger)
		}
		return errors.New("DATABASE_URL is required to execute 'tenants-up' without --dry-run")
	}

	migrator, err := tenant.NewFleetMigrator(starter, tenant.FleetMigratorConfig{Logger: logger})
	if err != nil {
		return err
	}

	report, err := migrator.MigrateTenants(ctx, *dryRun)
	_ = writeJSON(stdout, map[string]any{
		"command": "tenants-up",
		"dry_run": *dryRun,
		"tenants": report,
	})
	return err
}

func runProvision(ctx context.Context, args []string, globalDryRun bool, starter tenant.TxStarter, stdout io.Writer, logger *slog.Logger) error {
	fs := flag.NewFlagSet("provision", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	orgID := fs.String("org-id", "", "organization UUID to provision")
	schemaName := fs.String("schema", "", "optional immutable tenant_<hex> schema name (auto-generated if omitted)")
	appRole := fs.String("app-role", tenant.DefaultAppRole, "least-privilege PostgreSQL app role")
	workerRole := fs.String("worker-role", tenant.DefaultWorkerRole, "least-privilege PostgreSQL worker role")
	dryRun := fs.Bool("dry-run", globalDryRun, "validate provisioning parameters and preview tenant migrations without executing DDL")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if strings.TrimSpace(*orgID) == "" {
		return errors.New("provision requires --org-id <uuid>")
	}

	resolvedSchema := strings.TrimSpace(*schemaName)
	if resolvedSchema == "" {
		var err error
		resolvedSchema, err = tenant.GenerateSchemaName()
		if err != nil {
			return err
		}
	} else if err := tenant.ValidateSchemaName(resolvedSchema); err != nil {
		return err
	}

	if err := tenant.ValidateRoleName(*appRole); err != nil {
		return err
	}
	if err := tenant.ValidateRoleName(*workerRole); err != nil {
		return err
	}

	if *dryRun {
		tenantMigs, err := migrations.Tenant()
		if err != nil {
			return err
		}
		logger.Info("dry-run: tenant provisioning validated",
			"organization_id", *orgID,
			"schema_name", resolvedSchema,
			"target_version", migrations.LatestVersion(tenantMigs),
			"app_role", *appRole,
			"worker_role", *workerRole,
		)
		return writeJSON(stdout, map[string]any{
			"command":         "provision",
			"dry_run":         true,
			"organization_id": *orgID,
			"schema_name":     resolvedSchema,
			"target_version":  migrations.LatestVersion(tenantMigs),
			"migrations":      len(tenantMigs),
			"app_role":        *appRole,
			"worker_role":     *workerRole,
		})
	}

	if starter == nil {
		return errors.New("DATABASE_URL is required to execute 'provision' without --dry-run")
	}

	prov, err := tenant.NewProvisioner(starter, tenant.ProvisionerConfig{
		AppRole:    *appRole,
		WorkerRole: *workerRole,
		Logger:     logger,
	})
	if err != nil {
		return err
	}

	res, err := prov.Provision(ctx, tenant.ProvisionRequest{
		OrganizationID: *orgID,
		SchemaName:     resolvedSchema,
	})
	_ = writeJSON(stdout, map[string]any{
		"command": "provision",
		"result":  res,
	})
	return err
}

func runStatus(ctx context.Context, args []string, starter tenant.TxStarter, stdout io.Writer, logger *slog.Logger) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if err := fs.Parse(args); err != nil {
		return err
	}

	if starter == nil {
		return writeOfflineDryRunPlan("status", stdout, logger)
	}

	migrator, err := tenant.NewFleetMigrator(starter, tenant.FleetMigratorConfig{Logger: logger})
	if err != nil {
		return err
	}

	status, err := migrator.Status(ctx)
	if err != nil {
		return err
	}

	return writeJSON(stdout, map[string]any{
		"command": "status",
		"status":  status,
	})
}

func writeOfflineDryRunPlan(command string, stdout io.Writer, logger *slog.Logger) error {
	platMigs, err := migrations.Platform()
	if err != nil {
		return err
	}
	tenantMigs, err := migrations.Tenant()
	if err != nil {
		return err
	}
	logger.Info("offline migration inventory inspected",
		"command", command,
		"platform_target_version", migrations.LatestVersion(platMigs),
		"tenant_target_version", migrations.LatestVersion(tenantMigs),
	)
	return writeJSON(stdout, map[string]any{
		"command":                 command,
		"dry_run":                 true,
		"offline":                 true,
		"platform_target_version": migrations.LatestVersion(platMigs),
		"platform_migrations":     len(platMigs),
		"tenant_target_version":   migrations.LatestVersion(tenantMigs),
		"tenant_migrations":       len(tenantMigs),
	})
}

func writeJSON(w io.Writer, payload any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(payload)
}

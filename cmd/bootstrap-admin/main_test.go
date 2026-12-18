package main

import (
	"errors"
	"strings"
	"testing"

	"github.com/tevvit/tevvit-backend/internal/modules/auth/security"
)

func TestValidateBootstrapConfig_RefusesNonLocalEnvs(t *testing.T) {
	for _, env := range []string{"", "staging", "production", "prod", "dev"} {
		cfg := bootstrapConfig{
			AppEnv:      env,
			DatabaseURL: "postgres://user:pass@localhost:5432/tevvit?sslmode=disable",
			Email:       "admin@tevvit.local",
			Password:    "StrongLocalPass!2026",
		}
		err := validateBootstrapConfig(&cfg)
		if !errors.Is(err, errNonLocalEnv) {
			t.Errorf("APP_ENV=%q: error = %v, want errNonLocalEnv", env, err)
		}
	}
}

func TestValidateBootstrapConfig_RejectsWeakPasswordAndMissingEmail(t *testing.T) {
	shortPw := bootstrapConfig{
		AppEnv:      "local",
		DatabaseURL: "postgres://user:pass@localhost:5432/tevvit?sslmode=disable",
		Email:       "admin@tevvit.local",
		Password:    "short123",
	}
	if err := validateBootstrapConfig(&shortPw); !errors.Is(err, errWeakPassword) {
		t.Fatalf("short password error = %v, want errWeakPassword", err)
	}

	missingEmail := bootstrapConfig{
		AppEnv:      "local",
		DatabaseURL: "postgres://user:pass@localhost:5432/tevvit?sslmode=disable",
		Email:       "",
		Password:    "StrongLocalPass!2026",
	}
	if err := validateBootstrapConfig(&missingEmail); !errors.Is(err, errInvalidEmail) {
		t.Fatalf("missing email error = %v, want errInvalidEmail", err)
	}

	missingDB := bootstrapConfig{
		AppEnv:      "local",
		DatabaseURL: "",
		Email:       "admin@tevvit.local",
		Password:    "StrongLocalPass!2026",
	}
	if err := validateBootstrapConfig(&missingDB); !errors.Is(err, errMissingDatabase) {
		t.Fatalf("missing DATABASE_URL error = %v, want errMissingDatabase", err)
	}

	valid := bootstrapConfig{
		AppEnv:      "local",
		DatabaseURL: "postgres://user:pass@localhost:5432/tevvit?sslmode=disable",
		Email:       "  Admin@Tevvit.Local  ",
		Password:    "StrongLocalPass!2026",
	}
	if err := validateBootstrapConfig(&valid); err != nil {
		t.Fatalf("valid config returned unexpected error: %v", err)
	}
	if valid.Email != "admin@tevvit.local" {
		t.Fatalf("normalized email = %q, want admin@tevvit.local", valid.Email)
	}
	if valid.FullName != defaultAdminName {
		t.Fatalf("default full_name = %q, want %q", valid.FullName, defaultAdminName)
	}
}

func TestHashAdminPassword_Argon2id(t *testing.T) {
	const raw = "StrongLocalPass!2026"
	encoded, err := hashAdminPassword(raw)
	if err != nil {
		t.Fatalf("hashAdminPassword() error = %v", err)
	}
	if !strings.HasPrefix(encoded, "$argon2id$") {
		t.Fatalf("expected $argon2id$ encoded hash, got %q", encoded)
	}
	if strings.Contains(encoded, raw) {
		t.Fatal("password hash must never contain plaintext password")
	}

	hasher := security.NewArgon2Hasher(security.DefaultArgon2Params())
	ok, err := hasher.Verify(raw, encoded)
	if err != nil || !ok {
		t.Fatalf("Verify() = (%v, %v), want (true, nil)", ok, err)
	}
}

func TestValidateBootstrapConfig_FirstAdminAllowsProduction(t *testing.T) {
	cfg := bootstrapConfig{
		AppEnv:      "production",
		DatabaseURL: "postgres://user:pass@localhost:5432/tevvit?sslmode=disable",
		Email:       " Founder@Tevvit.com ",
		Password:    "StrongProdPass!2026",
		FirstAdmin:  true,
	}
	if err := validateBootstrapConfig(&cfg); err != nil {
		t.Fatalf("first-admin in production should validate, got %v", err)
	}
	if cfg.Email != "founder@tevvit.com" {
		t.Fatalf("email not normalized: %q", cfg.Email)
	}
}

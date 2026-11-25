package config

import "testing"

func TestNewEnvConfigParsesAdminBootstrapEnv(t *testing.T) {
	t.Setenv("CC_BRIDGE_ADMIN_USERNAME", "  portal-admin  ")
	t.Setenv("CC_BRIDGE_ADMIN_PASSWORD", "  keep exact password  ")
	t.Setenv("CC_BRIDGE_ADMIN_RESET", "true")

	cfg := NewEnvConfig()

	if cfg.AdminUsername != "portal-admin" {
		t.Fatalf("Expected AdminUsername to be trimmed, got %q", cfg.AdminUsername)
	}
	if cfg.AdminPassword != "  keep exact password  " {
		t.Fatalf("Expected AdminPassword to preserve exact value, got %q", cfg.AdminPassword)
	}
	if !cfg.AdminReset {
		t.Fatal("Expected AdminReset to be true")
	}
}

func TestNewEnvConfigParsesWebUITitleEnv(t *testing.T) {
	t.Setenv("WEB_UI_TITLE", "Customer Bridge")

	cfg := NewEnvConfig()

	if cfg.WebUITitle != "Customer Bridge" {
		t.Fatalf("Expected WebUITitle to come from WEB_UI_TITLE, got %q", cfg.WebUITitle)
	}
}

func TestNewEnvConfigDefaultsWebUITitle(t *testing.T) {
	t.Setenv("WEB_UI_TITLE", "")

	cfg := NewEnvConfig()

	if cfg.WebUITitle != "CC-Bridge" {
		t.Fatalf("Expected default WebUITitle to be CC-Bridge, got %q", cfg.WebUITitle)
	}
}

func TestValidateProductionSafetyRejectsWebUIOutsideProduction(t *testing.T) {
	cfg := &EnvConfig{
		Env:         "development",
		EnableWebUI: true,
	}

	if err := cfg.ValidateProductionSafety(); err == nil {
		t.Fatal("expected web UI outside production to require explicit insecure override")
	}
}

func TestValidateProductionSafetyAllowsProductionWebUI(t *testing.T) {
	cfg := &EnvConfig{
		Env:         "production",
		EnableWebUI: true,
	}

	if err := cfg.ValidateProductionSafety(); err != nil {
		t.Fatalf("expected production web UI to be allowed, got %v", err)
	}
}

func TestValidateProductionSafetyAllowsExplicitInsecureWebUIOverride(t *testing.T) {
	cfg := &EnvConfig{
		Env:                "development",
		EnableWebUI:        true,
		AllowInsecureWebUI: true,
	}

	if err := cfg.ValidateProductionSafety(); err != nil {
		t.Fatalf("expected explicit insecure web UI override to be allowed, got %v", err)
	}
}

// The Compose files used to substitute "your-super-strong-secret-key" whenever PROXY_ACCESS_KEY was
// unset. At 27 characters it passed both the old equality check against the env default and the
// 16-character floor, so a deployment could run a publicly known key that admits any client to
// /v1* and authorises /admin/config/reload. Every sample value in the repo is pinned here.
func TestIsPlaceholderProxyAccessKey(t *testing.T) {
	tests := []struct {
		key  string
		want bool
	}{
		{"your-proxy-access-key", true},        // internal/config/env.go default
		{"your-super-strong-secret-key", true}, // the Compose fallback that slipped through
		{"your-secret-key", true},
		{"changeme", true},
		{"change-me", true},
		// A value pasted into a deployment UI commonly picks up case or whitespace changes.
		{"Your-Super-Strong-Secret-Key", true},
		{"  your-proxy-access-key  ", true},
		// Empty is unusable as authentication, so it is refused for the same reason.
		{"", true},
		{"   ", true},

		{"s7Qw2xL9pR4vT6yB", false},
		{"your-super-strong-secret-key-but-mine", false},
	}

	for _, tt := range tests {
		if got := IsPlaceholderProxyAccessKey(tt.key); got != tt.want {
			t.Errorf("IsPlaceholderProxyAccessKey(%q) = %v, want %v", tt.key, got, tt.want)
		}
	}
}

func TestArchiveEnvConfigDefaultsAndValidation(t *testing.T) {
	t.Run("defaults are valid", func(t *testing.T) {
		t.Setenv("ARCHIVE_DATABASE_URL", "")
		t.Setenv("ARCHIVE_INTERVAL_SECONDS", "")
		t.Setenv("ARCHIVE_BATCH_SIZE", "")
		t.Setenv("ARCHIVE_MAX_BATCHES_PER_PASS", "")
		t.Setenv("ARCHIVE_PASS_BYTE_BUDGET_MB", "")

		cfg := NewEnvConfig()
		if cfg.ArchiveIntervalSeconds != 300 || cfg.ArchiveBatchSize != 200 || cfg.ArchiveMaxBatchesPerPass != 20 || cfg.ArchivePassByteBudgetMB != 128 {
			t.Fatalf("unexpected defaults: %+v", cfg)
		}
		if err := cfg.ValidateArchiveConfig(); err != nil {
			t.Fatalf("expected defaults to validate, got %v", err)
		}
	})

	invalidCases := []struct {
		name string
		env  map[string]string
	}{
		{"interval zero", map[string]string{"ARCHIVE_INTERVAL_SECONDS": "0"}},
		{"interval negative", map[string]string{"ARCHIVE_INTERVAL_SECONDS": "-5"}},
		{"interval non-int", map[string]string{"ARCHIVE_INTERVAL_SECONDS": "abc"}},
		{"batch zero", map[string]string{"ARCHIVE_BATCH_SIZE": "0"}},
		{"batch over 1000", map[string]string{"ARCHIVE_BATCH_SIZE": "1001"}},
		{"max batches zero", map[string]string{"ARCHIVE_MAX_BATCHES_PER_PASS": "0"}},
		{"byte budget zero", map[string]string{"ARCHIVE_PASS_BYTE_BUDGET_MB": "0"}},
	}

	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			cfg := NewEnvConfig()
			if err := cfg.ValidateArchiveConfig(); err == nil {
				t.Fatalf("expected ValidateArchiveConfig to fail for %s", tc.name)
			}
		})
	}
}

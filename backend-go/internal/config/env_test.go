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

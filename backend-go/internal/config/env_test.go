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

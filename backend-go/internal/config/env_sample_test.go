package config

import (
	"os"
	"strings"
	"testing"
)

// The sample file is public, so any credential it ships must be one startup refuses. Shipping
// them empty is the normal case; this keeps the file and the deny lists from drifting apart.
func TestEnvExampleShipsNoUsableCredential(t *testing.T) {
	data, err := os.ReadFile("../../.env.example")
	if err != nil {
		t.Fatalf("read .env.example: %v", err)
	}
	refused := map[string]func(string) bool{
		"PROXY_ACCESS_KEY":         IsPlaceholderProxyAccessKey,
		"CC_BRIDGE_ADMIN_PASSWORD": func(v string) bool { return v == "" || IsPlaceholderAdminPassword(v) },
	}
	for _, line := range strings.Split(string(data), "\n") {
		name, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if check := refused[name]; ok && check != nil {
			if !check(value) {
				t.Errorf("%s in .env.example would be accepted at startup", name)
			}
			delete(refused, name)
		}
	}
	for name := range refused {
		t.Errorf("%s is missing from .env.example", name)
	}
}

func TestPreviouslyShippedSampleCredentialsAreRefused(t *testing.T) {
	if !IsPlaceholderProxyAccessKey("your-secure-access-key-here") {
		t.Error("the earlier sample PROXY_ACCESS_KEY is accepted")
	}
	if !IsPlaceholderAdminPassword("change-this-before-first-start") {
		t.Error("the earlier sample admin password is accepted")
	}
	if IsPlaceholderAdminPassword("a-password-of-my-own") {
		t.Error("an ordinary admin password is refused")
	}
}

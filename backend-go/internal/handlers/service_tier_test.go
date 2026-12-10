package handlers

import (
	"encoding/json"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/config"
)

func TestIsFastModeForMessagesBridge(t *testing.T) {
	tests := []struct {
		name        string
		speed       string
		serviceType string
		want        bool
	}{
		{name: "responses fast", speed: "fast", serviceType: "responses", want: true},
		{name: "oauth fast", speed: "fast", serviceType: "openai-oauth", want: true},
		{name: "claude fast stays false", speed: "fast", serviceType: "claude", want: false},
		{name: "responses non fast stays false", speed: "normal", serviceType: "responses", want: false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isFastModeForMessagesBridge(tc.speed, tc.serviceType); got != tc.want {
				t.Fatalf("expected %v, got %v", tc.want, got)
			}
		})
	}
}

func TestNormalizeResponsesServiceTier(t *testing.T) {
	if got := normalizeResponsesServiceTier(" Priority "); got != "priority" {
		t.Fatalf("expected priority, got %q", got)
	}
	if got := normalizeResponsesServiceTier("default"); got != "default" {
		t.Fatalf("expected default, got %q", got)
	}
}

func TestResolveEffectiveResponsesServiceTier(t *testing.T) {
	tests := []struct {
		name            string
		body            string
		model           string
		upstream        *config.UpstreamConfig
		wantTier        string
		wantFast        bool
		wantOverridden  bool
		wantServiceTier *string
	}{
		{
			name:     "missing tier forced to ultrafast",
			body:     `{"type":"response.create"}`,
			upstream: &config.UpstreamConfig{ServiceType: "responses", CodexServiceTierOverride: "force_ultrafast"},
			wantTier: "ultrafast", wantOverridden: true, wantServiceTier: strPtr("ultrafast"),
		},
		{
			name:     "oauth default forced to ultrafast",
			body:     `{"service_tier":"default"}`,
			upstream: &config.UpstreamConfig{ServiceType: "openai-oauth", CodexServiceTierOverride: "force_ultrafast"},
			wantTier: "ultrafast", wantOverridden: true, wantServiceTier: strPtr("ultrafast"),
		},
		{
			name:     "explicit fast preserved under force ultrafast",
			body:     `{"service_tier":"fast"}`,
			upstream: &config.UpstreamConfig{ServiceType: "responses", CodexServiceTierOverride: "force_ultrafast"},
			wantTier: "priority", wantFast: true, wantServiceTier: strPtr("fast"),
		},
		{
			name:  "missing tier forced to priority",
			body:  `{"model":"gpt-5-codex","input":"hi"}`,
			model: "gpt-5-codex",
			upstream: &config.UpstreamConfig{
				ServiceType:              "responses",
				CodexServiceTierOverride: config.CodexServiceTierOverrideForceFast,
			},
			wantTier:        "priority",
			wantFast:        true,
			wantOverridden:  true,
			wantServiceTier: strPtr("priority"),
		},
		{
			name:  "default tier forced to priority",
			body:  `{"model":"gpt-5-codex","service_tier":"default","input":"hi"}`,
			model: "gpt-5-codex",
			upstream: &config.UpstreamConfig{
				ServiceType:              "openai-oauth",
				CodexServiceTierOverride: config.CodexServiceTierOverrideForceFast,
			},
			wantTier:        "priority",
			wantFast:        true,
			wantOverridden:  true,
			wantServiceTier: strPtr("priority"),
		},
		{
			name:  "priority tier remains unchanged",
			body:  `{"model":"gpt-5-codex","service_tier":"priority","input":"hi"}`,
			model: "gpt-5-codex",
			upstream: &config.UpstreamConfig{
				ServiceType:              "responses",
				CodexServiceTierOverride: config.CodexServiceTierOverrideForceFast,
			},
			wantTier:        "priority",
			wantFast:        true,
			wantOverridden:  false,
			wantServiceTier: strPtr("priority"),
		},
		{
			name:  "other non-empty tier remains unchanged",
			body:  `{"model":"gpt-5-codex","service_tier":"flex","input":"hi"}`,
			model: "gpt-5-codex",
			upstream: &config.UpstreamConfig{
				ServiceType:              "responses",
				CodexServiceTierOverride: config.CodexServiceTierOverrideForceFast,
			},
			wantTier:        "flex",
			wantFast:        false,
			wantOverridden:  false,
			wantServiceTier: strPtr("flex"),
		},
		{
			name:  "override applies to any request on enabled codex tab channel",
			body:  `{"model":"gpt-5","input":"hi"}`,
			model: "gpt-5",
			upstream: &config.UpstreamConfig{
				ServiceType:              "responses",
				CodexServiceTierOverride: config.CodexServiceTierOverrideForceFast,
			},
			wantTier:        "priority",
			wantFast:        true,
			wantOverridden:  true,
			wantServiceTier: strPtr("priority"),
		},
		{
			name:  "override off leaves default unchanged",
			body:  `{"model":"gpt-5-codex","service_tier":"default","input":"hi"}`,
			model: "gpt-5-codex",
			upstream: &config.UpstreamConfig{
				ServiceType:              "responses",
				CodexServiceTierOverride: config.CodexServiceTierOverrideOff,
			},
			wantTier:        "default",
			wantFast:        false,
			wantOverridden:  false,
			wantServiceTier: strPtr("default"),
		},
		{
			name:  "priority tier removed when forced default",
			body:  `{"model":"gpt-5-codex","service_tier":"priority","input":"hi"}`,
			model: "gpt-5-codex",
			upstream: &config.UpstreamConfig{
				ServiceType:              "responses",
				CodexServiceTierOverride: config.CodexServiceTierOverrideForceDefault,
			},
			wantTier:        "",
			wantFast:        false,
			wantOverridden:  true,
			wantServiceTier: nil,
		},
		{
			name:  "priority tier removed when forced default without model guard",
			body:  `{"model":"gpt-5","service_tier":"priority","input":"hi"}`,
			model: "gpt-5",
			upstream: &config.UpstreamConfig{
				ServiceType:              "responses",
				CodexServiceTierOverride: config.CodexServiceTierOverrideForceDefault,
			},
			wantTier:        "",
			wantFast:        false,
			wantOverridden:  true,
			wantServiceTier: nil,
		},
		{
			name:  "missing tier remains unchanged when forced default",
			body:  `{"model":"gpt-5-codex","input":"hi"}`,
			model: "gpt-5-codex",
			upstream: &config.UpstreamConfig{
				ServiceType:              "responses",
				CodexServiceTierOverride: config.CodexServiceTierOverrideForceDefault,
			},
			wantTier:        "",
			wantFast:        false,
			wantOverridden:  false,
			wantServiceTier: nil,
		},
		{
			name:  "default tier remains unchanged when forced default",
			body:  `{"model":"gpt-5-codex","service_tier":"default","input":"hi"}`,
			model: "gpt-5-codex",
			upstream: &config.UpstreamConfig{
				ServiceType:              "responses",
				CodexServiceTierOverride: config.CodexServiceTierOverrideForceDefault,
			},
			wantTier:        "default",
			wantFast:        false,
			wantOverridden:  false,
			wantServiceTier: strPtr("default"),
		},
		{
			name:  "other non-empty tier remains unchanged when forced default",
			body:  `{"model":"gpt-5-codex","service_tier":"flex","input":"hi"}`,
			model: "gpt-5-codex",
			upstream: &config.UpstreamConfig{
				ServiceType:              "responses",
				CodexServiceTierOverride: config.CodexServiceTierOverrideForceDefault,
			},
			wantTier:        "flex",
			wantFast:        false,
			wantOverridden:  false,
			wantServiceTier: strPtr("flex"),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			effectiveBody, serviceTier, isFastMode, overridden, err := resolveEffectiveResponsesServiceTier(
				[]byte(tc.body),
				tc.upstream,
			)
			if err != nil {
				t.Fatalf("resolveEffectiveResponsesServiceTier returned error: %v", err)
			}
			if serviceTier != tc.wantTier {
				t.Fatalf("serviceTier = %q, want %q", serviceTier, tc.wantTier)
			}
			if isFastMode != tc.wantFast {
				t.Fatalf("isFastMode = %v, want %v", isFastMode, tc.wantFast)
			}
			if overridden != tc.wantOverridden {
				t.Fatalf("overridden = %v, want %v", overridden, tc.wantOverridden)
			}

			var payload map[string]interface{}
			if err := json.Unmarshal(effectiveBody, &payload); err != nil {
				t.Fatalf("failed to unmarshal effective body: %v", err)
			}

			rawTier, hasTier := payload["service_tier"]
			if tc.wantServiceTier == nil {
				if hasTier {
					t.Fatalf("expected service_tier to be absent, got %#v", rawTier)
				}
				return
			}

			gotTier, ok := rawTier.(string)
			if !ok {
				t.Fatalf("expected string service_tier, got %#v", rawTier)
			}
			if gotTier != *tc.wantServiceTier {
				t.Fatalf("effective service_tier = %q, want %q", gotTier, *tc.wantServiceTier)
			}
		})
	}
}

func strPtr(v string) *string {
	return &v
}

func TestForceFastWithStandardBilling(t *testing.T) {
	for _, service := range []string{"responses", "openai-oauth"} {
		for _, tier := range []string{"", "default", "priority", "flex"} {
			t.Run(service+"/"+tier, func(t *testing.T) {
				upstream := &config.UpstreamConfig{ServiceType: service, CodexServiceTierOverride: config.CodexServiceTierOverrideForceFast, CodexPriorityStandardBilling: true}
				body, err := json.Marshal(map[string]string{"type": "response.create", "model": "test", "service_tier": tier})
				if err != nil {
					t.Fatal(err)
				}
				resolved, actual, fast, _, err := resolveEffectiveResponsesServiceTier(body, upstream)
				if err != nil {
					t.Fatal(err)
				}
				want := "priority"
				if tier == "flex" {
					want = "flex"
				}
				if actual != want || fast != (want == "priority") || billingServiceTier(upstream, actual) == "priority" {
					t.Fatalf("tier=%s fast=%v", actual, fast)
				}
				var request map[string]string
				if err := json.Unmarshal(resolved, &request); err != nil {
					t.Fatal(err)
				}
				if request["service_tier"] != want {
					t.Fatal(request)
				}
				if err := json.Unmarshal(prepareResponsesWebSocketClientPayload(upstream, body), &request); err != nil {
					t.Fatal(err)
				}
				if request["service_tier"] != want {
					t.Fatal(request)
				}
			})
		}
	}
	for _, mode := range []string{"off", "force_fast", "force_default"} {
		if billingServiceTier(&config.UpstreamConfig{ServiceType: "responses", CodexServiceTierOverride: mode}, "priority") != "priority" {
			t.Fatalf("existing mode %s changed billing", mode)
		}
	}
}

func TestStandardBillingToggleRequiresForceFast(t *testing.T) {
	for _, mode := range []string{"off", "force_default"} {
		if billingServiceTier(&config.UpstreamConfig{ServiceType: "responses", CodexServiceTierOverride: mode, CodexPriorityStandardBilling: true}, "priority") != "priority" {
			t.Fatalf("inactive toggle changed %s billing", mode)
		}
	}
}

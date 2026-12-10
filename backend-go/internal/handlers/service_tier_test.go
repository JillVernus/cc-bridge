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
	for mode, target := range map[string]string{"off": "", "force_priority": "priority", "force_fast": "priority", "force_ultrafast": "ultrafast", "force_default": "default"} {
		for _, input := range []string{"", "default", "auto", "priority", "fast", "flex", "ultrafast", "other"} {
			t.Run(mode+"/"+input, func(t *testing.T) {
				body := map[string]string{"type": "response.create"}
				if input != "" {
					body["service_tier"] = input
				}
				raw, err := json.Marshal(body)
				if err != nil {
					t.Fatal(err)
				}
				upstream := &config.UpstreamConfig{ServiceType: "responses", CodexServiceTierOverride: mode}
				got, tier, fast, changed, err := resolveEffectiveResponsesServiceTier(raw, upstream)
				want := target
				if mode == "off" {
					want = input
				}
				if err != nil || changed != (want != input) || tier != normalizeResponsesServiceTier(want) || fast != (tier == "priority") {
					t.Fatalf("tier=%q fast=%v changed=%v err=%v", tier, fast, changed, err)
				}
				var payload map[string]string
				if err := json.Unmarshal(got, &payload); err != nil {
					t.Fatal(err)
				}
				wire, present := payload["service_tier"]
				if wire != want || present != (want != "") {
					t.Fatalf("wire payload: %s", got)
				}
				ws, wsChanged := prepareResponsesWebSocketClientPayload(upstream, raw)
				if string(ws) != string(got) || wsChanged != changed {
					t.Fatalf("ws payload=%s changed=%v", ws, wsChanged)
				}
			})
		}
	}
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
				const want = "priority"
				if actual != want || !fast || billingServiceTier(upstream, actual) != "" {
					t.Fatalf("tier=%s fast=%v", actual, fast)
				}
				var request map[string]string
				if err := json.Unmarshal(resolved, &request); err != nil {
					t.Fatal(err)
				}
				if request["service_tier"] != want {
					t.Fatal(request)
				}
				ws, _ := prepareResponsesWebSocketClientPayload(upstream, body)
				if err := json.Unmarshal(ws, &request); err != nil {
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

package forwardproxy

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/requestlog"
)

// anthropicQuotaResponseHeaders is the unified rate-limit set captured from a successful
// POST https://api.anthropic.com/v1/messages relayed by this proxy on 2026-09-18.
func anthropicQuotaResponseHeaders() http.Header {
	return http.Header{
		"Content-Type":                               []string{"text/event-stream"},
		"Anthropic-Organization-Id":                  []string{"34e1f1a9-239a-4db8-9f13-047fe0b837f6"},
		"Anthropic-Workspace-Id":                     []string{"wrkspc_01MSD75sKFXUehLBetFyDvVE"},
		"Anthropic-Ratelimit-Unified-5h-Utilization": []string{"0.55"},
		"Anthropic-Ratelimit-Unified-5h-Reset":       []string{"1789725000"},
		"Anthropic-Ratelimit-Unified-5h-Status":      []string{"allowed"},
		"Anthropic-Ratelimit-Unified-7d-Utilization": []string{"0.64"},
		"Anthropic-Ratelimit-Unified-7d-Reset":       []string{"1789822800"},
		"Anthropic-Ratelimit-Unified-7d-Status":      []string{"allowed"},
	}
}

func TestObserveAnthropicQuotaHeaders(t *testing.T) {
	manager := newForwardProxyTestRequestLogManager(t)
	s := &Server{requestLogManager: manager, enabled: true}
	ensureSettingsTable(t, s)

	s.observeAnthropicQuotaHeaders(anthropicQuotaResponseHeaders(), "api.anthropic.com")

	entries := s.InterceptedClaudeQuotas()
	if len(entries) != 1 {
		t.Fatalf("InterceptedClaudeQuotas length = %d, want 1", len(entries))
	}
	entry := entries[0]
	if entry.OrganizationID != "34e1f1a9-239a-4db8-9f13-047fe0b837f6" {
		t.Errorf("OrganizationID = %q", entry.OrganizationID)
	}
	if entry.MaskedOrganizationID != "34e1f1a9...37f6" {
		t.Errorf("MaskedOrganizationID = %q, want the display-shortened form", entry.MaskedOrganizationID)
	}
	if entry.WorkspaceID != "wrkspc_01MSD75sKFXUehLBetFyDvVE" {
		t.Errorf("WorkspaceID = %q", entry.WorkspaceID)
	}
	if entry.Domain != "api.anthropic.com" {
		t.Errorf("Domain = %q", entry.Domain)
	}
	if entry.Quota == nil {
		t.Fatal("Quota is nil")
	}
	if entry.Quota.PrimaryUsedPercent != 55 || entry.Quota.SecondaryUsedPercent != 64 {
		t.Errorf("windows = %d/%d, want 55/64", entry.Quota.PrimaryUsedPercent, entry.Quota.SecondaryUsedPercent)
	}

	// The snapshot has to survive a restart, since the next reading only arrives with the next
	// relayed request.
	restored := &Server{requestLogManager: manager}
	if err := restored.loadInterceptedClaudeQuotas(); err != nil {
		t.Fatalf("loadInterceptedClaudeQuotas: %v", err)
	}
	reloaded := restored.InterceptedClaudeQuotas()
	if len(reloaded) != 1 || reloaded[0].Quota == nil || reloaded[0].Quota.PrimaryUsedPercent != 55 {
		t.Fatalf("persisted snapshot did not round-trip: %+v", reloaded)
	}
	if reloaded[0].Quota.PrimaryWindowMinutes != 300 || reloaded[0].Quota.SecondaryWindowMinutes != 10080 {
		t.Errorf("window lengths lost in persistence: %+v", reloaded[0].Quota)
	}
}

func TestObserveAnthropicQuotaHeadersIgnoresResponsesItCannotAttribute(t *testing.T) {
	tests := []struct {
		name    string
		headers http.Header
	}{
		{
			// A count_tokens reply: identity, but no limits to record.
			name: "no rate limit headers",
			headers: http.Header{
				"Anthropic-Organization-Id": []string{"34e1f1a9-239a-4db8-9f13-047fe0b837f6"},
			},
		},
		{
			// Limits with no organization cannot be attributed, and a shared key would average
			// two subscriptions into numbers belonging to neither.
			name: "no organization",
			headers: http.Header{
				"Anthropic-Ratelimit-Unified-5h-Utilization": []string{"0.55"},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manager := newForwardProxyTestRequestLogManager(t)
			s := &Server{requestLogManager: manager, enabled: true}
			ensureSettingsTable(t, s)

			s.observeAnthropicQuotaHeaders(tt.headers, "api.anthropic.com")

			if entries := s.InterceptedClaudeQuotas(); len(entries) != 0 {
				t.Fatalf("expected no snapshot, got %+v", entries)
			}
		})
	}
}

func TestObserveAnthropicQuotaHeadersKeepsIdentityAcrossReadings(t *testing.T) {
	manager := newForwardProxyTestRequestLogManager(t)
	s := &Server{requestLogManager: manager, enabled: true}
	ensureSettingsTable(t, s)

	s.observeAnthropicQuotaHeaders(anthropicQuotaResponseHeaders(), "api.anthropic.com")

	// A later response names the organization but not the workspace: the newer windows win,
	// while the identity that only the earlier reading carried is kept.
	later := http.Header{
		"Anthropic-Organization-Id":                  []string{"34e1f1a9-239a-4db8-9f13-047fe0b837f6"},
		"Anthropic-Ratelimit-Unified-5h-Utilization": []string{"0.61"},
		"Anthropic-Ratelimit-Unified-5h-Reset":       []string{"1789725000"},
	}
	s.observeAnthropicQuotaHeaders(later, "api.anthropic.com")

	entries := s.InterceptedClaudeQuotas()
	if len(entries) != 1 {
		t.Fatalf("readings for one organization must not fan out into several rows: %+v", entries)
	}
	if entries[0].Quota.PrimaryUsedPercent != 61 {
		t.Errorf("PrimaryUsedPercent = %d, want the newer 61", entries[0].Quota.PrimaryUsedPercent)
	}
	if entries[0].WorkspaceID != "wrkspc_01MSD75sKFXUehLBetFyDvVE" {
		t.Errorf("WorkspaceID = %q, want the earlier reading's value kept", entries[0].WorkspaceID)
	}
}

// Exercises the real HTTP capture path: the snapshot must be recorded from a relayed Claude
// response, and the client's bytes must be untouched by the extra observation.
func TestProxySSEResponseRecordsAnthropicQuotaHeaders(t *testing.T) {
	manager := newForwardProxyTestRequestLogManager(t)
	s := &Server{requestLogManager: manager, enabled: true}
	ensureSettingsTable(t, s)

	pending := &requestlog.RequestLog{
		Status:      requestlog.StatusPending,
		InitialTime: time.Now(),
		Type:        "claude",
		Endpoint:    "/v1/messages",
		ChannelUID:  forwardProxyChannelUID,
		ChannelName: forwardProxyChannelName,
	}
	if err := manager.Add(pending); err != nil {
		t.Fatalf("failed to add pending log: %v", err)
	}

	sse := strings.Join([]string{
		`event: message_start`,
		`data: {"type":"message_start","message":{"model":"claude-opus-5","usage":{"input_tokens":3,"output_tokens":0}}}`,
		"",
		`event: message_delta`,
		`data: {"type":"message_delta","usage":{"output_tokens":2}}`,
		"",
	}, "\n")

	req := httptest.NewRequest(http.MethodPost, "https://api.anthropic.com/v1/messages", strings.NewReader(`{"model":"claude-opus-5","stream":true}`))
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     anthropicQuotaResponseHeaders(),
		Body:       io.NopCloser(strings.NewReader(sse)),
	}

	var clientSink bytes.Buffer
	s.proxySSEResponse(&clientSink, resp, req, "api.anthropic.com", xInitiatorCostWindowRef{}, time.Now(), nil, pending.ID)

	entries := s.InterceptedClaudeQuotas()
	if len(entries) != 1 {
		t.Fatalf("InterceptedClaudeQuotas length = %d, want 1", len(entries))
	}
	if entries[0].Quota == nil || entries[0].Quota.SecondaryUsedPercent != 64 {
		t.Fatalf("weekly window not recorded from the relayed response: %+v", entries[0].Quota)
	}
	if !strings.Contains(clientSink.String(), "message_start") {
		t.Error("the client's stream must pass through unchanged")
	}
}

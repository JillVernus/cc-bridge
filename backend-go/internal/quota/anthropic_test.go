package quota

import (
	"net/http"
	"testing"
	"time"
)

// anthropicHeaderBlock is the header set observed on a real /v1/messages response relayed by the
// forward proxy (2026-09-18), trimmed to the rate-limit fields.
func anthropicHeaderBlock() http.Header {
	return http.Header{
		"Anthropic-Ratelimit-Unified-5h-Utilization": []string{"0.55"},
		"Anthropic-Ratelimit-Unified-5h-Reset":       []string{"1789725000"},
		"Anthropic-Ratelimit-Unified-5h-Status":      []string{"allowed"},
		"Anthropic-Ratelimit-Unified-7d-Utilization": []string{"0.64"},
		"Anthropic-Ratelimit-Unified-7d-Reset":       []string{"1789822800"},
		"Anthropic-Ratelimit-Unified-7d-Status":      []string{"allowed"},
		"Anthropic-Organization-Id":                  []string{"34e1f1a9-239a-4db8-9f13-047fe0b837f6"},
	}
}

func TestParseAnthropicQuotaHeaders(t *testing.T) {
	info := ParseAnthropicQuotaHeaders(anthropicHeaderBlock())
	if info == nil {
		t.Fatal("expected a snapshot from a response carrying the unified headers")
	}

	// Utilization is a fraction of the limit consumed; the shared shape stores a percentage.
	if info.PrimaryUsedPercent != 55 {
		t.Errorf("PrimaryUsedPercent = %d, want 55", info.PrimaryUsedPercent)
	}
	if info.SecondaryUsedPercent != 64 {
		t.Errorf("SecondaryUsedPercent = %d, want 64", info.SecondaryUsedPercent)
	}

	wantPrimaryReset := time.Unix(1789725000, 0).UTC()
	if !info.PrimaryResetAt.Equal(wantPrimaryReset) {
		t.Errorf("PrimaryResetAt = %s, want %s", info.PrimaryResetAt, wantPrimaryReset)
	}
	wantSecondaryReset := time.Unix(1789822800, 0).UTC()
	if !info.SecondaryResetAt.Equal(wantSecondaryReset) {
		t.Errorf("SecondaryResetAt = %s, want %s", info.SecondaryResetAt, wantSecondaryReset)
	}

	// Anthropic names the window in the header but never states its length.
	if info.PrimaryWindowMinutes != 300 {
		t.Errorf("PrimaryWindowMinutes = %d, want 300", info.PrimaryWindowMinutes)
	}
	if info.SecondaryWindowMinutes != 10080 {
		t.Errorf("SecondaryWindowMinutes = %d, want 10080", info.SecondaryWindowMinutes)
	}
	if info.UpdatedAt.IsZero() {
		t.Error("UpdatedAt should be stamped so the UI can age the reading")
	}
}

func TestParseAnthropicQuotaHeadersRejectsResponsesWithoutLimits(t *testing.T) {
	tests := []struct {
		name    string
		headers http.Header
	}{
		{name: "nil headers"},
		{
			// What a count_tokens reply looks like: identity, but no limits. Treating it as a
			// snapshot would report both windows as empty.
			name: "identity headers only",
			headers: http.Header{
				"Anthropic-Organization-Id": []string{"34e1f1a9-239a-4db8-9f13-047fe0b837f6"},
				"Anthropic-Workspace-Id":    []string{"wrkspc_01MSD75sKFXUehLBetFyDvVE"},
			},
		},
		{
			name:    "unparseable values",
			headers: http.Header{"Anthropic-Ratelimit-Unified-5h-Utilization": []string{"n/a"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if info := ParseAnthropicQuotaHeaders(tt.headers); info != nil {
				t.Errorf("expected nil, got %+v", info)
			}
		})
	}
}

func TestParseAnthropicQuotaHeadersPartialWindows(t *testing.T) {
	// A window reported without its counterpart still yields a snapshot: half a reading is worth
	// showing, and the missing half stays zero rather than inventing a reset instant.
	info := ParseAnthropicQuotaHeaders(http.Header{
		"Anthropic-Ratelimit-Unified-5h-Utilization": []string{"0.2"},
	})
	if info == nil {
		t.Fatal("expected a snapshot from a single reported window")
	}
	if info.PrimaryUsedPercent != 20 {
		t.Errorf("PrimaryUsedPercent = %d, want 20", info.PrimaryUsedPercent)
	}
	if !info.PrimaryResetAt.IsZero() || info.PrimaryWindowMinutes != 0 {
		t.Errorf("an unreported reset must stay unset, got %s / %d minutes", info.PrimaryResetAt, info.PrimaryWindowMinutes)
	}
	if info.SecondaryUsedPercent != 0 {
		t.Errorf("SecondaryUsedPercent = %d, want 0", info.SecondaryUsedPercent)
	}
}

func TestParseAnthropicQuotaHeadersClampsOverLimitUtilization(t *testing.T) {
	// A rejected request can report more than the limit consumed; the gauge tops out at 100.
	info := ParseAnthropicQuotaHeaders(http.Header{
		"Anthropic-Ratelimit-Unified-5h-Utilization": []string{"1.4"},
	})
	if info == nil || info.PrimaryUsedPercent != 100 {
		t.Fatalf("expected utilization clamped to 100, got %+v", info)
	}
}

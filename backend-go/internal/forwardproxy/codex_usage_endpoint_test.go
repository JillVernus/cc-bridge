package forwardproxy

import (
	"bufio"
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/quota"
)

// The shape /backend-api/wham/usage returns, per the OAuth channel's parser.
const codexUsageEndpointPayload = `{
	"plan_type": "team",
	"rate_limit": {
		"primary_window": {"used_percent": 37, "limit_window_seconds": 18000, "reset_after_seconds": 1200},
		"secondary_window": {"used_percent": 61, "limit_window_seconds": 604800, "reset_after_seconds": 90000}
	},
	"rate_limit_reset_credits": {
		"available_count": 2,
		"total_earned_count": 3,
		"expires_at": "2026-09-21T14:00:00Z"
	}
}`

const codexResetCreditsPayload = `{
	"available_count": 1,
	"total_earned_count": 3,
	"expires_at": "2026-09-21T14:00:00Z"
}`

func TestDetectCodexUsageEndpoint(t *testing.T) {
	tests := []struct {
		path string
		want codexUsageEndpointKind
	}{
		{"/backend-api/wham/usage", codexUsageEndpointUsage},
		{"/backend-api/codex/usage", codexUsageEndpointUsage},
		{"/backend-api/wham/usage/", codexUsageEndpointUsage},
		{"/BACKEND-API/WHAM/USAGE", codexUsageEndpointUsage},
		{"/backend-api/wham/rate-limit-reset-credits", codexUsageEndpointResetCredits},
		{"/backend-api/codex/rate-limit-reset-credits", codexUsageEndpointResetCredits},

		// Spending a banked reset is the user's call, never cc-bridge's: the consume endpoint
		// must never be classified as something this code reads or calls.
		{"/backend-api/codex/rate-limit-reset-credits/consume", codexUsageEndpointNone},
		{"/backend-api/wham/rate-limit-reset-credits/consume", codexUsageEndpointNone},

		// Unrelated paths, including a /usage that is not a backend-api quota endpoint.
		{"/backend-api/codex/responses", codexUsageEndpointNone},
		{"/v1/usage", codexUsageEndpointNone},
		{"/usage", codexUsageEndpointNone},
		{"", codexUsageEndpointNone},
	}

	for _, tt := range tests {
		if got := detectCodexUsageEndpoint(tt.path); got != tt.want {
			t.Fatalf("detectCodexUsageEndpoint(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
}

// The observation log is the only place the expiry is visible before the UI renders it, so it has
// to distinguish "ChatGPT reported no expiry" from "an expiry arrived and we dropped it" — dates
// usually ride on the individual credits rather than on the account.
func TestFormatCodexResetCreditSummary(t *testing.T) {
	account := time.Date(2026, 9, 21, 14, 0, 0, 0, time.UTC)
	soonest := time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)
	latest := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name    string
		credits *quota.CodexRateLimitResetCreditsInfo
		want    string
	}{
		{"nothing reported", nil, "none"},
		{
			"account level expiry",
			&quota.CodexRateLimitResetCreditsInfo{AvailableCount: 2, TotalEarnedCount: 3, ExpiresAt: &account},
			"2/3 expiring 2026-09-21T14:00:00Z",
		},
		{
			"per credit expiries report the soonest",
			&quota.CodexRateLimitResetCreditsInfo{
				AvailableCount:   3,
				TotalEarnedCount: 3,
				Credits: []quota.CodexRateLimitResetCredit{
					{ExpiresAt: &latest},
					{ExpiresAt: &soonest},
					{ID: "no-date"},
				},
			},
			"3/3 expiring 2026-09-24T12:00:00Z (3 dated credits)",
		},
		{
			"counts without any expiry say so",
			&quota.CodexRateLimitResetCreditsInfo{AvailableCount: 3, TotalEarnedCount: 3},
			"3/3 with no expiry reported",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := formatCodexResetCreditSummary(tt.credits); got != tt.want {
				t.Fatalf("formatCodexResetCreditSummary() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestDescribeCodexPayloadKeys(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{
			"names array element keys so an unexpected field shape is visible",
			`{"available_count": 3, "credits": [{"id": "a", "valid_until": "2026-09-24T12:00:00Z"}]}`,
			"available_count,credits[0]{id,valid_until}",
		},
		{"flat payload", `{"total_earned_count": 3, "available_count": 3}`, "available_count,total_earned_count"},
		{"empty object", `{}`, "none"},
		{"not an object", `<html>nope</html>`, "unparseable"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := describeCodexPayloadKeys([]byte(tt.body)); got != tt.want {
				t.Fatalf("describeCodexPayloadKeys() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestObserveCodexUsageEndpointResponse(t *testing.T) {
	authorized := http.Header{"Authorization": []string{"Bearer " + testJWT(testCodexAccessTokenClaims)}}

	t.Run("usage payload records windows and banked resets", func(t *testing.T) {
		s := &Server{requestLogManager: newForwardProxyTestRequestLogManager(t), enabled: true}
		s.observeCodexUsageEndpointResponse(codexUsageEndpointUsage, authorized, "chatgpt.com",
			"/backend-api/wham/usage", http.StatusOK, []byte(codexUsageEndpointPayload))

		entries := s.InterceptedCodexQuotas()
		if len(entries) != 1 {
			t.Fatalf("expected 1 snapshot, got %d", len(entries))
		}
		entry := entries[0]
		if entry.Source != codexQuotaSourceUsageEndpoint {
			t.Fatalf("Source = %q, want %q", entry.Source, codexQuotaSourceUsageEndpoint)
		}
		if entry.MaskedEmail != "s***@example.com" || entry.Name != "Demo User" {
			t.Fatalf("expected the token's profile on the snapshot, got %+v", entry)
		}
		if entry.Quota == nil || entry.Quota.PrimaryUsedPercent != 37 || entry.Quota.SecondaryUsedPercent != 61 {
			t.Fatalf("unexpected windows: %+v", entry.Quota)
		}
		credits := entry.Quota.RateLimitResetCredits
		if credits == nil {
			t.Fatal("expected banked reset credits")
		}
		if credits.AvailableCount != 2 || credits.TotalEarnedCount != 3 {
			t.Fatalf("unexpected banked resets: %+v", credits)
		}
		if credits.ExpiresAt == nil || !credits.ExpiresAt.Equal(time.Date(2026, 9, 21, 14, 0, 0, 0, time.UTC)) {
			t.Fatalf("unexpected banked reset expiry: %+v", credits.ExpiresAt)
		}
	})

	t.Run("reset-credits payload keeps the windows already observed", func(t *testing.T) {
		s := &Server{requestLogManager: newForwardProxyTestRequestLogManager(t), enabled: true}
		account, _ := codexAccountFromRequestHeaders(authorized)
		s.observeCodexRateLimitsFrame(account, "chatgpt.com", []byte(codexRateLimitsFrame))

		s.observeCodexUsageEndpointResponse(codexUsageEndpointResetCredits, authorized, "chatgpt.com",
			"/backend-api/wham/rate-limit-reset-credits", http.StatusOK, []byte(codexResetCreditsPayload))

		entry := s.InterceptedCodexQuotas()[0]
		if entry.Quota.RateLimitResetCredits == nil || entry.Quota.RateLimitResetCredits.AvailableCount != 1 {
			t.Fatalf("expected the banked resets to be recorded: %+v", entry.Quota.RateLimitResetCredits)
		}
		// An endpoint that reports only credits must not blank the windows the frame gave us.
		if entry.Quota.SecondaryUsedPercent != 44 || entry.Quota.SecondaryWindowMinutes != 10080 {
			t.Fatalf("expected the frame's weekly window to survive: %+v", entry.Quota)
		}
		if entry.Quota.PrimaryWindowMinutes != 300 {
			t.Fatalf("expected the frame's 5h window to survive: %+v", entry.Quota)
		}
	})

	t.Run("a later frame does not wipe banked resets", func(t *testing.T) {
		s := &Server{requestLogManager: newForwardProxyTestRequestLogManager(t), enabled: true}
		account, _ := codexAccountFromRequestHeaders(authorized)

		s.observeCodexUsageEndpointResponse(codexUsageEndpointUsage, authorized, "chatgpt.com",
			"/backend-api/wham/usage", http.StatusOK, []byte(codexUsageEndpointPayload))
		// Model traffic reports windows but never banked resets; this is the regression the
		// snapshot merge exists to prevent.
		s.observeCodexRateLimitsFrame(account, "chatgpt.com", []byte(codexRateLimitsFrame))

		entry := s.InterceptedCodexQuotas()[0]
		if entry.Source != codexQuotaSourceWebSocket {
			t.Fatalf("Source = %q, want the newest source %q", entry.Source, codexQuotaSourceWebSocket)
		}
		if entry.Quota.SecondaryUsedPercent != 44 {
			t.Fatalf("expected the frame's fresher window: %+v", entry.Quota)
		}
		if entry.Quota.RateLimitResetCredits == nil || entry.Quota.RateLimitResetCredits.AvailableCount != 2 {
			t.Fatalf("banked resets were lost by a later frame: %+v", entry.Quota.RateLimitResetCredits)
		}
	})

	t.Run("unusable responses are ignored", func(t *testing.T) {
		cases := []struct {
			name    string
			kind    codexUsageEndpointKind
			headers http.Header
			status  int
			body    string
		}{
			{"no account", codexUsageEndpointUsage, http.Header{}, http.StatusOK, codexUsageEndpointPayload},
			// A dead token is the client's problem; there is nothing to merge.
			{"unauthorized", codexUsageEndpointUsage, authorized, http.StatusUnauthorized, `{"error":"token_revoked"}`},
			{"html error page", codexUsageEndpointUsage, authorized, http.StatusOK, "<html>nope</html>"},
			{"empty credits", codexUsageEndpointResetCredits, authorized, http.StatusOK, `null`},
			{"not an endpoint", codexUsageEndpointNone, authorized, http.StatusOK, codexUsageEndpointPayload},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				s := &Server{requestLogManager: newForwardProxyTestRequestLogManager(t), enabled: true}
				s.observeCodexUsageEndpointResponse(tc.kind, tc.headers, "chatgpt.com",
					"/backend-api/wham/usage", tc.status, []byte(tc.body))

				if got := len(s.InterceptedCodexQuotas()); got != 0 {
					t.Fatalf("recorded %d snapshots, want 0", got)
				}
			})
		}
	})
}

// A keep-alive tunnel opened while interception was on outlives the switch being turned off, so
// the observation has to re-check the flag rather than trust the tunnel it arrived on.
func TestProxyRequestSkipsUsageEndpointsWhenInterceptionIsOff(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(codexUsageEndpointPayload))
	}))
	defer upstream.Close()

	for _, tt := range []struct {
		name        string
		enabled     bool
		wantRecords int
	}{
		{"interception on", true, 1},
		{"interception off", false, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := &Server{requestLogManager: newForwardProxyTestRequestLogManager(t), enabled: tt.enabled}

			upstreamConn, err := net.Dial("tcp", strings.TrimPrefix(upstream.URL, "http://"))
			if err != nil {
				t.Fatalf("dial upstream: %v", err)
			}
			defer upstreamConn.Close()

			req, err := http.NewRequest(http.MethodGet, upstream.URL+"/backend-api/wham/usage", nil)
			if err != nil {
				t.Fatalf("new request: %v", err)
			}
			req.Header.Set("Authorization", "Bearer "+testJWT(testCodexAccessTokenClaims))

			var clientSink bytes.Buffer
			if err := s.proxyRequest(&clientSink, upstreamConn, bufio.NewReader(upstreamConn), req, "chatgpt.com", nil); err != nil {
				t.Fatalf("proxyRequest failed: %v", err)
			}

			// Either way the client gets the response untouched.
			if !strings.Contains(clientSink.String(), `"available_count": 2`) {
				t.Fatalf("client did not receive the upstream body: %q", clientSink.String())
			}
			if got := len(s.InterceptedCodexQuotas()); got != tt.wantRecords {
				t.Fatalf("recorded %d snapshots, want %d", got, tt.wantRecords)
			}
		})
	}
}

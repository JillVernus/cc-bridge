package forwardproxy

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/JillVernus/cc-bridge/internal/quota"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
)

// codexRateLimitsFrame is the frame captured from wss://chatgpt.com/backend-api/codex/responses
// on 2026-09-16, verbatim.
const codexRateLimitsFrame = `{
	"type": "codex.rate_limits",
	"plan_type": "team",
	"rate_limits": {
		"allowed": true,
		"limit_reached": false,
		"primary": {"used_percent": 0, "window_minutes": 300, "reset_after_seconds": 17853, "reset_at": 1789588378},
		"secondary": {"used_percent": 44, "window_minutes": 10080, "reset_after_seconds": 240888, "reset_at": 1789811413}
	},
	"code_review_rate_limits": null,
	"additional_rate_limits": null,
	"credits": {"has_credits": true, "unlimited": false, "balance": null},
	"promo": null
}`

// ensureSettingsTable creates the settings table the snapshot store writes to. In production
// migration 001 creates it on the shared storage DB, but the request-log manager the tests
// build runs no migrations, so the schema is mirrored here — same shape as
// internal/database/migrations/001_config_tables.sql.
func ensureSettingsTable(t *testing.T, s *Server) {
	t.Helper()

	_, err := s.requestLogManager.GetDB().Exec(`
		CREATE TABLE IF NOT EXISTS settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL,
			category TEXT NOT NULL DEFAULT 'general',
			updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
		)`)
	if err != nil {
		t.Fatalf("create settings table: %v", err)
	}
}

func newCodexWSHandshake(t *testing.T, authorization string) *http.Request {
	t.Helper()

	req, err := http.NewRequest(http.MethodGet, "https://chatgpt.com/backend-api/codex/responses", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	return req
}

func TestWSCaptureTrackerRecordsRateLimitsFrame(t *testing.T) {
	manager := newForwardProxyTestRequestLogManager(t)
	s := &Server{requestLogManager: manager, enabled: true}
	tracker := newWSCaptureTracker(s, newCodexWSHandshake(t, "Bearer "+testJWT(testCodexAccessTokenClaims)), "chatgpt.com", xInitiatorCostWindowRef{})

	tracker.observeClientMessage([]byte(`{"type":"response.create","model":"gpt-5.6-luna"}`))
	tracker.observeUpstreamMessage([]byte(codexRateLimitsFrame))

	entries := s.InterceptedCodexQuotas()
	if len(entries) != 1 {
		t.Fatalf("InterceptedCodexQuotas length = %d, want 1: %+v", len(entries), entries)
	}
	entry := entries[0]
	if entry.AccountID != "00000000-0000-4000-8000-000000000001" {
		t.Fatalf("AccountID = %q, want the account from the handshake bearer", entry.AccountID)
	}
	if entry.MaskedAccountID != "00000000...0001" {
		t.Fatalf("MaskedAccountID = %q, want it masked", entry.MaskedAccountID)
	}
	if entry.PlanType != "team" {
		t.Fatalf("PlanType = %q, want team", entry.PlanType)
	}
	if entry.Source != codexQuotaSourceWebSocket {
		t.Fatalf("Source = %q, want %q", entry.Source, codexQuotaSourceWebSocket)
	}
	if entry.Domain != "chatgpt.com" {
		t.Fatalf("Domain = %q, want chatgpt.com", entry.Domain)
	}
	if entry.Quota == nil {
		t.Fatal("Quota snapshot is nil")
	}
	if entry.Quota.PrimaryWindowMinutes != 300 || entry.Quota.PrimaryResetAt.Unix() != 1789588378 {
		t.Fatalf("unexpected 5h window: minutes=%d resetAt=%d",
			entry.Quota.PrimaryWindowMinutes, entry.Quota.PrimaryResetAt.Unix())
	}
	if entry.Quota.SecondaryUsedPercent != 44 || entry.Quota.SecondaryWindowMinutes != 10080 || entry.Quota.SecondaryResetAt.Unix() != 1789811413 {
		t.Fatalf("unexpected weekly window: used=%d minutes=%d resetAt=%d",
			entry.Quota.SecondaryUsedPercent, entry.Quota.SecondaryWindowMinutes, entry.Quota.SecondaryResetAt.Unix())
	}
	if entry.UpdatedAt.IsZero() {
		t.Fatal("UpdatedAt should be set")
	}
}

// The frame is connection-level: Codex can send it before the first response.create and after a
// completion, and neither case may be dropped.
func TestWSCaptureTrackerRecordsRateLimitsOutsideATurn(t *testing.T) {
	manager := newForwardProxyTestRequestLogManager(t)

	t.Run("before any create", func(t *testing.T) {
		s := &Server{requestLogManager: manager, enabled: true}
		tracker := newWSCaptureTracker(s, newCodexWSHandshake(t, "Bearer "+testJWT(testCodexAccessTokenClaims)), "chatgpt.com", xInitiatorCostWindowRef{})

		tracker.observeUpstreamMessage([]byte(codexRateLimitsFrame))

		if len(s.InterceptedCodexQuotas()) != 1 {
			t.Fatal("a frame arriving before the first create was dropped")
		}
		if tracker.requestLogID != "" {
			t.Fatalf("requestLogID = %q, want no row to have been started", tracker.requestLogID)
		}
	})

	t.Run("after completion", func(t *testing.T) {
		s := &Server{requestLogManager: manager, enabled: true}
		tracker := newWSCaptureTracker(s, newCodexWSHandshake(t, "Bearer "+testJWT(testCodexAccessTokenClaims)), "chatgpt.com", xInitiatorCostWindowRef{})

		tracker.observeClientMessage([]byte(`{"type":"response.create","model":"gpt-5.6-luna"}`))
		tracker.observeUpstreamMessage([]byte(`{"type":"response.completed","response":{"usage":{"output_tokens":9}}}`))
		tracker.observeUpstreamMessage([]byte(codexRateLimitsFrame))

		if len(s.InterceptedCodexQuotas()) != 1 {
			t.Fatal("a frame arriving after completion was dropped")
		}
	})
}

// A rate-limits frame is not model output. Letting it set the first-payload time would report a
// first token for a response that has streamed nothing.
func TestWSCaptureTrackerRateLimitsFrameDoesNotAffectFirstToken(t *testing.T) {
	manager := newForwardProxyTestRequestLogManager(t)
	s := &Server{requestLogManager: manager, enabled: true}
	tracker := newWSCaptureTracker(s, newCodexWSHandshake(t, "Bearer "+testJWT(testCodexAccessTokenClaims)), "chatgpt.com", xInitiatorCostWindowRef{})

	tracker.observeClientMessage([]byte(`{"type":"response.create","model":"gpt-5.6-luna"}`))
	tracker.observeUpstreamMessage([]byte(codexRateLimitsFrame))

	if tracker.firstPayloadTime != nil {
		t.Fatal("firstPayloadTime was set by a rate-limits frame")
	}
	if tracker.firstTokenTime != nil {
		t.Fatal("firstTokenTime was set by a rate-limits frame")
	}

	tracker.observeUpstreamMessage([]byte(`{"type":"response.output_text.delta","delta":"Hi"}`))
	if tracker.firstPayloadTime == nil {
		t.Fatal("firstPayloadTime should be set by real streamed output")
	}
}

func TestRecordInterceptedCodexQuotaIgnoresUnusableInput(t *testing.T) {
	manager := newForwardProxyTestRequestLogManager(t)

	t.Run("unresolved account", func(t *testing.T) {
		s := &Server{requestLogManager: manager, enabled: true}
		// No Authorization header, so the account cannot be resolved; merging two accounts
		// under a shared key would report windows belonging to neither.
		tracker := newWSCaptureTracker(s, newCodexWSHandshake(t, ""), "chatgpt.com", xInitiatorCostWindowRef{})

		tracker.observeUpstreamMessage([]byte(codexRateLimitsFrame))

		if got := len(s.InterceptedCodexQuotas()); got != 0 {
			t.Fatalf("recorded %d snapshots for an unresolved account, want 0", got)
		}
	})

	t.Run("unparseable frame", func(t *testing.T) {
		s := &Server{requestLogManager: manager, enabled: true}
		tracker := newWSCaptureTracker(s, newCodexWSHandshake(t, "Bearer "+testJWT(testCodexAccessTokenClaims)), "chatgpt.com", xInitiatorCostWindowRef{})

		tracker.observeUpstreamMessage([]byte(`{"type":"codex.rate_limits","rate_limits":{}}`))

		if got := len(s.InterceptedCodexQuotas()); got != 0 {
			t.Fatalf("recorded %d snapshots for a frame with no windows, want 0", got)
		}
	})
}

// Two accounts commonly share one proxy, so their snapshots must not overwrite each other.
func TestInterceptedCodexQuotasKeepAccountsSeparate(t *testing.T) {
	manager := newForwardProxyTestRequestLogManager(t)
	s := &Server{requestLogManager: manager, enabled: true}

	first := interceptedCodexAccount{AccountID: "account-one", PlanType: "plus"}
	second := interceptedCodexAccount{AccountID: "account-two", PlanType: "team"}
	s.observeCodexRateLimitsFrame(first, "chatgpt.com", []byte(codexRateLimitsFrame))
	s.observeCodexRateLimitsFrame(second, "chatgpt.com", []byte(codexRateLimitsFrame))

	entries := s.InterceptedCodexQuotas()
	if len(entries) != 2 {
		t.Fatalf("InterceptedCodexQuotas length = %d, want 2: %+v", len(entries), entries)
	}
	seen := map[string]bool{}
	for _, entry := range entries {
		seen[entry.AccountID] = true
	}
	if !seen["account-one"] || !seen["account-two"] {
		t.Fatalf("both accounts should be listed, got %+v", seen)
	}
}

func TestInterceptedCodexQuotasAreCapped(t *testing.T) {
	manager := newForwardProxyTestRequestLogManager(t)
	s := &Server{requestLogManager: manager, enabled: true}

	// Account IDs can come from a client-supplied header, so the set must not grow without
	// bound. Observations are stamped in order so the eviction victim is predictable.
	total := maxInterceptedCodexQuotaAccounts + 4
	base := time.Now().Add(-time.Duration(total) * time.Minute)
	for i := 0; i < total; i++ {
		info, err := quota.ParseCodexUsagePayload([]byte(codexRateLimitsFrame))
		if err != nil {
			t.Fatalf("ParseCodexUsagePayload failed: %v", err)
		}
		info.UpdatedAt = base.Add(time.Duration(i) * time.Minute)
		s.recordInterceptedCodexQuota(
			interceptedCodexAccount{AccountID: fmt.Sprintf("account-%02d", i)},
			"chatgpt.com",
			codexQuotaSourceWebSocket,
			info,
		)
	}

	entries := s.InterceptedCodexQuotas()
	if len(entries) != maxInterceptedCodexQuotaAccounts {
		t.Fatalf("InterceptedCodexQuotas length = %d, want %d", len(entries), maxInterceptedCodexQuotaAccounts)
	}
	if entries[0].AccountID != fmt.Sprintf("account-%02d", total-1) {
		t.Fatalf("expected the newest account first, got %q", entries[0].AccountID)
	}
	oldestKept := fmt.Sprintf("account-%02d", total-maxInterceptedCodexQuotaAccounts)
	if entries[len(entries)-1].AccountID != oldestKept {
		t.Fatalf("expected %q to be the oldest survivor, got %q", oldestKept, entries[len(entries)-1].AccountID)
	}
}

func TestInterceptedCodexQuotasSurviveReload(t *testing.T) {
	manager := newForwardProxyTestRequestLogManager(t)
	writer := &Server{requestLogManager: manager, enabled: true}
	ensureSettingsTable(t, writer)

	account := interceptedCodexAccount{AccountID: "00000000-0000-4000-8000-000000000001", PlanType: "team"}
	writer.observeCodexRateLimitsFrame(account, "chatgpt.com", []byte(codexRateLimitsFrame))

	reader := &Server{requestLogManager: manager}
	if err := reader.loadInterceptedCodexQuotas(); err != nil {
		t.Fatalf("loadInterceptedCodexQuotas failed: %v", err)
	}

	entries := reader.InterceptedCodexQuotas()
	if len(entries) != 1 {
		t.Fatalf("InterceptedCodexQuotas length = %d after reload, want 1", len(entries))
	}
	entry := entries[0]
	if entry.AccountID != account.AccountID || entry.PlanType != "team" {
		t.Fatalf("unexpected entry after reload: %+v", entry)
	}
	if entry.Quota == nil || entry.Quota.SecondaryUsedPercent != 44 || entry.Quota.SecondaryWindowMinutes != 10080 {
		t.Fatalf("quota windows did not survive the reload: %+v", entry.Quota)
	}
	if entry.Quota.SecondaryResetAt.Unix() != 1789811413 {
		t.Fatalf("SecondaryResetAt = %d after reload, want 1789811413", entry.Quota.SecondaryResetAt.Unix())
	}
}

func TestLoadInterceptedCodexQuotasWithoutStoredRow(t *testing.T) {
	manager := newForwardProxyTestRequestLogManager(t)
	s := &Server{requestLogManager: manager}
	ensureSettingsTable(t, s)

	err := s.loadInterceptedCodexQuotas()
	if err == nil {
		t.Fatal("expected os.ErrNotExist when nothing has been stored")
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("loadInterceptedCodexQuotas error = %v, want os.ErrNotExist", err)
	}
	if got := len(s.InterceptedCodexQuotas()); got != 0 {
		t.Fatalf("listed %d snapshots with nothing stored, want 0", got)
	}
}

// codexQuotaResponseHeaders is the X-Codex-* set captured from a successful
// POST https://chatgpt.com/backend-api/codex/responses on 2026-09-16. The HTTP transport
// reports limits here; the WebSocket reports them in a frame instead.
func codexQuotaResponseHeaders() http.Header {
	return http.Header{
		"Content-Type":                     []string{"text/event-stream"},
		"X-Codex-Plan-Type":                []string{"team"},
		"X-Codex-Active-Limit":             []string{"premium"},
		"X-Codex-Primary-Used-Percent":     []string{"0"},
		"X-Codex-Primary-Window-Minutes":   []string{"300"},
		"X-Codex-Primary-Reset-At":         []string{"1789588378"},
		"X-Codex-Secondary-Used-Percent":   []string{"44"},
		"X-Codex-Secondary-Window-Minutes": []string{"10080"},
		"X-Codex-Secondary-Reset-At":       []string{"1789811413"},
		"X-Codex-Credits-Has-Credits":      []string{"True"},
	}
}

// Exercises the real HTTP capture path, not just the helper: the snapshot must be recorded and
// the client's bytes must be untouched by the extra observation.
func TestProxySSEResponseRecordsCodexQuotaHeaders(t *testing.T) {
	manager := newForwardProxyTestRequestLogManager(t)
	s := &Server{requestLogManager: manager, enabled: true}
	ensureSettingsTable(t, s)

	pending := &requestlog.RequestLog{
		Status:      requestlog.StatusPending,
		InitialTime: time.Now(),
		Type:        "responses",
		Endpoint:    "/backend-api/codex/responses",
		ChannelUID:  forwardProxyChannelUID,
		ChannelName: forwardProxyChannelName,
	}
	if err := manager.Add(pending); err != nil {
		t.Fatalf("failed to add pending log: %v", err)
	}

	req := httptest.NewRequest(http.MethodPost, "https://chatgpt.com/backend-api/codex/responses", strings.NewReader(`{"stream":true}`))
	req.Header.Set("Authorization", "Bearer "+testJWT(testCodexAccessTokenClaims))
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header:     codexQuotaResponseHeaders(),
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			`data: {"type":"response.output_text.delta","delta":"hi"}`,
			"",
			`data: {"type":"response.completed","response":{"usage":{"input_tokens":1,"output_tokens":1}}}`,
			"",
		}, "\n"))),
	}

	var clientSink bytes.Buffer
	s.proxySSEResponse(&clientSink, resp, req, "chatgpt.com", xInitiatorCostWindowRef{}, time.Now(), nil, pending.ID)

	entries := s.InterceptedCodexQuotas()
	if len(entries) != 1 {
		t.Fatalf("InterceptedCodexQuotas length = %d, want 1", len(entries))
	}
	entry := entries[0]
	if entry.Source != codexQuotaSourceHeaders {
		t.Fatalf("Source = %q, want %q", entry.Source, codexQuotaSourceHeaders)
	}
	if entry.PlanType != "team" || entry.AccountID != "00000000-0000-4000-8000-000000000001" {
		t.Fatalf("unexpected identity: plan=%q account=%q", entry.PlanType, entry.AccountID)
	}
	if entry.Quota == nil {
		t.Fatal("Quota snapshot is nil")
	}
	if entry.Quota.PrimaryWindowMinutes != 300 || entry.Quota.PrimaryResetAt.Unix() != 1789588378 {
		t.Fatalf("unexpected 5h window: minutes=%d resetAt=%d",
			entry.Quota.PrimaryWindowMinutes, entry.Quota.PrimaryResetAt.Unix())
	}
	if entry.Quota.SecondaryUsedPercent != 44 || entry.Quota.SecondaryWindowMinutes != 10080 || entry.Quota.SecondaryResetAt.Unix() != 1789811413 {
		t.Fatalf("unexpected weekly window: used=%d minutes=%d resetAt=%d",
			entry.Quota.SecondaryUsedPercent, entry.Quota.SecondaryWindowMinutes, entry.Quota.SecondaryResetAt.Unix())
	}
	if entry.Quota.ActiveLimit != "premium" {
		t.Fatalf("ActiveLimit = %q, want premium (headers carry it, the frame does not)", entry.Quota.ActiveLimit)
	}

	// The observation must not have consumed or altered what the client receives.
	if !strings.Contains(clientSink.String(), `"delta":"hi"`) {
		t.Fatalf("client did not receive the streamed body: %q", clientSink.String())
	}
	if !strings.Contains(clientSink.String(), "response.completed") {
		t.Fatalf("client did not receive the terminal event: %q", clientSink.String())
	}
}

func TestObserveCodexQuotaHeadersIgnoresUnusableResponses(t *testing.T) {
	tests := []struct {
		name           string
		requestHeader  http.Header
		responseHeader http.Header
	}{
		{
			name:           "no codex headers",
			requestHeader:  http.Header{"Authorization": []string{"Bearer " + testJWT(testCodexAccessTokenClaims)}},
			responseHeader: http.Header{"Content-Type": []string{"text/event-stream"}},
		},
		{
			name:           "codex headers but no credential",
			requestHeader:  http.Header{},
			responseHeader: codexQuotaResponseHeaders(),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := &Server{enabled: true}
			s.observeCodexQuotaHeaders(tc.requestHeader, tc.responseHeader, "chatgpt.com")

			if got := len(s.InterceptedCodexQuotas()); got != 0 {
				t.Fatalf("recorded %d snapshots, want 0", got)
			}
		})
	}
}

// Newest first, so the UI can show the most recently active account at the top.
func TestInterceptedCodexQuotasSortNewestFirst(t *testing.T) {
	s := &Server{}
	s.codexQuota = map[string]InterceptedCodexQuota{
		"older":  {AccountID: "older", UpdatedAt: time.Now().Add(-time.Hour)},
		"newest": {AccountID: "newest", UpdatedAt: time.Now()},
	}

	entries := s.InterceptedCodexQuotas()
	if len(entries) != 2 || entries[0].AccountID != "newest" {
		t.Fatalf("expected the newest snapshot first, got %+v", entries)
	}
}

func TestInterceptedCodexQuotasResolveAccountAliases(t *testing.T) {
	manager := newForwardProxyTestRequestLogManager(t)
	s := newAliasTestServer(t, manager)

	account := interceptedCodexAccount{AccountID: "00000000-0000-4000-8000-000000000001", PlanType: "team"}
	s.observeCodexRateLimitsFrame(account, "chatgpt.com", []byte(codexRateLimitsFrame))

	if got := s.InterceptedCodexQuotas()[0].Alias; got != "" {
		t.Fatalf("Alias = %q before one is configured, want empty", got)
	}

	cfg := s.GetConfig()
	cfg.CodexAccountAliases = map[string]string{account.AccountID: "  Company  "}
	if err := s.UpdateConfig(cfg); err != nil {
		t.Fatalf("UpdateConfig failed: %v", err)
	}

	// Resolved on read, so renaming takes effect without waiting for the next observation.
	entry := s.InterceptedCodexQuotas()[0]
	if entry.Alias != "Company" {
		t.Fatalf("Alias = %q, want the trimmed configured label", entry.Alias)
	}
	if entry.MaskedAccountID != "00000000...0001" || entry.PlanType != "team" {
		t.Fatalf("aliasing must not disturb the rest of the entry: %+v", entry)
	}

	// Blank is how the UI deletes an alias.
	cfg = s.GetConfig()
	cfg.CodexAccountAliases = map[string]string{account.AccountID: "   "}
	if err := s.UpdateConfig(cfg); err != nil {
		t.Fatalf("UpdateConfig failed: %v", err)
	}
	if got := s.InterceptedCodexQuotas()[0].Alias; got != "" {
		t.Fatalf("Alias = %q after clearing, want empty", got)
	}
}

func TestCodexAccountAliasesSurviveAConfigReload(t *testing.T) {
	manager := newForwardProxyTestRequestLogManager(t)
	s := newAliasTestServer(t, manager)

	cfg := s.GetConfig()
	cfg.CodexAccountAliases = map[string]string{
		"account-one":   "Personal",
		"":              "dropped: no account",
		"account-two":   "   ",
		"account-three": strings.Repeat("x", maxCodexAccountAliasLength+10),
		// Multi-byte label: truncation must cut runes, not bytes, or the config file ends up
		// holding invalid UTF-8.
		"account-four": strings.Repeat("é", maxCodexAccountAliasLength+10),
	}
	if err := s.UpdateConfig(cfg); err != nil {
		t.Fatalf("UpdateConfig failed: %v", err)
	}

	reloaded := s.GetConfig().CodexAccountAliases
	if reloaded["account-one"] != "Personal" {
		t.Fatalf("expected the alias to round-trip, got %+v", reloaded)
	}
	if _, ok := reloaded[""]; ok {
		t.Fatalf("a blank account ID must be dropped, got %+v", reloaded)
	}
	if _, ok := reloaded["account-two"]; ok {
		t.Fatalf("a blank alias must be dropped, got %+v", reloaded)
	}
	if len(reloaded["account-three"]) != maxCodexAccountAliasLength {
		t.Fatalf("expected the alias to be capped at %d, got %d",
			maxCodexAccountAliasLength, len(reloaded["account-three"]))
	}

	if got := []rune(reloaded["account-four"]); len(got) != maxCodexAccountAliasLength {
		t.Fatalf("expected the alias capped at %d runes, got %d", maxCodexAccountAliasLength, len(got))
	}
	if !utf8.ValidString(reloaded["account-four"]) {
		t.Fatalf("truncation produced invalid UTF-8: %q", reloaded["account-four"])
	}

	// Account IDs are opaque; unlike hosts they must not be lower-cased.
	mixedCase := "B285CB27-B88E"
	cfg = s.GetConfig()
	cfg.CodexAccountAliases = map[string]string{mixedCase: "Mixed"}
	if err := s.UpdateConfig(cfg); err != nil {
		t.Fatalf("UpdateConfig failed: %v", err)
	}
	if s.GetConfig().CodexAccountAliases[mixedCase] != "Mixed" {
		t.Fatalf("account IDs must keep their case, got %+v", s.GetConfig().CodexAccountAliases)
	}
}

// newAliasTestServer builds a server with a real config file, so UpdateConfig can persist.
func newAliasTestServer(t *testing.T, manager *requestlog.Manager) *Server {
	t.Helper()

	baseDir := t.TempDir()
	s, err := NewServer(ServerConfig{
		Port:              8443,
		BindAddress:       "127.0.0.1",
		CertDir:           filepath.Join(baseDir, "certs"),
		ConfigDir:         filepath.Join(baseDir, "config"),
		RequestLogManager: manager,
		Enabled:           true,
	})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	return s
}

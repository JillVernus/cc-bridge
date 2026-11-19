package forwardproxy

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/database"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
)

func TestSubscriptionIdentityCapturedAcrossHTTPTransports(t *testing.T) {
	for _, mode := range []string{"sse", "json"} {
		for _, provider := range []string{"codex", "claude"} {
			for _, id := range []string{"account-a", "account-b"} {
				t.Run(mode+"/"+provider+"/"+id, func(t *testing.T) {
					manager := newForwardProxyTestRequestLogManager(t)
					s := &Server{requestLogManager: manager}
					path := "/backend-api/codex/responses"
					if provider == "claude" {
						path = "/v1/messages"
					}
					req := httptest.NewRequest(http.MethodPost, "https://example.test"+path, nil)
					if provider == "claude" {
						req.Header.Set("Authorization", "Bearer sk-ant-oat-test")
					} else {
						req.Header.Set("Chatgpt-Account-Id", id)
					}
					pending, _ := createInterceptedPendingLog(req, time.Now(), "example.test", nil, "", "", "example.test")
					if err := manager.Add(pending); err != nil {
						t.Fatal(err)
					}
					header := http.Header{}
					if provider == "claude" {
						header.Set("Anthropic-Organization-Id", id)
					}
					resp := &http.Response{StatusCode: 200, Header: header, Body: io.NopCloser(strings.NewReader("{}"))}
					var output bytes.Buffer
					if mode == "sse" {
						s.proxySSEResponse(&output, resp, req, "example.test", xInitiatorCostWindowRef{}, pending.InitialTime, nil, pending.ID)
					} else {
						s.proxyJSONResponse(&output, resp, req, "example.test", xInitiatorCostWindowRef{}, pending.InitialTime, nil, pending.ID, nil)
					}
					got, err := manager.GetByID(pending.ID)
					if err != nil {
						t.Fatal(err)
					}
					if got.SubscriptionAccountKey != provider+":"+id {
						t.Fatalf("identity = %q", got.SubscriptionAccountKey)
					}
				})
			}
		}
	}
}

func TestSubscriptionIdentityDoesNotGuessClaudeOrMislabelAPIKeys(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "https://api.anthropic.com/v1/messages", nil)
	req.Header.Set("x-api-key", "sk-ant-api-test")
	header := http.Header{"Anthropic-Organization-Id": []string{"org"}}
	if subscriptionAccountKey(req, header) != "" {
		t.Fatal("API-key request mislabeled as a subscription")
	}
	req.Header.Set("Authorization", "Bearer sk-ant-oat-test")
	if subscriptionAccountKey(req, nil) != "" {
		t.Fatal("missing organization was guessed")
	}
	if subscriptionAccountKey(req, header) != "claude:org" {
		t.Fatal("subscription organization was not captured")
	}
}

func TestSubscriptionIdentityWebSocketRetainedOnError(t *testing.T) {
	manager := newForwardProxyTestRequestLogManager(t)
	tracker := newWSCaptureTracker(&Server{requestLogManager: manager}, newCodexWSHandshake(t, "Bearer "+testJWT(testCodexAccessTokenClaims)), "chatgpt.com", xInitiatorCostWindowRef{})
	tracker.observeClientMessage([]byte(`{"type":"response.create","model":"test"}`))
	tracker.completeErrorLocked(502, "test upstream failure")
	got, err := manager.GetByID(tracker.requestLogID)
	if err != nil {
		t.Fatal(err)
	}
	if got.SubscriptionAccountKey != "codex:00000000-0000-4000-8000-000000000001" {
		t.Fatal("WebSocket error dropped identity")
	}
}

func TestLegacyLabelsMoveToSharedDBWithoutResurrection(t *testing.T) {
	dir := t.TempDir()
	db, err := database.New(database.Config{Type: database.DialectSQLite, URL: filepath.Join(dir, "test.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := database.RunMigrations(db); err != nil {
		t.Fatal(err)
	}
	manager, err := requestlog.NewManagerWithDB(db, "")
	if err != nil {
		t.Fatal(err)
	}
	configDir := filepath.Join(dir, "config")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(configDir, "forward-proxy.json")
	if err := os.WriteFile(file, []byte(`{"enabled":true,"codexAccountAliases":{"a":"Legacy"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := ServerConfig{ConfigDir: configDir, CertDir: filepath.Join(dir, "certs"), RequestLogManager: manager}
	server, err := NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if server.GetConfig().CodexAccountAliases["a"] != "Legacy" {
		t.Fatal("legacy label was lost")
	}
	if err := manager.SetSubscriptionAccountAlias("codex", "a", ""); err != nil {
		t.Fatal(err)
	}
	if err := manager.SetSubscriptionAccountAlias("claude", "org", "Engineering"); err != nil {
		t.Fatal(err)
	}
	restored, err := NewServer(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if restored.GetConfig().CodexAccountAliases["a"] != "" || restored.GetConfig().ClaudeAccountAliases["org"] != "Engineering" {
		t.Fatal("labels did not survive restart")
	}
	updated := restored.GetConfig()
	updated.Enabled = false
	updated.CodexAccountAliases = nil
	updated.ClaudeAccountAliases = nil
	if err := manager.SetSubscriptionAccountAlias("codex", "a", "Saved separately"); err != nil {
		t.Fatal(err)
	}
	if err := manager.SetSubscriptionAccountAlias("claude", "org", "Saved separately Claude"); err != nil {
		t.Fatal(err)
	}
	if err := restored.UpdateConfig(updated); err != nil {
		t.Fatal(err)
	}
	if got := restored.GetConfig().CodexAccountAliases["a"]; got != "Saved separately" {
		t.Fatalf("proxy switch save overwrote account label: %q", got)
	}
	if got := restored.GetConfig().ClaudeAccountAliases["org"]; got != "Saved separately Claude" {
		t.Fatalf("proxy switch save overwrote Claude label: %q", got)
	}
	failingConfig := restored.GetConfig()
	failingConfig.CodexAccountAliases = map[string]string{"a": "Must roll back"}
	restored.configPath = dir // Writing config over a directory must fail, not update account labels.
	if err := restored.UpdateConfig(failingConfig); err == nil {
		t.Fatal("config write failure was ignored")
	}
	if got := restored.GetConfig().CodexAccountAliases["a"]; got != "Saved separately" {
		t.Fatalf("failed config save changed account label: %q", got)
	}
	restored.configPath = file
	saved, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(saved, []byte("AccountAliases")) {
		t.Fatal("runtime labels still written to JSON")
	}
}

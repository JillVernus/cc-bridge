package forwardproxy

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/requestlog"
)

func TestSubscriptionQuotaObservationsBroadcastWithoutLogEvents(t *testing.T) {
	for _, source := range []string{"websocket", "after-completion", "codex-headers", "usage-endpoint", "claude-headers"} {
		t.Run(source, func(t *testing.T) {
			manager := newForwardProxyTestRequestLogManager(t)
			s := &Server{requestLogManager: manager, enabled: true}
			ensureSettingsTable(t, s)
			req := newCodexWSHandshake(t, "Bearer "+testJWT(testCodexAccessTokenClaims))
			tracker := newWSCaptureTracker(s, req, "chatgpt.com", xInitiatorCostWindowRef{})
			if source == "after-completion" {
				tracker.observeClientMessage([]byte(`{"type":"response.create","model":"gpt-5.6-luna"}`))
				tracker.observeUpstreamMessage([]byte(`{"type":"response.completed","response":{"usage":{"output_tokens":9}}}`))
			}
			broadcaster := manager.GetBroadcaster()
			id, events := broadcaster.Subscribe()
			defer broadcaster.Unsubscribe(id)
			// Consecutive observations require no quiet period and no request-log row.
			for i := 0; i < 20; i++ {
				switch source {
				case "websocket", "after-completion":
					tracker.observeUpstreamMessage([]byte(codexRateLimitsFrame))
				case "codex-headers":
					s.observeCodexQuotaHeaders(req.Header, codexQuotaResponseHeaders(), "chatgpt.com")
				case "usage-endpoint":
					s.observeCodexUsageEndpointResponse(codexUsageEndpointUsage, req.Header, "chatgpt.com", "/backend-api/wham/usage", http.StatusOK, []byte(codexUsageEndpointPayload))
				case "claude-headers":
					s.observeAnthropicQuotaHeaders(anthropicQuotaResponseHeaders(), "api.anthropic.com")
				}
				select {
				case event := <-events:
					if event.Type != requestlog.EventSubscriptionQuota {
						t.Fatalf("expected quota event, got %q", event.Type)
					}
					payload := event.Data.(requestlog.SubscriptionQuotaPayload)
					provider := "codex"
					if source == "claude-headers" {
						provider = "claude"
					}
					var accounts []struct {
						Quota json.RawMessage `json:"quota"`
					}
					if err := json.Unmarshal(payload.Accounts, &accounts); err != nil {
						t.Fatal(err)
					}
					if payload.Provider != provider || len(accounts) != 1 || len(accounts[0].Quota) == 0 {
						t.Fatalf("missing live snapshot: %+v", payload)
					}
				default:
					t.Fatalf("observation %d emitted no quota event", i)
				}
			}
		})
	}
}

func TestSubscriptionQuotaBroadcastSurvivesPersistenceFailure(t *testing.T) {
	manager := newForwardProxyTestRequestLogManager(t)
	s := &Server{requestLogManager: manager, enabled: true}
	// No settings table: the live snapshot must still be delivered if persistence fails.
	id, events := manager.GetBroadcaster().Subscribe()
	defer manager.GetBroadcaster().Unsubscribe(id)
	s.observeAnthropicQuotaHeaders(anthropicQuotaResponseHeaders(), "api.anthropic.com")
	select {
	case event := <-events:
		if event.Type != requestlog.EventSubscriptionQuota {
			t.Fatalf("unexpected event %q", event.Type)
		}
	default:
		t.Fatal("persistence failure prevented live quota update")
	}
}

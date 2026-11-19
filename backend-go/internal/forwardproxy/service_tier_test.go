package forwardproxy

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/requestlog"
)

func TestCreateInterceptedPendingLogRecordsServiceTier(t *testing.T) {
	for _, tt := range []struct {
		name string
		path string
		body string
		want string
	}{
		{"claude fast", "/v1/messages", `{"speed":"fast"}`, "priority"},
		{"claude normal", "/v1/messages", `{"speed":"standard"}`, ""},
		{"claude normalizes speed", "/v1/messages", `{"speed":" FAST "}`, "priority"},
		{"claude service tier is not speed", "/v1/messages", `{"service_tier":"priority"}`, ""},
		{"codex priority", "/backend-api/codex/responses", `{"service_tier":"priority"}`, "priority"},
		{"responses normalizes priority", "/v1/responses", `{"service_tier":" Priority "}`, "priority"},
		{"responses default", "/v1/responses", `{"service_tier":"default"}`, "default"},
		{"responses flex", "/v1/responses", `{"service_tier":"flex"}`, "flex"},
		{"responses speed fallback", "/v1/responses", `{"speed":"fast"}`, "priority"},
		{"explicit tier wins over speed", "/v1/responses", `{"service_tier":"default","speed":"fast"}`, "default"},
		{"chat priority", "/v1/chat/completions", `{"service_tier":"priority"}`, "priority"},
		{"chat ignores speed", "/v1/chat/completions", `{"speed":"fast"}`, ""},
		{"gemini ignores unrelated fields", "/v1beta/models/gemini:generateContent", `{"speed":"fast","service_tier":"priority"}`, ""},
		{"unknown endpoint", "/v1/embeddings", `{"speed":"fast","service_tier":"priority"}`, ""},
		{"no tier", "/v1/responses", `{}`, ""},
		{"empty body", "/v1/responses", "", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "https://api.example.com"+tt.path, nil)
			record, _ := createInterceptedPendingLog(req, time.Now(), "api.example.com", []byte(tt.body), "", "", "api.example.com")
			if record.ServiceTier != tt.want {
				t.Errorf("ServiceTier = %q, want %q", record.ServiceTier, tt.want)
			}
			if record.ServiceTierOverridden {
				t.Error("capturing a service tier must not mark it as overridden")
			}
		})
	}
}

func TestWSCaptureTrackerRecordsServiceTierPerTurn(t *testing.T) {
	manager := newForwardProxyTestRequestLogManager(t)
	s := &Server{requestLogManager: manager, enabled: true}
	req := httptest.NewRequest(http.MethodGet, "https://chatgpt.com/backend-api/codex/responses", nil)
	tracker := newWSCaptureTracker(s, req, "chatgpt.com", xInitiatorCostWindowRef{})

	for _, tt := range []struct {
		name string
		body string
		want string
	}{
		{"priority", `{"type":"response.create","model":"gpt-5","service_tier":"priority"}`, "priority"},
		{"normal after priority", `{"type":"response.create","model":"gpt-5"}`, ""},
		{"speed fallback", `{"type":"response.create","model":"gpt-5","speed":"fast"}`, "priority"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			clientID, events := manager.GetBroadcaster().Subscribe()
			defer manager.GetBroadcaster().Unsubscribe(clientID)
			tracker.observeClientMessage([]byte(tt.body))
			pending := fetchLogByID(t, manager, tracker.requestLogID)
			if pending == nil || pending.Status != requestlog.StatusPending {
				t.Fatal("expected a pending WebSocket request log")
			}
			if pending.ServiceTier != tt.want {
				t.Errorf("pending ServiceTier = %q, want %q", pending.ServiceTier, tt.want)
			}
			select {
			case event := <-events:
				payload, ok := event.Data.(requestlog.LogCreatedPayload)
				if !ok || payload.ServiceTier != tt.want {
					t.Fatalf("log:created lost service tier: %+v", event)
				}
			default:
				t.Fatal("missing log:created event")
			}

			tracker.observeUpstreamMessage([]byte(`{"type":"response.completed","response":{"model":"gpt-5","usage":{"input_tokens":4,"output_tokens":2}}}`))
			completed := fetchLogByID(t, manager, tracker.requestLogID)
			if completed == nil || completed.Status != requestlog.StatusCompleted {
				t.Fatal("expected a completed WebSocket request log")
			}
			if completed.ServiceTier != tt.want {
				t.Errorf("completed ServiceTier = %q, want %q", completed.ServiceTier, tt.want)
			}
			select {
			case event := <-events:
				payload, ok := event.Data.(requestlog.LogUpdatedPayload)
				if !ok {
					t.Fatalf("expected log:updated payload, got %+v", event)
				}
				var tier string
				if payload.ServiceTier != nil {
					tier = *payload.ServiceTier
				}
				if tier != tt.want {
					t.Errorf("log:updated ServiceTier = %q, want %q", tier, tt.want)
				}
			default:
				t.Fatal("missing log:updated event")
			}
		})
	}
}

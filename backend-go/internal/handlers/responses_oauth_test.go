package handlers

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/quota"
	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/JillVernus/cc-bridge/internal/types"
	"github.com/gin-gonic/gin"
)

func TestBuildCodexOAuthRequest_ForcesStoreFalse(t *testing.T) {
	gin.SetMode(gin.TestMode)

	testCases := []struct {
		name string
		body string
	}{
		{
			name: "strips max_output_tokens",
			body: `{
				"model":"gpt-5.4",
				"stream":true,
				"store":true,
				"max_output_tokens":123,
				"metadata":{"source":"test"}
			}`,
		},
		{
			name: "strips max_tokens",
			body: `{
				"model":"gpt-5.4",
				"stream":true,
				"store":true,
				"max_tokens":456,
				"metadata":{"source":"test"}
			}`,
		},
		{
			name: "strips both max token fields",
			body: `{
				"model":"gpt-5.4",
				"stream":true,
				"store":true,
				"max_output_tokens":123,
				"max_tokens":456,
				"metadata":{"source":"test"}
			}`,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1/responses", bytes.NewReader(nil))

			responsesReq := types.ResponsesRequest{
				Model:  "gpt-5.4",
				Stream: true,
			}

			req, _, err := buildCodexOAuthRequest(
				c,
				nil,
				&config.UpstreamConfig{ServiceType: "openai-oauth"},
				[]byte(tc.body),
				responsesReq,
				"access-token",
				"account-1",
				false,
				false,
			)
			if err != nil {
				t.Fatalf("buildCodexOAuthRequest returned error: %v", err)
			}

			payloadBytes, err := io.ReadAll(req.Body)
			if err != nil {
				t.Fatalf("failed to read built request body: %v", err)
			}

			var payload map[string]interface{}
			if err := json.Unmarshal(payloadBytes, &payload); err != nil {
				t.Fatalf("failed to parse built request body: %v", err)
			}

			store, ok := payload["store"].(bool)
			if !ok {
				t.Fatalf("expected built request to include boolean store, got %#v", payload["store"])
			}
			if store {
				t.Fatalf("expected built request store=false, got true")
			}
			if maxOutputTokens, exists := payload["max_output_tokens"]; exists {
				t.Fatalf("expected max_output_tokens to be stripped, got %#v", maxOutputTokens)
			}
			if maxTokens, exists := payload["max_tokens"]; exists {
				t.Fatalf("expected max_tokens to be stripped, got %#v", maxTokens)
			}
			if model, _ := payload["model"].(string); model != "gpt-5.4" {
				t.Fatalf("expected model to be preserved, got %q", model)
			}
			if metadata, ok := payload["metadata"].(map[string]interface{}); !ok || metadata["source"] != "test" {
				t.Fatalf("expected metadata to be preserved, got %#v", payload["metadata"])
			}
		})
	}
}

func TestRefreshCodexOAuthQuotaAfterCompletionFetchesAndStoresUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)

	usageRequests := make(chan http.Header, 1)
	usageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		usageRequests <- r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"plan_type": "pro",
			"rate_limit": {
				"primary_window": {
					"used_percent": 7,
					"limit_window_seconds": 18000,
					"reset_at": 1893456000
				},
				"secondary_window": {
					"used_percent": 13,
					"limit_window_seconds": 604800,
					"reset_at": 1894060800
				}
			}
		}`)
	}))
	defer usageServer.Close()

	oldUsageEndpoints := codexOAuthUsageEndpoints
	oldResetStatusEndpoints := codexOAuthResetCreditStatusEndpoints
	oldUsageHTTPClient := codexOAuthUsageHTTPClient
	codexOAuthUsageEndpoints = []string{usageServer.URL + "/backend-api/codex/usage"}
	codexOAuthResetCreditStatusEndpoints = nil
	codexOAuthUsageHTTPClient = usageServer.Client()
	t.Cleanup(func() {
		codexOAuthUsageEndpoints = oldUsageEndpoints
		codexOAuthResetCreditStatusEndpoints = oldResetStatusEndpoints
		codexOAuthUsageHTTPClient = oldUsageHTTPClient
	})

	refreshCodexOAuthQuotaAfterCompletion(&codexOAuthQuotaRefreshContext{
		tokens: config.OAuthTokens{
			AccessToken: "access-token",
			AccountID:   "account-id",
		},
		channelID:   3,
		stableID:    "oauth-stable-http",
		channelName: "oauth-http",
	})

	select {
	case headers := <-usageRequests:
		if got := headers.Get("Authorization"); got != "Bearer access-token" {
			t.Fatalf("usage Authorization = %q", got)
		}
		if got := headers.Get("Chatgpt-Account-Id"); got != "account-id" {
			t.Fatalf("usage Chatgpt-Account-Id = %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for quota refresh")
	}

	stored := quota.GetManager().GetStatusForChannel(3, "oauth-stable-http", "oauth-http")
	if stored == nil || stored.CodexQuota == nil {
		t.Fatalf("expected stored Codex quota, got %+v", stored)
	}
	if stored.CodexQuota.PrimaryUsedPercentValue() != 7 || stored.CodexQuota.SecondaryUsedPercentValue() != 13 {
		t.Fatalf("stored quota = primary:%v secondary:%v, want primary:7 secondary:13",
			stored.CodexQuota.PrimaryUsedPercentValue(),
			stored.CodexQuota.SecondaryUsedPercentValue())
	}
}

func TestTryResponsesChannelWithOAuthRefreshesQuotaAfterSuccessfulHTTPResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"id":"resp_http_quota",
			"object":"response",
			"model":"gpt-5",
			"output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],
			"usage":{"input_tokens":1,"output_tokens":2,"total_tokens":3}
		}`)
	}))
	defer upstreamServer.Close()

	oldResponsesEndpoint := codexOAuthResponsesEndpoint
	codexOAuthResponsesEndpoint = upstreamServer.URL
	t.Cleanup(func() { codexOAuthResponsesEndpoint = oldResponsesEndpoint })

	usageRequests := make(chan http.Header, 1)
	usageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		usageRequests <- r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"plan_type": "pro",
			"rate_limit": {
				"primary_window": {
					"used_percent": 9,
					"limit_window_seconds": 18000,
					"reset_at": 1893456000
				},
				"secondary_window": {
					"used_percent": 17,
					"limit_window_seconds": 604800,
					"reset_at": 1894060800
				}
			}
		}`)
	}))
	defer usageServer.Close()

	oldUsageEndpoints := codexOAuthUsageEndpoints
	oldResetStatusEndpoints := codexOAuthResetCreditStatusEndpoints
	oldUsageHTTPClient := codexOAuthUsageHTTPClient
	codexOAuthUsageEndpoints = []string{usageServer.URL + "/backend-api/codex/usage"}
	codexOAuthResetCreditStatusEndpoints = nil
	codexOAuthUsageHTTPClient = usageServer.Client()
	t.Cleanup(func() {
		codexOAuthUsageEndpoints = oldUsageEndpoints
		codexOAuthResetCreditStatusEndpoints = oldResetStatusEndpoints
		codexOAuthUsageHTTPClient = oldUsageHTTPClient
	})

	cfgManager := newResponsesWebSocketTestConfigManager(t)
	upstream := &config.UpstreamConfig{
		ID:          "oauth-http-quota-stable",
		Index:       4,
		Name:        "oauth-http-quota",
		ServiceType: "openai-oauth",
		OAuthTokens: &config.OAuthTokens{
			AccessToken: "access-token",
			AccountID:   "account-id",
		},
	}
	store := false
	body := []byte(`{"model":"gpt-5","input":[{"role":"user","content":"hi"}],"stream":false,"store":false}`)
	responsesReq := types.ResponsesRequest{
		Model: "gpt-5",
		Store: &store,
	}
	recorder := newCloseNotifyRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))

	startTime := time.Now()
	success, failoverErr := tryResponsesChannelWithOAuth(
		c,
		&config.EnvConfig{RequestTimeout: 30000, MaxRequestBodyMB: 20},
		cfgManager,
		session.NewSessionManager(time.Hour, 100, 100000),
		upstream,
		body,
		responsesReq,
		&startTime,
		nil,
		"",
		nil,
		4,
		"oauth-http-quota",
		false,
		nil,
	)
	if !success || failoverErr != nil {
		t.Fatalf("tryResponsesChannelWithOAuth success=%v failoverErr=%+v response=%s", success, failoverErr, recorder.Body.String())
	}

	select {
	case headers := <-usageRequests:
		if got := headers.Get("Authorization"); got != "Bearer access-token" {
			t.Fatalf("usage Authorization = %q", got)
		}
		if got := headers.Get("Chatgpt-Account-Id"); got != "account-id" {
			t.Fatalf("usage Chatgpt-Account-Id = %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for post-request quota refresh")
	}

	var stored *quota.QuotaStatus
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		stored = quota.GetManager().GetStatusForChannel(4, "oauth-http-quota-stable", "oauth-http-quota")
		if stored != nil && stored.CodexQuota != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if stored == nil || stored.CodexQuota == nil {
		t.Fatalf("expected stored Codex quota, got %+v", stored)
	}
	if stored.CodexQuota.PrimaryUsedPercentValue() != 9 || stored.CodexQuota.SecondaryUsedPercentValue() != 17 {
		t.Fatalf("stored quota = primary:%v secondary:%v, want primary:9 secondary:17",
			stored.CodexQuota.PrimaryUsedPercentValue(),
			stored.CodexQuota.SecondaryUsedPercentValue())
	}
}

func TestTryMessagesChannelWithOAuthRefreshesQuotaAfterSuccessfulHTTPResponse(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"id":"resp_messages_quota",
			"object":"response",
			"model":"gpt-5",
			"output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],
			"usage":{"input_tokens":1,"output_tokens":2,"total_tokens":3}
		}`)
	}))
	defer upstreamServer.Close()

	oldResponsesEndpoint := codexOAuthResponsesEndpoint
	codexOAuthResponsesEndpoint = upstreamServer.URL
	t.Cleanup(func() { codexOAuthResponsesEndpoint = oldResponsesEndpoint })

	usageRequests := make(chan http.Header, 1)
	usageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		usageRequests <- r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{
			"plan_type": "pro",
			"rate_limit": {
				"primary_window": {
					"used_percent": 19,
					"limit_window_seconds": 18000,
					"reset_at": 1893456000
				},
				"secondary_window": {
					"used_percent": 23,
					"limit_window_seconds": 604800,
					"reset_at": 1894060800
				}
			}
		}`)
	}))
	defer usageServer.Close()

	oldUsageEndpoints := codexOAuthUsageEndpoints
	oldResetStatusEndpoints := codexOAuthResetCreditStatusEndpoints
	oldUsageHTTPClient := codexOAuthUsageHTTPClient
	codexOAuthUsageEndpoints = []string{usageServer.URL + "/backend-api/codex/usage"}
	codexOAuthResetCreditStatusEndpoints = nil
	codexOAuthUsageHTTPClient = usageServer.Client()
	t.Cleanup(func() {
		codexOAuthUsageEndpoints = oldUsageEndpoints
		codexOAuthResetCreditStatusEndpoints = oldResetStatusEndpoints
		codexOAuthUsageHTTPClient = oldUsageHTTPClient
	})

	cfgManager := newResponsesWebSocketTestConfigManager(t)
	upstream := &config.UpstreamConfig{
		ID:          "oauth-messages-quota-stable",
		Index:       5,
		Name:        "oauth-messages-quota",
		ServiceType: "openai-oauth",
		OAuthTokens: &config.OAuthTokens{
			AccessToken: "access-token",
			AccountID:   "account-id",
		},
	}
	body := []byte(`{"model":"claude-3-5-sonnet-20241022","max_tokens":128,"messages":[{"role":"user","content":"hi"}],"stream":false}`)
	claudeReq := types.ClaudeRequest{
		Model:     "claude-3-5-sonnet-20241022",
		MaxTokens: 128,
		Messages:  []types.ClaudeMessage{{Role: "user", Content: "hi"}},
		Stream:    false,
	}
	recorder := newCloseNotifyRecorder()
	c, _ := gin.CreateTestContext(recorder)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(body))

	startTime := time.Now()
	success, failoverErr := tryMessagesChannelWithOAuth(
		c,
		&config.EnvConfig{RequestTimeout: 30000, MaxRequestBodyMB: 20},
		cfgManager,
		upstream,
		body,
		claudeReq,
		&startTime,
		nil,
		"",
		nil,
		5,
		"oauth-messages-quota",
	)
	if !success || failoverErr != nil {
		t.Fatalf("tryMessagesChannelWithOAuth success=%v failoverErr=%+v response=%s", success, failoverErr, recorder.Body.String())
	}

	select {
	case headers := <-usageRequests:
		if got := headers.Get("Authorization"); got != "Bearer access-token" {
			t.Fatalf("usage Authorization = %q", got)
		}
		if got := headers.Get("Chatgpt-Account-Id"); got != "account-id" {
			t.Fatalf("usage Chatgpt-Account-Id = %q", got)
		}
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for post-request quota refresh")
	}

	var stored *quota.QuotaStatus
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		stored = quota.GetManager().GetStatusForChannel(5, "oauth-messages-quota-stable", "oauth-messages-quota")
		if stored != nil && stored.CodexQuota != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if stored == nil || stored.CodexQuota == nil {
		t.Fatalf("expected stored Codex quota, got %+v", stored)
	}
	if stored.CodexQuota.PrimaryUsedPercentValue() != 19 || stored.CodexQuota.SecondaryUsedPercentValue() != 23 {
		t.Fatalf("stored quota = primary:%v secondary:%v, want primary:19 secondary:23",
			stored.CodexQuota.PrimaryUsedPercentValue(),
			stored.CodexQuota.SecondaryUsedPercentValue())
	}
}

func TestBuildCodexOAuthRequest_StripsEncryptedReasoningState(t *testing.T) {
	gin.SetMode(gin.TestMode)

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/responses", bytes.NewReader(nil))

	body := []byte(`{
		"model":"gpt-5.4",
		"stream":true,
		"include":["reasoning.encrypted_content","file_search_call.results"],
		"input":[
			{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]},
			{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"QVhO...fQ=="},
			{"type":"reasoning","id":"rs_2","summary":[{"type":"summary_text","text":"kept summary"}]},
			{"type":"function_call","call_id":"call_1","name":"exec_command","arguments":"{}"}
		]
	}`)

	req, _, err := buildCodexOAuthRequest(
		c,
		nil,
		&config.UpstreamConfig{ServiceType: "openai-oauth"},
		body,
		types.ResponsesRequest{Model: "gpt-5.4", Stream: true},
		"access-token",
		"account-1",
		false,
		false,
	)
	if err != nil {
		t.Fatalf("buildCodexOAuthRequest returned error: %v", err)
	}

	payloadBytes, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatalf("failed to read built request body: %v", err)
	}
	var payload map[string]interface{}
	if err := json.Unmarshal(payloadBytes, &payload); err != nil {
		t.Fatalf("failed to parse built request body: %v", err)
	}

	include, ok := payload["include"].([]interface{})
	if !ok {
		t.Fatalf("expected include to preserve non-encrypted entries, got %#v", payload["include"])
	}
	if len(include) != 1 || include[0] != "file_search_call.results" {
		t.Fatalf("include = %#v, want file_search_call.results only", include)
	}

	input := payload["input"].([]interface{})
	if len(input) != 3 {
		t.Fatalf("input length = %d, want 3 after dropping encrypted reasoning item: %#v", len(input), input)
	}
	for _, item := range input {
		itemMap, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		if _, exists := itemMap["encrypted_content"]; exists {
			t.Fatalf("encrypted_content was not stripped: %#v", itemMap)
		}
	}
	if input[1].(map[string]interface{})["type"] != "reasoning" {
		t.Fatalf("expected non-encrypted reasoning summary to remain, got %#v", input[1])
	}
}

func TestSanitizeCodexOAuthEncryptedReasoningState_StripsNestedEncryptedContent(t *testing.T) {
	reqMap := map[string]interface{}{
		"type": "response.create",
		"response": map[string]interface{}{
			"include": []interface{}{"reasoning.encrypted_content", "file_search_call.results"},
			"input": []interface{}{
				map[string]interface{}{
					"type":              "reasoning",
					"encrypted_content": "QVhO...fQ==",
				},
				map[string]interface{}{
					"type": "message",
					"content": []interface{}{
						map[string]interface{}{
							"type": "input_text",
							"text": "hello",
						},
						map[string]interface{}{
							"type":              "thinking",
							"encrypted_content": "nested-secret",
						},
					},
				},
			},
		},
	}

	sanitizeCodexOAuthEncryptedReasoningState(reqMap)

	response := reqMap["response"].(map[string]interface{})
	include := response["include"].([]interface{})
	if len(include) != 1 || include[0] != "file_search_call.results" {
		t.Fatalf("include = %#v, want file_search_call.results only", include)
	}
	input := response["input"].([]interface{})
	if len(input) != 1 {
		t.Fatalf("input length = %d, want encrypted reasoning item removed", len(input))
	}
	message := input[0].(map[string]interface{})
	content := message["content"].([]interface{})
	if len(content) != 1 {
		t.Fatalf("content length = %d, want encrypted content item removed: %#v", len(content), content)
	}
	contentPart := content[0].(map[string]interface{})
	if contentPart["type"] != "input_text" || contentPart["text"] != "hello" {
		t.Fatalf("remaining content = %#v, want hello input_text", contentPart)
	}
}

func TestBuildCodexOAuthRequest_AppliesCodexPriorityOverride(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name           string
		body           string
		overrideMode   string
		wantTier       string
		wantOverridden bool
		wantSource     string
	}{
		{
			name:           "missing tier forced to priority",
			body:           `{"model":"gpt-5-codex","stream":true,"store":true}`,
			overrideMode:   config.CodexServiceTierOverrideForceFast,
			wantTier:       "priority",
			wantOverridden: true,
		},
		{
			name:           "default tier forced to priority",
			body:           `{"model":"gpt-5-codex","stream":true,"store":true,"service_tier":"default"}`,
			overrideMode:   config.CodexServiceTierOverrideForceFast,
			wantTier:       "priority",
			wantOverridden: true,
		},
		{
			name:           "priority tier preserved without override flag",
			body:           `{"model":"gpt-5-codex","stream":true,"store":true,"service_tier":"priority"}`,
			overrideMode:   config.CodexServiceTierOverrideForceFast,
			wantTier:       "priority",
			wantOverridden: false,
		},
		{
			name:           "override off preserves default tier",
			body:           `{"model":"gpt-5-codex","stream":true,"store":true,"service_tier":"default"}`,
			overrideMode:   config.CodexServiceTierOverrideOff,
			wantTier:       "default",
			wantOverridden: false,
		},
		{
			name:           "priority tier replaced when forced default and preserves unrelated fields",
			body:           `{"model":"gpt-5-codex","stream":true,"store":true,"service_tier":"priority","metadata":{"source":"task3"}}`,
			overrideMode:   config.CodexServiceTierOverrideForceDefault,
			wantTier:       "default",
			wantOverridden: true,
			wantSource:     "task3",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1/responses", bytes.NewReader(nil))

			responsesReq := types.ResponsesRequest{
				Model:  "gpt-5-codex",
				Stream: true,
			}

			req, overridden, err := buildCodexOAuthRequest(
				c,
				nil,
				&config.UpstreamConfig{
					ServiceType:              "openai-oauth",
					CodexServiceTierOverride: tc.overrideMode,
				},
				[]byte(tc.body),
				responsesReq,
				"access-token",
				"account-1",
				false,
				false,
			)
			if err != nil {
				t.Fatalf("buildCodexOAuthRequest returned error: %v", err)
			}
			if overridden != tc.wantOverridden {
				t.Fatalf("overridden = %v, want %v", overridden, tc.wantOverridden)
			}

			payloadBytes, err := io.ReadAll(req.Body)
			if err != nil {
				t.Fatalf("failed to read built request body: %v", err)
			}

			var payload map[string]interface{}
			if err := json.Unmarshal(payloadBytes, &payload); err != nil {
				t.Fatalf("failed to parse built request body: %v", err)
			}

			rawTier, hasTier := payload["service_tier"]
			if tc.wantTier == "" {
				if hasTier {
					t.Fatalf("expected service_tier to be absent, got %#v", rawTier)
				}
			} else {
				gotTier, _ := rawTier.(string)
				if gotTier != tc.wantTier {
					t.Fatalf("service_tier = %q, want %q", gotTier, tc.wantTier)
				}
			}
			if tc.wantSource != "" {
				metadata, ok := payload["metadata"].(map[string]interface{})
				if !ok {
					t.Fatalf("expected metadata to be preserved, got %#v", payload["metadata"])
				}
				if gotSource, _ := metadata["source"].(string); gotSource != tc.wantSource {
					t.Fatalf("metadata.source = %q, want %q", gotSource, tc.wantSource)
				}
			}
		})
	}
}

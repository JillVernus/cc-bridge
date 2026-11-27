package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/metrics"
	"github.com/JillVernus/cc-bridge/internal/pricing"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/scheduler"
	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/gin-gonic/gin"
)

func TestChatCompletionsHandler_RecordsNonStreamOpenAIUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ensureChatTestPricingManager(t)

	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Fatalf("unexpected upstream path %s", r.URL.Path)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatalf("read upstream request body: %v", err)
		}
		var payload map[string]interface{}
		if err := json.Unmarshal(body, &payload); err != nil {
			t.Fatalf("unmarshal upstream request body: %v", err)
		}
		if payload["model"] != "gpt-5.6-sol" {
			t.Fatalf("expected redirected model gpt-5.6-sol, got %#v", payload["model"])
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"3e1d3872-997e-4b9b-9d2c-733279b456f1","object":"chat.completion","created":1778721028,"model":"gpt-5.6-sol","choices":[{"index":0,"message":{"role":"assistant","content":"OK","reasoning_content":"reasoning"},"logprobs":null,"finish_reason":"stop"}],"usage":{"prompt_tokens":100,"prompt_tokens_details":{"cached_tokens":20,"cache_write_tokens":30},"completion_tokens":10,"total_tokens":110},"system_fingerprint":"fp_8b330d02d0_prod0820_fp8_kvcache_20260402"}`)
	}))
	defer upstreamServer.Close()

	cfgManager := createTestConfigManager(t, config.Config{
		ChatUpstream: []config.UpstreamConfig{
			{
				ID:          "chat-usage",
				Name:        "Chat Usage",
				BaseURL:     upstreamServer.URL,
				ServiceType: "openai_chat",
				Status:      "active",
				APIKeys:     []string{"sk-chat"},
				Index:       0,
			},
		},
		ChatLoadBalance: "failover",
	})

	traceAffinity := session.NewTraceAffinityManager()
	t.Cleanup(traceAffinity.Stop)
	channelScheduler := scheduler.NewChannelScheduler(
		cfgManager,
		metrics.NewMetricsManager(),
		metrics.NewMetricsManager(),
		traceAffinity,
	)
	reqLogManager := newTestRequestLogManager(t)
	envCfg := &config.EnvConfig{
		ProxyAccessKey: "test-proxy-key",
		RequestTimeout: 30000,
		LogLevel:       "error",
	}

	router := gin.New()
	router.POST("/v1/chat/completions", ChatCompletionsHandlerWithAPIKey(
		envCfg,
		cfgManager,
		channelScheduler,
		reqLogManager,
		nil,
		nil,
		nil,
		nil,
	))

	requestBody := []byte(`{"model":"gpt-5.6-sol","messages":[{"role":"user","content":"please only reply OK"}]}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(requestBody))
	req.Header.Set("Authorization", "Bearer test-proxy-key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	recent, err := reqLogManager.GetRecent(nil)
	if err != nil {
		t.Fatalf("GetRecent failed: %v", err)
	}
	if len(recent.Requests) != 1 {
		t.Fatalf("expected 1 request log, got %d", len(recent.Requests))
	}
	got := recent.Requests[0]
	if got.InputTokens != 50 {
		t.Fatalf("expected input tokens 50, got %d", got.InputTokens)
	}
	if got.OutputTokens != 10 {
		t.Fatalf("expected output tokens 10, got %d", got.OutputTokens)
	}
	if got.CacheCreationInputTokens != 30 {
		t.Fatalf("expected cache creation input tokens 30, got %d", got.CacheCreationInputTokens)
	}
	if got.CacheReadInputTokens != 20 {
		t.Fatalf("expected cache read input tokens 20, got %d", got.CacheReadInputTokens)
	}
	if got.TotalTokens != 60 {
		t.Fatalf("expected normalized total tokens 60, got %d", got.TotalTokens)
	}
	if got.ResponseModel != "gpt-5.6-sol" {
		t.Fatalf("expected response model gpt-5.6-sol, got %q", got.ResponseModel)
	}
	expectedInputCost := float64(50) * 1.0 / 1_000_000
	expectedOutputCost := float64(10) * 2.0 / 1_000_000
	expectedCacheCreationCost := float64(30) * 1.25 / 1_000_000
	expectedCacheReadCost := float64(20) * 0.1 / 1_000_000
	expectedPrice := expectedInputCost + expectedOutputCost + expectedCacheCreationCost + expectedCacheReadCost
	if math.Abs(got.InputCost-expectedInputCost) > 1e-12 {
		t.Fatalf("expected input cost %.12f, got %.12f", expectedInputCost, got.InputCost)
	}
	if math.Abs(got.OutputCost-expectedOutputCost) > 1e-12 {
		t.Fatalf("expected output cost %.12f, got %.12f", expectedOutputCost, got.OutputCost)
	}
	if math.Abs(got.CacheCreationCost-expectedCacheCreationCost) > 1e-12 {
		t.Fatalf("expected cache creation cost %.12f, got %.12f", expectedCacheCreationCost, got.CacheCreationCost)
	}
	if math.Abs(got.CacheReadCost-expectedCacheReadCost) > 1e-12 {
		t.Fatalf("expected cache read cost %.12f, got %.12f", expectedCacheReadCost, got.CacheReadCost)
	}
	if math.Abs(got.Price-expectedPrice) > 1e-12 {
		t.Fatalf("expected price %.12f, got %.12f", expectedPrice, got.Price)
	}
}

func TestExtractChatUsageFromJSON_CacheWriteGPT56(t *testing.T) {
	tests := []struct {
		name, responseModel, requestModel string
		wantInput, wantCreate, wantRead   int
	}{
		{name: "gpt56", responseModel: "gpt-5.6-sol", requestModel: "gpt-5.6", wantInput: 50, wantCreate: 30, wantRead: 20},
		{name: "older", responseModel: "gpt-5.5", requestModel: "gpt-5.5", wantInput: 80, wantCreate: 0, wantRead: 20},
		{name: "request fallback", requestModel: "gpt-5.6", wantInput: 50, wantCreate: 30, wantRead: 20},
		{name: "response precedence", responseModel: "gpt-5.5", requestModel: "gpt-5.6", wantInput: 80, wantCreate: 0, wantRead: 20},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := []byte(`{"model":"` + tt.responseModel + `","usage":{"prompt_tokens":100,"prompt_tokens_details":{"cached_tokens":20,"cache_write_tokens":30},"completion_tokens":10,"total_tokens":110}}`)
			usage := extractChatUsageFromJSON(body, tt.requestModel)
			if usage == nil {
				t.Fatal("expected usage")
			}
			if usage.InputTokens != tt.wantInput || usage.CacheCreationInputTokens != tt.wantCreate || usage.CacheReadInputTokens != tt.wantRead {
				t.Fatalf("usage = %+v", usage)
			}
			if usage.TotalTokens != 110 || usage.ResponseModel != tt.responseModel {
				t.Fatalf("usage metadata = %+v", usage)
			}
		})
	}
}

func TestExtractChatUsageFromSSE_CacheWriteModelPrecedence(t *testing.T) {
	body := []byte("data: {\"model\":\"gpt-5.5\",\"usage\":{\"prompt_tokens\":100,\"prompt_tokens_details\":{\"cached_tokens\":20,\"cache_write_tokens\":30},\"completion_tokens\":10,\"total_tokens\":110}}\n\ndata: [DONE]\n\n")
	usage := extractChatUsageFromSSE(body, "gpt-5.6")
	if usage == nil {
		t.Fatal("expected usage")
	}
	if usage.InputTokens != 80 || usage.CacheCreationInputTokens != 0 || usage.CacheReadInputTokens != 20 {
		t.Fatalf("usage = %+v", usage)
	}
}

func ensureChatTestPricingManager(t *testing.T) {
	t.Helper()
	cacheCreationPrice := 1.25
	cacheReadPrice := 0.10

	cfg := pricing.PricingConfig{
		Currency: "USD",
		Models: map[string]pricing.ModelPricing{
			"claude-opus-4-6": {
				InputPrice:  15,
				OutputPrice: 75,
			},
			"deepseek-v4-flash": {
				InputPrice:  1,
				OutputPrice: 2,
			},
			"gpt-5.6-sol": {
				InputPrice:         1,
				OutputPrice:        2,
				CacheCreationPrice: &cacheCreationPrice,
				CacheReadPrice:     &cacheReadPrice,
			},
			"gemini-2.5-pro": {
				InputPrice:  1,
				OutputPrice: 2,
			},
		},
	}

	if pm := pricing.GetManager(); pm != nil {
		pm.UpdateConfigFromDB(cfg)
		return
	}

	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("failed to marshal pricing config: %v", err)
	}
	tmpDir, err := os.MkdirTemp("", "chat-pricing-*")
	if err != nil {
		t.Fatalf("failed to create temp pricing dir: %v", err)
	}
	path := filepath.Join(tmpDir, "pricing.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("failed to write pricing config: %v", err)
	}
	if _, err := pricing.InitManager(path); err != nil {
		t.Fatalf("failed to init pricing manager: %v", err)
	}
}

// chatStreamUsageTestRouter wires the handler the way the non-streaming usage
// test does, so both cover the same setup.
func chatStreamUsageTestRouter(t *testing.T, upstreamServerURL, serviceType string) (*gin.Engine, *requestlog.Manager) {
	t.Helper()

	cfgManager := createTestConfigManager(t, config.Config{
		ChatUpstream: []config.UpstreamConfig{
			{
				ID:          "chat-stream-usage",
				Name:        "Chat Stream Usage",
				BaseURL:     upstreamServerURL,
				ServiceType: serviceType,
				Status:      "active",
				APIKeys:     []string{"sk-chat"},
				Index:       0,
			},
		},
		ChatLoadBalance: "failover",
	})

	traceAffinity := session.NewTraceAffinityManager()
	t.Cleanup(traceAffinity.Stop)
	channelScheduler := scheduler.NewChannelScheduler(
		cfgManager,
		metrics.NewMetricsManager(),
		metrics.NewMetricsManager(),
		traceAffinity,
	)
	reqLogManager := newTestRequestLogManager(t)
	envCfg := &config.EnvConfig{
		ProxyAccessKey: "test-proxy-key",
		RequestTimeout: 30000,
		LogLevel:       "error",
	}

	router := gin.New()
	router.POST("/v1/chat/completions", ChatCompletionsHandlerWithAPIKey(
		envCfg,
		cfgManager,
		channelScheduler,
		reqLogManager,
		nil,
		nil,
		nil,
		nil,
	))
	return router, reqLogManager
}

func chatStreamUsageSingleLog(t *testing.T, reqLogManager *requestlog.Manager) *requestlog.RequestLog {
	t.Helper()

	recent, err := reqLogManager.GetRecent(nil)
	if err != nil {
		t.Fatalf("GetRecent failed: %v", err)
	}
	if len(recent.Requests) != 1 {
		t.Fatalf("expected 1 request log, got %d", len(recent.Requests))
	}
	return &recent.Requests[0]
}

type cancelOnChatDoneRecorder struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (r *cancelOnChatDoneRecorder) Flush() {
	r.ResponseRecorder.Flush()
	if strings.HasSuffix(r.Body.String(), "data: [DONE]\n\n") {
		r.cancel()
	}
}

func TestChatCompletionsStreamRecordsUsageWhenClientClosesAfterDone(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, err := io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"OK\"}}]}\n\n"+
			"data: {\"model\":\"gpt-5\",\"choices\":[],\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":3,\"total_tokens\":15}}\n\n"+
			"data: [DONE]\n\n")
		if err != nil {
			t.Errorf("write upstream stream: %v", err)
			return
		}
		w.(http.Flusher).Flush()
		// The client closes after [DONE], before upstream EOF.
		<-r.Context().Done()
	}))
	defer upstream.Close()
	router, logs := chatStreamUsageTestRouter(t, upstream.URL, "openai")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/v1/chat/completions", strings.NewReader(
		`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}],"stream":true,"stream_options":{"include_usage":true}}`))
	req.Header.Set("Authorization", "Bearer test-proxy-key")
	req.Header.Set("Content-Type", "application/json")
	rec := &cancelOnChatDoneRecorder{ResponseRecorder: httptest.NewRecorder(), cancel: cancel}
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "data: [DONE]\n\n") || ctx.Err() != context.Canceled {
		t.Fatalf("expected a complete response followed by client cancellation, got HTTP %d, body %q, context %v", rec.Code, rec.Body, ctx.Err())
	}
	got := chatStreamUsageSingleLog(t, logs)
	if got.HTTPStatus != http.StatusOK || got.Error != "" || got.InputTokens != 12 || got.OutputTokens != 3 || got.TotalTokens != 15 {
		t.Fatalf("expected a successful log with 12 input and 3 output tokens, got HTTP %d, error %q, tokens %d/%d/%d",
			got.HTTPStatus, got.Error, got.InputTokens, got.OutputTokens, got.TotalTokens)
	}
	if !strings.HasSuffix(rec.Body.String(), "data: [DONE]\n\n") {
		t.Fatalf("unexpected response data after [DONE]: %q", rec.Body)
	}
}

// TestChatCompletionsStreamClaudeBillsWithoutIncludeUsage covers a client that
// never sends stream_options.include_usage: no usage chunk reaches it, but the
// request must still be billed. Anthropic reports input tokens only in
// message_start, so that is also the case that used to log 0 input.
func TestChatCompletionsStreamClaudeBillsWithoutIncludeUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ensureChatTestPricingManager(t)

	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `event: message_start
data: {"type":"message_start","message":{"id":"msg_stream","type":"message","role":"assistant","usage":{"input_tokens":1234,"cache_read_input_tokens":200,"cache_creation_input_tokens":50,"output_tokens":1}}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":42}}

event: message_stop
data: {"type":"message_stop"}

`)
	}))
	defer upstreamServer.Close()

	router, reqLogManager := chatStreamUsageTestRouter(t, upstreamServer.URL, "claude")

	requestBody := []byte(`{"model":"claude-opus-4-6","messages":[{"role":"user","content":"hi"}],"stream":true}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(requestBody))
	req.Header.Set("Authorization", "Bearer test-proxy-key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), `"usage"`) {
		t.Fatalf("client did not ask for a usage chunk, got %s", rec.Body.String())
	}

	got := chatStreamUsageSingleLog(t, reqLogManager)
	if got.InputTokens != 1234 {
		t.Fatalf("expected input tokens 1234, got %d", got.InputTokens)
	}
	if got.OutputTokens != 42 {
		t.Fatalf("expected output tokens 42, got %d", got.OutputTokens)
	}
	if got.CacheReadInputTokens != 200 {
		t.Fatalf("expected cache read tokens 200, got %d", got.CacheReadInputTokens)
	}
	if got.CacheCreationInputTokens != 50 {
		t.Fatalf("expected cache creation tokens 50, got %d", got.CacheCreationInputTokens)
	}

	// Cache costs come from the pricing defaults rather than this test, so pin the
	// two components that are unambiguous and require a non-zero total.
	expectedInputCost := float64(1234) * 15 / 1_000_000
	expectedOutputCost := float64(42) * 75 / 1_000_000
	if math.Abs(got.InputCost-expectedInputCost) > 1e-12 {
		t.Fatalf("expected input cost %.12f, got %.12f", expectedInputCost, got.InputCost)
	}
	if math.Abs(got.OutputCost-expectedOutputCost) > 1e-12 {
		t.Fatalf("expected output cost %.12f, got %.12f", expectedOutputCost, got.OutputCost)
	}
	if got.Price <= 0 {
		t.Fatalf("expected a non-zero price, got %.12f", got.Price)
	}
}

// TestChatCompletionsStreamClaudeKeepsCacheBillingWhenClientAsksForUsage pins the
// precedence between the two usage sources on the Claude stream path. When the
// client sends stream_options.include_usage, the converted stream contains a usage
// chunk, so extractChatUsageFromSSE finds usage and the collector has to win:
// that chunk carries prompt_tokens and completion_tokens but no cache fields, so
// letting the SSE parse win would silently zero the cache billing.
func TestChatCompletionsStreamClaudeKeepsCacheBillingWhenClientAsksForUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ensureChatTestPricingManager(t)

	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `event: message_start
data: {"type":"message_start","message":{"id":"msg_stream","type":"message","role":"assistant","usage":{"input_tokens":1234,"cache_read_input_tokens":200,"cache_creation_input_tokens":50,"output_tokens":1}}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":42}}

event: message_stop
data: {"type":"message_stop"}

`)
	}))
	defer upstreamServer.Close()

	router, reqLogManager := chatStreamUsageTestRouter(t, upstreamServer.URL, "claude")

	requestBody := []byte(`{"model":"claude-opus-4-6","messages":[{"role":"user","content":"hi"}],"stream":true,"stream_options":{"include_usage":true}}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(requestBody))
	req.Header.Set("Authorization", "Bearer test-proxy-key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d body=%s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"usage"`) {
		t.Fatalf("client asked for a usage chunk, got %s", rec.Body.String())
	}

	got := chatStreamUsageSingleLog(t, reqLogManager)
	if got.InputTokens != 1234 {
		t.Fatalf("expected input tokens 1234, got %d", got.InputTokens)
	}
	if got.OutputTokens != 42 {
		t.Fatalf("expected output tokens 42, got %d", got.OutputTokens)
	}
	if got.CacheReadInputTokens != 200 {
		t.Fatalf("expected cache read tokens 200, got %d", got.CacheReadInputTokens)
	}
	if got.CacheCreationInputTokens != 50 {
		t.Fatalf("expected cache creation tokens 50, got %d", got.CacheCreationInputTokens)
	}
	if got.Price <= 0 {
		t.Fatalf("expected a non-zero price, got %.12f", got.Price)
	}
}

// TestChatCompletionsStreamGeminiBillsWithoutIncludeUsage covers the Gemini
// upstream, which previously emitted no usage at all on the stream path.
func TestChatCompletionsStreamGeminiBillsWithoutIncludeUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ensureChatTestPricingManager(t)

	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"hi"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":900,"candidatesTokenCount":30,"thoughtsTokenCount":12,"totalTokenCount":942}}

data: [DONE]

`)
	}))
	defer upstreamServer.Close()

	router, reqLogManager := chatStreamUsageTestRouter(t, upstreamServer.URL, "gemini")

	requestBody := []byte(`{"model":"gemini-2.5-pro","messages":[{"role":"user","content":"hi"}],"stream":true}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(requestBody))
	req.Header.Set("Authorization", "Bearer test-proxy-key")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	got := chatStreamUsageSingleLog(t, reqLogManager)
	if got.InputTokens != 900 {
		t.Fatalf("expected input tokens 900, got %d", got.InputTokens)
	}
	if got.OutputTokens != 42 {
		t.Fatalf("expected output tokens 42 (30 candidates + 12 thoughts), got %d", got.OutputTokens)
	}

	expectedPrice := float64(900)*1/1_000_000 + float64(42)*2/1_000_000
	if math.Abs(got.Price-expectedPrice) > 1e-12 {
		t.Fatalf("expected price %.12f, got %.12f", expectedPrice, got.Price)
	}
}

func TestChatCompletionsHandler_RecordsReasoningEffort(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ensureChatTestPricingManager(t)

	tests := []struct {
		name string
		body string
		want string
	}{
		{
			name: "top-level reasoning_effort normalized",
			body: `{"model":"gpt-5.6-sol","reasoning_effort":" HIGH ","messages":[{"role":"user","content":"hi"}]}`,
			want: "high",
		},
		{
			name: "nested reasoning.effort fallback",
			body: `{"model":"gpt-5.6-sol","reasoning":{"effort":"xhigh"},"messages":[{"role":"user","content":"hi"}]}`,
			want: "xhigh",
		},
		{
			name: "top-level reasoning_effort takes precedence over nested reasoning.effort",
			body: `{"model":"gpt-5.6-sol","reasoning_effort":"medium","reasoning":{"effort":"high"},"messages":[{"role":"user","content":"hi"}]}`,
			want: "medium",
		},
		{
			name: "oversized effort is capped at 32 chars",
			body: `{"model":"gpt-5.6-sol","reasoning_effort":"` + strings.Repeat("x", 64) + `","messages":[{"role":"user","content":"hi"}]}`,
			want: strings.Repeat("x", 32),
		},
		{
			name: "absent reasoning effort stays empty",
			body: `{"model":"gpt-5.6-sol","messages":[{"role":"user","content":"hi"}]}`,
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"id":"chatcmpl-1","object":"chat.completion","created":1778721028,"model":"gpt-5.6-sol","choices":[{"index":0,"message":{"role":"assistant","content":"OK"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12}}`)
			}))
			defer upstreamServer.Close()

			router, reqLogManager := chatStreamUsageTestRouter(t, upstreamServer.URL, "openai_chat")

			req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(tt.body))
			req.Header.Set("Authorization", "Bearer test-proxy-key")
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()

			router.ServeHTTP(rec, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("expected status 200, got %d body=%s", rec.Code, rec.Body.String())
			}

			got := chatStreamUsageSingleLog(t, reqLogManager)
			if got.ReasoningEffort != tt.want {
				t.Fatalf("ReasoningEffort = %q, want %q", got.ReasoningEffort, tt.want)
			}
		})
	}
}

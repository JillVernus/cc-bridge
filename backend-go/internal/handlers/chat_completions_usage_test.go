package handlers

import (
	"bytes"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/metrics"
	"github.com/JillVernus/cc-bridge/internal/pricing"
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

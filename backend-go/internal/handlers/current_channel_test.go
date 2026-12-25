package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/gin-gonic/gin"
)

func createTestConfigManager(t *testing.T, cfg config.Config) *config.ConfigManager {
	t.Helper()

	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.json")

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.WriteFile(cfgPath, data, 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfgManager, err := config.NewConfigManager(cfgPath)
	if err != nil {
		t.Fatalf("NewConfigManager: %v", err)
	}
	t.Cleanup(func() { _ = cfgManager.Close() })

	return cfgManager
}

func TestGetCurrentMessagesChannel_NormalChannel(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfg := config.Config{
		Upstream: []config.UpstreamConfig{
			{
				ID:          "ch-normal",
				Name:        "Claude-Normal",
				ServiceType: "claude",
				Status:      "active",
				APIKeys:     []string{"key-1"},
			},
		},
		LoadBalance:              "failover",
		ResponsesUpstream:        []config.UpstreamConfig{},
		ResponsesLoadBalance:     "failover",
		GeminiUpstream:           []config.UpstreamConfig{},
		GeminiLoadBalance:        "failover",
		CurrentUpstream:          0,
		CurrentResponsesUpstream: 0,
	}
	cfgManager := createTestConfigManager(t, cfg)

	r := gin.New()
	r.GET("/api/messages/channels/current", GetCurrentMessagesChannel(cfgManager))

	req := httptest.NewRequest(http.MethodGet, "/api/messages/channels/current", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d, body=%s", w.Code, w.Body.String())
	}

	var resp struct {
		ChannelName string `json:"channelName"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	if resp.ChannelName != "Claude-Normal" {
		t.Fatalf("expected channelName=Claude-Normal, got %q", resp.ChannelName)
	}
}

func TestGetCurrentMessagesChannel_UserOwnedKeyGetsGenericChannelName(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfg := config.Config{
		Upstream: []config.UpstreamConfig{
			{
				ID:          "ch-normal",
				Name:        "Secret-Messages-Channel",
				ServiceType: "claude",
				Status:      "active",
				APIKeys:     []string{"key-1"},
			},
		},
		LoadBalance:              "failover",
		ResponsesUpstream:        []config.UpstreamConfig{},
		ResponsesLoadBalance:     "failover",
		GeminiUpstream:           []config.UpstreamConfig{},
		GeminiLoadBalance:        "failover",
		CurrentUpstream:          0,
		CurrentResponsesUpstream: 0,
	}
	cfgManager := createTestConfigManager(t, cfg)

	// The real middleware, because the owner role it stores is what hides the name.
	fixture := setupWebAuthHandlerFixture(t, "development")
	manager, err := apikey.NewManagerWithDB(fixture.db)
	if err != nil {
		t.Fatalf("new api key manager: %v", err)
	}
	NewAPIKeyHandlerWithOwnerResolver(manager, fixture.svc.GetUserByID)
	created, err := manager.Create(&apikey.CreateAPIKeyRequest{
		Name:             "user-key",
		OwnerUserID:      fixture.userID,
		AllowedEndpoints: []string{middleware.EndpointPermissionMessagesChannelCurrent},
	})
	if err != nil {
		t.Fatalf("create api key: %v", err)
	}
	r := gin.New()
	r.Use(middleware.WebAuthMiddlewareWithAPIKeyAndFailureLimiter(&config.EnvConfig{ProxyAccessKey: "master-key-for-tests"}, nil, manager, nil))
	r.GET("/api/messages/channels/current", GetCurrentMessagesChannel(cfgManager))

	req := httptest.NewRequest(http.MethodGet, "/api/messages/channels/current", nil)
	req.Header.Set("x-api-key", created.Key)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d, body=%s", w.Code, w.Body.String())
	}

	var resp struct {
		ChannelName string `json:"channelName"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	if resp.ChannelName != "Messages API" {
		t.Fatalf("expected generic channelName=Messages API, got %q", resp.ChannelName)
	}
	if strings.Contains(w.Body.String(), "Secret-Messages-Channel") {
		t.Fatalf("response leaked channel name: %s", w.Body.String())
	}
}

func TestGetCurrentMessagesChannel_CompositeResolvesOpusTarget(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfg := config.Config{
		Upstream: []config.UpstreamConfig{
			{
				ID:          "ch-composite",
				Name:        "Composite-Primary",
				ServiceType: "composite",
				Status:      "active",
				CompositeMappings: []config.CompositeMapping{
					{Pattern: "haiku", TargetChannelID: "ch-haiku"},
					{Pattern: "sonnet", TargetChannelID: "ch-sonnet"},
					{Pattern: "opus", TargetChannelID: "ch-opus"},
				},
			},
			{
				ID:          "ch-haiku",
				Name:        "Haiku-Target",
				ServiceType: "claude",
				Status:      "active",
				APIKeys:     []string{"key-h"},
			},
			{
				ID:          "ch-sonnet",
				Name:        "Sonnet-Target",
				ServiceType: "claude",
				Status:      "active",
				APIKeys:     []string{"key-s"},
			},
			{
				ID:          "ch-opus",
				Name:        "Opus-Target",
				ServiceType: "claude",
				Status:      "active",
				APIKeys:     []string{"key-o"},
			},
		},
		LoadBalance:              "failover",
		ResponsesUpstream:        []config.UpstreamConfig{},
		ResponsesLoadBalance:     "failover",
		GeminiUpstream:           []config.UpstreamConfig{},
		GeminiLoadBalance:        "failover",
		CurrentUpstream:          0,
		CurrentResponsesUpstream: 0,
	}
	cfgManager := createTestConfigManager(t, cfg)

	r := gin.New()
	r.GET("/api/messages/channels/current", GetCurrentMessagesChannel(cfgManager))

	req := httptest.NewRequest(http.MethodGet, "/api/messages/channels/current", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d, body=%s", w.Code, w.Body.String())
	}

	var resp struct {
		ChannelName string `json:"channelName"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	if resp.ChannelName != "Opus-Target" {
		t.Fatalf("expected channelName=Opus-Target, got %q", resp.ChannelName)
	}
}

func TestGetCurrentMessagesChannel_CompositeResolvesResponsesPoolTarget(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfg := config.Config{
		Upstream: []config.UpstreamConfig{
			{
				ID:          "ch-composite",
				Name:        "Composite-Primary",
				ServiceType: "composite",
				Status:      "active",
				CompositeMappings: []config.CompositeMapping{
					{Pattern: "haiku", TargetChannelID: "ch-haiku"},
					{Pattern: "sonnet", TargetChannelID: "ch-sonnet"},
					{Pattern: "opus", TargetChannelID: "resp-opus", TargetPool: "responses"},
				},
			},
			{
				ID:          "ch-haiku",
				Name:        "Haiku-Target",
				ServiceType: "claude",
				Status:      "active",
				APIKeys:     []string{"key-h"},
			},
			{
				ID:          "ch-sonnet",
				Name:        "Sonnet-Target",
				ServiceType: "claude",
				Status:      "active",
				APIKeys:     []string{"key-s"},
			},
		},
		LoadBalance: "failover",
		ResponsesUpstream: []config.UpstreamConfig{
			{
				ID:          "resp-opus",
				Name:        "Codex-Opus",
				ServiceType: "responses",
				Status:      "active",
				APIKeys:     []string{"key-r"},
			},
		},
		ResponsesLoadBalance:     "failover",
		GeminiUpstream:           []config.UpstreamConfig{},
		GeminiLoadBalance:        "failover",
		CurrentUpstream:          0,
		CurrentResponsesUpstream: 0,
	}
	cfgManager := createTestConfigManager(t, cfg)

	r := gin.New()
	r.GET("/api/messages/channels/current", GetCurrentMessagesChannel(cfgManager))

	req := httptest.NewRequest(http.MethodGet, "/api/messages/channels/current", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d, body=%s", w.Code, w.Body.String())
	}

	var resp struct {
		ChannelName string `json:"channelName"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	if resp.ChannelName != "Codex-Opus" {
		t.Fatalf("expected channelName=Codex-Opus, got %q", resp.ChannelName)
	}
}

func TestGetCurrentMessagesChannel_NoChannels(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfgManager := createTestConfigManager(t, config.Config{
		Upstream:                 []config.UpstreamConfig{},
		LoadBalance:              "failover",
		ResponsesUpstream:        []config.UpstreamConfig{},
		ResponsesLoadBalance:     "failover",
		GeminiUpstream:           []config.UpstreamConfig{},
		GeminiLoadBalance:        "failover",
		CurrentUpstream:          0,
		CurrentResponsesUpstream: 0,
	})

	r := gin.New()
	r.GET("/api/messages/channels/current", GetCurrentMessagesChannel(cfgManager))

	req := httptest.NewRequest(http.MethodGet, "/api/messages/channels/current", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected status 503, got %d, body=%s", w.Code, w.Body.String())
	}
}

// When multiple non-composite channels exist, the endpoint returns the first
// active channel (the primary). This is intentional — the hook only needs to
// know if the primary channel is "Run AnyTime".
func TestGetCurrentMessagesChannel_MultipleChannels_ReturnsFirst(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfg := config.Config{
		Upstream: []config.UpstreamConfig{
			{
				ID:          "ch-1",
				Name:        "Channel-1",
				ServiceType: "claude",
				Status:      "active",
				APIKeys:     []string{"key-1"},
			},
			{
				ID:          "ch-2",
				Name:        "Channel-2",
				ServiceType: "claude",
				Status:      "active",
				APIKeys:     []string{"key-2"},
			},
		},
		LoadBalance:              "failover",
		ResponsesUpstream:        []config.UpstreamConfig{},
		ResponsesLoadBalance:     "failover",
		GeminiUpstream:           []config.UpstreamConfig{},
		GeminiLoadBalance:        "failover",
		CurrentUpstream:          0,
		CurrentResponsesUpstream: 0,
	}
	cfgManager := createTestConfigManager(t, cfg)

	r := gin.New()
	r.GET("/api/messages/channels/current", GetCurrentMessagesChannel(cfgManager))

	req := httptest.NewRequest(http.MethodGet, "/api/messages/channels/current", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d, body=%s", w.Code, w.Body.String())
	}

	var resp struct {
		ChannelName string `json:"channelName"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v", err)
	}

	if resp.ChannelName != "Channel-1" {
		t.Fatalf("expected channelName=Channel-1, got %q", resp.ChannelName)
	}
}

package handlers

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/credit"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

// proxyBridge serves every /v1 surface over a real listener with real key auth, credit checks and
// request logs, in front of one upstream channel per pool. Its key belongs to a normal user.
type proxyBridge struct {
	*creditProxyIntegrationFixture
	url     string
	key     string
	keyID   int64
	config  *config.ConfigManager
	upURL   string
	apiRate *middleware.RateLimiter
}

func newProxyBridge(t *testing.T, serviceType string, upstream http.HandlerFunc, adjust ...func(*config.UpstreamConfig)) *proxyBridge {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ensureChatTestPricingManager(t)
	f := newCreditProxyIntegrationFixture(t)
	f.envCfg.LogLevel, f.envCfg.RequestTimeout = "error", 5000
	NewAPIKeyHandlerWithOwnerResolver(f.apiKeyManager, f.creditService.ResolveUser)
	key := f.createAPIKey(t, "bridge-key", false, f.user.ID)
	if _, _, err := f.creditService.GrantCredit(context.Background(), credit.GrantCreditCommand{
		ActorUserID: f.admin.ID, TargetUserID: f.user.ID, Amount: 100, Remark: "seed",
	}); err != nil {
		t.Fatalf("grant credit: %v", err)
	}
	f.requestLogManager.SetCreditDebitRecorder(func(id string) {
		if err := f.creditService.DebitRequestLog(context.Background(), id); err != nil {
			t.Errorf("debit: %v", err)
		}
	})

	up := httptest.NewServer(upstream)
	t.Cleanup(up.Close)
	channel := config.UpstreamConfig{
		ID: "ch", Name: "Secret-Relay", BaseURL: up.URL, ServiceType: serviceType, Status: "active",
		APIKeys: []string{"operator-key"}, ResponsesWebSocketEnabled: true,
	}
	for _, fn := range adjust {
		fn(&channel)
	}
	pool := func() []config.UpstreamConfig { return []config.UpstreamConfig{channel} }
	cm := newTestConfigManagerWithConfig(t, config.Config{
		Upstream: pool(), ResponsesUpstream: pool(), GeminiUpstream: pool(), ChatUpstream: pool(),
	})
	sch := newTestScheduler(t, cm)
	limiter := middleware.NewChannelRateLimiter()
	t.Cleanup(limiter.Stop)
	tracker := config.NewFailoverTracker()

	r := gin.New()
	r.Use(middleware.SecurityHeadersMiddleware())
	sessions := session.NewSessionManager(time.Hour, 100, 100000)
	for _, prefix := range []string{"/v1", "/v1beta", "/v1alpha"} {
		g := r.Group(prefix)
		middleware.UseProxyAuthAndCreditMiddleware(g, f.envCfg, f.apiKeyManager, f.creditService)
		g.POST("/models/*action", GeminiHandlerWithAPIKey(f.envCfg, cm, sch, f.requestLogManager, f.apiKeyManager, nil, tracker, limiter))
		if prefix != "/v1" {
			continue
		}
		g.POST("/messages", ProxyHandlerWithAPIKey(f.envCfg, cm, sch, f.requestLogManager, f.apiKeyManager, nil, tracker, limiter))
		g.POST("/responses", ResponsesHandlerWithAPIKey(f.envCfg, cm, sessions, sch, f.requestLogManager, f.apiKeyManager, nil, tracker, limiter, NewSessionGuard()))
		g.GET("/responses", ResponsesWebSocketHandler(f.envCfg, cm, sch, f.requestLogManager, f.apiKeyManager, tracker, limiter, f.creditService, nil))
		g.POST("/chat/completions", ChatCompletionsHandlerWithAPIKey(f.envCfg, cm, sch, f.requestLogManager, f.apiKeyManager, nil, tracker, limiter))
	}
	server := httptest.NewServer(r)
	t.Cleanup(server.Close)
	return &proxyBridge{creditProxyIntegrationFixture: f, url: server.URL, key: key.Key, keyID: key.ID, config: cm, upURL: up.URL}
}

// open sends the request and returns the response with its body still unread.
func (b *proxyBridge) open(t *testing.T, ctx context.Context, path, body string, headers map[string]string) *http.Response {
	t.Helper()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.url+path, strings.NewReader(body))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", b.key)
	for name, value := range headers {
		if value == "" {
			req.Header.Del(name)
			continue
		}
		req.Header.Set(name, value)
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	return resp
}

func (b *proxyBridge) post(t *testing.T, path, body string, headers map[string]string) (int, http.Header, string) {
	t.Helper()
	resp := b.open(t, context.Background(), path, body, headers)
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(data)
}

func (b *proxyBridge) dial(t *testing.T) *websocket.Conn {
	t.Helper()
	conn, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(b.url, "http")+"/v1/responses", http.Header{"X-Api-Key": {b.key}})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	return conn
}

// settled waits until `want` request rows exist and none is pending, and returns them with the
// credit spent so far.
func (b *proxyBridge) settled(t *testing.T, want int) ([]requestlog.RequestLog, float64) {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		result, err := b.requestLogManager.GetRecent(nil)
		if err != nil {
			t.Fatalf("read request logs: %v", err)
		}
		done := len(result.Requests) >= want
		for _, row := range result.Requests {
			done = done && row.Status != requestlog.StatusPending
		}
		if done {
			time.Sleep(50 * time.Millisecond) // the debit follows the row update
			account, err := b.creditService.GetAccount(context.Background(), b.user.ID, "user")
			if err != nil {
				t.Fatalf("read account: %v", err)
			}
			return result.Requests, 100 - account.Balance
		}
		if time.Now().After(deadline) {
			t.Fatalf("request logs did not settle: %+v", result.Requests)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

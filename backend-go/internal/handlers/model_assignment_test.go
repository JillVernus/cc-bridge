package handlers

import (
	"bytes"
	"context"
	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/scheduler"
	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/gin-gonic/gin"
)

type assignmentHarness struct {
	failFor                   atomic.Int32
	router                    *gin.Engine
	limiter                   *middleware.ChannelRateLimiter
	cfg                       *config.ConfigManager
	primaryHits, fallbackHits atomic.Int32
	primaryStatus             atomic.Int32
	key                       *apikey.ValidatedKey
}

func newAssignmentHarness(t *testing.T, pool string, queue bool) *assignmentHarness {
	t.Helper()
	gin.SetMode(gin.TestMode)
	h := &assignmentHarness{key: &apikey.ValidatedKey{ID: 1, OwnerUserID: "same-owner", ModelAssignments: []apikey.ModelAssignment{{Pool: pool, Model: "model-a", ChannelID: "primary"}}}}
	h.primaryStatus.Store(200)
	success := map[string]string{
		"responses": `{"id":"r","object":"response","status":"completed","model":"model-a","output":[],"usage":{"input_tokens":1,"output_tokens":1}}`,
		"messages":  `{"id":"m","type":"message","role":"assistant","model":"model-a","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`,
		"chat":      `{"id":"c","object":"chat.completion","model":"model-a","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`,
		"gemini":    `{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1,"candidatesTokenCount":1}}`,
	}[pool]
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.primaryHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		status := int(h.primaryStatus.Load())
		if h.failFor.Load() > 0 && h.failFor.Add(-1) == 0 {
			h.primaryStatus.Store(200)
		}
		w.WriteHeader(status)
		if status != 200 {
			w.Write([]byte(`{"error":{"message":"unavailable"}}`))
		} else {
			w.Write([]byte(success))
		}
	}))
	t.Cleanup(primary.Close)
	fallback := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.fallbackHits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(success))
	}))
	t.Cleanup(fallback.Close)
	service := map[string]string{"responses": "responses", "messages": "claude", "chat": "openai", "gemini": "gemini"}[pool]
	channels := []config.UpstreamConfig{{ID: "primary", Name: "Primary", BaseURL: primary.URL, ServiceType: service, Status: "disabled", APIKeys: []string{"synthetic-primary"}, MaxConcurrent: 1, ConcurrencyQueueEnabled: queue, ConcurrencyQueueTimeout: 1}, {ID: "fallback", Name: "Fallback", BaseURL: fallback.URL, ServiceType: service, Status: "active", APIKeys: []string{"synthetic-fallback"}, Index: 1}}
	cfg := config.Config{Failover: config.FailoverConfig{Enabled: true, Rules: []config.FailoverRule{{ErrorCodes: "503", Action: config.ActionFailoverThreshold, Threshold: 2}}}}
	switch pool {
	case "responses":
		cfg.ResponsesUpstream = channels
	case "messages":
		cfg.Upstream = channels
	case "gemini":
		cfg.GeminiUpstream = channels
	case "chat":
		cfg.ChatUpstream = channels
	}
	h.cfg = newTestConfigManagerWithConfig(t, cfg)
	sch := newTestScheduler(t, h.cfg)
	h.limiter = middleware.NewChannelRateLimiter()
	t.Cleanup(h.limiter.Stop)
	env := &config.EnvConfig{LogLevel: "error", RequestTimeout: 5000}
	tracker := config.NewFailoverTracker()
	h.router = gin.New()
	h.router.Use(func(c *gin.Context) {
		c.Set(middleware.ContextKeyAPIKeyID, int64(1))
		c.Set(middleware.ContextKeyValidatedKey, h.key)
	})
	var handler gin.HandlerFunc
	switch pool {
	case "responses":
		handler = ResponsesHandlerWithAPIKey(env, h.cfg, session.NewSessionManager(time.Hour, 100, 100000), sch, nil, nil, nil, tracker, h.limiter, NewSessionGuard())
	case "messages":
		handler = ProxyHandlerWithAPIKey(env, h.cfg, sch, nil, nil, nil, tracker, h.limiter)
	case "gemini":
		handler = GeminiHandlerWithAPIKey(env, h.cfg, sch, nil, nil, nil, tracker, h.limiter)
	case "chat":
		handler = ChatCompletionsHandlerWithAPIKey(env, h.cfg, sch, nil, nil, nil, tracker, h.limiter)
	}
	if pool == "gemini" {
		h.router.POST("/v1/gemini/models/*action", handler)
	} else {
		h.router.POST("/*path", handler)
	}
	return h
}

func (h *assignmentHarness) call(pool, model string) *httptest.ResponseRecorder {
	path := map[string]string{"responses": "/v1/responses", "messages": "/v1/messages", "chat": "/v1/chat/completions", "gemini": "/v1/gemini/models/" + model + ":generateContent"}[pool]
	body := `{"model":"` + model + `","stream":false,"max_tokens":10,"messages":[{"role":"user","content":"hi"}],"input":"hi","contents":[{"parts":[{"text":"hi"}]}]}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	h.router.ServeHTTP(&closeNotifyRecorder{ResponseRecorder: rec, closeCh: make(chan bool)}, req)
	return rec
}

func TestModelAssignmentRouting(t *testing.T) {
	for _, pool := range []string{"responses", "messages", "gemini", "chat"} {
		t.Run(pool, func(t *testing.T) {
			h := newAssignmentHarness(t, pool, false)
			if r := h.call(pool, "model-a"); r.Code != 200 {
				t.Fatalf("assigned: %d %s", r.Code, r.Body.String())
			}
			if h.primaryHits.Load() != 1 || h.fallbackHits.Load() != 0 {
				t.Fatal("did not use disabled primary")
			}
			if r := h.call(pool, "model-other"); r.Code != 200 {
				t.Fatalf("unassigned model: %d %s", r.Code, r.Body.String())
			}
			h.key = &apikey.ValidatedKey{ID: 2, OwnerUserID: "same-owner"}
			if r := h.call(pool, "model-a"); r.Code != 200 {
				t.Fatalf("other key: %d %s", r.Code, r.Body.String())
			}
			if h.primaryHits.Load() != 1 || h.fallbackHits.Load() != 2 {
				t.Fatal("assignment leaked across models or keys")
			}
		})
	}
}

func TestModelAssignmentThreshold(t *testing.T) {
	for _, pool := range []string{"responses", "messages", "gemini", "chat"} {
		t.Run(pool, func(t *testing.T) {
			h := newAssignmentHarness(t, pool, false)
			// The existing legacy threshold of 2 migrates to two retry steps, then failover.
			h.primaryStatus.Store(503)
			h.failFor.Store(2)
			if r := h.call(pool, "model-a"); r.Code != 200 {
				t.Fatalf("recovery before failover: %d %s", r.Code, r.Body.String())
			}
			if h.primaryHits.Load() != 3 || h.fallbackHits.Load() != 0 {
				t.Fatal("did not keep the retries on the primary")
			}
			h.primaryStatus.Store(503)
			if r := h.call(pool, "model-a"); r.Code != 200 {
				t.Fatalf("at threshold: %d %s", r.Code, r.Body.String())
			}
			if h.primaryHits.Load() != 6 || h.fallbackHits.Load() != 1 {
				t.Fatalf("threshold hits primary=%d fallback=%d", h.primaryHits.Load(), h.fallbackHits.Load())
			}
			h.primaryStatus.Store(200)
			if r := h.call(pool, "model-a"); r.Code != 200 {
				t.Fatal(r.Body.String())
			}
			if h.primaryHits.Load() != 7 {
				t.Fatal("did not return to assigned primary")
			}
		})
	}
}

func TestModelAssignmentCapacityDoesNotFailover(t *testing.T) {
	for _, pool := range []string{"responses", "messages", "gemini", "chat"} {
		for _, queue := range []bool{false, true} {
			t.Run(pool+map[bool]string{true: " queue timeout", false: " no queue"}[queue], func(t *testing.T) {
				h := newAssignmentHarness(t, pool, queue)
				cfg := h.cfg.GetConfig()
				channels := cfg.Upstream
				switch pool {
				case "responses":
					channels = cfg.ResponsesUpstream
				case "gemini":
					channels = cfg.GeminiUpstream
				case "chat":
					channels = cfg.ChatUpstream
				}
				held := h.limiter.AcquireConcurrency(context.Background(), &channels[0], pool)
				defer held.Release()
				if r := h.call(pool, "model-a"); r.Code != 429 {
					t.Fatalf("capacity: %d %s", r.Code, r.Body.String())
				}
				if h.primaryHits.Load() != 0 || h.fallbackHits.Load() != 0 {
					t.Fatal("capacity triggered upstream request or fallback")
				}
				held.Release()
				if r := h.call(pool, "model-a"); r.Code != 200 {
					t.Fatal("released slot was not reusable: ", r.Body.String())
				}
			})
		}
	}
}

func TestModelAssignmentWaitsForRelease(t *testing.T) {
	h := newAssignmentHarness(t, "responses", true)
	primary := h.cfg.GetConfig().ResponsesUpstream[0]
	held := h.limiter.AcquireConcurrency(context.Background(), &primary, "responses")
	released := make(chan struct{})
	go func() { time.Sleep(80 * time.Millisecond); held.Release(); close(released) }()
	start := time.Now()
	r := h.call("responses", "model-a")
	<-released
	if r.Code != 200 || time.Since(start) < 70*time.Millisecond || h.fallbackHits.Load() != 0 {
		t.Fatalf("wait/release: %d %s", r.Code, r.Body.String())
	}
}

func TestModelAssignmentWebSocketRoutesDisabledAndGuardsModel(t *testing.T) {
	for _, fold := range []bool{false, true} {
		t.Run(map[bool]string{true: "continue thinking", false: "raw"}[fold], func(t *testing.T) {
			up := newCompositeWSUpstream(t)
			cfg := newTestConfigManagerWithConfig(t, config.Config{ResponsesUpstream: []config.UpstreamConfig{{ID: "primary", Name: "Primary", BaseURL: up.server.URL, ServiceType: "responses", Status: "disabled", APIKeys: []string{"synthetic"}, ResponsesWebSocketEnabled: true, ContinueThinkingEnabled: fold, MaxConcurrent: 1}}})
			limiter := middleware.NewChannelRateLimiter()
			t.Cleanup(limiter.Stop)
			sch := newTestScheduler(t, cfg)
			router := gin.New()
			router.Use(func(c *gin.Context) {
				c.Set(middleware.ContextKeyAPIKeyID, int64(1))
				c.Set(middleware.ContextKeyValidatedKey, &apikey.ValidatedKey{ModelAssignments: []apikey.ModelAssignment{{Pool: "responses", Model: "model-a", ChannelID: "primary"}}})
			})
			router.GET("/v1/responses", ResponsesWebSocketHandler(nil, cfg, sch, nil, nil, config.NewFailoverTracker(), limiter, nil, nil))
			bridge := httptest.NewServer(router)
			t.Cleanup(bridge.Close)
			conn := dialCompositeWSBridge(t, bridge)
			conn.SetReadDeadline(time.Now().Add(3 * time.Second))
			if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"model-a","input":[]}`)); err != nil {
				t.Fatal(err)
			}
			if got := expectUpstreamFrame(t, up); !strings.Contains(got, `"model":"model-a"`) {
				t.Fatal(got)
			}
			if _, _, err := conn.ReadMessage(); err != nil {
				t.Fatal(err)
			}
			primary := cfg.GetConfig().ResponsesUpstream[0]
			primary.ConcurrencyQueueEnabled = true
			probeContext, cancelProbe := context.WithTimeout(context.Background(), time.Second)
			probe := limiter.AcquireConcurrency(probeContext, &primary, "responses")
			cancelProbe()
			if !probe.Allowed {
				t.Fatalf("idle connection retained its turn slot: %v", probe.Error)
			}
			probe.Release()
			if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"model-other","input":[]}`)); err != nil {
				t.Fatal(err)
			}
			_, payload, err := conn.ReadMessage()
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(payload), "model_assignment_reconnect_required") {
				t.Fatal(string(payload))
			}
			if len(up.received) != 0 {
				t.Fatal("wrong model was forwarded on assigned connection")
			}
			conn.Close()
		})
	}
}

func TestModelAssignmentWithoutEnabledChannels(t *testing.T) {
	for _, pool := range []string{"responses", "messages", "chat", "gemini"} {
		t.Run(pool, func(t *testing.T) {
			h := newAssignmentHarness(t, pool, false)
			disabled := "disabled"
			update := config.UpstreamUpdate{Status: &disabled}
			var err error
			switch pool {
			case "messages":
				_, err = h.cfg.UpdateUpstream(1, update)
			case "responses":
				_, err = h.cfg.UpdateResponsesUpstream(1, update)
			case "chat":
				_, err = h.cfg.UpdateChatUpstream(1, update)
			case "gemini":
				_, err = h.cfg.UpdateGeminiUpstream(1, update)
			}
			if err != nil {
				t.Fatal(err)
			}
			if r := h.call(pool, "model-a"); r.Code != 200 {
				t.Fatalf("no enabled channels: %d %s", r.Code, r.Body.String())
			}
			if h.primaryHits.Load() != 1 || h.fallbackHits.Load() != 0 {
				t.Fatal("disabled assignment not used")
			}
		})
	}
}

func TestModelAssignmentRuntimeChannelACL(t *testing.T) {
	for _, pool := range []string{"responses", "messages", "chat", "gemini"} {
		t.Run(pool, func(t *testing.T) {
			h := newAssignmentHarness(t, pool, false)
			switch pool {
			case "messages":
				h.key.AllowedChannelsMsg = []string{"fallback"}
			case "responses":
				h.key.AllowedChannelsResp = []string{"fallback"}
			case "chat":
				h.key.AllowedChannelsChat = []string{"fallback"}
			case "gemini":
				h.key.AllowedChannelsGemini = []string{"fallback"}
			}
			if r := h.call(pool, "model-a"); r.Code != 403 {
				t.Fatalf("ACL: %d %s", r.Code, r.Body.String())
			}
			if h.primaryHits.Load() != 0 || h.fallbackHits.Load() != 0 {
				t.Fatal("assignment bypassed runtime ACL")
			}
		})
	}
}

func TestModelAssignmentWebSocketHandshakeThreshold(t *testing.T) {
	fallback := newCompositeWSUpstream(t)
	var hits atomic.Int32
	primary := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(503)
		w.Write([]byte(`{"error":{"message":"busy"}}`))
	}))
	t.Cleanup(primary.Close)
	cfg := newTestConfigManagerWithConfig(t, config.Config{ResponsesUpstream: []config.UpstreamConfig{
		{ID: "primary", Name: "Primary", BaseURL: primary.URL, ServiceType: "responses", Status: "disabled", APIKeys: []string{"synthetic-primary"}, ResponsesWebSocketEnabled: true},
		{ID: "fallback", Name: "Fallback", BaseURL: fallback.server.URL, ServiceType: "responses", Status: "active", APIKeys: []string{"synthetic-fallback"}, ResponsesWebSocketEnabled: true},
	}, Failover: config.FailoverConfig{Enabled: true, Rules: []config.FailoverRule{{ErrorCodes: "503", ActionChain: []config.ActionStep{{Action: config.ActionRetry, MaxAttempts: 4}, {Action: config.ActionFailover}}}}}})
	sch := newTestScheduler(t, cfg)
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(middleware.ContextKeyAPIKeyID, int64(1))
		c.Set(middleware.ContextKeyValidatedKey, &apikey.ValidatedKey{ModelAssignments: []apikey.ModelAssignment{{Pool: "responses", Model: "model-a", ChannelID: "primary"}}})
	})
	router.GET("/v1/responses", ResponsesWebSocketHandler(nil, cfg, sch, nil, nil, config.NewFailoverTracker(), nil, nil, nil))
	bridge := httptest.NewServer(router)
	t.Cleanup(bridge.Close)
	conn := dialCompositeWSBridge(t, bridge)
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"model-a","input":[]}`)); err != nil {
		t.Fatal(err)
	}
	expectUpstreamFrame(t, fallback)
	if _, _, err := conn.ReadMessage(); err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 5 {
		t.Fatalf("handshake attempts = %d, want 5 before fallback", hits.Load())
	}
	conn.Close()
}

func TestModelAssignmentChatUsesWholeActionChain(t *testing.T) {
	h := newAssignmentHarness(t, "chat", false)
	if err := h.cfg.UpdateFailoverConfig(config.FailoverConfig{Enabled: true, Rules: []config.FailoverRule{{ErrorCodes: "503", ActionChain: []config.ActionStep{{Action: config.ActionRetry, MaxAttempts: 1}, {Action: config.ActionRetry, MaxAttempts: 2}, {Action: config.ActionFailover}}}}}); err != nil {
		t.Fatal(err)
	}
	h.primaryStatus.Store(503)
	if r := h.call("chat", "model-a"); r.Code != 200 {
		t.Fatalf("multi-step chain: %d %s", r.Code, r.Body.String())
	}
	if h.primaryHits.Load() != 4 || h.fallbackHits.Load() != 1 {
		t.Fatalf("primary=%d fallback=%d, want full retry chain", h.primaryHits.Load(), h.fallbackHits.Load())
	}
}

func TestAssignedFailoverSuspendsUntilQuotaReset(t *testing.T) {
	h := newAssignmentHarness(t, "responses", false)
	logs := newTestRequestLogManager(t)
	primary := h.cfg.GetConfig().ResponsesUpstream[0]
	reset := time.Now().Add(time.Hour)
	primary.QuotaResetAt = &reset
	applyAssignedFailoverState(h.cfg, logs, &primary, "responses", "synthetic", 429, config.FailoverDecision{Action: config.ActionSuspendChan, SuspendChannel: true, Reason: "quota_exhausted"})
	suspended, until, reason := logs.IsChannelSuspended(0, "responses")
	if !suspended || !until.Equal(reset) || reason != "quota_exhausted" {
		t.Fatalf("suspension: %v %v %s", suspended, until, reason)
	}
}

func TestModelAssignmentWebSocketSlotsWaitAndRelease(t *testing.T) {
	limiter := middleware.NewChannelRateLimiter()
	t.Cleanup(limiter.Stop)
	primary := &config.UpstreamConfig{ID: "primary", MaxConcurrent: 1, ConcurrencyQueueEnabled: true, ConcurrencyQueueTimeout: 1}
	held := limiter.AcquireConcurrency(context.Background(), primary, "responses")
	ctx, cancel := context.WithCancel(context.Background())
	slots := &responsesWebSocketAssignmentSlots{ctx: ctx, cancel: cancel, limiter: limiter, upstream: primary}
	defer slots.close()
	released := make(chan struct{})
	go func() { time.Sleep(80 * time.Millisecond); held.Release(); close(released) }()
	start := time.Now()
	if err := slots.acquire([]byte(`{"type":"response.create"}`)); err != nil {
		t.Fatal(err)
	}
	<-released
	if time.Since(start) < 70*time.Millisecond {
		t.Fatal("did not wait for primary slot")
	}
	if got := limiter.GetConcurrencyStatus(primary, "responses"); got.InFlight != 1 {
		t.Fatalf("in-flight slot: %+v", got)
	}
	slots.observe([]byte(`{"type":"response.completed"}`))
	if got := limiter.GetConcurrencyStatus(primary, "responses"); got.InFlight != 0 {
		t.Fatalf("completed response retained slot: %+v", got)
	}
}

func TestModelAssignmentRespectsReturnErrorRule(t *testing.T) {
	for _, pool := range []string{"responses", "messages", "chat", "gemini"} {
		t.Run(pool, func(t *testing.T) {
			h := newAssignmentHarness(t, pool, false)
			if err := h.cfg.UpdateFailoverConfig(config.FailoverConfig{Enabled: true, Rules: []config.FailoverRule{{ErrorCodes: "503", ActionChain: []config.ActionStep{{Action: config.ActionReturnError}}}}}); err != nil {
				t.Fatal(err)
			}
			h.primaryStatus.Store(503)
			if r := h.call(pool, "model-a"); r.Code != 503 {
				t.Fatalf("return-error rule: %d %s", r.Code, r.Body.String())
			}
			if h.primaryHits.Load() != 1 || h.fallbackHits.Load() != 0 {
				t.Fatal("return-error rule triggered retry or fallback")
			}
		})
	}
}

func TestModelAssignmentPrecedesPromotionAndAffinity(t *testing.T) {
	h := newAssignmentHarness(t, "responses", false)
	promotion := time.Now().Add(time.Hour)
	if _, err := h.cfg.UpdateResponsesUpstream(1, config.UpstreamUpdate{PromotionUntil: &promotion}); err != nil {
		t.Fatal(err)
	}
	sch := newTestScheduler(t, h.cfg)
	sch.SetTraceAffinity("client", 1)
	ctx := scheduler.WithModelAssignment(context.Background(), "responses", "primary")
	selected, err := sch.SelectChannel(ctx, "client", map[int]bool{}, true, nil, "model-a")
	if err != nil {
		t.Fatal(err)
	}
	if selected.Upstream.ID != "primary" || selected.Reason != "model_assignment" {
		t.Fatalf("selection = %+v", selected)
	}
}

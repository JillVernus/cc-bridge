package handlers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/gin-gonic/gin"
)

// The slot taken for a request must be back once it is over, whatever the outcome —
// a leaked slot permanently shrinks the channel.
func TestSingleChannelResponsesReleasesConcurrencySlot(t *testing.T) {
	gin.SetMode(gin.TestMode)

	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":{"message":"boom"}}`))
	}))
	t.Cleanup(failing.Close)

	tests := []struct {
		name       string
		upstream   func(t *testing.T) string
		wantStatus int
	}{
		{name: "success", upstream: func(t *testing.T) string { return newResponsesUpstreamStub(t, "a").server.URL }, wantStatus: http.StatusOK},
		{name: "upstream error", upstream: func(t *testing.T) string { return failing.URL }, wantStatus: http.StatusInternalServerError},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := aclCompositeConfig(tt.upstream(t), newResponsesUpstreamStub(t, "b").server.URL)
			cfg.ResponsesUpstream[1].MaxConcurrent = 1
			cfgManager := newTestConfigManagerWithConfig(t, cfg)
			limiter := middleware.NewChannelRateLimiter()
			t.Cleanup(limiter.Stop)

			// Twice: with a limit of 1, the second request only gets through if the
			// first gave its slot back.
			for i := 0; i < 2; i++ {
				rec, c, body, req := compositeRoutingRequest(t, "gpt-5.1", nil)
				runSingleChannelCompositeWithLimiter(t, cfgManager, c, body, req, nil, nil, limiter)
				if rec.Code != tt.wantStatus {
					t.Fatalf("request %d: status = %d, want %d (body=%s)", i, rec.Code, tt.wantStatus, rec.Body.String())
				}
			}

			target := cfgManager.GetConfig().ResponsesUpstream[1]
			if status := limiter.GetConcurrencyStatus(&target, "responses"); status != (middleware.ChannelConcurrencyStatus{}) {
				t.Fatalf("status after requests = %+v, want nothing in flight", status)
			}
		})
	}
}

// A full target is refused with 429 and never called. The slot is charged to the
// channel the composite routed to, not to the composite the client selected.
func TestSingleChannelResponsesRejectsWhenTargetIsFull(t *testing.T) {
	gin.SetMode(gin.TestMode)

	channelA := newResponsesUpstreamStub(t, "a")
	channelB := newResponsesUpstreamStub(t, "b")
	cfg := aclCompositeConfig(channelA.server.URL, channelB.server.URL)
	cfg.ResponsesUpstream[1].MaxConcurrent = 1
	cfgManager := newTestConfigManagerWithConfig(t, cfg)
	limiter := middleware.NewChannelRateLimiter()
	t.Cleanup(limiter.Stop)

	target := cfgManager.GetConfig().ResponsesUpstream[1]
	holder := limiter.AcquireConcurrency(context.Background(), &target, "responses")
	if !holder.Allowed {
		t.Fatal("could not take the target's only slot")
	}
	defer holder.Release()

	rec, c, body, req := compositeRoutingRequest(t, "gpt-5.1", nil)
	runSingleChannelCompositeWithLimiter(t, cfgManager, c, body, req, nil, nil, limiter)

	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429 (body=%s)", rec.Code, rec.Body.String())
	}
	if channelA.hitCount() != 0 || channelB.hitCount() != 0 {
		t.Fatalf("a full target was called or substituted (a=%d b=%d)", channelA.hitCount(), channelB.hitCount())
	}
	if status := limiter.GetConcurrencyStatus(&target, "responses"); status.InFlight != 1 || status.Queued != 0 {
		t.Fatalf("status = %+v, want only the holder in flight", status)
	}
}

// In multi-channel mode a full channel is skipped for the next one, and the skip is not
// recorded as a failure: a busy channel is not a broken one and must not trip the breaker.
func TestMultiChannelResponsesFailsOverFromFullChannel(t *testing.T) {
	gin.SetMode(gin.TestMode)

	channelA := newResponsesUpstreamStub(t, "a")
	channelB := newResponsesUpstreamStub(t, "b")
	cfgManager := newTestConfigManagerWithConfig(t, config.Config{
		ResponsesUpstream: []config.UpstreamConfig{
			{ID: "resp-a", Name: "Channel A", BaseURL: channelA.server.URL, ServiceType: "responses", Status: "active", APIKeys: []string{"sk-a"}, Priority: 1, MaxConcurrent: 1},
			{ID: "resp-b", Name: "Channel B", BaseURL: channelB.server.URL, ServiceType: "responses", Status: "active", APIKeys: []string{"sk-b"}, Priority: 2, Index: 1},
		},
		ResponsesLoadBalance: "failover",
	})
	scheduler := newTestScheduler(t, cfgManager)
	limiter := middleware.NewChannelRateLimiter()
	t.Cleanup(limiter.Stop)

	full := cfgManager.GetConfig().ResponsesUpstream[0]
	holder := limiter.AcquireConcurrency(context.Background(), &full, "responses")
	defer holder.Release()

	rec, c, body, req := compositeRoutingRequest(t, "gpt-5.1", nil)
	reqLogManager := newTestRequestLogManager(t)
	start := time.Now()
	logID := addPendingLogForTest(t, reqLogManager, start, "/v1/responses", "responses", req.Model, false, 0, "")
	handleMultiChannelResponses(c, &config.EnvConfig{LogLevel: "error", RequestTimeout: 5000}, cfgManager, scheduler,
		session.NewSessionManager(24*time.Hour, 100, 100000), body, req, "user-test", "", nil, "", "", false,
		start, reqLogManager, logID, nil, nil, nil, nil, limiter)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	if channelA.hitCount() != 0 || channelB.hitCount() != 1 {
		t.Fatalf("hits a=%d b=%d, want the full channel skipped for the next one", channelA.hitCount(), channelB.hitCount())
	}
	if m := scheduler.GetResponsesMetricsManager().GetMetrics(0); m != nil && m.FailureCount != 0 {
		t.Fatalf("full channel recorded %d failures, want 0", m.FailureCount)
	}
}

// The status endpoint lists only channels with a limit, from every pool, with live counts
func TestGetChannelConcurrency(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfgManager := newTestConfigManagerWithConfig(t, config.Config{
		Upstream:     []config.UpstreamConfig{{ID: "msg-unlimited", Name: "Unlimited", ServiceType: "claude", Status: "active", APIKeys: []string{"k"}}},
		ChatUpstream: []config.UpstreamConfig{{ID: "chat-a", Name: "Chat A", ServiceType: "openai", Status: "active", APIKeys: []string{"k"}, MaxConcurrent: 2, ConcurrencyQueueEnabled: true}},
	})
	limiter := middleware.NewChannelRateLimiter()
	t.Cleanup(limiter.Stop)

	chat := cfgManager.GetConfig().ChatUpstream[0]
	holder := limiter.AcquireConcurrency(context.Background(), &chat, "chat")
	defer holder.Release()

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/channels/concurrency", nil)
	GetChannelConcurrency(cfgManager, limiter)(c)

	var body struct {
		Channels []channelConcurrencyEntry `json:"channels"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v (body=%s)", err, rec.Body.String())
	}
	want := []channelConcurrencyEntry{{Pool: "chat", ChannelID: "chat-a", Name: "Chat A", Limit: 2, InFlight: 1, QueueEnabled: true}}
	if len(body.Channels) != len(want) || body.Channels[0] != want[0] {
		t.Fatalf("channels = %+v, want %+v", body.Channels, want)
	}
}

// A client that gives up while queued for a slot is logged as a 499 disconnect, not left
// pending for the stale sweeper to relabel as a timeout. Nothing reaches the upstream.
func TestMultiChannelResponsesLogsDisconnectWhileQueued(t *testing.T) {
	gin.SetMode(gin.TestMode)

	channelA := newResponsesUpstreamStub(t, "a")
	cfgManager := newTestConfigManagerWithConfig(t, config.Config{
		ResponsesUpstream: []config.UpstreamConfig{
			{ID: "resp-a", Name: "Channel A", BaseURL: channelA.server.URL, ServiceType: "responses", Status: "active", APIKeys: []string{"sk-a"},
				MaxConcurrent: 1, ConcurrencyQueueEnabled: true},
		},
		ResponsesLoadBalance: "failover",
	})
	limiter := middleware.NewChannelRateLimiter()
	t.Cleanup(limiter.Stop)

	full := cfgManager.GetConfig().ResponsesUpstream[0]
	holder := limiter.AcquireConcurrency(context.Background(), &full, "responses")
	defer holder.Release()

	_, c, body, req := compositeRoutingRequest(t, "gpt-5.1", nil)
	ctx, cancel := context.WithCancel(c.Request.Context())
	c.Request = c.Request.WithContext(ctx)
	reqLogManager := newTestRequestLogManager(t)
	start := time.Now()
	logID := addPendingLogForTest(t, reqLogManager, start, "/v1/responses", "responses", req.Model, false, 0, "")

	done := make(chan struct{})
	go func() {
		defer close(done)
		handleMultiChannelResponses(c, &config.EnvConfig{LogLevel: "error", RequestTimeout: 5000}, cfgManager, newTestScheduler(t, cfgManager),
			session.NewSessionManager(24*time.Hour, 100, 100000), body, req, "user-test", "", nil, "", "", false,
			start, reqLogManager, logID, nil, nil, nil, nil, limiter)
	}()

	deadline := time.Now().Add(2 * time.Second)
	for limiter.GetConcurrencyStatus(&full, "responses").Queued != 1 {
		if time.Now().After(deadline) {
			t.Fatal("request never queued for the slot")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("handler did not return after the client disconnected")
	}

	entry, err := reqLogManager.GetByID(logID)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if entry.HTTPStatus != 499 || entry.Error != slotWaitDisconnectedError {
		t.Fatalf("log = status %q http %d error %q, want 499 %q", entry.Status, entry.HTTPStatus, entry.Error, slotWaitDisconnectedError)
	}
	if channelA.hitCount() != 0 {
		t.Fatalf("upstream called %d times for a disconnected client", channelA.hitCount())
	}
	if status := limiter.GetConcurrencyStatus(&full, "responses"); status.InFlight != 1 || status.Queued != 0 {
		t.Fatalf("status = %+v, want only the holder in flight", status)
	}
}

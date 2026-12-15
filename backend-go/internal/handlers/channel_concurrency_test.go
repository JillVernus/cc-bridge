package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/JillVernus/cc-bridge/internal/types"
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
	time.Sleep(60 * time.Millisecond)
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
	if entry.DurationMs < 50 {
		t.Fatalf("queued disconnect durationMs = %dms, want >= 50ms (includes queue wait)", entry.DurationMs)
	}
	if channelA.hitCount() != 0 {
		t.Fatalf("upstream called %d times for a disconnected client", channelA.hitCount())
	}
	if status := limiter.GetConcurrencyStatus(&full, "responses"); status.InFlight != 1 || status.Queued != 0 {
		t.Fatalf("status = %+v, want only the holder in flight", status)
	}
}

func waitForConcurrencyQueued(t *testing.T, limiter *middleware.ChannelRateLimiter, upstream *config.UpstreamConfig, pool string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for limiter.GetConcurrencyStatus(upstream, pool).Queued != 1 {
		if time.Now().After(deadline) {
			t.Fatalf("request never queued for %s slot", pool)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Waiting in the concurrency queue must not inflate DurationMs or FirstTokenDurationMs
// once the request actually dispatches upstream, while CompleteTime - InitialTime still
// reflects the wall-clock time spent in the proxy.
func TestConcurrencyQueueWaitExcludedFromDispatchedDuration(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const (
		queueWait       = 150 * time.Millisecond
		upstreamDelay   = 15 * time.Millisecond
		maxDispatchedMs = 100
	)

	t.Run("responses stream success", func(t *testing.T) {
		upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(upstreamDelay)
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = fmt.Fprint(w, strings.Join([]string{
				`event: response.output_text.delta`,
				`data: {"type":"response.output_text.delta","delta":"hello"}`,
				``,
				`event: response.completed`,
				`data: {"type":"response.completed","response":{"id":"resp_q","model":"gpt-5.1","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"hello"}]}],"usage":{"input_tokens":5,"output_tokens":2,"total_tokens":7}}}`,
				``,
			}, "\n"))
		}))
		defer upstreamServer.Close()

		cfgManager := newTestConfigManagerWithConfig(t, config.Config{
			ResponsesUpstream: []config.UpstreamConfig{
				{
					ID: "resp-q", Name: "Resp Queue", BaseURL: upstreamServer.URL,
					ServiceType: "responses", Status: "active", APIKeys: []string{"sk-test"},
					MaxConcurrent: 1, ConcurrencyQueueEnabled: true,
				},
			},
			ResponsesLoadBalance: "failover",
		})
		limiter := middleware.NewChannelRateLimiter()
		t.Cleanup(limiter.Stop)

		target := cfgManager.GetConfig().ResponsesUpstream[0]
		holder := limiter.AcquireConcurrency(context.Background(), &target, "responses")
		defer holder.Release()

		body := []byte(`{"model":"gpt-5.1","input":"hi","stream":true}`)
		var req types.ResponsesRequest
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")

		reqLogManager := newTestRequestLogManager(t)
		start := time.Now()
		logID := addPendingLogForTest(t, reqLogManager, start, "/v1/responses", "responses", req.Model, true, 0, target.Name)

		done := make(chan struct{})
		go func() {
			defer close(done)
			handleMultiChannelResponses(c, &config.EnvConfig{LogLevel: "error", RequestTimeout: 5000}, cfgManager, newTestScheduler(t, cfgManager),
				session.NewSessionManager(24*time.Hour, 100, 100000), body, req, "user-test", "", nil, "", "", false,
				start, reqLogManager, logID, nil, nil, nil, nil, limiter)
		}()

		waitForConcurrencyQueued(t, limiter, &target, "responses")
		time.Sleep(queueWait)
		holder.Release()

		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("handler did not complete after slot release")
		}

		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
		}
		entry := mustGetRecentLogByID(t, reqLogManager, logID)
		if entry.Status != requestlog.StatusCompleted {
			t.Fatalf("status = %q, want completed", entry.Status)
		}
		if entry.FirstTokenDurationMs <= 0 || entry.FirstTokenDurationMs >= maxDispatchedMs {
			t.Fatalf("firstTokenDurationMs = %dms, want (0, %d)", entry.FirstTokenDurationMs, maxDispatchedMs)
		}
		if entry.DurationMs < entry.FirstTokenDurationMs || entry.DurationMs >= maxDispatchedMs {
			t.Fatalf("durationMs = %dms (firstToken=%dms), want [firstToken, %d)", entry.DurationMs, entry.FirstTokenDurationMs, maxDispatchedMs)
		}
		if wall := entry.CompleteTime.Sub(entry.InitialTime); wall < queueWait {
			t.Fatalf("wall time CompleteTime-InitialTime = %v, want >= %v", wall, queueWait)
		}
	})

	t.Run("messages upstream 500 error", func(t *testing.T) {
		upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(upstreamDelay)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"type":"api_error","message":"boom"}}`))
		}))
		defer upstreamServer.Close()

		cfgManager := newTestConfigManagerWithConfig(t, config.Config{
			Upstream: []config.UpstreamConfig{
				{
					ID: "msg-q", Name: "Msg Queue", BaseURL: upstreamServer.URL,
					ServiceType: "claude", Status: "active", APIKeys: []string{"sk-test"},
					MaxConcurrent: 1, ConcurrencyQueueEnabled: true,
				},
			},
			LoadBalance: "failover",
		})
		limiter := middleware.NewChannelRateLimiter()
		t.Cleanup(limiter.Stop)

		target := cfgManager.GetConfig().Upstream[0]
		holder := limiter.AcquireConcurrency(context.Background(), &target, "messages")
		defer holder.Release()

		body := []byte(`{"model":"claude-sonnet-4","max_tokens":16,"messages":[{"role":"user","content":"hi"}]}`)
		claudeReq := types.ClaudeRequest{Model: "claude-sonnet-4", MaxTokens: 16}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")

		reqLogManager := newTestRequestLogManager(t)
		start := time.Now()
		logID := addPendingLogForTest(t, reqLogManager, start, "/v1/messages", "claude", claudeReq.Model, false, 0, target.Name)

		done := make(chan struct{})
		go func() {
			defer close(done)
			handleMultiChannelProxy(c, &config.EnvConfig{LogLevel: "error", RequestTimeout: 5000}, cfgManager, newTestScheduler(t, cfgManager),
				body, claudeReq, "user-test", "", nil, start, reqLogManager, logID, nil, nil, nil, nil, limiter)
		}()

		waitForConcurrencyQueued(t, limiter, &target, "messages")
		time.Sleep(queueWait)
		holder.Release()

		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("handler did not complete after slot release")
		}

		entry := mustGetRecentLogByID(t, reqLogManager, logID)
		if entry.Status != requestlog.StatusError || entry.HTTPStatus != http.StatusInternalServerError {
			t.Fatalf("log = status %q http %d, want error 500", entry.Status, entry.HTTPStatus)
		}
		if entry.DurationMs <= 0 || entry.DurationMs >= maxDispatchedMs {
			t.Fatalf("durationMs = %dms, want (0, %d)", entry.DurationMs, maxDispatchedMs)
		}
		if wall := entry.CompleteTime.Sub(entry.InitialTime); wall < queueWait {
			t.Fatalf("wall time CompleteTime-InitialTime = %v, want >= %v", wall, queueWait)
		}
	})

	t.Run("gemini upstream 500 error", func(t *testing.T) {
		upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(upstreamDelay)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":{"code":500,"message":"boom"}}`))
		}))
		defer upstreamServer.Close()

		cfgManager := newTestConfigManagerWithConfig(t, config.Config{
			GeminiUpstream: []config.UpstreamConfig{
				{
					ID: "gem-q", Name: "Gemini Queue", BaseURL: upstreamServer.URL,
					ServiceType: "gemini", Status: "active", APIKeys: []string{"sk-test"},
					MaxConcurrent: 1, ConcurrencyQueueEnabled: true,
				},
			},
			GeminiLoadBalance: "failover",
		})
		limiter := middleware.NewChannelRateLimiter()
		t.Cleanup(limiter.Stop)

		target := cfgManager.GetConfig().GeminiUpstream[0]
		holder := limiter.AcquireConcurrency(context.Background(), &target, "gemini")
		defer holder.Release()

		body := []byte(`{"contents":[{"parts":[{"text":"hi"}]}]}`)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Params = gin.Params{{Key: "action", Value: "gemini-2.5-pro:generateContent"}}
		c.Request = httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-2.5-pro:generateContent", bytes.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")

		reqLogManager := newTestRequestLogManager(t)
		start := time.Now()
		logID := addPendingLogForTest(t, reqLogManager, start, "/v1/gemini", "gemini", "gemini-2.5-pro", false, 0, target.Name)

		done := make(chan struct{})
		go func() {
			defer close(done)
			handleMultiChannelGemini(c, &config.EnvConfig{LogLevel: "error", RequestTimeout: 5000}, cfgManager, newTestScheduler(t, cfgManager),
				body, "gemini-2.5-pro", false, start, reqLogManager, logID, nil, nil, nil, limiter, nil)
		}()

		waitForConcurrencyQueued(t, limiter, &target, "gemini")
		time.Sleep(queueWait)
		holder.Release()

		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("handler did not complete after slot release")
		}

		entry := mustGetRecentLogByID(t, reqLogManager, logID)
		if entry.Status != requestlog.StatusError || entry.HTTPStatus != http.StatusInternalServerError {
			t.Fatalf("log = status %q http %d, want error 500", entry.Status, entry.HTTPStatus)
		}
		if entry.DurationMs <= 0 || entry.DurationMs >= maxDispatchedMs {
			t.Fatalf("durationMs = %dms, want (0, %d)", entry.DurationMs, maxDispatchedMs)
		}
		if wall := entry.CompleteTime.Sub(entry.InitialTime); wall < queueWait {
			t.Fatalf("wall time CompleteTime-InitialTime = %v, want >= %v", wall, queueWait)
		}
	})

	t.Run("chat multi-channel 499 disconnect during upstream call", func(t *testing.T) {
		inUpstream := make(chan struct{})
		releaseUpstream := make(chan struct{})
		upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(inUpstream)
			select {
			case <-r.Context().Done():
			case <-releaseUpstream:
			}
		}))
		defer upstreamServer.Close()
		defer close(releaseUpstream)

		cfgManager := newTestConfigManagerWithConfig(t, config.Config{
			ChatUpstream: []config.UpstreamConfig{
				{
					ID: "chat-q", Name: "Chat Queue", BaseURL: upstreamServer.URL,
					ServiceType: "openai_chat", Status: "active", APIKeys: []string{"sk-test"},
					MaxConcurrent: 1, ConcurrencyQueueEnabled: true,
				},
			},
			ChatLoadBalance: "failover",
		})
		limiter := middleware.NewChannelRateLimiter()
		t.Cleanup(limiter.Stop)

		target := cfgManager.GetConfig().ChatUpstream[0]
		holder := limiter.AcquireConcurrency(context.Background(), &target, "chat")
		defer holder.Release()

		body := []byte(`{"model":"gpt-5","messages":[{"role":"user","content":"hi"}]}`)
		var req types.ChatCompletionsRequest
		if err := json.Unmarshal(body, &req); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		ctx, cancel := context.WithCancel(context.Background())
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body)).WithContext(ctx)
		c.Request.Header.Set("Content-Type", "application/json")

		reqLogManager := newTestRequestLogManager(t)
		start := time.Now()
		logID := addPendingLogForTest(t, reqLogManager, start, "/v1/chat/completions", "openai_chat", req.Model, false, 0, target.Name)

		done := make(chan struct{})
		go func() {
			defer close(done)
			handleChatMultiChannel(c, &config.EnvConfig{LogLevel: "error", RequestTimeout: 5000}, cfgManager, newTestScheduler(t, cfgManager),
				reqLogManager, nil, limiter, &req, start, logID, nil)
		}()

		waitForConcurrencyQueued(t, limiter, &target, "chat")
		time.Sleep(queueWait)
		holder.Release()

		select {
		case <-inUpstream:
		case <-time.After(3 * time.Second):
			t.Fatal("chat request never reached upstream after slot release")
		}
		time.Sleep(upstreamDelay)
		cancel()

		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("chat handler did not return after client disconnect")
		}

		entry := mustGetRecentLogByID(t, reqLogManager, logID)
		if entry.Status != requestlog.StatusError || entry.HTTPStatus != 499 {
			t.Fatalf("log = status %q http %d, want error 499", entry.Status, entry.HTTPStatus)
		}
		if entry.DurationMs <= 0 || entry.DurationMs >= maxDispatchedMs {
			t.Fatalf("durationMs = %dms, want (0, %d)", entry.DurationMs, maxDispatchedMs)
		}
		if wall := entry.CompleteTime.Sub(entry.InitialTime); wall < queueWait {
			t.Fatalf("wall time CompleteTime-InitialTime = %v, want >= %v", wall, queueWait)
		}
	})
}

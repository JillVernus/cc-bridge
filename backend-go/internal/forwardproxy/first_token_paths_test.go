package forwardproxy

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/requestlog"
)

// The log counts whole milliseconds, and a local upstream can answer in less than one.
const firstTokenDelay = 5 * time.Millisecond

func TestProxySSEResponse_RecordsFirstTokenForMITMPath(t *testing.T) {
	reqLogManager := newForwardProxyTestRequestLogManager(t)

	startTime := time.Now().Add(-150 * time.Millisecond)
	pending := &requestlog.RequestLog{
		Status:       requestlog.StatusPending,
		InitialTime:  startTime,
		Type:         "claude",
		ProviderName: "api.anthropic.com",
		Model:        "claude-sonnet-4",
		Stream:       true,
		Endpoint:     "/v1/messages",
		ChannelUID:   "subscription:forward-proxy",
		ChannelName:  forwardProxyChannelName,
	}
	if err := reqLogManager.Add(pending); err != nil {
		t.Fatalf("failed to add pending log: %v", err)
	}

	s := &Server{
		allowPrivateDestinations: true,
		requestLogManager:        reqLogManager,
	}

	req := httptest.NewRequest(http.MethodPost, "https://api.anthropic.com/v1/messages", strings.NewReader(`{"stream":true}`))
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
		},
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			"event: message_start",
			`data: {"type":"message_start","message":{"id":"msg_mitm","model":"claude-sonnet-4-20250514","usage":{"input_tokens":1,"output_tokens":1}}}`,
			"",
			"event: content_block_delta",
			`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello"}}`,
			"",
			"event: message_stop",
			`data: {"type":"message_stop"}`,
			"",
		}, "\n"))),
	}

	var clientSink bytes.Buffer
	s.proxySSEResponse(&clientSink, resp, req, "api.anthropic.com", xInitiatorCostWindowRef{}, startTime, nil, pending.ID)

	got, err := reqLogManager.GetByID(pending.ID)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if got == nil {
		t.Fatalf("expected request log")
	}
	if got.FirstTokenTime == nil {
		t.Fatalf("expected firstTokenTime captured in MITM SSE path")
	}
	if got.FirstTokenDurationMs <= 0 {
		t.Fatalf("expected positive firstTokenDurationMs, got %d", got.FirstTokenDurationMs)
	}
	if got.HTTPStatus != http.StatusOK {
		t.Fatalf("expected HTTP status 200 in stored record, got %d", got.HTTPStatus)
	}
}

func TestProxySSEResponse_ResponsesTerminalCompletedOutputDoesNotRecordFirstToken(t *testing.T) {
	reqLogManager := newForwardProxyTestRequestLogManager(t)

	startTime := time.Now().Add(-120 * time.Millisecond)
	pending := &requestlog.RequestLog{
		Status:       requestlog.StatusPending,
		InitialTime:  startTime,
		Type:         "responses",
		ProviderName: "api.openai.com",
		Model:        "gpt-5",
		Stream:       true,
		Endpoint:     "/v1/responses",
		ChannelUID:   "subscription:forward-proxy",
		ChannelName:  forwardProxyChannelName,
	}
	if err := reqLogManager.Add(pending); err != nil {
		t.Fatalf("failed to add pending log: %v", err)
	}

	s := &Server{
		allowPrivateDestinations: true,
		requestLogManager:        reqLogManager,
	}

	req := httptest.NewRequest(http.MethodPost, "https://api.openai.com/v1/responses", strings.NewReader(`{"stream":true}`))
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
		},
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			`data: {"type":"response.completed","response":{"id":"resp_1","model":"gpt-5-codex","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"Hi"}]}],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}`,
			``,
		}, "\n"))),
	}

	var clientSink bytes.Buffer
	s.proxySSEResponse(&clientSink, resp, req, "api.openai.com", xInitiatorCostWindowRef{}, startTime, nil, pending.ID)

	got, err := reqLogManager.GetByID(pending.ID)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if got == nil {
		t.Fatalf("expected request log")
	}
	if got.FirstTokenTime != nil {
		t.Fatalf("terminal-only completed output must not set firstTokenTime")
	}
	if got.FirstTokenDurationMs != 0 {
		t.Fatalf("expected firstTokenDurationMs 0 for missing first token, got %d", got.FirstTokenDurationMs)
	}
	if got.DurationMs <= 0 {
		t.Fatalf("expected positive durationMs, got %d", got.DurationMs)
	}
}

func TestProxySSEResponse_ResponsesFinalizationOnlyStreamDoesNotRecordFirstToken(t *testing.T) {
	reqLogManager := newForwardProxyTestRequestLogManager(t)

	startTime := time.Now().Add(-120 * time.Millisecond)
	pending := &requestlog.RequestLog{
		Status:       requestlog.StatusPending,
		InitialTime:  startTime,
		Type:         "responses",
		ProviderName: "api.openai.com",
		Model:        "gpt-5",
		Stream:       true,
		Endpoint:     "/v1/responses",
		ChannelUID:   "subscription:forward-proxy",
		ChannelName:  forwardProxyChannelName,
	}
	if err := reqLogManager.Add(pending); err != nil {
		t.Fatalf("failed to add pending log: %v", err)
	}

	s := &Server{
		allowPrivateDestinations: true,
		requestLogManager:        reqLogManager,
	}

	req := httptest.NewRequest(http.MethodPost, "https://api.openai.com/v1/responses", strings.NewReader(`{"stream":true}`))
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
		},
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			`data: {"type":"response.output_text.done","text":"Hi"}`,
			`data: {"type":"response.completed","response":{"id":"resp_1","model":"gpt-5-codex","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"Hi"}]}],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}`,
			``,
		}, "\n"))),
	}

	var clientSink bytes.Buffer
	s.proxySSEResponse(&clientSink, resp, req, "api.openai.com", xInitiatorCostWindowRef{}, startTime, nil, pending.ID)

	got, err := reqLogManager.GetByID(pending.ID)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if got == nil {
		t.Fatalf("expected request log")
	}
	if got.FirstTokenTime != nil {
		t.Fatalf("finalization-only stream must not set firstTokenTime")
	}
	if got.FirstTokenDurationMs != 0 {
		t.Fatalf("expected firstTokenDurationMs 0 for missing first token, got %d", got.FirstTokenDurationMs)
	}
	if got.DurationMs <= 0 {
		t.Fatalf("expected positive durationMs, got %d", got.DurationMs)
	}
}

func TestHandleHTTPForward_RecordsFirstTokenForSSEPath(t *testing.T) {
	reqLogManager := newForwardProxyTestRequestLogManager(t)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(firstTokenDelay)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "event: content_block_delta\n")
		_, _ = io.WriteString(w, `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello from forward"}}`+"\n\n")
		_, _ = io.WriteString(w, "event: message_stop\n")
		_, _ = io.WriteString(w, `data: {"type":"message_stop"}`+"\n\n")
	}))
	defer upstream.Close()

	upstreamURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatalf("failed to parse upstream URL: %v", err)
	}
	hostOnly := strings.ToLower(upstreamURL.Hostname())

	s := &Server{
		allowPrivateDestinations: true,
		requestLogManager:        reqLogManager,
		httpClient:               upstream.Client(),
		enabled:                  true,
		interceptDomains: map[string]bool{
			hostOnly: true,
		},
	}

	body := `{"model":"claude-sonnet-4","stream":true,"speed":"fast","metadata":{"user_id":"user_abc"}}`
	req := httptest.NewRequest(http.MethodPost, upstream.URL+"/v1/messages", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	rec := httptest.NewRecorder()
	s.handleHTTPForward(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	recent, err := reqLogManager.GetRecent(&requestlog.RequestLogFilter{Limit: 10})
	if err != nil {
		t.Fatalf("GetRecent failed: %v", err)
	}
	if len(recent.Requests) != 1 {
		t.Fatalf("expected exactly one request log, got %d", len(recent.Requests))
	}

	got := recent.Requests[0]
	if got.FirstTokenTime == nil {
		t.Fatalf("expected firstTokenTime captured in HTTP forward SSE path")
	}
	if got.FirstTokenDurationMs <= 0 {
		t.Fatalf("expected positive firstTokenDurationMs, got %d", got.FirstTokenDurationMs)
	}
	if got.Status != requestlog.StatusCompleted {
		t.Fatalf("expected completed status, got %s", got.Status)
	}
	if got.ServiceTier != "priority" {
		t.Errorf("ServiceTier = %q, want priority after SSE completion", got.ServiceTier)
	}
}

func TestHandleHTTPForward_RecordsFirstTokenForZenMessagesThinkingStream(t *testing.T) {
	reqLogManager := newForwardProxyTestRequestLogManager(t)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(firstTokenDelay)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "event: message_start\n")
		_, _ = io.WriteString(w, `data: {"type":"message_start","message":{"id":"msg_zen","model":"MiniMax-M2.5","usage":{"input_tokens":1,"output_tokens":0}}}`+"\n\n")
		_, _ = io.WriteString(w, "event: content_block_start\n")
		_, _ = io.WriteString(w, `data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`+"\n\n")
		_, _ = io.WriteString(w, "event: content_block_delta\n")
		_, _ = io.WriteString(w, `data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"Thinking..."}}`+"\n\n")
		_, _ = io.WriteString(w, "event: message_stop\n")
		_, _ = io.WriteString(w, `data: {"type":"message_stop"}`+"\n\n")
	}))
	defer upstream.Close()

	upstreamURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatalf("failed to parse upstream URL: %v", err)
	}
	hostOnly := strings.ToLower(upstreamURL.Hostname())

	s := &Server{
		allowPrivateDestinations: true,
		requestLogManager:        reqLogManager,
		httpClient:               upstream.Client(),
		enabled:                  true,
		interceptDomains: map[string]bool{
			hostOnly: true,
		},
	}

	body := `{"model":"MiniMax-M2.5","stream":true}`
	req := httptest.NewRequest(http.MethodPost, upstream.URL+"/zen/v1/messages", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	rec := httptest.NewRecorder()
	s.handleHTTPForward(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	recent, err := reqLogManager.GetRecent(&requestlog.RequestLogFilter{Limit: 10})
	if err != nil {
		t.Fatalf("GetRecent failed: %v", err)
	}
	if len(recent.Requests) != 1 {
		t.Fatalf("expected exactly one request log, got %d", len(recent.Requests))
	}

	got := recent.Requests[0]
	if got.Type != "claude" {
		t.Fatalf("expected claude type for zen messages path, got %q", got.Type)
	}
	if got.FirstTokenTime == nil {
		t.Fatalf("expected firstTokenTime captured for zen thinking stream")
	}
	if got.FirstTokenDurationMs <= 0 {
		t.Fatalf("expected positive firstTokenDurationMs, got %d", got.FirstTokenDurationMs)
	}
}

func TestHandleHTTPForward_RecordsFirstTokenForOpenAIToolCallStream(t *testing.T) {
	reqLogManager := newForwardProxyTestRequestLogManager(t)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(firstTokenDelay)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"content":null,"tool_calls":[{"function":{"name":"bash"},"id":"call_1","index":0,"type":"function"}]}}],"id":"chatcmpl-1","model":"claude-haiku-4.5"}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"choices":[{"index":0,"delta":{"content":"done"}}],"id":"chatcmpl-1","model":"claude-haiku-4.5"}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	defer upstream.Close()

	upstreamURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatalf("failed to parse upstream URL: %v", err)
	}
	hostOnly := strings.ToLower(upstreamURL.Hostname())

	s := &Server{
		allowPrivateDestinations: true,
		requestLogManager:        reqLogManager,
		httpClient:               upstream.Client(),
		enabled:                  true,
		interceptDomains: map[string]bool{
			hostOnly: true,
		},
	}

	req := httptest.NewRequest(http.MethodPost, upstream.URL+"/chat/completions", strings.NewReader(`{"model":"claude-haiku-4.5","stream":true}`))
	req.Header.Set("Content-Type", "application/json")

	rec := httptest.NewRecorder()
	s.handleHTTPForward(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	recent, err := reqLogManager.GetRecent(&requestlog.RequestLogFilter{Limit: 10})
	if err != nil {
		t.Fatalf("GetRecent failed: %v", err)
	}
	if len(recent.Requests) != 1 {
		t.Fatalf("expected exactly one request log, got %d", len(recent.Requests))
	}

	got := recent.Requests[0]
	if got.FirstTokenTime == nil {
		t.Fatalf("expected firstTokenTime captured for tool-call-first openai stream")
	}
	if got.FirstTokenDurationMs <= 0 {
		t.Fatalf("expected positive firstTokenDurationMs, got %d", got.FirstTokenDurationMs)
	}
}

func newForwardProxyTestRequestLogManager(t *testing.T) *requestlog.Manager {
	t.Helper()

	dbPath := filepath.Join(t.TempDir(), "forward_proxy_request_logs.db")
	manager, err := requestlog.NewManager(dbPath)
	if err != nil {
		t.Fatalf("failed to create request log manager: %v", err)
	}
	t.Cleanup(func() {
		_ = manager.Close()
	})
	return manager
}

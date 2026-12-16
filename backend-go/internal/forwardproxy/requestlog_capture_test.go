package forwardproxy

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/pricing"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
)

var forwardProxyPricingInitOnce sync.Once

func ensureForwardProxyTestPricingManager(t *testing.T) {
	t.Helper()

	forwardProxyPricingInitOnce.Do(func() {
		cfg := pricing.PricingConfig{
			Currency: "USD",
			Models: map[string]pricing.ModelPricing{
				"test-windowed-cost-model": {
					InputPrice:  1_000_000,
					OutputPrice: 1_000_000,
				},
			},
		}

		data, err := json.Marshal(cfg)
		if err != nil {
			t.Fatalf("failed to marshal pricing config: %v", err)
		}

		tmpDir, err := os.MkdirTemp("", "forwardproxy-pricing-*")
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
	})
}

func TestUpdateConfig_NormalizesDomainAliases(t *testing.T) {
	s := &Server{
		allowPrivateDestinations: true,
		configPath:               filepath.Join(t.TempDir(), "forward-proxy.json"),
		interceptDomains:         make(map[string]bool),
		xInitiatorDomainState:    make(map[string]time.Time),
	}

	err := s.UpdateConfig(Config{
		Enabled:          true,
		InterceptDomains: []string{" API.OPENAI.COM ", "api.openai.com"},
		DomainAliases: map[string]string{
			" API.OPENAI.COM ":  " OpenAI ",
			"files.example.com": "",
		},
		XInitiatorOverride: XInitiatorOverrideConfig{
			Enabled:         false,
			Mode:            XInitiatorOverrideModeFixedWindow,
			DurationSeconds: 300,
		},
	})
	if err != nil {
		t.Fatalf("UpdateConfig failed: %v", err)
	}

	got := s.GetConfig()
	if len(got.DomainAliases) != 1 {
		t.Fatalf("expected exactly one normalized alias, got %#v", got.DomainAliases)
	}
	if got.DomainAliases["api.openai.com"] != "OpenAI" {
		t.Fatalf("expected normalized alias OpenAI, got %#v", got.DomainAliases)
	}
}

func TestHandleHTTPForward_InterceptedUnknownEndpointCreatesMainLogRow(t *testing.T) {
	reqLogManager := newForwardProxyTestRequestLogManager(t)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"data":[{"embedding":[0.1,0.2]}]}`)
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
		domainAliases: map[string]string{
			hostOnly: "OpenAI",
		},
	}

	req := httptest.NewRequest(http.MethodPost, upstream.URL+"/v1/embeddings", strings.NewReader(`{"model":"text-embedding-3-small","input":"hello"}`))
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
	if got.Status != requestlog.StatusCompleted {
		t.Fatalf("expected completed status, got %s", got.Status)
	}
	if got.Type != "forward-proxy" {
		t.Fatalf("expected generic forward-proxy type, got %q", got.Type)
	}
	if got.ProviderName != "OpenAI" {
		t.Fatalf("expected providerName alias %q, got %q", "OpenAI", got.ProviderName)
	}
	if got.Model != "text-embedding-3-small" {
		t.Fatalf("expected request model preserved, got %q", got.Model)
	}
	if got.Endpoint != "/v1/embeddings" {
		t.Fatalf("expected endpoint /v1/embeddings, got %q", got.Endpoint)
	}
	if got.HTTPStatus != http.StatusOK {
		t.Fatalf("expected HTTP status 200, got %d", got.HTTPStatus)
	}
}

func TestHandleHTTPForward_InterceptedResponsesJSONParsesUsage(t *testing.T) {
	reqLogManager := newForwardProxyTestRequestLogManager(t)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"id":"resp_123","model":"gpt-5.6-sol","status":"completed","usage":{"input_tokens":100,"input_tokens_details":{"cached_tokens":20,"cache_write_tokens":30},"output_tokens":10,"total_tokens":110},"output":[{"type":"message","content":[{"type":"output_text","text":"hello"}]}]}`)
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

	req := httptest.NewRequest(http.MethodPost, upstream.URL+"/v1/responses", strings.NewReader(`{"model":"gpt-5.6","stream":false,"service_tier":"priority","user":"user-1","prompt_cache_key":"sess-1","input":"hello"}`))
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
	if got.Type != "responses" {
		t.Fatalf("expected responses type, got %q", got.Type)
	}
	if got.Status != requestlog.StatusCompleted {
		t.Fatalf("expected completed status, got %s", got.Status)
	}
	if got.InputTokens != 50 || got.OutputTokens != 10 {
		t.Fatalf("expected usage 50/10, got %d/%d", got.InputTokens, got.OutputTokens)
	}
	if got.CacheCreationInputTokens != 30 || got.CacheReadInputTokens != 20 {
		t.Fatalf("expected cache usage 30/20, got %d/%d", got.CacheCreationInputTokens, got.CacheReadInputTokens)
	}
	if got.ResponseModel != "gpt-5.6-sol" {
		t.Fatalf("expected responseModel gpt-5.6-sol, got %q", got.ResponseModel)
	}
	if got.ClientID != "user-1" {
		t.Fatalf("expected clientID user-1, got %q", got.ClientID)
	}
	if got.SessionID != "sess-1" {
		t.Fatalf("expected sessionID sess-1, got %q", got.SessionID)
	}
	if got.ServiceTier != "priority" {
		t.Errorf("ServiceTier = %q, want priority after JSON completion", got.ServiceTier)
	}
}

func TestHandleHTTPForward_InterceptedGeminiJSONParsesUsage(t *testing.T) {
	reqLogManager := newForwardProxyTestRequestLogManager(t)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"modelVersion":"gemini-2.5-pro","usageMetadata":{"promptTokenCount":11,"candidatesTokenCount":5,"totalTokenCount":16},"candidates":[{"content":{"parts":[{"text":"hello"}]}}]}`)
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

	req := httptest.NewRequest(http.MethodPost, upstream.URL+"/v1beta/models/gemini-2.5-pro:generateContent", strings.NewReader(`{"contents":[{"parts":[{"text":"hello"}]}]}`))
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
	if got.Type != "gemini" {
		t.Fatalf("expected gemini type, got %q", got.Type)
	}
	if got.Status != requestlog.StatusCompleted {
		t.Fatalf("expected completed status, got %s", got.Status)
	}
	if got.InputTokens != 11 || got.OutputTokens != 5 {
		t.Fatalf("expected usage 11/5, got %d/%d", got.InputTokens, got.OutputTokens)
	}
	if got.ResponseModel != "gemini-2.5-pro" {
		t.Fatalf("expected responseModel gemini-2.5-pro, got %q", got.ResponseModel)
	}
}

func TestHandleHTTPForward_PersistsXInitiatorMetadata(t *testing.T) {
	reqLogManager := newForwardProxyTestRequestLogManager(t)

	var seen []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("X-Initiator"))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"id":"resp_123","model":"gpt-5","status":"completed","usage":{"input_tokens":4,"output_tokens":2,"total_tokens":6}}`)
	}))
	defer upstream.Close()

	upstreamURL, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatalf("failed to parse upstream URL: %v", err)
	}
	hostOnly := strings.ToLower(upstreamURL.Hostname())

	current := time.Date(2026, 3, 28, 10, 0, 0, 0, time.UTC)
	s := &Server{
		allowPrivateDestinations: true,
		requestLogManager:        reqLogManager,
		httpClient:               upstream.Client(),
		enabled:                  true,
		interceptDomains: map[string]bool{
			hostOnly: true,
		},
		xInitiatorOverride: XInitiatorOverrideConfig{
			Enabled:         true,
			Mode:            XInitiatorOverrideModeFixedWindow,
			DurationSeconds: 300,
		},
		xInitiatorDomainState: make(map[string]time.Time),
		now: func() time.Time {
			return current
		},
	}

	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPost, upstream.URL+"/v1/responses", strings.NewReader(`{"model":"gpt-5","stream":false}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Initiator", "user")

		rec := httptest.NewRecorder()
		s.handleHTTPForward(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d body=%s", rec.Code, rec.Body.String())
		}

		current = current.Add(5 * time.Second)
	}

	if len(seen) != 2 {
		t.Fatalf("expected 2 upstream requests, got %d", len(seen))
	}
	if seen[0] != "user" {
		t.Fatalf("expected first upstream header to stay user, got %q", seen[0])
	}
	if seen[1] != "agent" {
		t.Fatalf("expected second upstream header to be overridden to agent, got %q", seen[1])
	}

	recent, err := reqLogManager.GetRecent(&requestlog.RequestLogFilter{Limit: 10})
	if err != nil {
		t.Fatalf("GetRecent failed: %v", err)
	}
	if len(recent.Requests) != 2 {
		t.Fatalf("expected exactly two request logs, got %d", len(recent.Requests))
	}

	first := recent.Requests[1]
	if first.OriginalXInitiator != "user" {
		t.Fatalf("expected first originalXInitiator=user, got %q", first.OriginalXInitiator)
	}
	if first.EffectiveXInitiator != "user" {
		t.Fatalf("expected first effectiveXInitiator=user, got %q", first.EffectiveXInitiator)
	}

	second := recent.Requests[0]
	if second.OriginalXInitiator != "user" {
		t.Fatalf("expected second originalXInitiator=user, got %q", second.OriginalXInitiator)
	}
	if second.EffectiveXInitiator != "agent" {
		t.Fatalf("expected second effectiveXInitiator=agent, got %q", second.EffectiveXInitiator)
	}
}

func TestHandleHTTPForward_WindowedCostAccounting(t *testing.T) {
	ensureForwardProxyTestPricingManager(t)

	reqLogManager := newForwardProxyTestRequestLogManager(t)

	responses := []string{
		`{"id":"resp_1","model":"test-windowed-cost-model","status":"completed","usage":{"input_tokens":1,"output_tokens":0,"total_tokens":1}}`,
		`{"id":"resp_2","model":"test-windowed-cost-model","status":"completed","usage":{"input_tokens":1,"output_tokens":0,"total_tokens":1}}`,
		`{"id":"resp_3","model":"test-windowed-cost-model","status":"completed","usage":{"input_tokens":1,"output_tokens":0,"total_tokens":1}}`,
		`{"id":"resp_4","model":"test-windowed-cost-model","status":"completed","usage":{"input_tokens":1,"output_tokens":0,"total_tokens":1}}`,
	}

	var (
		seen       []string
		responseIx int
	)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if responseIx >= len(responses) {
			t.Fatalf("unexpected extra upstream request %d", responseIx+1)
		}
		seen = append(seen, r.Header.Get("X-Initiator"))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, responses[responseIx])
		responseIx++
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
		xInitiatorOverride: XInitiatorOverrideConfig{
			Enabled:         true,
			Mode:            XInitiatorOverrideModeWindowedCost,
			DurationSeconds: 300,
			TotalCost:       2.5,
		},
		xInitiatorCostDomainState: make(map[string]xInitiatorCostState),
		now:                       time.Now,
	}

	makeRequest := func(initiator string) {
		t.Helper()

		req := httptest.NewRequest(http.MethodPost, upstream.URL+"/v1/responses", strings.NewReader(`{"model":"test-windowed-cost-model","stream":false}`))
		req.Header.Set("Content-Type", "application/json")
		if initiator != "" {
			req.Header.Set("X-Initiator", initiator)
		}

		rec := httptest.NewRecorder()
		s.handleHTTPForward(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d body=%s", rec.Code, rec.Body.String())
		}
	}

	makeRequest("user")
	firstState, ok := s.xInitiatorCostDomainState[hostOnly]
	if !ok {
		t.Fatalf("expected trigger request completion to keep windowed cost state active")
	}
	if firstState.accumulatedCost != 1 {
		t.Fatalf("expected trigger request cost to accumulate to 1, got %v", firstState.accumulatedCost)
	}
	if firstState.budgetCost != 2.5 {
		t.Fatalf("expected budget cost 2.5, got %v", firstState.budgetCost)
	}

	makeRequest("agent")
	secondState, ok := s.xInitiatorCostDomainState[hostOnly]
	if !ok {
		t.Fatalf("expected active window to remain after non-user completion")
	}
	if secondState.accumulatedCost != 2 {
		t.Fatalf("expected non-user request to accumulate cost to 2, got %v", secondState.accumulatedCost)
	}

	makeRequest("user")
	if _, ok := s.xInitiatorCostDomainState[hostOnly]; ok {
		t.Fatalf("expected threshold-crossing completion to clear active cost state immediately")
	}

	makeRequest("user")
	freshState, ok := s.xInitiatorCostDomainState[hostOnly]
	if !ok {
		t.Fatalf("expected post-reset trigger request to start a fresh cost window")
	}
	if freshState.accumulatedCost != 1 {
		t.Fatalf("expected fresh trigger request cost to accumulate to 1, got %v", freshState.accumulatedCost)
	}
	if freshState.budgetCost != 2.5 {
		t.Fatalf("expected fresh state budget cost 2.5, got %v", freshState.budgetCost)
	}

	if want := []string{"user", "agent", "agent", "user"}; len(seen) != len(want) {
		t.Fatalf("expected %d upstream requests, got %d (%v)", len(want), len(seen), seen)
	} else {
		for i, got := range seen {
			if got != want[i] {
				t.Fatalf("expected upstream X-Initiator sequence %v, got %v", want, seen)
			}
		}
	}

	recent, err := reqLogManager.GetRecent(&requestlog.RequestLogFilter{Limit: 10})
	if err != nil {
		t.Fatalf("GetRecent failed: %v", err)
	}
	if len(recent.Requests) != 4 {
		t.Fatalf("expected exactly four request logs, got %d", len(recent.Requests))
	}
	for i, got := range recent.Requests {
		if got.Price != 1 {
			t.Fatalf("expected request log %d price 1, got %v", i, got.Price)
		}
	}
}

func TestProxyRequest_InterceptedResponsesEndpointCreatesCompletedLog(t *testing.T) {
	reqLogManager := newForwardProxyTestRequestLogManager(t)

	s := &Server{
		allowPrivateDestinations: true,
		requestLogManager:        reqLogManager,
		enabled:                  true,
	}

	upstreamConn, upstreamPeer := net.Pipe()
	defer upstreamConn.Close()
	defer upstreamPeer.Close()

	go func() {
		reader := bufio.NewReader(upstreamPeer)
		req, err := http.ReadRequest(reader)
		if err != nil {
			t.Errorf("failed to read proxied request: %v", err)
			return
		}
		if req.URL.Path != "/v1/responses" {
			t.Errorf("expected proxied path /v1/responses, got %q", req.URL.Path)
			return
		}

		body := `{"id":"resp_mitm","model":"gpt-5","status":"completed","usage":{"input_tokens":9,"output_tokens":4,"total_tokens":13}}`
		_, err = io.WriteString(upstreamPeer, fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", len(body), body))
		if err != nil {
			t.Errorf("failed to write upstream response: %v", err)
		}
	}()

	req := httptest.NewRequest(http.MethodPost, "https://api.openai.com/v1/responses", strings.NewReader(`{"model":"gpt-5","stream":false,"service_tier":"priority"}`))
	var clientSink bytes.Buffer

	err := s.proxyRequest(&clientSink, upstreamConn, bufio.NewReader(upstreamConn), req, "api.openai.com", nil)
	if err != nil {
		t.Fatalf("proxyRequest failed: %v", err)
	}

	recent, err := reqLogManager.GetRecent(&requestlog.RequestLogFilter{Limit: 10})
	if err != nil {
		t.Fatalf("GetRecent failed: %v", err)
	}
	if len(recent.Requests) != 1 {
		t.Fatalf("expected exactly one request log, got %d", len(recent.Requests))
	}

	got := recent.Requests[0]
	if got.Type != "responses" {
		t.Fatalf("expected responses type, got %q", got.Type)
	}
	if got.Status != requestlog.StatusCompleted {
		t.Fatalf("expected completed status, got %s", got.Status)
	}
	if got.InputTokens != 9 || got.OutputTokens != 4 {
		t.Fatalf("expected usage 9/4, got %d/%d", got.InputTokens, got.OutputTokens)
	}
	if got.ResponseModel != "gpt-5" {
		t.Fatalf("expected responseModel gpt-5, got %q", got.ResponseModel)
	}
	if got.ServiceTier != "priority" {
		t.Errorf("ServiceTier = %q, want priority after MITM completion", got.ServiceTier)
	}
}

func TestProxySSEResponse_ResponsesSSECompletesLogAfterTerminalEventWithoutEOF(t *testing.T) {
	reqLogManager := newForwardProxyTestRequestLogManager(t)

	startTime := time.Now().Add(-150 * time.Millisecond)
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

	body := newBlockingReadCloser(strings.Join([]string{
		`data: {"type":"response.output_text.delta","delta":"Hi"}`,
		``,
		`data: {"type":"response.completed","response":{"model":"gpt-5-codex","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"Hi"}]}],"usage":{"input_tokens":5,"output_tokens":1,"total_tokens":6}}}`,
		``,
		``,
	}, "\n"))
	t.Cleanup(func() {
		_ = body.Close()
	})

	s := &Server{
		allowPrivateDestinations: true,
		requestLogManager:        reqLogManager,
	}

	req := httptest.NewRequest(http.MethodPost, "https://api.openai.com/v1/responses", strings.NewReader(`{"model":"gpt-5","stream":true}`))
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
		},
		Body: body,
	}

	var clientSink bytes.Buffer
	done := make(chan struct{})
	go func() {
		s.proxySSEResponse(&clientSink, resp, req, "api.openai.com", xInitiatorCostWindowRef{}, startTime, nil, pending.ID)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(300 * time.Millisecond):
		_ = body.Close()
		<-done
		t.Fatal("expected Responses SSE log to complete after response.completed without waiting for EOF")
	}

	recent, err := reqLogManager.GetRecent(&requestlog.RequestLogFilter{Limit: 10})
	if err != nil {
		t.Fatalf("GetRecent failed: %v", err)
	}
	if len(recent.Requests) != 1 {
		t.Fatalf("expected exactly one request log, got %d", len(recent.Requests))
	}

	got := recent.Requests[0]
	if got.Status != requestlog.StatusCompleted {
		t.Fatalf("expected completed status, got %s", got.Status)
	}
	if got.InputTokens != 5 || got.OutputTokens != 1 {
		t.Fatalf("expected usage 5/1, got %d/%d", got.InputTokens, got.OutputTokens)
	}
	if got.ResponseModel != "gpt-5-codex" {
		t.Fatalf("expected responseModel gpt-5-codex, got %q", got.ResponseModel)
	}
}

func TestHandleHTTPForward_ResponsesSSECompletesLogAfterTerminalEventWithoutEOF(t *testing.T) {
	reqLogManager := newForwardProxyTestRequestLogManager(t)

	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseUpstream := func() {
		releaseOnce.Do(func() {
			close(release)
		})
	}

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `data: {"type":"response.output_text.delta","delta":"Hi"}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"type":"response.completed","response":{"model":"gpt-5-codex","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"Hi"}]}],"usage":{"input_tokens":5,"output_tokens":1,"total_tokens":6}}}`+"\n\n")
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		<-release
	}))
	t.Cleanup(func() {
		releaseUpstream()
		upstream.Close()
	})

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

	req := httptest.NewRequest(http.MethodPost, upstream.URL+"/v1/responses", strings.NewReader(`{"model":"gpt-5","stream":true}`))
	req.Header.Set("Content-Type", "application/json")

	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		s.handleHTTPForward(rec, req)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(300 * time.Millisecond):
		releaseUpstream()
		<-done
		t.Fatal("expected HTTP forward Responses SSE log to complete after response.completed without waiting for EOF")
	}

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
	if got.Status != requestlog.StatusCompleted {
		t.Fatalf("expected completed status, got %s", got.Status)
	}
	if got.InputTokens != 5 || got.OutputTokens != 1 {
		t.Fatalf("expected usage 5/1, got %d/%d", got.InputTokens, got.OutputTokens)
	}
	if got.ResponseModel != "gpt-5-codex" {
		t.Fatalf("expected responseModel gpt-5-codex, got %q", got.ResponseModel)
	}
}

func TestHandleHTTPForward_UnknownSSEStreamStillParsesClaudeStyleUsage(t *testing.T) {
	reqLogManager := newForwardProxyTestRequestLogManager(t)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "event: message_delta\n")
		_, _ = io.WriteString(w, `data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":65,"output_tokens":131,"cache_creation_input_tokens":13688,"cache_read_input_tokens":510}}`+"\n\n")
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

	req := httptest.NewRequest(http.MethodPost, upstream.URL+"/v1/messages", strings.NewReader(`{"stream":true}`))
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
		t.Fatalf("expected claude type (path is /v1/messages), got %q", got.Type)
	}
	if got.InputTokens != 65 {
		t.Fatalf("expected input tokens 65, got %d", got.InputTokens)
	}
	if got.OutputTokens != 131 {
		t.Fatalf("expected output tokens 131, got %d", got.OutputTokens)
	}
	if got.CacheCreationInputTokens != 13688 {
		t.Fatalf("expected cache creation tokens 13688, got %d", got.CacheCreationInputTokens)
	}
	if got.CacheReadInputTokens != 510 {
		t.Fatalf("expected cache read tokens 510, got %d", got.CacheReadInputTokens)
	}
}

func TestHandleHTTPForward_InterceptedOpenAIChatSSEParsesFinalUsageAndModel(t *testing.T) {
	reqLogManager := newForwardProxyTestRequestLogManager(t)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `data: {"id":"chatcmpl-1","choices":[{"index":0,"delta":{"role":"assistant","content":"hello"}}]}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"id":"chatcmpl-1","choices":[{"finish_reason":"stop","index":0,"delta":{"content":null}}],"usage":{"completion_tokens":10,"prompt_tokens":100,"prompt_tokens_details":{"cached_tokens":20,"cache_write_tokens":30},"total_tokens":110},"model":"gpt-5.6-sol"}`+"\n\n")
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

	req := httptest.NewRequest(http.MethodPost, upstream.URL+"/chat/completions", strings.NewReader(`{"model":"gpt-5.6","stream":true}`))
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
	if got.Type != "openai" {
		t.Fatalf("expected openai type, got %q", got.Type)
	}
	if got.Status != requestlog.StatusCompleted {
		t.Fatalf("expected completed status, got %s", got.Status)
	}
	if got.InputTokens != 50 {
		t.Fatalf("expected normalized input tokens 50, got %d", got.InputTokens)
	}
	if got.CacheCreationInputTokens != 30 {
		t.Fatalf("expected cache creation tokens 30, got %d", got.CacheCreationInputTokens)
	}
	if got.CacheReadInputTokens != 20 {
		t.Fatalf("expected cache read tokens 20, got %d", got.CacheReadInputTokens)
	}
	if got.OutputTokens != 10 {
		t.Fatalf("expected output tokens 10, got %d", got.OutputTokens)
	}
	if got.ResponseModel != "gpt-5.6-sol" {
		t.Fatalf("expected responseModel gpt-5.6-sol, got %q", got.ResponseModel)
	}
}

func TestParseResponsesJSONUsage_CacheWriteModelGate(t *testing.T) {
	testInterceptedJSONCacheWriteModelGate(t, "/v1/responses", "input_tokens", "input_tokens_details")
}

func TestParseOpenAIChatJSONUsage_CacheWriteModelGate(t *testing.T) {
	testInterceptedJSONCacheWriteModelGate(t, "/v1/chat/completions", "prompt_tokens", "prompt_tokens_details")
}

func testInterceptedJSONCacheWriteModelGate(t *testing.T, path, inputField, detailsField string) {
	t.Helper()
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
			body := []byte(fmt.Sprintf(`{"model":%q,"usage":{"%s":100,"%s":{"cached_tokens":20,"cache_write_tokens":30},"output_tokens":10,"completion_tokens":10,"total_tokens":110}}`, tt.responseModel, inputField, detailsField))
			usage := parseInterceptedJSONResponse(path, tt.requestModel, body)
			if usage.InputTokens != tt.wantInput || usage.CacheCreationInputTokens != tt.wantCreate || usage.CacheReadInputTokens != tt.wantRead {
				t.Fatalf("usage = %+v", usage)
			}
		})
	}
}

type blockingReadCloser struct {
	reader *strings.Reader
	done   chan struct{}
	once   sync.Once
}

func newBlockingReadCloser(data string) *blockingReadCloser {
	return &blockingReadCloser{
		reader: strings.NewReader(data),
		done:   make(chan struct{}),
	}
}

func (b *blockingReadCloser) Read(p []byte) (int, error) {
	if b.reader.Len() > 0 {
		return b.reader.Read(p)
	}
	<-b.done
	return 0, io.EOF
}

func (b *blockingReadCloser) Close() error {
	b.once.Do(func() {
		close(b.done)
	})
	return nil
}

func TestForwardProxyChannelNameFor(t *testing.T) {
	codexBearer := http.Header{"Authorization": []string{"Bearer " + testJWT(testCodexAccessTokenClaims)}}

	tests := []struct {
		name    string
		logType string
		headers http.Header
		want    string
	}{
		{
			// The plan is what differs between the two subscriptions sharing this proxy, and the
			// shield icon on every one of these rows already says "forward proxied".
			name:    "codex names the vendor and the plan",
			logType: "responses",
			headers: codexBearer,
			want:    "ChatGPT (team)",
		},
		{
			// The Chatgpt-Account-Id fallback: a subscription whose plan we could not read.
			name:    "codex without a plan claim still names the vendor",
			logType: "responses",
			headers: http.Header{"Chatgpt-Account-Id": []string{"acct-from-header"}},
			want:    "ChatGPT",
		},
		{
			name:    "chat completions carrying a ChatGPT account is the same subscription",
			logType: "openai",
			headers: codexBearer,
			want:    "ChatGPT (team)",
		},
		{
			name:    "claude code's oauth bearer names the Anthropic subscription",
			logType: "claude",
			headers: http.Header{"Authorization": []string{"Bearer sk-ant-oat01-abcdef"}},
			want:    "Official Claude",
		},
		{
			// Claude Code negotiates the oauth beta, which identifies it even where the bearer
			// does not reach this code.
			name:    "the oauth beta identifies claude code too",
			logType: "claude",
			headers: http.Header{
				"Anthropic-Beta": []string{"claude-code-20250219,oauth-2025-04-20,effort-2025-11-24"},
			},
			want: "Official Claude",
		},
		{
			// An API-key call is not a subscription, and labelling it one would be a claim the
			// summary card then totals up.
			name:    "an api key is not a subscription",
			logType: "claude",
			headers: http.Header{"X-Api-Key": []string{"sk-ant-api03-secret"}},
			want:    "Forward Proxied",
		},
		{
			name:    "a bearer api key is not a subscription either",
			logType: "claude",
			headers: http.Header{"Authorization": []string{"Bearer sk-ant-api03-secret"}},
			want:    "Forward Proxied",
		},
		{
			name:    "gemini names no subscription",
			logType: "gemini",
			headers: http.Header{"Authorization": []string{"Bearer something"}},
			want:    "Forward Proxied",
		},
		{
			name:    "no headers at all",
			logType: "responses",
			headers: nil,
			want:    "Forward Proxied",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := forwardProxyChannelNameFor(tt.logType, tt.headers); got != tt.want {
				t.Errorf("forwardProxyChannelNameFor(%q) = %q, want %q", tt.logType, got, tt.want)
			}
		})
	}
}

// The label is derived from the path as well as the credential, so the request-level helper has
// to classify the protocol the same way the log row's type does.
func TestForwardProxyChannelNameForRequest(t *testing.T) {
	tests := []struct {
		name string
		req  *http.Request
		want string
	}{
		{
			name: "codex responses",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodPost, "https://chatgpt.com/backend-api/codex/responses", nil)
				r.Header.Set("Authorization", "Bearer "+testJWT(testCodexAccessTokenClaims))
				return r
			}(),
			want: "ChatGPT (team)",
		},
		{
			name: "claude messages",
			req: func() *http.Request {
				r := httptest.NewRequest(http.MethodPost, "https://api.anthropic.com/v1/messages", nil)
				r.Header.Set("Authorization", "Bearer sk-ant-oat01-abcdef")
				return r
			}(),
			want: "Official Claude",
		},
		{
			name: "no request",
			req:  nil,
			want: "Forward Proxied",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := forwardProxyChannelNameForRequest(tt.req); got != tt.want {
				t.Errorf("forwardProxyChannelNameForRequest() = %q, want %q", got, tt.want)
			}
		})
	}
}

// The two subscriptions this exists for are told apart by the label the row is written with, so
// the pending row — the one the UI shows while the request is still in flight — has to carry it
// too, not just the completion.
func TestCreateInterceptedPendingLogNamesTheAccount(t *testing.T) {
	tests := []struct {
		name          string
		authorization string
		want          string
	}{
		{
			name:          "bearer names the subscription",
			authorization: "Bearer " + testJWT(testCodexAccessTokenClaims),
			want:          "ChatGPT (team)",
		},
		{
			name: "unauthenticated traffic keeps the bare label",
			want: "Forward Proxied",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "https://chatgpt.com/backend-api/codex/responses", strings.NewReader(`{"model":"gpt-5"}`))
			if tt.authorization != "" {
				req.Header.Set("Authorization", tt.authorization)
			}

			pending, _ := createInterceptedPendingLog(req, time.Now(), "chatgpt.com", []byte(`{"model":"gpt-5"}`), "", "", "chatgpt.com")
			if pending.ChannelName != tt.want {
				t.Errorf("ChannelName = %q, want %q", pending.ChannelName, tt.want)
			}
			// The stable identifier the admin UI classifies rows on must not move with the label.
			if pending.ChannelUID != forwardProxyChannelUID {
				t.Errorf("ChannelUID = %q, want %q", pending.ChannelUID, forwardProxyChannelUID)
			}
		})
	}
}

func TestCreateInterceptedCompletionRecordCarriesTheResolvedLabel(t *testing.T) {
	// The completion takes the label the pending row was written with rather than re-deriving it,
	// so a turn cannot start under one subscription and finish under another.
	record := createInterceptedCompletionRecord("/v1/responses", "ChatGPT (plus)", nil, http.StatusOK, time.Now().Add(-time.Second), time.Now(), "chatgpt.com", nil)
	if record.ChannelName != "ChatGPT (plus)" {
		t.Errorf("ChannelName = %q, want %q", record.ChannelName, "ChatGPT (plus)")
	}
	if record.ChannelUID != forwardProxyChannelUID {
		t.Errorf("ChannelUID = %q, want %q", record.ChannelUID, forwardProxyChannelUID)
	}
}

func TestExtractInterceptedReasoningEffort(t *testing.T) {
	tests := []struct {
		name    string
		logType string
		body    string
		want    string
	}{
		{
			// The shape Claude Code 2.1.272 actually sends, taken from a captured request on the
			// deployment: adaptive thinking plus an explicit effort under output_config.
			name:    "claude states the effort outright",
			logType: "claude",
			body:    `{"model":"claude-opus-5","max_tokens":64000,"thinking":{"type":"adaptive","display":"updates"},"output_config":{"effort":"high"}}`,
			want:    "high",
		},
		{
			name:    "claude budget of 20000 buckets to high",
			logType: "claude",
			body:    `{"model":"claude-opus-5","thinking":{"type":"enabled","budget_tokens":20000}}`,
			want:    "high",
		},
		{
			name:    "claude budget of 10000 buckets to medium",
			logType: "claude",
			body:    `{"thinking":{"type":"enabled","budget_tokens":10000}}`,
			want:    "medium",
		},
		{
			name:    "claude budget below medium buckets to low",
			logType: "claude",
			body:    `{"thinking":{"type":"enabled","budget_tokens":4000}}`,
			want:    "low",
		},
		{
			// Thinking off is not an effort level — badging it would claim a reasoning setting
			// for a request that asked for none.
			name:    "claude disabled thinking reports nothing",
			logType: "claude",
			body:    `{"thinking":{"type":"disabled","budget_tokens":20000}}`,
			want:    "",
		},
		{
			name:    "claude without any thinking config reports nothing",
			logType: "claude",
			body:    `{"model":"claude-opus-5","max_tokens":8192}`,
			want:    "",
		},
		{
			// output_config wins over a budget that is also present: it is what the client asked
			// for, the budget is a consequence.
			name:    "claude prefers the stated effort over the budget",
			logType: "claude",
			body:    `{"output_config":{"effort":"low"},"thinking":{"type":"enabled","budget_tokens":31999}}`,
			want:    "low",
		},
		{
			name:    "responses reads reasoning.effort",
			logType: "responses",
			body:    `{"model":"gpt-6-astra","reasoning":{"effort":"Medium"}}`,
			want:    "medium",
		},
		{
			name:    "responses reads codex persistent effort when wire sends disabled",
			logType: "responses",
			body:    `{"model":"gpt-6.3-astra","reasoning":{"effort":"disabled","context":"all_turns"},"client_metadata":{"x-codex-turn-metadata":"{\"reasoning_effort\":\"persistent\"}"}}`,
			want:    "persistent",
		},
		{
			name:    "responses reads codex mid-conversation configuration_update effort",
			logType: "responses",
			body:    `{"model":"gpt-6.3-astra","reasoning":{"effort":"low"},"input":[{"type":"configuration_update","reasoning":{"effort":"medium"}}]}`,
			want:    "medium",
		},
		{
			name:    "openai reads reasoning_effort",
			logType: "openai",
			body:    `{"model":"gpt-6","reasoning_effort":"xhigh"}`,
			want:    "xhigh",
		},
		{
			name:    "openai falls back to nested reasoning.effort",
			logType: "openai",
			body:    `{"model":"gpt-6","reasoning":{"effort":"high"}}`,
			want:    "high",
		},
		{
			name:    "antigravity reads the wrapped explicit thinking level",
			logType: "gemini",
			body:    `{"model":"gemini-test-low","request":{"generationConfig":{"thinkingConfig":{"includeThoughts":true,"thinkingLevel":"HIGH"}}}}`,
			want:    "high",
		},
		{
			name:    "native gemini reads the explicit thinking level",
			logType: "gemini",
			body:    `{"generationConfig":{"thinkingConfig":{"thinkingLevel":" LOW "}}}`,
			want:    "low",
		},
		{
			name:    "antigravity prefers the nested request thinking level",
			logType: "gemini",
			body:    `{"generationConfig":{"thinkingConfig":{"thinkingLevel":"LOW"}},"request":{"generationConfig":{"thinkingConfig":{"thinkingLevel":"HIGH"}}}}`,
			want:    "high",
		},
		{
			name:    "antigravity maps numeric thinkingLevel 100 to xhigh",
			logType: "gemini",
			body:    `{"model":"gemini-4-neon-xhigh","request":{"generationConfig":{"thinkingConfig":{"includeThoughts":true,"thinkingLevel":100}}}}`,
			want:    "xhigh",
		},
		{
			name:    "native gemini maps numeric thinkingLevel 100 to xhigh",
			logType: "gemini",
			body:    `{"generationConfig":{"thinkingConfig":{"thinkingLevel":100}}}`,
			want:    "xhigh",
		},
		{
			name:    "gemini maps stringified 100 thinkingLevel to xhigh",
			logType: "gemini",
			body:    `{"request":{"generationConfig":{"thinkingConfig":{"thinkingLevel":"100"}}}}`,
			want:    "xhigh",
		},
		{
			name:    "gemini maps snake_case numeric thinking_level 100 to xhigh",
			logType: "gemini",
			body:    `{"request":{"generation_config":{"thinking_config":{"thinking_level":100}}}}`,
			want:    "xhigh",
		},
		{
			name:    "gemini maps xhigh string variants to xhigh",
			logType: "gemini",
			body:    `{"request":{"generationConfig":{"thinkingConfig":{"thinkingLevel":"XHIGH"}}}}`,
			want:    "xhigh",
		},
		{
			name:    "gemini maps EXTRA_HIGH thinkingLevel to xhigh",
			logType: "gemini",
			body:    `{"request":{"generationConfig":{"thinkingConfig":{"thinkingLevel":"EXTRA_HIGH"}}}}`,
			want:    "xhigh",
		},
		{
			name:    "gemini maps THINKING_LEVEL_XHIGH to xhigh",
			logType: "gemini",
			body:    `{"request":{"generationConfig":{"thinkingConfig":{"thinkingLevel":"THINKING_LEVEL_XHIGH"}}}}`,
			want:    "xhigh",
		},
		{
			name:    "antigravity prefers nested numeric 100 over outer LOW",
			logType: "gemini",
			body:    `{"generationConfig":{"thinkingConfig":{"thinkingLevel":"LOW"}},"request":{"generationConfig":{"thinkingConfig":{"thinkingLevel":100}}}}`,
			want:    "xhigh",
		},
		{
			name:    "gemini numeric 0 thinkingLevel reports nothing",
			logType: "gemini",
			body:    `{"request":{"generationConfig":{"thinkingConfig":{"thinkingLevel":0}}}}`,
			want:    "",
		},
		{
			name:    "gemini THINKING_LEVEL_UNSPECIFIED reports nothing",
			logType: "gemini",
			body:    `{"request":{"generationConfig":{"thinkingConfig":{"thinkingLevel":"THINKING_LEVEL_UNSPECIFIED"}}}}`,
			want:    "",
		},
		{
			name:    "gemini model name alone does not specify an effort",
			logType: "gemini",
			body:    `{"model":"gemini-test-high"}`,
			want:    "",
		},
		{
			// A token budget does not specify a named thinking level.
			name:    "gemini budget alone reports no effort",
			logType: "gemini",
			body:    `{"generationConfig":{"thinkingConfig":{"thinkingBudget":8000}}}`,
			want:    "",
		},
		{
			name:    "empty body reports nothing",
			logType: "claude",
			body:    "",
			want:    "",
		},
		{
			// An unrecognised value is kept rather than dropped: the set grows, and the frontend
			// already styles what it does not know as neutral.
			name:    "unknown effort survives",
			logType: "claude",
			body:    `{"output_config":{"effort":"blistering"}}`,
			want:    "blistering",
		},
		{
			name:    "an oversized value is capped rather than stored whole",
			logType: "claude",
			body:    `{"output_config":{"effort":"` + strings.Repeat("h", 100) + `"}}`,
			want:    strings.Repeat("h", 32),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := extractInterceptedReasoningEffort(tt.logType, []byte(tt.body)); got != tt.want {
				t.Errorf("extractInterceptedReasoningEffort() = %q, want %q", got, tt.want)
			}
		})
	}
}

// The effort has to land on the pending row: that is the only row that sees the request body, and
// the completion record never rewrites the field.
func TestCreateInterceptedPendingLogRecordsReasoningEffort(t *testing.T) {
	body := []byte(`{"model":"claude-opus-5","thinking":{"type":"adaptive","display":"updates"},"output_config":{"effort":"high"},"stream":true}`)
	req := httptest.NewRequest(http.MethodPost, "https://api.anthropic.com/v1/messages", bytes.NewReader(body))

	pending, _ := createInterceptedPendingLog(req, time.Now(), "api.anthropic.com", body, "", "", "api.anthropic.com")
	if pending.Type != "claude" {
		t.Fatalf("Type = %q, want claude", pending.Type)
	}
	if pending.ReasoningEffort != "high" {
		t.Errorf("ReasoningEffort = %q, want high", pending.ReasoningEffort)
	}
}

// Codex over HTTP had the same blank badge as Claude, for the same reason: only the WebSocket
// tracker ever read an effort.
func TestCreateInterceptedPendingLogRecordsResponsesReasoningEffort(t *testing.T) {
	body := []byte(`{"model":"gpt-6-astra","reasoning":{"effort":"medium"},"stream":true}`)
	req := httptest.NewRequest(http.MethodPost, "https://chatgpt.com/backend-api/codex/responses", bytes.NewReader(body))

	pending, _ := createInterceptedPendingLog(req, time.Now(), "chatgpt.com", body, "", "", "chatgpt.com")
	if pending.ReasoningEffort != "medium" {
		t.Errorf("ReasoningEffort = %q, want medium", pending.ReasoningEffort)
	}
}

func TestCreateInterceptedPendingLogRecordsCodexPersistentReasoningEffort(t *testing.T) {
	body := []byte(`{"model":"gpt-6.3-astra","reasoning":{"effort":"disabled","context":"all_turns"},"stream":true}`)
	req := httptest.NewRequest(http.MethodPost, "https://chatgpt.com/backend-api/codex/responses", bytes.NewReader(body))
	req.Header.Set("X-Codex-Turn-Metadata", `{"model":"gpt-6.3-astra","reasoning_effort":"persistent","thread_source":"user"}`)

	pending, _ := createInterceptedPendingLog(req, time.Now(), "chatgpt.com", body, "", "", "chatgpt.com")
	if pending.ReasoningEffort != "persistent" {
		t.Errorf("ReasoningEffort = %q, want persistent", pending.ReasoningEffort)
	}
}

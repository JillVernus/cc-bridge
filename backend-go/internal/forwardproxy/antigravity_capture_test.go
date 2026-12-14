package forwardproxy

import (
	"bufio"
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/requestlog"
)

func TestExtractInterceptedRequestMeta_GeminiStreamingEndpoint(t *testing.T) {
	for _, tc := range []struct {
		path   string
		body   string
		model  string
		stream bool
	}{
		{"/v1internal:streamGenerateContent", `{"model":"gemini-4-hydrogen-high","request":{"contents":[]}}`, "gemini-4-hydrogen-high", true},
		{"/v1beta/models/gemini-test:streamGenerateContent", `{}`, "gemini-test", true},
		{"/v1beta/models/gemini-test:generateContent", `{}`, "gemini-test", false},
		{"/v1internal:generateContent", `{"model":"gemini-test"}`, "gemini-test", false},
	} {
		t.Run(tc.path, func(t *testing.T) {
			model, stream := extractInterceptedRequestMeta("gemini", tc.path, []byte(tc.body))
			if model != tc.model || stream != tc.stream {
				t.Errorf("meta = (%q, %v), want (%q, %v)", model, stream, tc.model, tc.stream)
			}
		})
	}
}

func TestAntigravityStreamCapture(t *testing.T) {
	// Sanitized event shapes and token counts from req_1794652803206768922.
	const first = `data: {"response":{"candidates":[{"content":{"parts":[{"text":"Hello"}]}}],"usageMetadata":{"promptTokenCount":8411,"candidatesTokenCount":16,"totalTokenCount":8450,"thoughtsTokenCount":23},"modelVersion":"gemini-4-hydrogen"}}` + "\n\n"
	const last = `data: {"response":{"candidates":[{"content":{"parts":[{"text":" world","thoughtSignature":"test-signature"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":9476,"candidatesTokenCount":20,"totalTokenCount":9519,"thoughtsTokenCount":23},"modelVersion":"gemini-4-hydrogen"}}` + "\n\n"
	const body = `{"model":"gemini-4-hydrogen-high","request":{"contents":[],"generationConfig":{"maxOutputTokens":262144,"thinkingConfig":{"includeThoughts":true,"thinkingLevel":"HIGH"}}}}`
	const path = "/v1internal:streamGenerateContent"

	for _, transport := range []string{"http-forward", "mitm"} {
		t.Run(transport, func(t *testing.T) {
			manager := newForwardProxyTestRequestLogManager(t)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				w.(http.Flusher).Flush()
				time.Sleep(20 * time.Millisecond)
				if _, err := io.WriteString(w, first); err != nil {
					t.Error(err)
					return
				}
				w.(http.Flusher).Flush()
				time.Sleep(20 * time.Millisecond)
				if _, err := io.WriteString(w, last); err != nil {
					t.Error(err)
				}
			}))
			defer upstream.Close()
			upstreamURL, err := url.Parse(upstream.URL)
			if err != nil {
				t.Fatal(err)
			}
			host := upstreamURL.Hostname()
			s := &Server{
				allowPrivateDestinations: true,
				requestLogManager:        manager,
				httpClient:               upstream.Client(),
				enabled:                  true,
				interceptDomains:         map[string]bool{host: true},
			}
			req := httptest.NewRequest(http.MethodPost, upstream.URL+path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			var forwarded string
			if transport == "http-forward" {
				rec := httptest.NewRecorder()
				s.handleHTTPForward(rec, req)
				if rec.Code != http.StatusOK {
					t.Fatalf("HTTP status = %d", rec.Code)
				}
				forwarded = rec.Body.String()
			} else {
				start := time.Now()
				pending, _ := createInterceptedPendingLog(req, start, host, []byte(body), "", "", host)
				if err := manager.Add(pending); err != nil {
					t.Fatal(err)
				}
				outbound, err := http.NewRequest(http.MethodPost, upstream.URL+path, strings.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				resp, err := upstream.Client().Do(outbound)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				var wire bytes.Buffer
				s.proxySSEResponse(&wire, resp, req, host, xInitiatorCostWindowRef{}, start, []byte(body), pending.ID)
				forwardedResp, err := http.ReadResponse(bufio.NewReader(&wire), req)
				if err != nil {
					t.Fatal(err)
				}
				defer forwardedResp.Body.Close()
				data, err := io.ReadAll(forwardedResp.Body)
				if err != nil {
					t.Fatal(err)
				}
				forwarded = string(data)
			}
			if forwarded != first+last {
				t.Fatal("forwarded response differs from upstream SSE")
			}
			recent, err := manager.GetRecent(&requestlog.RequestLogFilter{Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			if len(recent.Requests) != 1 {
				t.Fatalf("log count = %d, want 1", len(recent.Requests))
			}
			got := recent.Requests[0]
			if !got.Stream || got.Status != requestlog.StatusCompleted || got.Type != "gemini" {
				t.Errorf("stream/status/type = %v/%q/%q", got.Stream, got.Status, got.Type)
			}
			if got.Model != "gemini-4-hydrogen-high" || got.ResponseModel != "gemini-4-hydrogen" {
				t.Errorf("request/response model = %q/%q", got.Model, got.ResponseModel)
			}
			if got.ReasoningEffort != "high" {
				t.Errorf("reasoning effort = %q, want high", got.ReasoningEffort)
			}
			if got.InputTokens != 9476 || got.OutputTokens != 43 || got.TotalTokens != 9519 {
				t.Errorf("input/output/total = %d/%d/%d", got.InputTokens, got.OutputTokens, got.TotalTokens)
			}
			if got.FirstTokenTime == nil || got.FirstTokenDurationMs <= 0 || got.DurationMs <= got.FirstTokenDurationMs {
				t.Errorf("invalid stream timing: first=%v, TTFT=%dms, total=%dms", got.FirstTokenTime, got.FirstTokenDurationMs, got.DurationMs)
			}
		})
	}
}

func TestCreateInterceptedPendingLog_AntigravityXHighNumericThinkingLevel(t *testing.T) {
	// Sanitized request shape from req_1795682424922514100 where Antigravity encodes xhigh as numeric 100.
	const body = `{"model":"gemini-4-neon-xhigh","request":{"contents":[],"generationConfig":{"maxOutputTokens":262144,"thinkingConfig":{"includeThoughts":true,"thinkingLevel":100}}}}`
	req := httptest.NewRequest(http.MethodPost, "https://daily-cloudcode-pa.googleapis.com/v1internal:streamGenerateContent", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")

	pending, _ := createInterceptedPendingLog(req, time.Now(), "Antigravity", []byte(body), "", "", "daily-cloudcode-pa.googleapis.com")
	if pending.Type != "gemini" {
		t.Errorf("Type = %q, want gemini", pending.Type)
	}
	if pending.Model != "gemini-4-neon-xhigh" {
		t.Errorf("Model = %q, want gemini-4-neon-xhigh", pending.Model)
	}
	if pending.ReasoningEffort != "xhigh" {
		t.Errorf("ReasoningEffort = %q, want xhigh", pending.ReasoningEffort)
	}
	if !pending.Stream {
		t.Errorf("Stream = %v, want true", pending.Stream)
	}
}

func TestAntigravityStreamCapture_FunctionCallWithoutTextRecordsFirstToken(t *testing.T) {
	// Sanitized event shapes from live Antigravity tool-call turns where the model emits
	// functionCall + thoughtSignature with no text/thought summary before the empty STOP trailer.
	const first = `data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"thoughtSignature":"test-signature","functionCall":{"id":"call_1","name":"run_command","args":{"CommandLine":"ls","WaitMsBeforeAsync":5000}}}]}}],"usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":80,"thoughtsTokenCount":40,"totalTokenCount":1120},"modelVersion":"gemini-4-neon"}}` + "\n\n"
	const stop = `data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"text":""}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":82,"thoughtsTokenCount":40,"totalTokenCount":1122},"modelVersion":"gemini-4-neon"}}` + "\n\n"
	const trailer = `data: {"response":{},"traceId":"trace_1","metadata":{}}` + "\n\n"
	const body = `{"model":"gemini-4-neon-xhigh","request":{"contents":[],"generationConfig":{"thinkingConfig":{"includeThoughts":true,"thinkingLevel":100}}}}`
	const path = "/v1internal:streamGenerateContent"

	for _, transport := range []string{"http-forward", "mitm"} {
		t.Run(transport, func(t *testing.T) {
			manager := newForwardProxyTestRequestLogManager(t)
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				w.WriteHeader(http.StatusOK)
				w.(http.Flusher).Flush()
				time.Sleep(20 * time.Millisecond)
				if _, err := io.WriteString(w, first); err != nil {
					t.Error(err)
					return
				}
				w.(http.Flusher).Flush()
				time.Sleep(20 * time.Millisecond)
				if _, err := io.WriteString(w, stop+trailer); err != nil {
					t.Error(err)
				}
			}))
			defer upstream.Close()
			upstreamURL, err := url.Parse(upstream.URL)
			if err != nil {
				t.Fatal(err)
			}
			host := upstreamURL.Hostname()
			s := &Server{
				allowPrivateDestinations: true,
				requestLogManager:        manager,
				httpClient:               upstream.Client(),
				enabled:                  true,
				interceptDomains:         map[string]bool{host: true},
			}
			req := httptest.NewRequest(http.MethodPost, upstream.URL+path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/json")

			if transport == "http-forward" {
				rec := httptest.NewRecorder()
				s.handleHTTPForward(rec, req)
				if rec.Code != http.StatusOK {
					t.Fatalf("HTTP status = %d", rec.Code)
				}
			} else {
				start := time.Now()
				pending, _ := createInterceptedPendingLog(req, start, host, []byte(body), "", "", host)
				if err := manager.Add(pending); err != nil {
					t.Fatal(err)
				}
				outbound, err := http.NewRequest(http.MethodPost, upstream.URL+path, strings.NewReader(body))
				if err != nil {
					t.Fatal(err)
				}
				resp, err := upstream.Client().Do(outbound)
				if err != nil {
					t.Fatal(err)
				}
				defer resp.Body.Close()
				var wire bytes.Buffer
				s.proxySSEResponse(&wire, resp, req, host, xInitiatorCostWindowRef{}, start, []byte(body), pending.ID)
			}

			recent, err := manager.GetRecent(&requestlog.RequestLogFilter{Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			if len(recent.Requests) != 1 {
				t.Fatalf("log count = %d, want 1", len(recent.Requests))
			}
			got := recent.Requests[0]
			if got.FirstTokenTime == nil || got.FirstTokenDurationMs <= 0 || got.DurationMs <= got.FirstTokenDurationMs {
				t.Errorf("invalid stream timing for functionCall-only Gemini stream: first=%v, TTFT=%dms, total=%dms", got.FirstTokenTime, got.FirstTokenDurationMs, got.DurationMs)
			}
			if got.OutputTokens != 122 {
				t.Errorf("outputTokens = %d, want 122", got.OutputTokens)
			}
		})
	}
}

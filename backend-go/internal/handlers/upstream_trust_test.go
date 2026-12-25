package handlers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
)

const (
	plainMessagesBody = `{"model":"claude-opus-4-6","max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`
	streamMessageBody = `{"model":"claude-opus-4-6","max_tokens":5,"stream":true,"messages":[{"role":"user","content":"hi"}]}`
	upstreamSecret    = "relay-7.internal said no"
)

func TestBridgeCredentialsStayOutOfUpstreamRequests(t *testing.T) {
	var query string
	var header http.Header
	b := newProxyBridge(t, "claude", func(w http.ResponseWriter, r *http.Request) {
		query, header = r.URL.RawQuery, r.Header.Clone()
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"m","type":"message","role":"assistant","model":"m","content":[],"usage":{}}`)
	})
	status, _, body := b.post(t, "/v1/messages?beta=true&key="+b.key, plainMessagesBody,
		map[string]string{"x-api-key": "", "Cookie": "cc_bridge_session=portal-session"})
	if status != http.StatusOK {
		t.Fatalf("status = %d: %s", status, body)
	}
	if query != "beta=true" {
		t.Errorf("upstream query = %q, want only beta=true", query)
	}
	if got := header.Get("Cookie"); got != "" {
		t.Errorf("upstream received Cookie %q", got)
	}
}

func TestUpstreamRedirectIsNotFollowed(t *testing.T) {
	hits := 0
	internal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		_, _ = io.WriteString(w, "internal-record")
	}))
	defer internal.Close()
	for _, code := range []int{http.StatusFound, http.StatusTemporaryRedirect} {
		for _, stream := range []string{plainMessagesBody, streamMessageBody} {
			b := newProxyBridge(t, "claude", func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", internal.URL)
				w.WriteHeader(code)
			})
			status, _, body := b.post(t, "/v1/messages", stream, nil)
			if hits != 0 || strings.Contains(body, "internal-record") {
				t.Fatalf("%d was followed: hits=%d body=%s", code, hits, body)
			}
			if status < 300 {
				t.Errorf("status = %d, want a failure", status)
			}
		}
	}
}

func TestUpstreamContentCannotActOnPortalOrigin(t *testing.T) {
	b := newProxyBridge(t, "gemini", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Set-Cookie", "upstream=1; Path=/")
		_, _ = io.WriteString(w, "<script>1</script>")
	})
	for _, prefix := range []string{"/v1", "/v1beta", "/v1alpha"} {
		_, header, _ := b.post(t, prefix+"/models/m:generateContent", `{"contents":[]}`, nil)
		if got := header.Get("Content-Security-Policy"); !strings.HasPrefix(got, "sandbox;") {
			t.Errorf("%s: Content-Security-Policy = %q, want a sandbox", prefix, got)
		}
		if got := header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options = %q", prefix, got)
		}
		if got := header.Get("Set-Cookie"); got != "" {
			t.Errorf("%s: forwarded Set-Cookie %q", prefix, got)
		}
	}
}

// Failures that arrive without an error status must be worded for the client like those with one.
func TestInBandUpstreamErrorsAreSanitizedForUsers(t *testing.T) {
	sse := func(events string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, events)
		}
	}
	claudeError := "event: error\ndata: {\"type\":\"error\",\"error\":{\"type\":\"overloaded_error\",\"message\":\"" + upstreamSecret + "\"}}\n\n"
	claudeStart := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"m\",\"content\":[],\"usage\":{}}}\n\n" +
		"event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n"
	responsesFailed := "event: response.failed\ndata: {\"type\":\"response.failed\",\"response\":{\"id\":\"r\",\"status\":\"failed\",\"error\":{\"code\":\"rate_limit_exceeded\",\"message\":\"" + upstreamSecret + "\",\"relay\":\"" + upstreamSecret + "\"}}}\n\n"
	responsesBody := `{"model":"gpt-5.1","stream":true,"input":"hi"}`
	chatBody := `{"model":"gpt-5.1","stream":true,"messages":[{"role":"user","content":"hi"}]}`

	tests := []struct {
		name, service, path, body string
		upstream                  http.HandlerFunc
		keep                      string
	}{
		{"Messages stream answered with JSON", "claude", "/v1/messages", streamMessageBody, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"error":{"message":"`+upstreamSecret+`"}}`)
		}, upstreamErrorUserMessage},
		{"Messages error as first event", "claude", "/v1/messages", streamMessageBody, sse(claudeError), upstreamErrorUserMessage},
		{"Messages error mid-stream", "claude", "/v1/messages", streamMessageBody, sse(claudeStart + claudeError), "overloaded_error"},
		{"Responses failure event", "responses", "/v1/responses", responsesBody, sse(responsesFailed), "rate_limit_exceeded"},
		{"Chat error chunk", "openai", "/v1/chat/completions", chatBody, sse(`data: {"error":{"message":"` + upstreamSecret + `","code":"overloaded"}}` + "\n\ndata: [DONE]\n\n"), "overloaded"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newProxyBridge(t, tt.service, tt.upstream)
			_, _, body := b.post(t, tt.path, tt.body, nil)
			if strings.Contains(body, upstreamSecret) {
				t.Errorf("upstream wording reached a normal user: %s", body)
			}
			if !strings.Contains(body, tt.keep) {
				t.Errorf("response lacks %q: %s", tt.keep, body)
			}
		})
	}

	t.Run("Responses WebSocket error frame", func(t *testing.T) {
		b := newProxyBridge(t, "responses", func(w http.ResponseWriter, r *http.Request) {
			conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer conn.Close()
			_, _, _ = conn.ReadMessage()
			_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"error","status":429,"error":{"code":"usage_limit_reached","message":"`+upstreamSecret+`"}}`))
			_, _, _ = conn.ReadMessage()
		})
		conn := b.dial(t)
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-5.1","input":[]}`))
		_, frame, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		if strings.Contains(string(frame), upstreamSecret) || !strings.Contains(string(frame), "usage_limit_reached") || !strings.Contains(string(frame), "429") {
			t.Errorf("frame = %s", frame)
		}
	})
}

func TestSanitizeStreamErrorPayloadLeavesOtherPayloadsAlone(t *testing.T) {
	for _, payload := range []string{
		`{"type":"response.output_text.delta","delta":"an error"}`,
		`{"type":"response.completed","response":{"error":null}}`,
		`{"choices":[{"delta":{"content":"error"}}],"error":null}`,
		`[DONE] error`,
	} {
		if got := string(sanitizeStreamErrorPayload(true, []byte(payload))); got != payload {
			t.Errorf("payload changed: %s -> %s", payload, got)
		}
	}
	failure := `{"type":"error","error":{"message":"detail"}}`
	if got := string(sanitizeStreamErrorPayload(false, []byte(failure))); got != failure {
		t.Errorf("an admin's error was changed: %s", got)
	}
}

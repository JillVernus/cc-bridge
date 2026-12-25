package handlers

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

const (
	billedInput  = 100_000
	billedOutput = 50_000
)

// meteredUpstream answers in the format its path calls for and always spends the same tokens. Like
// OpenAI, its Chat streams report usage only when asked to; optionSeen records whether they were.
func meteredUpstream(optionSeen *atomic.Bool) http.HandlerFunc {
	geminiChunk := fmt.Sprintf(`{"candidates":[{"content":{"role":"model","parts":[{"text":"HELLO"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":%d,"candidatesTokenCount":%d,"thoughtsTokenCount":10000,"totalTokenCount":%d}}`, billedInput, billedOutput-10000, billedInput+billedOutput)
	responsesUsage := fmt.Sprintf(`"usage":{"input_tokens":%d,"output_tokens":%d,"total_tokens":%d}`, billedInput, billedOutput, billedInput+billedOutput)
	chatUsage := fmt.Sprintf(`"usage":{"prompt_tokens":%d,"completion_tokens":%d,"total_tokens":%d}`, billedInput, billedOutput, billedInput+billedOutput)
	return func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		stream := gjson.GetBytes(raw, "stream").Bool()
		incomplete := strings.Contains(string(raw), "CUTOFF")
		if gjson.GetBytes(raw, "stream_options").Exists() && optionSeen != nil {
			optionSeen.Store(true)
		}
		sse := func(events ...string) {
			w.Header().Set("Content-Type", "text/event-stream")
			for _, e := range events {
				if name := gjson.Get(e, "type").String(); name != "" {
					fmt.Fprintf(w, "event: %s\n", name)
				}
				fmt.Fprintf(w, "data: %s\n\n", e)
			}
		}
		js := func(s string) { w.Header().Set("Content-Type", "application/json"); _, _ = io.WriteString(w, s) }
		switch p := r.URL.Path; {
		case strings.Contains(p, "streamGenerateContent"):
			if r.URL.Query().Get("alt") == "sse" {
				sse(geminiChunk)
			} else {
				js("[" + geminiChunk + "\n]")
			}
		case strings.Contains(p, "generateContent"):
			js(geminiChunk)
		case strings.HasSuffix(p, "/messages"):
			if !stream {
				js(fmt.Sprintf(`{"id":"m","type":"message","role":"assistant","model":"gpt-5.6-sol","content":[{"type":"text","text":"HELLO"}],"stop_reason":"end_turn","usage":{"input_tokens":%d,"output_tokens":%d}}`, billedInput, billedOutput))
				return
			}
			sse(fmt.Sprintf(`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"gpt-5.6-sol","content":[],"usage":{"input_tokens":%d,"output_tokens":1}}}`, billedInput),
				`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"HELLO"}}`,
				`{"type":"content_block_stop","index":0}`,
				fmt.Sprintf(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":%d}}`, billedOutput),
				`{"type":"message_stop"}`)
		case strings.HasSuffix(p, "/responses"):
			status := "completed"
			if incomplete {
				status = "incomplete"
			}
			final := `{"id":"r","object":"response","status":"` + status + `","model":"gpt-5.6-sol","output":[{"type":"message","id":"x","role":"assistant","content":[{"type":"output_text","text":"HELLO"}]}],` + responsesUsage + `}`
			if !stream {
				js(final)
				return
			}
			sse(`{"type":"response.output_text.delta","output_index":0,"delta":"HELLO"}`, `{"type":"response.`+status+`","response":`+final+`}`)
		default:
			if !stream {
				js(`{"id":"c","object":"chat.completion","model":"gpt-5.6-sol","choices":[{"index":0,"message":{"role":"assistant","content":"HELLO"},"finish_reason":"stop"}],` + chatUsage + `}`)
				return
			}
			sse(`{"id":"c","model":"gpt-5.6-sol","choices":[{"index":0,"delta":{"role":"assistant","content":"HELLO"},"finish_reason":null}]}`,
				`{"id":"c","model":"gpt-5.6-sol","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`)
			if gjson.GetBytes(raw, "stream_options.include_usage").Bool() {
				sse(`{"id":"c","model":"gpt-5.6-sol","choices":[],` + chatUsage + `}`)
			}
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
		}
	}
}

func billingBody(pool, prompt string, stream bool) (path, body string) {
	quoted, _ := json.Marshal(prompt)
	switch pool {
	case "messages":
		return "/v1/messages", fmt.Sprintf(`{"model":"gpt-5.6-sol","max_tokens":100,"stream":%t,"messages":[{"role":"user","content":%s}]}`, stream, quoted)
	case "responses":
		return "/v1/responses", fmt.Sprintf(`{"model":"gpt-5.6-sol","stream":%t,"input":%s}`, stream, quoted)
	default:
		return "/v1/chat/completions", fmt.Sprintf(`{"model":"gpt-5.6-sol","stream":%t,"messages":[{"role":"user","content":%s}]}`, stream, quoted)
	}
}

func TestBillingChargesEveryServiceType(t *testing.T) {
	pools := map[string][]string{
		"messages":  {"claude", "openai", "openai_chat", "gemini", "responses"},
		"responses": {"responses", "openai"},
		"chat":      {"openai", "openai_chat", "claude", "gemini"},
	}
	for pool, serviceTypes := range pools {
		for _, serviceType := range serviceTypes {
			for _, stream := range []bool{true, false} {
				t.Run(fmt.Sprintf("%s/%s/stream=%t", pool, serviceType, stream), func(t *testing.T) {
					b := newProxyBridge(t, serviceType, meteredUpstream(nil))
					path, body := billingBody(pool, "hi", stream)
					status, _, out := b.post(t, path, body, nil)
					if status != http.StatusOK || !strings.Contains(out, "HELLO") {
						t.Fatalf("status %d: %s", status, out)
					}
					rows, spent := b.settled(t, 1)
					if rows[0].InputTokens != billedInput || rows[0].OutputTokens != billedOutput {
						t.Errorf("tokens: got %d/%d", rows[0].InputTokens, rows[0].OutputTokens)
					}
					if spent <= 0 || math.Abs(spent-rows[0].Price) > 1e-6 {
						t.Errorf("spent %v for a price of %v", spent, rows[0].Price)
					}
				})
			}
		}
	}
}

func TestBillingChatUsageChunkIsHiddenUnlessRequested(t *testing.T) {
	_, body := billingBody("chat", "hi", true)
	withOption := strings.Replace(body, `"stream":true`, `"stream":true,"stream_options":{"include_usage":true}`, 1)
	var costs []float64
	for _, tt := range []struct {
		body    string
		visible bool
	}{{body, false}, {withOption, true}} {
		b := newProxyBridge(t, "openai", meteredUpstream(nil))
		_, _, out := b.post(t, "/v1/chat/completions", tt.body, nil)
		if got := strings.Contains(out, "prompt_tokens"); got != tt.visible {
			t.Errorf("usage chunk visible=%v, want %v: %s", got, tt.visible, out)
		}
		if !strings.Contains(out, "[DONE]") {
			t.Errorf("stream did not end: %s", out)
		}
		_, spent := b.settled(t, 1)
		costs = append(costs, spent)
	}
	if costs[0] <= 0 || costs[0] != costs[1] {
		t.Fatalf("the option changed the charge: %v", costs)
	}
}

func TestBillingEstimatesWhenUpstreamHasNoStreamUsage(t *testing.T) {
	flagged := func(u *config.UpstreamConfig) { u.StreamUsageUnsupported = true }
	for pool, serviceTypes := range map[string][]string{"messages": {"openai", "openai_chat"}, "chat": {"openai"}, "responses": {"openai"}} {
		for _, serviceType := range serviceTypes {
			t.Run(pool+"/"+serviceType, func(t *testing.T) {
				var optionSeen atomic.Bool
				b := newProxyBridge(t, serviceType, meteredUpstream(&optionSeen), flagged)
				path, body := billingBody(pool, strings.Repeat("word", 1000), true)
				b.post(t, path, body, nil)
				rows, spent := b.settled(t, 1)
				if optionSeen.Load() {
					t.Error("stream_options was sent to an upstream that rejects it")
				}
				if rows[0].InputTokens < 1000 || rows[0].OutputTokens < 1 || spent <= 0 {
					t.Errorf("not estimated: %d/%d, spent %v", rows[0].InputTokens, rows[0].OutputTokens, spent)
				}
			})
		}
	}
}

func TestBillingGeminiStreamFramings(t *testing.T) {
	for _, suffix := range []string{"", "?alt=sse"} {
		t.Run("query="+suffix, func(t *testing.T) {
			b := newProxyBridge(t, "gemini", meteredUpstream(nil))
			status, _, out := b.post(t, "/v1beta/models/gpt-5.6-sol:streamGenerateContent"+suffix, `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`, nil)
			rows, spent := b.settled(t, 1)
			if status != http.StatusOK || rows[0].OutputTokens != billedOutput || spent <= 0 {
				t.Fatalf("status %d, %d/%d, spent %v: %s", status, rows[0].InputTokens, rows[0].OutputTokens, spent, out)
			}
		})
	}
}

func TestBillingChargesIncompleteResponses(t *testing.T) {
	for _, pool := range []string{"responses", "messages"} {
		t.Run(pool, func(t *testing.T) {
			b := newProxyBridge(t, "responses", meteredUpstream(nil))
			path, body := billingBody(pool, "CUTOFF", true)
			_, _, out := b.post(t, path, body, nil)
			rows, spent := b.settled(t, 1)
			if rows[0].OutputTokens != billedOutput || spent <= 0 {
				t.Fatalf("%d/%d, spent %v: %s", rows[0].InputTokens, rows[0].OutputTokens, spent, out)
			}
			if pool == "messages" && !strings.Contains(out, `"max_tokens"`) {
				t.Errorf("the client was not told that the answer is cut off: %s", out)
			}
		})
	}
}

// slowUpstream delivers some text, then waits until the test releases it before finishing.
func slowUpstream(release <-chan struct{}) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		text := strings.Repeat("word", 100)
		if strings.HasSuffix(r.URL.Path, "/responses") {
			fmt.Fprintf(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":%q}\n\n", text)
		} else {
			fmt.Fprintf(w, "data: {\"id\":\"c\",\"choices\":[{\"index\":0,\"delta\":{\"content\":%q}}]}\n\n", text)
		}
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		for i := 0; i < 20; i++ { // enough writes for the bridge to notice that its client left
			fmt.Fprintf(w, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"x\"}\n\n")
			w.(http.Flusher).Flush()
			time.Sleep(5 * time.Millisecond)
		}
		fmt.Fprintf(w, "data: {\"type\":\"response.completed\",\"response\":{\"id\":\"r\",\"model\":\"gpt-5.6-sol\",\"usage\":{\"input_tokens\":%d,\"output_tokens\":%d}}}\n\n", billedInput, billedOutput)
	}
}

func TestBillingChargesClientThatHangsUp(t *testing.T) {
	for _, pool := range []string{"responses", "chat"} {
		t.Run(pool, func(t *testing.T) {
			release := make(chan struct{})
			serviceType := map[string]string{"responses": "responses", "chat": "openai"}[pool]
			b := newProxyBridge(t, serviceType, slowUpstream(release))
			path, body := billingBody(pool, strings.Repeat("word", 1000), true)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			resp := b.open(t, ctx, path, body, nil)
			if _, err := bufio.NewReader(resp.Body).ReadString('\n'); err != nil {
				t.Fatalf("read first event: %v", err)
			}
			cancel()
			_ = resp.Body.Close()
			time.Sleep(50 * time.Millisecond)
			close(release)

			rows, spent := b.settled(t, 1)
			if len(rows) != 1 || rows[0].HTTPStatus != 499 {
				t.Errorf("rows: %+v", rows)
			}
			if pool == "responses" && rows[0].OutputTokens != billedOutput {
				t.Errorf("real usage was not used: %d/%d", rows[0].InputTokens, rows[0].OutputTokens)
			}
			if rows[0].InputTokens < 1000 || rows[0].OutputTokens < 100 || spent <= 0 {
				t.Errorf("not charged: %d/%d, spent %v", rows[0].InputTokens, rows[0].OutputTokens, spent)
			}
		})
	}
}

func TestBillingWebSocketTurns(t *testing.T) {
	usage := fmt.Sprintf(`"response":{"id":"r","model":"gpt-5.6-sol","usage":{"input_tokens":%d,"output_tokens":%d}}`, billedInput, billedOutput)
	delta := `{"type":"response.output_text.delta","delta":"` + strings.Repeat("word", 100) + `"}`
	tests := map[string]struct {
		afterDelta func(*websocket.Conn) // the upstream, once the client has the first text
		hangUp     bool
		wantOutput int // 0: not charged, -1: estimated
	}{
		"incomplete": {func(c *websocket.Conn) {
			_ = c.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.incomplete",`+usage+`}`))
		}, false, billedOutput},
		"client leaves, upstream finishes in time": {func(c *websocket.Conn) {
			time.Sleep(300 * time.Millisecond)
			_ = c.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed",`+usage+`}`))
		}, true, billedOutput},
		"client leaves, upstream keeps going": {func(*websocket.Conn) {}, true, -1},
		"upstream drops the turn":             {func(c *websocket.Conn) { _ = c.Close() }, false, 0},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			b := newProxyBridge(t, "responses", func(w http.ResponseWriter, r *http.Request) {
				conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer conn.Close()
				if _, _, err := conn.ReadMessage(); err != nil {
					return
				}
				_ = conn.WriteMessage(websocket.TextMessage, []byte(delta))
				tt.afterDelta(conn)
				_, _, _ = conn.ReadMessage()
			})
			client := b.dial(t)
			prompt := strings.Repeat("word", 1000)
			if err := client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"gpt-5.6-sol","input":"`+prompt+`"}`)); err != nil {
				t.Fatal(err)
			}
			if _, _, err := client.ReadMessage(); err != nil {
				t.Fatalf("read delta: %v", err)
			}
			if tt.hangUp {
				_ = client.Close()
			} else {
				_, _, _ = client.ReadMessage()
				_ = client.Close()
			}
			rows, spent := b.settled(t, 1)
			got := rows[0].OutputTokens
			switch {
			case tt.wantOutput > 0 && (got != tt.wantOutput || spent <= 0),
				tt.wantOutput == 0 && (got != 0 || spent != 0),
				tt.wantOutput < 0 && (got != 100 || rows[0].InputTokens != 1000 || spent <= 0):
				t.Fatalf("status %d, %d/%d, spent %v", rows[0].HTTPStatus, rows[0].InputTokens, got, spent)
			}
		})
	}
}

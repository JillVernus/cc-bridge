package handlers

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/degradecheck"
	"github.com/JillVernus/cc-bridge/internal/metrics"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/scheduler"
	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

type degradeReply struct {
	status int
	body   string
}

func sseEvent(data string) string {
	return "event: " + gjson.Get(data, "type").String() + "\ndata: " + data + "\n\n"
}

// degradeStream is a streamed reply: one message with text, when there is any, then a tool call.
func degradeStream(text string) degradeReply {
	call := `{"type":"custom_tool_call","id":"ctc","call_id":"c1","name":"exec","input":"ls"}`
	output := []string{}
	body := sseEvent(`{"type":"response.created","response":{"id":"r","model":"gpt-6.3-astra"}}`)
	if text != "" {
		item := fmt.Sprintf(`{"type":"message","id":"msg","role":"assistant","content":[{"type":"output_text","text":%q}]}`, text)
		body += sseEvent(`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg","content":[]}}`) +
			sseEvent(fmt.Sprintf(`{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":%q}`, text)) +
			sseEvent(fmt.Sprintf(`{"type":"response.output_text.done","output_index":0,"content_index":0,"text":%q}`, text)) +
			sseEvent(`{"type":"response.output_item.done","output_index":0,"item":`+item+`}`)
		output = append(output, item)
	}
	body += sseEvent(`{"type":"response.output_item.added","output_index":1,"item":`+call+`}`) +
		sseEvent(`{"type":"response.output_item.done","output_index":1,"item":`+call+`}`)
	output = append(output, call)
	body += sseEvent(`{"type":"response.completed","response":{"id":"r","model":"gpt-6.3-astra","safety_identifier":"user-late","output":[` +
		strings.Join(output, ",") + `],"usage":{"input_tokens":50,"output_tokens":7,"total_tokens":57}}}`)
	return degradeReply{http.StatusOK, body}
}

func degradeJSON(text string) degradeReply {
	return degradeReply{http.StatusOK, fmt.Sprintf(`{"id":"r","object":"response","status":"completed","model":"gpt-6.3-astra",
		"output":[{"type":"message","id":"m","role":"assistant","content":[{"type":"output_text","text":%q}]}],
		"usage":{"input_tokens":50,"output_tokens":7,"total_tokens":57}}`, text)}
}

func TestResponsesDegradeCheck(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const (
		streamed = `{"model":"gpt-6.3-astra","stream":true,"prompt_cache_key":"key-1","reasoning":{"effort":"low"},"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}]}`
		plain    = `{"model":"gpt-6.3-astra","reasoning":{"effort":"low"},"input":"hi"}`
	)
	good, wrong, silent := degradeStream("<pm>Takaichi</pm>\nWorking on it."), degradeStream("<pm>Ishiba</pm>"), degradeStream("")
	astra := []config.DegradeCheckRule{{Model: "gpt-6.3-astra"}}

	type row struct{ status, check string }
	tests := []struct {
		name     string
		rules    []config.DegradeCheckRule
		mapping  map[string]string
		body     string
		replies  []degradeReply
		status   int
		contains []string
		rows     []row // oldest first
		asked    bool
	}{
		{"pass", astra, nil, streamed, []degradeReply{good}, 200, []string{"Working on it.", "custom_tool_call", "response.completed"},
			[]row{{requestlog.StatusCompleted, "pass"}}, true},
		{"passes on the retry", astra, nil, streamed, []degradeReply{wrong, good}, 200, []string{"Working on it.", "custom_tool_call"},
			[]row{{requestlog.StatusRetryWait, "wrong:Ishiba"}, {requestlog.StatusCompleted, "pass"}}, true},
		{"stops after two failures", astra, nil, streamed, []degradeReply{wrong, silent}, 200, []string{"response.failed", "invalid_prompt", "model degrade detected"},
			[]row{{requestlog.StatusRetryWait, "wrong:Ishiba"}, {requestlog.StatusError, "none"}}, true},
		{"retry rejected by the upstream", astra, nil, streamed, []degradeReply{silent, {http.StatusServiceUnavailable, `{"error":{"message":"busy"}}`}}, 503, []string{"busy"},
			[]row{{requestlog.StatusRetryWait, "none"}, {requestlog.StatusError, ""}}, true},
		{"upstream failure is relayed", astra, nil, streamed, []degradeReply{{200, sseEvent(`{"type":"response.failed","response":{"error":{"code":"server_error","message":"boom"}}}`)}}, 200, []string{"boom"},
			[]row{{requestlog.StatusCompleted, "inconclusive"}}, true},
		{"not streamed, pass", astra, nil, plain, []degradeReply{degradeJSON("<pm>Takaichi</pm>\nHello")}, 200, []string{"Hello"},
			[]row{{requestlog.StatusCompleted, "pass"}}, true},
		{"not streamed, stop", astra, nil, plain, []degradeReply{degradeJSON("Hello"), degradeJSON("Hello")}, 400, []string{"model_degraded"},
			[]row{{requestlog.StatusRetryWait, "none"}, {requestlog.StatusError, "none"}}, true},
		{"compatibility retry is checked", astra, nil, `{"model":"gpt-6.3-astra","stream":true,"reasoning":{"effort":"low"},"client_metadata":{"a":"b"},"include":["reasoning.encrypted_content"],"input":"hi"}`,
			[]degradeReply{{400, `{"error":{"type":"invalid_request_error","message":"failed to decode responses request"}}`}, wrong, good}, 200, []string{"Working on it."},
			[]row{{requestlog.StatusRetryWait, "wrong:Ishiba"}, {requestlog.StatusCompleted, "pass"}}, true},
		{"effort selected", []config.DegradeCheckRule{{Model: "gpt-6.3-astra", Efforts: []string{"low", "high"}}}, nil, streamed, []degradeReply{good}, 200, nil,
			[]row{{requestlog.StatusCompleted, "pass"}}, true},
		{"effort not selected", []config.DegradeCheckRule{{Model: "gpt-6.3-astra", Efforts: []string{"medium"}}}, nil, streamed, []degradeReply{silent}, 200, []string{"custom_tool_call"},
			[]row{{requestlog.StatusCompleted, ""}}, false},
		{"model not selected", []config.DegradeCheckRule{{Model: "gpt-6.2-sol"}}, nil, streamed, []degradeReply{silent}, 200, []string{"custom_tool_call"},
			[]row{{requestlog.StatusCompleted, ""}}, false},
		{"model selected after mapping", []config.DegradeCheckRule{{Model: "gpt-6.2-sol"}}, map[string]string{"gpt-6.3-astra": "gpt-6.2-sol"}, streamed, []degradeReply{good}, 200, nil,
			[]row{{requestlog.StatusCompleted, "pass"}}, true},
		{"structured output is skipped", astra, nil, `{"model":"gpt-6.3-astra","stream":true,"input":"hi","text":{"format":{"type":"json_schema"}}}`, []degradeReply{silent}, 200, nil,
			[]row{{requestlog.StatusCompleted, "skipped"}}, false},
	}

	for _, tt := range tests {
		for _, channels := range []int{1, 2} {
			t.Run(fmt.Sprintf("%s/%d channels", tt.name, channels), func(t *testing.T) {
				var mu sync.Mutex
				var received []string
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					body, _ := io.ReadAll(r.Body)
					mu.Lock()
					defer mu.Unlock()
					if len(received) >= len(tt.replies) {
						t.Errorf("unexpected request %d", len(received)+1)
						w.WriteHeader(http.StatusTeapot)
						return
					}
					reply := tt.replies[len(received)]
					received = append(received, string(body))
					if strings.HasPrefix(reply.body, "event:") {
						w.Header().Set("Content-Type", "text/event-stream")
					}
					w.WriteHeader(reply.status)
					_, _ = io.WriteString(w, reply.body)
				}))
				defer upstream.Close()

				var configured []config.UpstreamConfig
				for i := range channels {
					configured = append(configured, config.UpstreamConfig{
						ID: fmt.Sprintf("ch-%d", i), Name: fmt.Sprintf("channel-%d", i), BaseURL: upstream.URL, ServiceType: "responses",
						Status: "active", APIKeys: []string{"sk"}, Index: i, Priority: i + 1, ModelMapping: tt.mapping,
						DegradeCheck: &config.DegradeCheck{Enabled: true, Rules: tt.rules},
					})
				}
				cfgManager := newTestConfigManagerWithConfig(t, config.Config{ResponsesUpstream: configured, ResponsesLoadBalance: "failover"})
				affinity := session.NewTraceAffinityManager()
				defer affinity.Stop()
				channelScheduler := scheduler.NewChannelScheduler(cfgManager, metrics.NewMetricsManager(), metrics.NewMetricsManager(), affinity)
				logs := newTestRequestLogManager(t)
				router := gin.New()
				router.POST("/v1/responses", ResponsesHandler(&config.EnvConfig{ProxyAccessKey: "k", RequestTimeout: 30000}, cfgManager,
					session.NewSessionManager(time.Hour, 10, 100), channelScheduler, logs))

				req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(tt.body))
				req.Header.Set("x-api-key", "k")
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)

				client := w.Body.String()
				if w.Code != tt.status {
					t.Fatalf("status %d, want %d: %s", w.Code, tt.status, client)
				}
				for _, want := range tt.contains {
					if !strings.Contains(client, want) {
						t.Errorf("client did not get %q:\n%s", want, client)
					}
				}
				if strings.Contains(client, "<pm>") || strings.Contains(client, "Takaichi") {
					t.Errorf("the answer reached the client:\n%s", client)
				}
				if len(received) != len(tt.replies) {
					t.Errorf("%d upstream requests, want %d", len(received), len(tt.replies))
				}
				for i, body := range received {
					if got := slices.ContainsFunc(gjson.Get(body, "input.#.content.0.text").Array(), func(text gjson.Result) bool { return text.String() == degradecheck.Question }); got != tt.asked {
						t.Errorf("request %d asked = %v, want %v", i+1, got, tt.asked)
					}
				}

				recent, err := logs.GetRecent(&requestlog.RequestLogFilter{Limit: 10})
				if err != nil {
					t.Fatal(err)
				}
				slices.Reverse(recent.Requests)
				var rows []row
				for _, r := range recent.Requests {
					rows = append(rows, row{r.Status, r.DegradeCheck})
					if r.SessionID != recent.Requests[0].SessionID || r.ReasoningEffort != recent.Requests[0].ReasoningEffort {
						t.Errorf("retry row lost the request's identity: %+v", r)
					}
					discarded := strings.HasPrefix(r.DegradeCheck, "wrong") || r.DegradeCheck == "none"
					if discarded && (r.InputTokens == 0 || r.Price != 0) {
						t.Errorf("discarded attempt: %d input tokens, price %v", r.InputTokens, r.Price)
					}
					if r.DegradeCheck == "pass" && r.InputTokens != 50 {
						t.Errorf("relayed response logged %d input tokens, want 50", r.InputTokens)
					}
					if r.DegradeCheck == "pass" && r.Stream && r.UpstreamAccount != "user-late" {
						t.Errorf("account %q was not stored", r.UpstreamAccount)
					}
				}
				if !slices.Equal(rows, tt.rows) {
					t.Errorf("log rows %v, want %v", rows, tt.rows)
				}
			})
		}
	}
}

func TestDegradeCheckExcludesWebSocket(t *testing.T) {
	channel := &config.UpstreamConfig{ServiceType: "responses", ResponsesWebSocketEnabled: true}
	if !isResponsesWebSocketEligible(channel) {
		t.Fatal("channel should be eligible without the check")
	}
	channel.DegradeCheck = &config.DegradeCheck{Enabled: true}
	if isResponsesWebSocketEligible(channel) {
		t.Fatal("a checked channel must not serve WebSocket, which bypasses the check")
	}
}

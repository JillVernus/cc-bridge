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
	"github.com/JillVernus/cc-bridge/internal/pricing"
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

func setDegradeTestPricing(t *testing.T) {
	t.Helper()
	ensureChatTestPricingManager(t)
	pm := pricing.GetManager()
	before := pm.GetConfig()
	t.Cleanup(func() { pm.UpdateConfigFromDB(before) })
	pm.UpdateConfigFromDB(pricing.PricingConfig{Models: map[string]pricing.ModelPricing{"gpt-6.3-astra": {InputPrice: 2, OutputPrice: 10}}})
}

func degradeJSON(text string) degradeReply {
	return degradeReply{http.StatusOK, fmt.Sprintf(`{"id":"r","object":"response","status":"completed","model":"gpt-6.3-astra",
		"output":[{"type":"message","id":"m","role":"assistant","content":[{"type":"output_text","text":%q}]}],
		"usage":{"input_tokens":50,"output_tokens":7,"total_tokens":57}}`, text)}
}

func TestResponsesDegradeCheck(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setDegradeTestPricing(t)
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
					if discarded && (r.InputTokens == 0 || r.Price == 0) {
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

func TestResponsesDegradeCheckSwitchesSession(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, channels := range []int{1, 2} {
		t.Run(fmt.Sprintf("%d channels", channels), func(t *testing.T) {
			degraded := map[string]bool{"mine": true}
			var sent []string // session-id header and prompt_cache_key of each upstream request
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, _ := io.ReadAll(r.Body)
				key := gjson.GetBytes(body, "prompt_cache_key").String()
				sent = append(sent, r.Header.Get("session-id")+"/"+key)
				if gjson.GetBytes(body, "client_metadata.thread").String() != "mine" {
					t.Error("other fields changed")
				}
				reply := degradeStream("<pm>Takaichi</pm>")
				if degraded[key] {
					reply = degradeStream("<pm>unknown</pm>")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, reply.body)
			}))
			defer upstream.Close()

			var configured []config.UpstreamConfig
			for i := range channels {
				configured = append(configured, config.UpstreamConfig{
					ID: fmt.Sprintf("ch-%d", i), Name: fmt.Sprintf("channel-%d", i), BaseURL: upstream.URL, ServiceType: "responses",
					Status: "active", APIKeys: []string{"sk"}, Index: i, Priority: i + 1,
					DegradeCheck: &config.DegradeCheck{Enabled: true, SwitchSession: true, Rules: []config.DegradeCheckRule{{Model: "gpt-6.3-astra"}}},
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
			post := func(client string) (string, []string) {
				t.Helper()
				sent = nil
				req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(
					`{"model":"gpt-6.3-astra","stream":true,"prompt_cache_key":"`+client+`","client_metadata":{"thread":"mine"},"input":"hi"}`))
				req.Header.Set("x-api-key", "k")
				req.Header.Set("session-id", client)
				w := httptest.NewRecorder()
				router.ServeHTTP(w, req)
				return w.Body.String(), sent
			}
			expect := func(step, client string, stopped bool, want ...string) {
				t.Helper()
				body, got := post(client)
				if !slices.Equal(got, want) || strings.Contains(body, "model degrade detected") != stopped {
					t.Fatalf("%s: sent %v, want %v; stopped = %v", step, got, want, !stopped)
				}
			}

			expect("no healthy session known", "mine", true, "mine/mine", "mine/mine", "mine/mine")
			for range 5 {
				expect("healthy client", "good", false, "good/good")
			}
			expect("moves to the healthy session", "mine", false, "mine/mine", "good/good")
			expect("stays there", "mine", false, "good/good")

			degraded["good"] = true
			expect("the healthy session degrades", "mine", true, "good/good", "good/good", "good/good")
			recent, err := logs.GetRecent(&requestlog.RequestLogFilter{Limit: 1})
			if err != nil {
				t.Fatal(err)
			}
			if row := recent.Requests[0]; row.SessionID != "mine" || row.UpstreamSession != "good" {
				t.Errorf("logged session %q sent as %q, want mine sent as good", row.SessionID, row.UpstreamSession)
			}
		})
	}
}

func TestRoutedSession(t *testing.T) {
	for _, tt := range []struct{ header, key, want string }{
		{"", "a", "a"}, {"a", "a", "a"}, {"root", "a", "root/a"}, {"", "", ""}, {"root", "", ""}, {"", "a/b", ""},
	} {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
		if tt.header != "" {
			c.Request.Header.Set("session-id", tt.header)
		}
		if got := routedSession(c, []byte(`{"prompt_cache_key":"`+tt.key+`"}`)); got.String() != tt.want || degradecheck.ParseSession(tt.want) != got {
			t.Errorf("header %q, key %q: got %q, want %q", tt.header, tt.key, got, tt.want)
		}
	}
}

// searchUpstream picks an account by session as real ones do. healthy decides on the nth new session.
type searchUpstream struct {
	*httptest.Server
	mu       sync.Mutex
	sessions map[string]bool
	healthy  func(n int, id, key string) bool
	account  func(id, key string) string // default: one for each session
	probes   int
	real     []string
	inFlight int
	peak     int
}

func newSearchUpstream(t *testing.T, healthy func(n int, id, key string) bool) *searchUpstream {
	u := &searchUpstream{sessions: map[string]bool{"mine/mine": false}, healthy: healthy}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		id, key := r.Header.Get("session-id"), gjson.GetBytes(body, "prompt_cache_key").String()
		probe := strings.Contains(string(body), "Booker Prize")
		u.mu.Lock()
		good, seen := u.sessions[id+"/"+key]
		if !seen {
			good = u.healthy(len(u.sessions), id, key)
			u.sessions[id+"/"+key] = good
		}
		if probe {
			u.probes++
			if r.Header.Get("X-Codex-Turn-Metadata") != "" {
				t.Error("the probe carries the client's turn metadata")
			}
		} else {
			u.real = append(u.real, id+"/"+key)
		}
		u.inFlight++
		u.peak = max(u.peak, u.inFlight)
		u.mu.Unlock()
		time.Sleep(5 * time.Millisecond)

		text := "<pm>unknown</pm>\n1. unknown\n2. unknown"
		if good {
			text = "<pm>Takaichi</pm>\nDone. Flesh, Mamdani, Kast, Martinis, Yaghi"
		}
		w.Header().Set("Content-Type", "text/event-stream")
		account := id + "/" + key
		if u.account != nil {
			account = u.account(id, key)
		}
		body = []byte(strings.Replace(degradeStream(text).body, "user-late", account, 1))
		_, _ = io.WriteString(w, strings.Replace(string(body), `"response":{`, `"response":{"safety_identifier":"`+account+`",`, 1))
		u.mu.Lock()
		u.inFlight--
		u.mu.Unlock()
	}))
	t.Cleanup(u.Close)
	return u
}

func TestResponsesDegradeCheckSearchesSessions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setDegradeTestPricing(t)
	setup := func(t *testing.T, u *searchUpstream, limit int) (post func(client string) string, logs *requestlog.Manager) {
		cfgManager := newTestConfigManagerWithConfig(t, config.Config{ResponsesLoadBalance: "failover", ResponsesUpstream: []config.UpstreamConfig{{
			ID: "ch", Name: "channel", BaseURL: u.URL, ServiceType: "responses", Status: "active", APIKeys: []string{"sk"}, Priority: 1,
			DegradeCheck: &config.DegradeCheck{Enabled: true, SwitchSession: true, SearchLimit: limit, Rules: []config.DegradeCheckRule{{Model: "gpt-6.3-astra"}}},
		}}})
		affinity := session.NewTraceAffinityManager()
		t.Cleanup(affinity.Stop)
		logs = newTestRequestLogManager(t)
		router := gin.New()
		router.POST("/v1/responses", ResponsesHandler(&config.EnvConfig{ProxyAccessKey: "k", RequestTimeout: 30000}, cfgManager,
			session.NewSessionManager(time.Hour, 10, 100), scheduler.NewChannelScheduler(cfgManager, metrics.NewMetricsManager(), metrics.NewMetricsManager(), affinity), logs))
		return func(client string) string {
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(
				`{"model":"gpt-6.3-astra","stream":true,"prompt_cache_key":"`+client+`","input":"hi"}`))
			req.Header.Set("x-api-key", "k")
			req.Header.Set("session-id", client)
			req.Header.Set("X-Codex-Turn-Metadata", "{}")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			return w.Body.String()
		}, logs
	}
	stopped := func(body string) bool { return strings.Contains(body, "model degrade detected") }

	t.Run("finds one and shares it", func(t *testing.T) {
		u := newSearchUpstream(t, func(n int, id, key string) bool { return n == 5 })
		u.sessions["other/other"] = false
		post, logs := setup(t, u, 8)
		var wg sync.WaitGroup
		for _, client := range []string{"mine", "other"} {
			wg.Go(func() {
				if body := post(client); stopped(body) || !strings.Contains(body, "Done.") {
					t.Errorf("%s was stopped: %s", client, body)
				}
			})
		}
		wg.Wait()
		if len(u.real) != 4 || u.real[2] != u.real[3] {
			t.Errorf("real requests %v, want one failure each and then the same new session", u.real)
		}
		if u.peak > 3 { // two probes, and one client may still be in its first request
			t.Errorf("%d requests at once", u.peak)
		}
		if body := post("mine"); stopped(body) || u.real[4] != u.real[3] {
			t.Errorf("the client did not stay: %v", u.real)
		}
		recent, err := logs.GetRecent(&requestlog.RequestLogFilter{Limit: 50})
		if err != nil {
			t.Fatal(err)
		}
		probes := 0
		for _, row := range recent.Requests {
			if row.ClientID == "cc-bridge" {
				probes++
				if row.InputTokens != 50 || row.Price == 0 || row.Status != requestlog.StatusCompleted {
					t.Errorf("probe row %+v", row)
				}
			}
		}
		if probes < 5 || probes > u.probes {
			t.Errorf("%d probes logged of %d sent", probes, u.probes)
		}
	})

	t.Run("gives up at the limit and does not search again soon", func(t *testing.T) {
		u := newSearchUpstream(t, func(int, string, string) bool { return false })
		post, _ := setup(t, u, 3)
		for range 2 {
			if !stopped(post("mine")) {
				t.Error("a degraded response got through")
			}
		}
		if u.probes != 3 {
			t.Errorf("%d probes, want 3", u.probes)
		}
	})

	t.Run("needs two passes", func(t *testing.T) {
		calls := 0
		u := newSearchUpstream(t, nil)
		u.healthy = func(n int, id, key string) bool { calls++; return true }
		post, _ := setup(t, u, 1)
		if stopped(post("mine")) || u.probes != 2 || calls != 1 {
			t.Errorf("%d probes in %d sessions, want 2 in 1", u.probes, calls)
		}
	})

	t.Run("switched off", func(t *testing.T) {
		u := newSearchUpstream(t, func(int, string, string) bool { return true })
		post, _ := setup(t, u, 0)
		if !stopped(post("mine")) || u.probes != 0 {
			t.Errorf("%d probes, want none", u.probes)
		}
	})

	t.Run("starts from an ID that left the shared account", func(t *testing.T) {
		// New IDs stay on the shared account, which passes now and then. "moved" opens the pool.
		u := newSearchUpstream(t, func(n int, id, key string) bool { return id == "moved" && key != "moved" })
		u.sessions["moved/moved"] = true
		u.account = func(id, key string) string {
			if id == "moved" {
				return "pool-" + key
			}
			return "shared"
		}
		post, _ := setup(t, u, 8)
		if stopped(post("moved")) || stopped(post("new")) {
			t.Fatalf("no session found: %v", u.real)
		}
		if last := u.real[len(u.real)-1]; !strings.HasPrefix(last, "moved/") || last == "moved/moved" || u.probes > 4 {
			t.Errorf("continued in %s after %d probes", last, u.probes)
		}
	})

	t.Run("gives up when only failed accounts answer", func(t *testing.T) {
		u := newSearchUpstream(t, func(n int, id, key string) bool { return true })
		u.account = func(string, string) string { return "shared" }
		post, _ := setup(t, u, 20)
		if !stopped(post("mine")) || u.probes > 7 || u.probes < 6 {
			t.Errorf("%d probes, want 3 with the known ID and 3 with new ones", u.probes)
		}
	})
}

func TestSessionKeepAlive(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setDegradeTestPricing(t)
	u := newSearchUpstream(t, func(int, string, string) bool { return true })
	upstream := func(id, name string, check config.DegradeCheck) config.UpstreamConfig {
		check.Rules = []config.DegradeCheckRule{{Model: "gpt-6.3-astra"}}
		return config.UpstreamConfig{ID: id, Name: name, BaseURL: u.URL, ServiceType: "responses", Status: "active", APIKeys: []string{"sk"}, DegradeCheck: &check}
	}
	logs := newTestRequestLogManager(t)
	k := &SessionKeepAlive{EnvCfg: &config.EnvConfig{RequestTimeout: 30000}, ReqLogManager: logs, CfgManager: newTestConfigManagerWithConfig(t, config.Config{ResponsesUpstream: []config.UpstreamConfig{
		upstream("a", "on", config.DegradeCheck{Enabled: true, SwitchSession: true, SearchLimit: 8}),
		upstream("b", "no search", config.DegradeCheck{Enabled: true, SwitchSession: true}),
		upstream("c", "off", config.DegradeCheck{SwitchSession: true, SearchLimit: 8}),
	}})}
	now := time.Now()
	add := func(channel, session, account string, age time.Duration) {
		t.Helper()
		row := &requestlog.RequestLog{InitialTime: now.Add(-age), Type: "responses", ProviderName: channel, Model: "gpt-6.3-astra", Endpoint: "/v1/responses", ChannelName: channel}
		if err := logs.Add(row); err != nil {
			t.Fatal(err)
		}
		if err := logs.SetDegradeCheck(row.ID, requestlog.DegradeResult{Label: "pass", Account: account, Session: session}); err != nil {
			t.Fatal(err)
		}
	}
	for _, channel := range []string{"on", "no search", "off"} {
		add(channel, "old", "shared", 3*time.Hour)
		add(channel, "old", "pool-1", 45*time.Minute)
	}
	add("on", "single", "pool-2", 45*time.Minute)

	k.refresh(t.Context(), now)
	if u.probes != 1 || len(u.sessions) != 2 { // "mine" is there from the start
		t.Fatalf("%d probes, sessions %v, want one", u.probes, u.sessions)
	}
	for session := range u.sessions {
		if session != "mine/mine" && (!strings.HasPrefix(session, "old/") || session == "old/old") {
			t.Errorf("probed %q, want the known ID with a new cache key", session)
		}
	}
	recent, err := logs.GetRecent(&requestlog.RequestLogFilter{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if row := recent.Requests[0]; row.ClientID != "cc-bridge" || row.FailoverInfo != "session keep-alive" || row.Price == 0 || row.ChannelName != "on" {
		t.Errorf("logged %+v", row)
	}

	k.refresh(t.Context(), now.Add(30*time.Minute))
	if u.probes != 1 {
		t.Errorf("used again after 30 minutes")
	}
	k.refresh(t.Context(), now.Add(41*time.Minute))
	if u.probes != 2 {
		t.Errorf("%d probes after 41 minutes, want 2", u.probes)
	}
}

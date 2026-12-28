package handlers

import (
	"context"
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
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/pricing"
	"github.com/JillVernus/cc-bridge/internal/providers"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/scheduler"
	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func setProbeTestPricing(t *testing.T) {
	t.Helper()
	ensureChatTestPricingManager(t)
	pm := pricing.GetManager()
	before := pm.GetConfig()
	t.Cleanup(func() { pm.UpdateConfigFromDB(before) })
	pm.UpdateConfigFromDB(pricing.PricingConfig{Models: map[string]pricing.ModelPricing{
		"gpt-6.3-astra": {InputPrice: 2, OutputPrice: 10}, sessionSearchModel: {InputPrice: 1, OutputPrice: 5}, sessionOpenModel: {InputPrice: 0.1, OutputPrice: 0.5},
	}})
}

// sessionUpstream answers by session, like an upstream that picks the account by it.
type sessionUpstream struct {
	*httptest.Server
	mu       sync.Mutex
	behave   func(id, key string) (healthy bool, account string)
	broken   bool // probes get an error
	delay    time.Duration
	running  map[string]int // requests by session
	overlaps int
	openings int    // requests that only show the account
	failOpen int    // the number of the one that gets an error
	only     string // the one model it offers, if set
	requests []sessionRequest
}

type sessionRequest struct {
	probe         bool
	session, body string
}

func sessionReply(text, account string) string {
	event := func(data string) string {
		return "event: " + gjson.Get(data, "type").String() + "\ndata: " + data + "\n\n"
	}
	return event(fmt.Sprintf(`{"type":"response.created","response":{"id":"r","model":"gpt-6.3-astra","safety_identifier":%q}}`, account)) +
		event(fmt.Sprintf(`{"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":%q}`, text)) +
		event(fmt.Sprintf(`{"type":"response.completed","response":{"id":"r","model":"gpt-6.3-astra","safety_identifier":%q,"output":[],"usage":{"input_tokens":50,"output_tokens":7,"total_tokens":57}}}`, account))
}

func newSessionUpstream(t *testing.T, behave func(id, key string) (bool, string)) *sessionUpstream {
	u := &sessionUpstream{behave: behave, running: make(map[string]int)}
	u.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		id, key := r.Header.Get("session-id"), gjson.GetBytes(body, "prompt_cache_key").String()
		probe := strings.Contains(string(body), "Booker Prize")
		if probe && r.Header.Get("X-Codex-Turn-Metadata") != "" {
			t.Error("the probe carries the client's turn metadata")
		}
		u.mu.Lock()
		failed := false
		if strings.Contains(string(body), "Say hi.") {
			u.openings++
			failed = u.openings == u.failOpen
		} else {
			u.requests = append(u.requests, sessionRequest{probe, id + "/" + key, string(body)})
		}
		healthy, account := u.behave(id, key)
		broken := u.broken
		if u.running[key]++; u.running[key] > 1 {
			u.overlaps++
		}
		u.mu.Unlock()
		time.Sleep(u.delay)
		u.set(func() { u.running[key]-- })
		if failed || probe && broken || u.only != "" && gjson.GetBytes(body, "model").String() != u.only {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		text := "Done."
		if probe && healthy {
			text = "Flesh, Mamdani, Kast, Martinis, Yaghi, Takaichi"
		} else if probe {
			text = "unknown"
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, sessionReply(text, account))
	}))
	t.Cleanup(u.Close)
	return u
}

func (u *sessionUpstream) set(change func()) {
	u.mu.Lock()
	defer u.mu.Unlock()
	change()
}

// sent lists the sessions of the probes or of the other requests, in order.
func (u *sessionUpstream) sent(probes bool) []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	sessions := []string{}
	for _, r := range u.requests {
		if r.probe == probes {
			sessions = append(sessions, r.session)
		}
	}
	return sessions
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 300 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("never happened: %s", what)
}

func TestSessionGuard(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setProbeTestPricing(t)

	type bridge struct {
		*sessionUpstream
		logs *requestlog.Manager
		post func(client string) string
	}
	const plain = `{"model":"%s","stream":true,"prompt_cache_key":"%s","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}]}`
	// restart returns a bridge with nothing in memory. One and two channels take different paths.
	restart := func(t *testing.T, u *sessionUpstream, logs *requestlog.Manager, channels, limit int) bridge {
		var configured []config.UpstreamConfig
		for i := range channels {
			configured = append(configured, config.UpstreamConfig{ID: fmt.Sprintf("ch-%d", i), Name: fmt.Sprintf("channel-%d", i), Index: i, BaseURL: u.URL,
				ServiceType: "responses", Status: "active", APIKeys: []string{"sk"}, Priority: i + 1,
				DegradeCheck: &config.DegradeCheck{Enabled: true, CheckMinutes: 5, SearchLimit: limit, Rules: []config.DegradeCheckRule{{Model: "gpt-6.3-astra"}}}})
		}
		cfgManager := newTestConfigManagerWithConfig(t, config.Config{ResponsesLoadBalance: "failover", DebugLog: config.DebugLogConfig{Enabled: true}, ResponsesUpstream: configured})
		affinity := session.NewTraceAffinityManager()
		t.Cleanup(affinity.Stop)
		router := gin.New()
		router.Use(func(c *gin.Context) { c.Set(middleware.ContextKeyAPIKeyID, int64(7)) })
		router.POST("/v1/responses", ResponsesHandler(&config.EnvConfig{ProxyAccessKey: "k", RequestTimeout: 30000}, cfgManager,
			session.NewSessionManager(time.Hour, 10, 100), scheduler.NewChannelScheduler(cfgManager, metrics.NewMetricsManager(), metrics.NewMetricsManager(), affinity), logs))
		return bridge{u, logs, func(client string) string {
			model, key, _ := strings.Cut(client, ":")
			if key == "" {
				model, key = "gpt-6.3-astra", client
			}
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(fmt.Sprintf(plain, model, key)))
			req.Header.Set("x-api-key", "k")
			req.Header.Set("session-id", key)
			req.Header.Set("X-Codex-Turn-Metadata", "{}")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)
			return w.Body.String()
		}}
	}
	stopped := func(body string) bool {
		return strings.Contains(body, "response.failed") && strings.Contains(body, `"message":"model degrade detected, request abort"`)
	}
	rows := func(t *testing.T, logs *requestlog.Manager, probes bool) []requestlog.RequestLog {
		t.Helper()
		recent, err := logs.GetRecent(&requestlog.RequestLogFilter{Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		slices.Reverse(recent.Requests)
		return slices.DeleteFunc(recent.Requests, func(r requestlog.RequestLog) bool { return (r.ClientID == "cc-bridge") != probes })
	}
	// checked puts a session that passed some time ago into the log.
	checked := func(t *testing.T, logs *requestlog.Manager, session, account string, age time.Duration) {
		t.Helper()
		row := &requestlog.RequestLog{InitialTime: time.Now().Add(-age), Type: "responses", ProviderName: "channel-0", ChannelName: "channel-0", Model: "gpt-6.3-astra", Endpoint: "/v1/responses", ClientID: "cc-bridge"}
		if err := logs.Add(row); err != nil {
			t.Fatal(err)
		}
		if err := logs.SetDegradeCheck(row.ID, requestlog.DegradeResult{Label: requestlog.DegradePass, Account: account, Session: session}); err != nil {
			t.Fatal(err)
		}
	}
	own := func(healthy bool) func(id, key string) (bool, string) {
		return func(id, key string) (bool, string) { return healthy, "account-" + id + key }
	}

	for _, channels := range []int{1, 2} {
		run := func(name string, test func(t *testing.T)) { t.Run(fmt.Sprintf("%s/%d channels", name, channels), test) }

		run("searches first and stays", func(t *testing.T) {
			tried := map[string]bool{}
			u := newSessionUpstream(t, nil)
			u.behave = func(id, key string) (bool, string) {
				if _, seen := tried[key]; !seen {
					tried[key] = len(tried) >= 3 // the first sessions are bad
				}
				return tried[key], "account-" + key
			}
			b := restart(t, u, newTestRequestLogManager(t), channels, 8)
			var mu sync.Mutex
			charged := map[string]bool{}
			b.logs.SetCreditDebitRecorder(func(id string) { mu.Lock(); defer mu.Unlock(); charged[id] = true })
			var wg sync.WaitGroup
			for _, client := range []string{"one", "two"} {
				wg.Go(func() {
					if body := b.post(client); strings.TrimSpace(strings.ReplaceAll(body, "account-", "")) == "" || !strings.Contains(body, `"delta":"Done."`) || stopped(body) {
						t.Errorf("%s got %q", client, body)
					}
				})
			}
			wg.Wait()
			b.post("one")
			sent := u.sent(false)
			if len(sent) != 3 || sent[0] == sent[1] || sent[2] != sent[0] && sent[2] != sent[1] {
				t.Errorf("requests sent in %q, want a session for each conversation", sent)
			}
			u.mu.Lock()
			for _, r := range u.requests {
				key := gjson.Get(r.body, "prompt_cache_key").String()
				if !r.probe && (!tried[key] || gjson.Get(r.body, "input.#").Int() != 1 || gjson.Get(r.body, "input.0.content.0.text").String() != "hi") {
					t.Errorf("sent %s, healthy %v", r.body, tried[key])
				}
			}
			u.mu.Unlock()
			for _, row := range rows(t, b.logs, false) {
				if row.DegradeCheck != "routed" || row.UpstreamAccount == "" || row.UpstreamSession == "" || row.Status != requestlog.StatusCompleted {
					t.Errorf("request row %+v", row)
				}
			}
			var probes []requestlog.RequestLog
			eventually(t, "every probe to be recorded and charged", func() bool {
				probes = rows(t, b.logs, true)
				mu.Lock()
				defer mu.Unlock()
				return !slices.ContainsFunc(probes, func(r requestlog.RequestLog) bool {
					return r.DegradeCheck == "" || !r.HasDebugData || !charged[r.ID]
				})
			})
			for _, row := range probes {
				debug, err := b.logs.GetDebugLog(row.ID)
				if err != nil || !strings.Contains(debug.RequestBody, "Booker Prize") || !strings.Contains(debug.ResponseBody, "safety_identifier") ||
					!strings.HasPrefix(row.UpstreamSession, debug.RequestHeaders["Session-Id"]) {
					t.Errorf("debug log %+v, %v", debug, err)
				}
				if row.InputTokens != 50 || row.Price == 0 || row.Status != requestlog.StatusCompleted || row.DegradeCheck != "pass" && row.DegradeCheck != "fail" ||
					row.APIKeyID == nil || *row.APIKeyID != 7 {
					t.Errorf("probe row %+v", row)
				}
			}
		})

		run("stops when none passes", func(t *testing.T) {
			b := restart(t, newSessionUpstream(t, own(false)), newTestRequestLogManager(t), channels, 3)
			for range 2 { // the second one comes during the pause
				if body := b.post("one"); !stopped(body) {
					t.Errorf("got %q", body)
				}
			}
			if real, probes := b.sent(false), b.sent(true); len(real) != 0 || len(probes) != 3 {
				t.Errorf("sent %d requests and %d probes, want 0 and 3", len(real), len(probes))
			}
			for _, row := range rows(t, b.logs, false) {
				if row.DegradeCheck != "blocked" || row.Status != requestlog.StatusError || row.Error == "" {
					t.Errorf("row %+v", row)
				}
			}
		})

		run("gives up early when only a failed account answers", func(t *testing.T) {
			answers := 0
			u := newSessionUpstream(t, nil)
			u.behave = func(string, string) (bool, string) { answers++; return answers > 2, "shared" }
			b := restart(t, u, newTestRequestLogManager(t), channels, 20)
			if body := b.post("one"); !stopped(body) || len(u.sent(true)) > 6 || u.openings != sessionOpenRequests {
				t.Errorf("%d probes and %d openings, got %q", len(u.sent(true)), u.openings, body)
			}
		})

		run("gets an ID off a busy shared account", func(t *testing.T) {
			for _, limit := range []int{1, 3} {
				// Like an upstream whose shared account serves 20 requests a minute: later IDs go elsewhere.
				served, moved, fresh := 0, map[string]bool{}, 0
				u := newSessionUpstream(t, nil)
				u.failOpen = 5
				u.behave = func(id, key string) (bool, string) {
					if !moved[id] {
						if served++; served <= 20 {
							return false, "shared"
						}
						moved[id] = true
					}
					if id != key {
						fresh++
					}
					return fresh > 1 || limit == 1, "pool-" + key // the first one is bad
				}
				b := restart(t, u, newTestRequestLogManager(t), channels, limit)
				if body := b.post("one"); stopped(body) {
					t.Fatalf("got %q", body)
				}
				id, key, _ := strings.Cut(u.sent(false)[0], "/")
				if !moved[id] || id == key || u.openings > 21 {
					t.Errorf("sent in %q after %d openings", u.sent(false), u.openings)
				}
				for _, row := range rows(t, b.logs, true) {
					if strings.HasSuffix(row.FailoverInfo, "new ID") != (row.Model == sessionOpenModel) {
						t.Errorf("sent %s for %q", row.Model, row.FailoverInfo)
					}
					if strings.HasSuffix(row.FailoverInfo, "new ID") && row.Status == requestlog.StatusCompleted && (row.DegradeCheck != "" || row.UpstreamAccount == "" || row.Price == 0 || row.APIKeyID == nil) {
						t.Errorf("row %+v", row)
					}
				}
			}
		})

		run("sends as usual when the upstream cannot be checked", func(t *testing.T) {
			u := newSessionUpstream(t, own(true))
			u.broken = true
			b := restart(t, u, newTestRequestLogManager(t), channels, 2)
			if body := b.post("one"); !strings.Contains(body, "Done.") || !slices.Equal(u.sent(false), []string{"one/one"}) {
				t.Errorf("sent in %q, got %q", u.sent(false), body)
			}
		})

		run("leaves other models alone", func(t *testing.T) {
			b := restart(t, newSessionUpstream(t, own(false)), newTestRequestLogManager(t), channels, 3)
			b.post("gpt-other:one")
			if real, probes := b.sent(false), b.sent(true); !slices.Equal(real, []string{"one/one"}) || len(probes) != 0 {
				t.Errorf("sent in %q with %d probes", real, len(probes))
			}
		})

		run("leaves the naming of a conversation alone", func(t *testing.T) {
			b := restart(t, newSessionUpstream(t, own(false)), newTestRequestLogManager(t), channels, 3)
			b.post(`gpt-6.3-astra:one","text":{"format":{"type":"json_schema","schema":{"properties":{"title":{"type":"string"}}}}},"x":"`)
			if real, probes := b.sent(false), b.sent(true); len(real) != 1 || !strings.HasSuffix(real[0], "/one") || len(probes) != 0 {
				t.Errorf("sent in %q with %d probes", real, len(probes))
			}
			// Other structured output can be the work itself.
			b.post(`gpt-6.3-astra:two","text":{"format":{"type":"json_schema","schema":{"properties":{"title":{"type":"string"},"body":{"type":"string"}}}}},"x":"`)
			if real, probes := b.sent(false), b.sent(true); len(real) != 1 || len(probes) == 0 {
				t.Errorf("sent in %q with %d probes", real, len(probes))
			}
		})

		// spare keeps a request from starting a search for the next conversation.
		spare := func(t *testing.T, logs *requestlog.Manager) {
			checked(t, logs, "spare/spare", "spare", 30*time.Minute)
		}

		run("uses a recent check without another", func(t *testing.T) {
			u, logs := newSessionUpstream(t, func(string, string) (bool, string) { return true, "good" }), newTestRequestLogManager(t)
			checked(t, logs, "s/k", "good", 4*time.Minute)
			spare(t, logs)
			b := restart(t, u, logs, channels, 8)
			b.post("one")
			b.post("one")
			if real, probes := b.sent(false), b.sent(true); !slices.Equal(real, []string{"s/k", "s/k"}) || len(probes) != 0 {
				t.Errorf("sent in %q with probes %q", real, probes)
			}
		})

		run("checks before a request, and moves on when that fails", func(t *testing.T) {
			healthy := true
			u, logs := newSessionUpstream(t, nil), newTestRequestLogManager(t)
			u.behave = func(id, key string) (bool, string) { return healthy || key != "k", "account-" + id + key }
			checked(t, logs, "s/k", "account-sk", 10*time.Minute)
			spare(t, logs)
			b := restart(t, u, logs, channels, 8)
			b.post("one")
			b.post("one") // it passed, so it is recent now
			if real, probes := u.sent(false), u.sent(true); !slices.Equal(real, []string{"s/k", "s/k"}) || !slices.Equal(probes, []string{"s/k"}) {
				t.Fatalf("sent in %q with probes %q", real, probes)
			}

			u.set(func() { healthy = false; u.requests = nil })
			logs = newTestRequestLogManager(t)
			checked(t, logs, "s/k", "account-sk", 10*time.Minute)
			spare(t, logs)
			b = restart(t, u, logs, channels, 8)
			body := b.post("one")
			if real, probes := u.sent(false), u.sent(true); stopped(body) || !slices.Equal(real, []string{"spare/spare"}) || !slices.Equal(probes[:2], []string{"s/k", "s/k"}) {
				t.Errorf("sent in %q with probes %q, got %q", real, probes, body)
			}
		})

		run("goes on when a check gets no answer", func(t *testing.T) {
			u, logs := newSessionUpstream(t, own(true)), newTestRequestLogManager(t)
			u.broken = true
			checked(t, logs, "s/k", "account-sk", 10*time.Minute)
			spare(t, logs)
			b := restart(t, u, logs, channels, 8)
			b.post("one")
			b.post("one")
			if real, probes := u.sent(false), u.sent(true); !slices.Equal(real, []string{"s/k", "s/k"}) || !slices.Equal(probes, []string{"s/k"}) {
				t.Errorf("sent in %q with probes %q", real, probes)
			}
		})

		run("checks before the next request when the account changed", func(t *testing.T) {
			for _, reached := range []bool{true, false} {
				u, logs := newSessionUpstream(t, nil), newTestRequestLogManager(t)
				answers := 0
				u.behave = func(id, key string) (bool, string) {
					if answers++; key == "k" && answers == 2 && !reached {
						return true, "old" // the check does not get to the account of the conversation
					}
					return true, "new"
				}
				checked(t, logs, "s/k", "old", time.Minute)
				spare(t, logs)
				b := restart(t, u, logs, channels, 8)
				b.post("one")
				b.post("one")
				want := []string{"s/k", "s/k"}
				if !reached {
					want[1] = "spare/spare"
				}
				if real, probes := u.sent(false), u.sent(true); !slices.Equal(real, want) || probes[0] != "s/k" {
					t.Errorf("reached %v: sent in %q with probes %q", reached, real, probes)
				}
			}
		})

		run("lets conversations take turns in few sessions", func(t *testing.T) {
			u, logs := newSessionUpstream(t, own(true)), newTestRequestLogManager(t)
			u.delay = 10 * time.Millisecond
			checked(t, logs, "s/k", "account-sk", 4*time.Minute)
			b := restart(t, u, logs, channels, 8)
			b.post("one")
			var wg sync.WaitGroup
			for _, client := range []string{"one", "two", "three", "four"} {
				wg.Go(func() { b.post(client); b.post(client) })
			}
			wg.Wait()
			used := map[string]int{}
			for _, session := range u.sent(false) {
				used[session]++
			}
			if len(used) > 2 || used["s/k"] < 3 || u.overlaps != 0 {
				t.Errorf("used %v with %d overlaps", used, u.overlaps)
			}
			b = restart(t, u, logs, channels, 8)
			b.post("one")
			if sent := u.sent(false); sent[len(sent)-1] != "s/k" {
				t.Errorf("after a restart the conversation moved to %q", sent[len(sent)-1])
			}
		})

		run("shares a session when no other is found", func(t *testing.T) {
			u, logs := newSessionUpstream(t, func(_, key string) (bool, string) { return key == "k", "account-" + key }), newTestRequestLogManager(t)
			checked(t, logs, "s/k", "account-k", time.Minute)
			b := restart(t, u, logs, channels, 3)
			b.post("one")
			b.post("two")
			if real := u.sent(false); !slices.Equal(real, []string{"s/k", "s/k"}) {
				t.Errorf("sent in %q", real)
			}
		})

		run("tries the cheap model first, then the one in use", func(t *testing.T) {
			for _, only := range []string{"", "gpt-6.3-astra"} {
				u := newSessionUpstream(t, own(true))
				u.only = only
				b := restart(t, u, newTestRequestLogManager(t), channels, 8)
				b.post("one")
				session, passed := u.sent(false)[0], []string{}
				for _, row := range rows(t, b.logs, true) {
					if s := degradecheck.ParseSession(row.UpstreamSession); s.ID+"/"+s.CacheKey == session && row.DegradeCheck == "pass" {
						passed = append(passed, row.Model)
					}
				}
				want := []string{sessionSearchModel, "gpt-6.3-astra"}
				if only != "" {
					want[0] = only
				}
				if !slices.Equal(passed, want) {
					t.Errorf("only %q: passed with %q, want %q", only, passed, want)
				}
				// One probe with the other model does not make a session ready for it.
				if stored, err := b.logs.CheckedSessions("channel-0", sessionSearchModel, time.Now().Add(-time.Hour)); err != nil || len(stored) != 0 {
					t.Errorf("sessions for the cheap model: %+v, %v", stored, err)
				}
			}
		})

		run("searches from an ID that left the shared account", func(t *testing.T) {
			u, logs := newSessionUpstream(t, nil), newTestRequestLogManager(t)
			u.behave = func(id, key string) (bool, string) {
				if id == "moved" {
					return true, "pool-" + key
				}
				return false, "shared"
			}
			checked(t, logs, "old", "shared", 5*time.Hour)
			checked(t, logs, "old/j", "pool-1", 4*time.Hour)
			checked(t, logs, "old/k", "pool-2", 2*time.Hour) // forgotten by now
			checked(t, logs, "moved", "shared", 3*time.Hour)
			checked(t, logs, "moved/k", "pool", 59*time.Minute)
			if err := logs.SetDegradeCheck(rows(t, logs, true)[4].ID, requestlog.DegradeResult{Label: requestlog.DegradeFail}); err != nil {
				t.Fatal(err) // no session to use, but the ID is good
			}
			b := restart(t, u, logs, channels, 8)
			if body := b.post("one"); stopped(body) {
				t.Errorf("got %q", body)
			}
			if probes := u.sent(true); slices.ContainsFunc(probes, func(s string) bool { return !strings.HasPrefix(s, "moved/") }) || u.openings != 0 {
				t.Errorf("probed %q with %d openings", probes, u.openings)
			}
			if sent := u.sent(false); len(sent) != 1 || !strings.HasPrefix(sent[0], "moved/") || sent[0] == "moved/k" {
				t.Errorf("sent in %q", sent)
			}
		})
	}
}

func newTestProber(t *testing.T, u *sessionUpstream) *sessionProber {
	t.Helper()
	return &sessionProber{envCfg: &config.EnvConfig{RequestTimeout: 30000}, cfgManager: newTestConfigManagerWithConfig(t, config.Config{}), reqLogManager: newTestRequestLogManager(t),
		upstream: &config.UpstreamConfig{ID: "a", Name: "on", BaseURL: u.URL, ServiceType: "responses", Status: "active", APIKeys: []string{"sk"},
			DegradeCheck: &config.DegradeCheck{Enabled: true, CheckMinutes: 5, SearchLimit: 8, Rules: []config.DegradeCheckRule{{Model: "gpt-6.3-astra"}}}},
		apiKey: "sk", model: "gpt-6.3-astra", client: httptest.NewRequest(http.MethodPost, "/v1/responses", nil)}
}

// testPool returns a guard that knows sessions "s/<key>", each on an account named like its key.
func testPool(t *testing.T, u *sessionUpstream, keys ...string) (*SessionGuard, *sessionProber, *sessionPool, func(key string) *checkedSession) {
	guard, prober := NewSessionGuard(), newTestProber(t, u)
	pool := guard.pool(prober)
	for _, key := range keys {
		pool.sessions[degradecheck.Session{ID: "s", CacheKey: key}] = &checkedSession{account: key, checkedAt: time.Now()}
	}
	return guard, prober, pool, func(key string) *checkedSession {
		guard.mu.Lock()
		defer guard.mu.Unlock()
		return pool.sessions[degradecheck.Session{ID: "s", CacheKey: key}]
	}
}

func TestSessionServesOneRequestAtATime(t *testing.T) {
	setProbeTestPricing(t)
	guard, prober, pool, _ := testPool(t, newSessionUpstream(t, func(string, string) (bool, string) { return false, "bad" }), "k")
	queued := func(n int) {
		t.Helper()
		eventually(t, fmt.Sprintf("%d requests in the queue", n), func() bool {
			guard.mu.Lock()
			defer guard.mu.Unlock()
			for _, s := range pool.sessions {
				return len(s.queue) == n
			}
			return false
		})
	}
	session, ok := guard.acquire(t.Context(), prober, "one")
	if !ok || session.CacheKey != "k" {
		t.Fatalf("got %q, %v", session, ok)
	}
	type turn struct {
		client string
		at     time.Time
	}
	turns := make(chan turn, 3)
	take := func(client string) {
		if _, ok := guard.acquire(t.Context(), prober, client); ok {
			turns <- turn{client, time.Now()}
		}
	}
	go take("two")
	queued(1)
	left, leave := context.WithCancel(t.Context())
	gone := make(chan bool)
	go func() { _, ok := guard.acquire(left, prober, "gone"); gone <- ok }()
	queued(2)
	go take("one") // it does not get ahead of the others
	queued(3)
	leave()
	if <-gone {
		t.Error("a request that was canceled got the session")
	}
	queued(2)
	select {
	case next := <-turns:
		t.Fatalf("%q went on beside a request", next.client)
	default:
	}
	for _, want := range []string{"two", "one"} {
		released := time.Now()
		guard.release(prober, session)
		next := <-turns
		if gap := next.at.Sub(released); next.client != want || gap < sessionSwitchGap-10*time.Millisecond || gap > 2*sessionSwitchGap {
			t.Errorf("%q was next after %v, want %q after %v", next.client, gap, want, sessionSwitchGap)
		}
	}
	guard.mu.Lock()
	if waited := pool.clients["one"].waited; waited < sessionSwitchGap*3/2 {
		t.Errorf("counted %v of waiting for others", waited) // although the last request before was its own
	}
	guard.mu.Unlock()
	released := time.Now()
	guard.release(prober, session)
	if guard.acquire(t.Context(), prober, "one"); time.Since(released) > sessionSwitchGap/2 {
		t.Errorf("the same conversation waited %v", time.Since(released))
	}
}

func TestConversationGetsItsOwnSessionAfterWaiting(t *testing.T) {
	setProbeTestPricing(t)
	home := degradecheck.Session{ID: "s", CacheKey: "home"}
	for _, tt := range []struct {
		name         string
		waited       time.Duration
		alone, spare bool
		want         string // key, "" for none, "new" for one from a search
	}{
		{"not yet", sessionWaitLimit / 2, false, true, ""},
		{"takes the spare", sessionWaitLimit, false, true, "spare"},
		{"stays when it need not wait", sessionWaitLimit, true, true, "home"},
		{"searches without a spare", sessionWaitLimit, false, false, "new"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			keys := []string{"home"}
			if tt.spare {
				keys = append(keys, "spare")
			}
			guard, prober, pool, get := testPool(t, newSessionUpstream(t, func(_, key string) (bool, string) { return true, key }), keys...)
			pool.clients["one"] = &sessionUse{session: home, at: time.Now(), waited: tt.waited}
			if !tt.alone {
				pool.clients["two"] = &sessionUse{session: home, at: time.Now()}
				get("home").busy, get("home").client = true, "two"
			}
			limit := 100 * time.Millisecond
			if tt.want == "new" {
				limit = 10 * time.Second
			}
			ctx, cancel := context.WithTimeout(t.Context(), limit)
			defer cancel()
			session, _ := guard.acquire(ctx, prober, "one")
			got := session.CacheKey
			if got != "" && !slices.Contains(keys, got) {
				got = "new"
			}
			if got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// The first conversation works in "home", and "spare" was checked longer ago.
func TestSecondConversationTakesTheSpare(t *testing.T) {
	home := degradecheck.Session{ID: "s", CacheKey: "home"}
	now := time.Now()
	for _, tt := range []struct {
		name      string
		first     sessionUse
		second    *sessionUse // before this request, if it is not new
		busy      string      // the conversation being served in home
		spareUsed bool        // by a third conversation
		want      string      // "" when it waits
	}{
		{"new, the first is working", sessionUse{at: now}, nil, "first", false, "spare"},
		{"new, the first is between requests", sessionUse{at: now}, nil, "", false, "spare"},
		{"new, the first pauses", sessionUse{at: now.Add(-2 * sessionBusyWindow)}, nil, "", false, "spare"},
		{"came before there was a spare", sessionUse{at: now, since: now.Add(-time.Minute)}, &sessionUse{at: now, since: now}, "first", false, "spare"},
		{"need not wait", sessionUse{at: now, since: now.Add(-time.Minute)}, &sessionUse{at: now, since: now}, "", false, "home"},
		{"waits for itself", sessionUse{at: now, since: now.Add(-time.Minute)}, &sessionUse{at: now, since: now}, "second", false, ""},
		{"was there first", sessionUse{at: now, since: now}, &sessionUse{at: now, since: now.Add(-time.Minute)}, "first", false, ""},
		{"no spare left", sessionUse{at: now, since: now.Add(-time.Minute)}, &sessionUse{at: now, since: now}, "first", true, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			guard, prober, pool, get := testPool(t, newSessionUpstream(t, func(_, key string) (bool, string) { return true, key }), "home", "spare")
			get("spare").checkedAt = now.Add(-2 * time.Minute)
			tt.first.session = home
			pool.clients["first"] = &tt.first
			if tt.second != nil {
				tt.second.session = home
				pool.clients["second"] = tt.second
			}
			if tt.spareUsed {
				pool.clients["third"] = &sessionUse{session: degradecheck.Session{ID: "s", CacheKey: "spare"}, at: now}
			}
			get("home").busy, get("home").client = tt.busy != "", tt.busy
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			if session, _ := guard.acquire(ctx, prober, "second"); session.CacheKey != tt.want {
				t.Errorf("got %q, want %q", session.CacheKey, tt.want)
			}
		})
	}
}

func TestSessionAwayFromItsAccount(t *testing.T) {
	setProbeTestPricing(t)
	u := newSessionUpstream(t, nil)
	account := "shared"
	u.behave = func(_, key string) (bool, string) {
		if key == "k" && account != "k" {
			return false, account
		}
		return true, key
	}
	guard, prober, pool, get := testPool(t, u, "k", "spare")
	upstreams := []config.UpstreamConfig{*prober.upstream}
	pool.prober, pool.usedAt = prober.detach(), time.Now()
	pool.clients["one"] = &sessionUse{session: degradecheck.Session{ID: "s", CacheKey: "k"}, at: time.Now()}
	get("k").checkedAt = time.Now().Add(-sessionKeepAliveAfter)
	look := func(after time.Duration) {
		t.Helper()
		guard.checkIdle(upstreams, time.Now().Add(after))
		eventually(t, "the check to end", func() bool {
			s := get("k")
			return s == nil || !func() bool { guard.mu.Lock(); defer guard.mu.Unlock(); return s.checking }()
		})
	}
	look(0)
	if s := get("k"); s == nil || s.away != 1 {
		t.Fatalf("after one check on another account: %+v", s)
	}
	if session, ok := guard.acquire(t.Context(), prober, "one"); !ok || session.CacheKey != "spare" {
		t.Errorf("meanwhile the conversation got %q, %v", session, ok)
	}
	channel := &checkedSessionsChannel{ChannelID: "a"}
	if guard.describe([]*checkedSessionsChannel{channel}, time.Now()); len(channel.Sessions) != 1 {
		t.Errorf("listed %+v", channel.Sessions)
	}
	before := len(u.sent(true))
	if look(time.Minute); len(u.sent(true)) != before {
		t.Error("checked again too soon")
	}
	u.set(func() { account = "k" })
	if look(sessionKeepAliveCheck); get("k") == nil || get("k").away != 0 {
		t.Errorf("back on its account: %+v", get("k"))
	}

	u.set(func() { account = "shared" })
	for i := range sessionAwayChecks {
		if get("k") == nil {
			t.Fatalf("dropped after %d checks", i)
		}
		guard.mu.Lock()
		pool.sessions[degradecheck.Session{ID: "s", CacheKey: "k"}].nextCheck = time.Time{}
		pool.sessions[degradecheck.Session{ID: "s", CacheKey: "k"}].checkedAt = time.Now().Add(-sessionKeepAliveAfter)
		pool.clients["two"] = &sessionUse{session: degradecheck.Session{ID: "s", CacheKey: "k"}, at: time.Now()}
		guard.mu.Unlock()
		look(0)
	}
	if s := get("k"); s != nil {
		t.Errorf("still there after %d checks on another account: %+v", sessionAwayChecks, s)
	}
}

func TestSharedAccountNeedsTwoNewIDs(t *testing.T) {
	setProbeTestPricing(t)
	answers := 0
	u := newSessionUpstream(t, func(string, string) (bool, string) {
		if answers++; answers == 1 {
			return false, "pool" // failed before, and reached by chance
		}
		return false, "shared"
	})
	hunt := &sessionHunt{prober: newTestProber(t, u), failed: map[string]time.Time{"pool": time.Now()}}
	hunt.try(t.Context(), "", 8)
	if hunt.shared != "shared" {
		t.Errorf("took %q for the shared account", hunt.shared)
	}
}

func TestPoolsDoNotShareSessions(t *testing.T) {
	setProbeTestPricing(t)
	first := newTestProber(t, newSessionUpstream(t, func(string, string) (bool, string) { return true, "good" }))
	first.probe(t.Context(), degradecheck.Session{ID: "s", CacheKey: "k"}, "session check")
	second := first.detach()
	second.apiKey = "sk-2"
	guard := NewSessionGuard()
	for i, p := range []*sessionProber{first, second} {
		pool := guard.pool(p)
		guard.load(pool, p, time.Now())
		if len(pool.sessions) != 1-i {
			t.Errorf("pool %d has %d sessions", i, len(pool.sessions))
		}
	}
}

// The model a client names can differ from the one sent, and the channel can map it once more.
func TestProbesUseTheModelThatIsSent(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setProbeTestPricing(t)
	u := newSessionUpstream(t, func(_, key string) (bool, string) { return true, key })
	prober := newTestProber(t, u)
	prober.model, prober.upstream.ModelMapping = "alias", map[string]string{"gpt-6": "gpt-6.3-astra"}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	c.Set(contextKeySessionGuard, NewSessionGuard())
	c.Set(middleware.ContextKeyAPIKeyID, int64(7))
	route, ok := routeResponsesSession(c, &providers.ResponsesProvider{}, prober, []byte(`{"model":"gpt-6.3","prompt_cache_key":"one"}`), "")
	if !ok || route == nil {
		t.Fatalf("route %v, %v", route, ok)
	}
	// The next attempt of the same request does not wait for the one before.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c.Request = c.Request.WithContext(ctx)
	guard := c.MustGet(contextKeySessionGuard).(*SessionGuard)
	guard.mu.Lock()
	if used := guard.pool(prober).usedBy(time.Now())[route.session]; len(used) != 1 || used[7] != 1 {
		t.Errorf("used by %v, want API key 7", used)
	}
	guard.mu.Unlock()
	if again, ok := routeResponsesSession(c, &providers.ResponsesProvider{}, prober, []byte(`{"model":"gpt-6.3","prompt_cache_key":"one"}`), ""); !ok || again.session != route.session {
		t.Errorf("the next attempt got %v, %v", again, ok)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	models := map[string]bool{}
	for _, r := range u.requests {
		models[gjson.Get(r.body, "model").String()] = true
	}
	if len(models) != 2 || !models[sessionSearchModel] || !models["gpt-6.3-astra"] || prober.clientModel == "" {
		t.Errorf("probed with %v for a client that named %q", models, prober.clientModel)
	}
}

func TestAccountReader(t *testing.T) {
	stream := sessionReply(`say \"safety_identifier\": \"fake\"`, "real")
	for _, size := range []int{1, 7, 4096} {
		var found []string
		ended := false
		var out strings.Builder
		r := &accountReader{ReadCloser: io.NopCloser(strings.NewReader(strings.Replace(stream, `"safety_identifier"`, `"x"`, 1))), ended: func() { ended = true }, found: func(account string) { found = append(found, account) }}
		if _, err := io.CopyBuffer(struct{ io.Writer }{&out}, struct{ io.Reader }{r}, make([]byte, size)); err != nil {
			t.Fatal(err)
		}
		if !ended || !slices.Equal(found, []string{"real"}) || out.String() != strings.Replace(stream, `"safety_identifier"`, `"x"`, 1) {
			t.Errorf("size %d: found %q", size, found)
		}
	}
}

package handlers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/gin-gonic/gin"
)

// A composite rule promises its backups and its accepted models. Whether another channel
// happens to be active in the pool must not change that promise. The requests go through
// the public handlers, because they choose between the single- and multi-channel path.
func TestCompositeRuleHoldsWhenItIsTheOnlyActiveChannel(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const (
		responsesBody = `{"id":"r","object":"response","status":"completed","model":"%MODEL%","output":[{"id":"m","type":"message","role":"assistant","content":[{"type":"output_text","text":"%TEXT%"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`
		messagesBody  = `{"id":"m","type":"message","role":"assistant","model":"%MODEL%","content":[{"type":"text","text":"%TEXT%"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`
	)

	tests := []struct {
		name          string
		pool          string
		model         string
		primaryStatus int
		primaryModel  string
		accepted      []string
	}{
		{name: "responses backup after an upstream error", pool: "responses", model: "gpt-5.1", primaryStatus: 503, primaryModel: "gpt-5.1"},
		{name: "responses backup after a wrong model", pool: "responses", model: "gpt-5.1", primaryStatus: 200, primaryModel: "gpt-4o-mini", accepted: []string{"gpt-5.1"}},
		{name: "messages backup after an upstream error", pool: "messages", model: "claude-haiku-4-5", primaryStatus: 503, primaryModel: "claude-haiku-4-5"},
	}

	for _, tt := range tests {
		for _, otherActive := range []bool{true, false} {
			name := tt.name + "/only the composite is active"
			if otherActive {
				name = tt.name + "/another channel is active too"
			}
			t.Run(name, func(t *testing.T) {
				success := responsesBody
				service, targetPool := "responses", config.CompositeTargetPoolResponses
				mapping := config.CompositeMapping{MatchType: config.CompositeMatchTypeExact, Pattern: tt.model}
				if tt.pool == "messages" {
					success = messagesBody
					service, targetPool = "claude", config.CompositeTargetPoolMessages
					mapping = config.CompositeMapping{Pattern: "haiku"}
				}
				upstream := func(text, model string, status int) (string, *atomic.Int32) {
					hits := &atomic.Int32{}
					server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						hits.Add(1)
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(status)
						if status != http.StatusOK {
							_, _ = io.WriteString(w, `{"error":{"message":"unavailable"}}`)
							return
						}
						_, _ = io.WriteString(w, strings.NewReplacer("%MODEL%", model, "%TEXT%", text).Replace(success))
					}))
					t.Cleanup(server.Close)
					return server.URL, hits
				}
				primaryURL, primaryHits := upstream("from primary", tt.primaryModel, tt.primaryStatus)
				backupURL, backupHits := upstream("from backup", tt.model, http.StatusOK)
				otherURL, otherHits := upstream("from other", tt.model, http.StatusOK)

				mapping.TargetPool = targetPool
				mapping.TargetChannelID = "primary"
				mapping.FailoverTargets = []config.CompositeTargetRef{{Pool: targetPool, ChannelID: "backup"}}
				mapping.AcceptedResponseModels = tt.accepted

				otherStatus := "disabled"
				if otherActive {
					otherStatus = "active"
				}
				// Rules may target disabled channels, so only the composite counts as active.
				channels := []config.UpstreamConfig{
					{ID: "composite", Name: "Composite", ServiceType: "composite", Status: "active", Priority: 1, CompositeMappings: []config.CompositeMapping{mapping}},
					{ID: "primary", Name: "Primary", BaseURL: primaryURL, ServiceType: service, Status: "disabled", Priority: 2, APIKeys: []string{"synthetic-primary"}},
					{ID: "backup", Name: "Backup", BaseURL: backupURL, ServiceType: service, Status: "disabled", Priority: 3, APIKeys: []string{"synthetic-backup"}},
					{ID: "other", Name: "Other", BaseURL: otherURL, ServiceType: service, Status: otherStatus, Priority: 4, APIKeys: []string{"synthetic-other"}},
				}
				cfg := config.Config{
					LoadBalance:          "failover",
					ResponsesLoadBalance: "failover",
					Failover: config.FailoverConfig{Enabled: true, Rules: []config.FailoverRule{
						{ErrorCodes: "503", ActionChain: []config.ActionStep{{Action: config.ActionFailover}}},
					}},
				}
				path := "/v1/responses"
				if tt.pool == "messages" {
					cfg.Upstream = channels
					path = "/v1/messages"
				} else {
					cfg.ResponsesUpstream = channels
				}

				cfgManager := newTestConfigManagerWithConfig(t, cfg)
				sch := newTestScheduler(t, cfgManager)
				env := &config.EnvConfig{LogLevel: "error", RequestTimeout: 5000, ProxyAccessKey: "synthetic-access"}
				if got := sch.IsMultiChannelMode(tt.pool == "responses"); got != otherActive {
					t.Fatalf("multi-channel mode = %v, want %v", got, otherActive)
				}

				router := gin.New()
				if tt.pool == "messages" {
					router.POST(path, ProxyHandlerWithAPIKey(env, cfgManager, sch, nil, nil, nil, config.NewFailoverTracker(), nil))
				} else {
					router.POST(path, ResponsesHandlerWithAPIKey(env, cfgManager, session.NewSessionManager(time.Hour, 100, 100000), sch, nil, nil, nil, config.NewFailoverTracker(), nil, NewSessionGuard()))
				}

				body := `{"model":"` + tt.model + `","stream":false,"max_tokens":10,"messages":[{"role":"user","content":"hi"}],"input":"hi"}`
				rec := newCloseNotifyRecorder()
				req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("x-api-key", "synthetic-access")
				router.ServeHTTP(rec, req)

				if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "from backup") {
					t.Errorf("client got %d %s, want 200 from the backup", rec.Code, strings.TrimSpace(rec.Body.String()))
				}
				if p, b, o := primaryHits.Load(), backupHits.Load(), otherHits.Load(); p != 1 || b != 1 || o != 0 {
					t.Errorf("hits primary=%d backup=%d other=%d, want 1, 1, 0", p, b, o)
				}
			})
		}
	}
}

// A model no rule covers is the client's mistake or a missing rule. A retryable 503 would
// hide that, so the lone composite keeps answering 400.
func TestLoneCompositeNamesTheModelWithoutARule(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfgManager := newTestConfigManagerWithConfig(t, config.Config{
		LoadBalance: "failover",
		Upstream: []config.UpstreamConfig{
			{ID: "composite", Name: "Composite", ServiceType: "composite", Status: "active", CompositeMappings: []config.CompositeMapping{
				{Pattern: "haiku", TargetPool: config.CompositeTargetPoolMessages, TargetChannelID: "target"},
			}},
			{ID: "target", Name: "Target", BaseURL: "http://127.0.0.1:1", ServiceType: "claude", Status: "disabled", APIKeys: []string{"synthetic"}},
		},
	})
	env := &config.EnvConfig{LogLevel: "error", RequestTimeout: 5000, ProxyAccessKey: "synthetic-access"}
	router := gin.New()
	router.POST("/v1/messages", ProxyHandlerWithAPIKey(env, cfgManager, newTestScheduler(t, cfgManager), nil, nil, nil, config.NewFailoverTracker(), nil))

	rec := newCloseNotifyRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"model":"claude-sonnet-5","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", "synthetic-access")
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "NO_COMPOSITE_MAPPING") {
		t.Fatalf("got %d %s, want 400 NO_COMPOSITE_MAPPING", rec.Code, rec.Body.String())
	}
}

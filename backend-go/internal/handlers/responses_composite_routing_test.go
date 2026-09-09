package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/scheduler"
	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/JillVernus/cc-bridge/internal/types"
	"github.com/gin-gonic/gin"
)

// responsesUpstreamStub is a fake Responses upstream that records whether it was hit.
type responsesUpstreamStub struct {
	server *httptest.Server
	mu     sync.Mutex
	hits   int
	models []string
}

func newResponsesUpstreamStub(t *testing.T, id string) *responsesUpstreamStub {
	t.Helper()
	stub := &responsesUpstreamStub{}
	stub.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var payload map[string]interface{}
		_ = json.Unmarshal(body, &payload)
		stub.mu.Lock()
		stub.hits++
		if model, ok := payload["model"].(string); ok {
			stub.models = append(stub.models, model)
		}
		stub.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"id":"resp_`+id+`","object":"response","model":"m","output":[{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"`+id+`"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`)
	}))
	t.Cleanup(stub.server.Close)
	return stub
}

func (s *responsesUpstreamStub) hitCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hits
}

func (s *responsesUpstreamStub) modelsSent() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.models...)
}

// compositeRoutingRequest builds a gin context for POST /v1/responses carrying the given
// API key permissions.
func compositeRoutingRequest(t *testing.T, model string, key *apikey.ValidatedKey) (*httptest.ResponseRecorder, *gin.Context, []byte, types.ResponsesRequest) {
	t.Helper()
	bodyBytes := []byte(`{"model":"` + model + `","stream":false,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}]}`)
	var responsesReq types.ResponsesRequest
	if err := json.Unmarshal(bodyBytes, &responsesReq); err != nil {
		t.Fatalf("unmarshal request: %v", err)
	}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	c.Request = req
	if key != nil {
		c.Set(middleware.ContextKeyValidatedKey, key)
	}
	return rec, c, bodyBytes, responsesReq
}

func runSingleChannelComposite(t *testing.T, cfgManager *config.ConfigManager, c *gin.Context, bodyBytes []byte, req types.ResponsesRequest, allowedResp, allowedMsg []string) {
	t.Helper()
	runSingleChannelCompositeWithLimiter(t, cfgManager, c, bodyBytes, req, allowedResp, allowedMsg, nil)
}

func runSingleChannelCompositeWithLimiter(
	t *testing.T,
	cfgManager *config.ConfigManager,
	c *gin.Context,
	bodyBytes []byte,
	req types.ResponsesRequest,
	allowedResp, allowedMsg []string,
	limiter *middleware.ChannelRateLimiter,
) {
	t.Helper()
	reqLogManager := newTestRequestLogManager(t)
	start := time.Now()
	logID := addPendingLogForTest(t, reqLogManager, start, "/v1/responses", "responses", req.Model, false, 0, "composite")
	handleSingleChannelResponses(
		c,
		&config.EnvConfig{LogLevel: "error", RequestTimeout: 5000},
		cfgManager,
		newTestScheduler(t, cfgManager),
		session.NewSessionManager(24*time.Hour, 100, 100000),
		bodyBytes,
		req,
		start,
		reqLogManager,
		logID,
		nil,
		allowedResp,
		allowedMsg,
		nil,
		"user-test",
		"",
		nil,
		limiter,
		"",
		false,
	)
}

func runMultiChannelComposite(t *testing.T, cfgManager *config.ConfigManager, c *gin.Context, bodyBytes []byte, req types.ResponsesRequest, allowedResp, allowedMsg []string) {
	t.Helper()
	reqLogManager := newTestRequestLogManager(t)
	start := time.Now()
	logID := addPendingLogForTest(t, reqLogManager, start, "/v1/responses", "responses", req.Model, false, 0, "composite")
	handleMultiChannelResponses(
		c,
		&config.EnvConfig{LogLevel: "error", RequestTimeout: 5000},
		cfgManager,
		newTestScheduler(t, cfgManager),
		session.NewSessionManager(24*time.Hour, 100, 100000),
		bodyBytes,
		req,
		"user-test",
		"",
		nil,
		"",
		"",
		false,
		start,
		reqLogManager,
		logID,
		nil,
		allowedResp,
		allowedMsg,
		nil,
		nil,
	)
}

// aclCompositeConfig builds a Responses pool with one composite that assigns model
// "gpt-5.1" to channel A and "gpt-5.1-mini" to channel B — one channel per rule, and no
// backups anywhere.
func aclCompositeConfig(channelAURL, channelBURL string) config.Config {
	return config.Config{
		ResponsesUpstream: []config.UpstreamConfig{
			{
				ID:          "composite-acl",
				Name:        "Router",
				ServiceType: "composite",
				Status:      "active",
				Index:       0,
				CompositeMappings: []config.CompositeMapping{
					{
						MatchType:       config.CompositeMatchTypeExact,
						Pattern:         "gpt-5.1",
						TargetPool:      config.CompositeTargetPoolResponses,
						TargetChannelID: "resp-a",
					},
					{
						MatchType:       config.CompositeMatchTypeExact,
						Pattern:         "gpt-5.1-mini",
						TargetPool:      config.CompositeTargetPoolResponses,
						TargetChannelID: "resp-b",
					},
				},
			},
			{ID: "resp-a", Name: "Channel A", BaseURL: channelAURL, ServiceType: "responses", Status: "active", APIKeys: []string{"sk-a"}, Index: 1},
			{ID: "resp-b", Name: "Channel B", BaseURL: channelBURL, ServiceType: "responses", Status: "active", APIKeys: []string{"sk-b"}, Index: 2},
		},
		ResponsesLoadBalance: "failover",
	}
}

// The headline behaviour: different models reach different channels, on both HTTP paths.
func TestCompositeRoutesEachModelToItsAssignedChannel(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, mode := range []string{"single", "multi"} {
		for _, tc := range []struct {
			model     string
			wantA     int
			wantB     int
			wantHitOn string
		}{
			{model: "gpt-5.1", wantA: 1, wantB: 0, wantHitOn: "A"},
			{model: "gpt-5.1-mini", wantA: 0, wantB: 1, wantHitOn: "B"},
		} {
			t.Run(mode+"/"+tc.model, func(t *testing.T) {
				channelA := newResponsesUpstreamStub(t, "a")
				channelB := newResponsesUpstreamStub(t, "b")
				cfgManager := newTestConfigManagerWithConfig(t, aclCompositeConfig(channelA.server.URL, channelB.server.URL))

				rec, c, body, req := compositeRoutingRequest(t, tc.model, nil)
				if mode == "single" {
					runSingleChannelComposite(t, cfgManager, c, body, req, nil, nil)
				} else {
					runMultiChannelComposite(t, cfgManager, c, body, req, nil, nil)
				}

				if rec.Code != http.StatusOK {
					t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
				}
				if channelA.hitCount() != tc.wantA || channelB.hitCount() != tc.wantB {
					t.Fatalf("model %q went to A=%d B=%d, want A=%d B=%d (expected channel %s)",
						tc.model, channelA.hitCount(), channelB.hitCount(), tc.wantA, tc.wantB, tc.wantHitOn)
				}
			})
		}
	}
}

// When the assigned channel fails, no other channel is contacted — not the composite's
// other rule target, and not any top-level channel the scheduler might otherwise fall
// through to.
func TestCompositeMatchedTargetFailureNeverContactsAnotherChannel(t *testing.T) {
	gin.SetMode(gin.TestMode)

	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := dead.URL
	dead.Close()

	for _, mode := range []string{"single", "multi"} {
		t.Run(mode, func(t *testing.T) {
			otherRuleTarget := newResponsesUpstreamStub(t, "b")
			unrelated := newResponsesUpstreamStub(t, "unrelated")

			cfg := aclCompositeConfig(deadURL, otherRuleTarget.server.URL)
			// A healthy, higher-priority-looking direct channel sitting in the same pool:
			// scheduler fall-through would land here, and must not.
			cfg.ResponsesUpstream = append(cfg.ResponsesUpstream, config.UpstreamConfig{
				ID: "resp-unrelated", Name: "Unrelated", BaseURL: unrelated.server.URL,
				ServiceType: "responses", Status: "active", APIKeys: []string{"sk-u"}, Index: 3,
			})
			cfgManager := newTestConfigManagerWithConfig(t, cfg)

			rec, c, body, req := compositeRoutingRequest(t, "gpt-5.1", nil)
			if mode == "single" {
				runSingleChannelComposite(t, cfgManager, c, body, req, nil, nil)
			} else {
				runMultiChannelComposite(t, cfgManager, c, body, req, nil, nil)
			}

			if otherRuleTarget.hitCount() != 0 {
				t.Fatalf("the other rule's channel was contacted (%d hits)", otherRuleTarget.hitCount())
			}
			if unrelated.hitCount() != 0 {
				t.Fatalf("selection fell through to an unrelated channel (%d hits)", unrelated.hitCount())
			}
			if rec.Code == http.StatusOK {
				t.Fatalf("expected an error status, got 200 body=%s", rec.Body.String())
			}
		})
	}
}

// A key allowed the composite but not the channel its rule assigns must be refused, and
// must not be quietly served by a channel it does happen to be allowed.
func TestCompositeDeniedTargetIsRefusedNotSubstituted(t *testing.T) {
	gin.SetMode(gin.TestMode)

	for _, mode := range []string{"single", "multi"} {
		t.Run(mode, func(t *testing.T) {
			channelA := newResponsesUpstreamStub(t, "a")
			channelB := newResponsesUpstreamStub(t, "b")
			cfgManager := newTestConfigManagerWithConfig(t, aclCompositeConfig(channelA.server.URL, channelB.server.URL))

			// Allowed: the composite and channel B. The request is for gpt-5.1, whose rule
			// assigns channel A.
			allowed := []string{"composite-acl", "resp-b"}
			key := &apikey.ValidatedKey{AllowedChannelsResp: allowed}
			rec, c, body, req := compositeRoutingRequest(t, "gpt-5.1", key)
			if mode == "single" {
				runSingleChannelComposite(t, cfgManager, c, body, req, allowed, nil)
			} else {
				runMultiChannelComposite(t, cfgManager, c, body, req, allowed, nil)
			}

			if channelA.hitCount() != 0 {
				t.Fatalf("denied channel was forwarded to (%d hits)", channelA.hitCount())
			}
			if channelB.hitCount() != 0 {
				t.Fatalf("an allowed but unassigned channel was substituted (%d hits)", channelB.hitCount())
			}
			if rec.Code == http.StatusOK {
				t.Fatalf("expected an error status, got 200 body=%s", rec.Body.String())
			}
			if bytes.Contains(rec.Body.Bytes(), []byte("Channel A")) || bytes.Contains(rec.Body.Bytes(), []byte("Channel B")) {
				t.Fatalf("error body disclosed target channel identities: %s", rec.Body.String())
			}
		})
	}
}

// A legacy Responses composite whose targets live in the Messages pool must have those
// targets checked against the Messages allow-list, not the Responses one.
func TestCompositeCrossPoolTargetUsesMessagesAllowList(t *testing.T) {
	gin.SetMode(gin.TestMode)

	target := newResponsesUpstreamStub(t, "cross")
	cfg := config.Config{
		Upstream: []config.UpstreamConfig{
			{ID: "msg-target", Name: "Bridged", BaseURL: target.server.URL, ServiceType: "responses", Status: "active", APIKeys: []string{"sk-x"}, Index: 0},
		},
		ResponsesUpstream: []config.UpstreamConfig{
			{
				ID:          "composite-cross",
				Name:        "Legacy Router",
				ServiceType: "composite",
				Status:      "active",
				Index:       0,
				// No matchType: a legacy record that bridges into the Messages pool.
				CompositeMappings: []config.CompositeMapping{{
					Pattern:         "gpt-5",
					TargetPool:      config.CompositeTargetPoolMessages,
					TargetChannelID: "msg-target",
				}},
			},
		},
		ResponsesLoadBalance: "failover",
	}
	cfgManager := newTestConfigManagerWithConfig(t, cfg)

	// Responses allow-list contains the composite; the Messages allow-list excludes the
	// bridged target, so the request must not be forwarded.
	allowedResp := []string{"composite-cross"}
	allowedMsg := []string{"some-other-messages-channel"}
	key := &apikey.ValidatedKey{AllowedChannelsResp: allowedResp, AllowedChannelsMsg: allowedMsg}
	_, c, body, req := compositeRoutingRequest(t, "gpt-5.1", key)
	runSingleChannelComposite(t, cfgManager, c, body, req, allowedResp, allowedMsg)

	if target.hitCount() != 0 {
		t.Fatalf("cross-pool target was forwarded to despite the Messages allow-list denying it")
	}

	// The same request succeeds once the Messages allow-list grants the target.
	allowedMsg = []string{"msg-target"}
	key = &apikey.ValidatedKey{AllowedChannelsResp: allowedResp, AllowedChannelsMsg: allowedMsg}
	rec, c, body, req := compositeRoutingRequest(t, "gpt-5.1", key)
	runSingleChannelComposite(t, cfgManager, c, body, req, allowedResp, allowedMsg)
	if target.hitCount() != 1 {
		t.Fatalf("allowed cross-pool target hits = %d, want 1 (status=%d body=%s)", target.hitCount(), rec.Code, rec.Body.String())
	}
}

// The WebSocket path resolves its target through the same filter stack as HTTP.
func TestCompositeWebSocketTargetFilterEnforcesChannelACL(t *testing.T) {
	cfg := aclCompositeConfig("http://a.invalid", "http://b.invalid")
	for i := range cfg.ResponsesUpstream {
		cfg.ResponsesUpstream[i].ResponsesWebSocketEnabled = true
	}
	cfgManager := newTestConfigManagerWithConfig(t, cfg)
	sched := newTestScheduler(t, cfgManager)

	resolve := func(model string, allowedResp []string) (*scheduler.SelectionResult, error) {
		deferred, err := sched.SelectChannelDeferredComposite(context.Background(), "", map[int]bool{}, true, []string{"composite-acl"})
		if err != nil {
			t.Fatalf("SelectChannelDeferredComposite() error = %v", err)
		}
		filter := scheduler.CombineCompositeTargetFilters(
			responsesWebSocketTargetFilter,
			responsesCompositeACLFilter(nil, allowedResp),
		)
		return sched.ResolveCompositeForModel(deferred, model, true, nil, filter)
	}

	t.Run("an allowed assigned channel resolves", func(t *testing.T) {
		selection, err := resolve("gpt-5.1", []string{"composite-acl", "resp-a"})
		if err != nil {
			t.Fatalf("ResolveCompositeForModel() error = %v", err)
		}
		if selection.Upstream.Name != "Channel A" {
			t.Fatalf("resolved target = %q, want Channel A", selection.Upstream.Name)
		}
	})

	t.Run("a denied assigned channel is not swapped for an allowed one", func(t *testing.T) {
		selection, err := resolve("gpt-5.1", []string{"composite-acl", "resp-b"})
		if err == nil {
			t.Fatalf("expected resolution to fail, got target %q", selection.Upstream.Name)
		}
		if !errors.Is(err, scheduler.ErrCompositeTargetUnavailable) {
			t.Fatalf("error = %v, want ErrCompositeTargetUnavailable", err)
		}
	})

	t.Run("a key allowed only the composite reaches no target", func(t *testing.T) {
		selection, err := resolve("gpt-5.1", []string{"composite-acl"})
		if err == nil {
			t.Fatalf("expected resolution to fail, got target %q", selection.Upstream.Name)
		}
	})

	t.Run("the ACL filter checks each target against its own pool", func(t *testing.T) {
		filter := responsesCompositeACLFilter([]string{"msg-only"}, []string{"resp-only"})
		msgTarget := &config.UpstreamConfig{ID: "msg-only"}
		respTarget := &config.UpstreamConfig{ID: "resp-only"}
		if !filter(msgTarget, config.CompositeTargetPoolMessages) {
			t.Fatal("Messages-pool target allowed by the Messages list was rejected")
		}
		if filter(msgTarget, config.CompositeTargetPoolResponses) {
			t.Fatal("Messages-pool id was accepted against the Responses allow-list")
		}
		if !filter(respTarget, config.CompositeTargetPoolResponses) {
			t.Fatal("Responses-pool target allowed by the Responses list was rejected")
		}
		if filter(respTarget, config.CompositeTargetPoolMessages) {
			t.Fatal("Responses-pool id was accepted against the Messages allow-list")
		}
	})
}

// Single-active-channel mode must honour legacy "contains" rules, which an explicit-only
// matcher would reject outright.
func TestSingleChannelCompositeRoutesLegacyContainsRule(t *testing.T) {
	gin.SetMode(gin.TestMode)

	target := newResponsesUpstreamStub(t, "legacy")
	cfg := config.Config{
		ResponsesUpstream: []config.UpstreamConfig{
			{
				ID:          "composite-legacy",
				Name:        "Legacy Router",
				ServiceType: "composite",
				Status:      "active",
				Index:       0,
				CompositeMappings: []config.CompositeMapping{{
					Pattern:         "codex",
					TargetPool:      config.CompositeTargetPoolResponses,
					TargetChannelID: "resp-legacy",
				}},
			},
			{ID: "resp-legacy", Name: "Legacy Target", BaseURL: target.server.URL, ServiceType: "responses", Status: "active", APIKeys: []string{"sk-l"}, Index: 1},
		},
		ResponsesLoadBalance: "failover",
	}
	cfgManager := newTestConfigManagerWithConfig(t, cfg)

	rec, c, body, req := compositeRoutingRequest(t, "gpt-5.1-codex-max", nil)
	runSingleChannelComposite(t, cfgManager, c, body, req, nil, nil)

	if target.hitCount() != 1 {
		t.Fatalf("legacy contains rule did not route (hits=%d status=%d body=%s)", target.hitCount(), rec.Code, rec.Body.String())
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
}

// Each rule's optional model override applies to its own channel only.
func TestCompositeAppliesPerRuleTargetModel(t *testing.T) {
	gin.SetMode(gin.TestMode)

	channelA := newResponsesUpstreamStub(t, "a")
	channelB := newResponsesUpstreamStub(t, "b")
	cfg := aclCompositeConfig(channelA.server.URL, channelB.server.URL)
	cfg.ResponsesUpstream[0].CompositeMappings[0].TargetModel = "gpt-5.1-codex"
	cfgManager := newTestConfigManagerWithConfig(t, cfg)

	_, c, body, req := compositeRoutingRequest(t, "gpt-5.1", nil)
	runSingleChannelComposite(t, cfgManager, c, body, req, nil, nil)
	if models := channelA.modelsSent(); len(models) != 1 || models[0] != "gpt-5.1-codex" {
		t.Fatalf("channel A received models %v, want [gpt-5.1-codex]", models)
	}

	// The rule without an override forwards the incoming model unchanged.
	_, c2, body2, req2 := compositeRoutingRequest(t, "gpt-5.1-mini", nil)
	runSingleChannelComposite(t, cfgManager, c2, body2, req2, nil, nil)
	if models := channelB.modelsSent(); len(models) != 1 || models[0] != "gpt-5.1-mini" {
		t.Fatalf("channel B received models %v, want [gpt-5.1-mini]", models)
	}
}

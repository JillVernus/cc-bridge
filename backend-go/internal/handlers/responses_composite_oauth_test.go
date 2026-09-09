package handlers

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// codexOAuthStub stands in for the shared Codex OAuth Responses endpoint. All OAuth
// channels dial the same URL, so calls are told apart by their bearer token.
type codexOAuthStub struct {
	mu      sync.Mutex
	tokens  []string
	models  []string
	failing map[string]int // bearer token -> status to answer with

	// A successful OAuth response makes the handler fire a fire-and-forget quota refresh
	// goroutine that reads the package-level endpoint variables. Each success is counted
	// and the usage stub signals when that goroutine has read them, so cleanup can restore
	// the variables only once no goroutine is still using them.
	pendingRefreshes int
	usageHits        chan struct{}
}

func newCodexOAuthStub(t *testing.T) *codexOAuthStub {
	t.Helper()
	stub := &codexOAuthStub{failing: map[string]int{}, usageHits: make(chan struct{}, 16)}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)

		stub.mu.Lock()
		stub.tokens = append(stub.tokens, token)
		stub.models = append(stub.models, gjson.GetBytes(body, "model").String())
		status, shouldFail := stub.failing[token]
		if !shouldFail {
			stub.pendingRefreshes++
		}
		stub.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		if shouldFail {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, `{"error":{"message":"upstream unavailable"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"id":"resp_oauth","object":"response","model":"gpt-5","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`)
	}))
	t.Cleanup(server.Close)

	// Answers 404 so the refresh gives up immediately after reading the endpoint list.
	usageServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		select {
		case stub.usageHits <- struct{}{}:
		default:
		}
	}))
	t.Cleanup(usageServer.Close)

	old := codexOAuthResponsesEndpoint
	codexOAuthResponsesEndpoint = server.URL
	oldUsage := codexOAuthUsageEndpoints
	oldReset := codexOAuthResetCreditStatusEndpoints
	codexOAuthUsageEndpoints = []string{usageServer.URL}
	codexOAuthResetCreditStatusEndpoints = nil

	t.Cleanup(func() {
		stub.drainQuotaRefreshes(t)
		codexOAuthResponsesEndpoint = old
		codexOAuthUsageEndpoints = oldUsage
		codexOAuthResetCreditStatusEndpoints = oldReset
	})

	return stub
}

// drainQuotaRefreshes blocks until every refresh goroutine started by a successful OAuth
// response has read the endpoint variables.
func (s *codexOAuthStub) drainQuotaRefreshes(t *testing.T) {
	t.Helper()
	s.mu.Lock()
	pending := s.pendingRefreshes
	s.pendingRefreshes = 0
	s.mu.Unlock()

	for i := 0; i < pending; i++ {
		select {
		case <-s.usageHits:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for the post-completion quota refresh to finish")
		}
	}
}

func (s *codexOAuthStub) failToken(token string, status int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failing["Bearer "+token] = status
}

func (s *codexOAuthStub) calledWith(token string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	count := 0
	for _, seen := range s.tokens {
		if seen == "Bearer "+token {
			count++
		}
	}
	return count
}

func (s *codexOAuthStub) modelsSeen() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.models...)
}

func oauthResponsesChannel(id, name, token string, index int) config.UpstreamConfig {
	return config.UpstreamConfig{
		ID:          id,
		Name:        name,
		ServiceType: "openai-oauth",
		Status:      "active",
		Index:       index,
		// No refresh token, so the manager uses the access token as-is.
		OAuthTokens: &config.OAuthTokens{AccessToken: token, AccountID: "acct-" + id},
	}
}

// compositeOAuthConfig assigns gpt-5.1 to channelA and gpt-5.1-mini to channelB, with
// per-channel service types chosen by the caller. One channel per rule; no backups.
func compositeOAuthConfig(channelA, channelB config.UpstreamConfig, targetModel string) config.Config {
	channelA.Index = 1
	channelB.Index = 2
	return config.Config{
		ResponsesUpstream: []config.UpstreamConfig{
			{
				ID:          "composite-oauth",
				Name:        "Router",
				ServiceType: "composite",
				Status:      "active",
				Index:       0,
				CompositeMappings: []config.CompositeMapping{
					{
						MatchType:       config.CompositeMatchTypeExact,
						Pattern:         "gpt-5.1",
						TargetModel:     targetModel,
						TargetPool:      config.CompositeTargetPoolResponses,
						TargetChannelID: channelA.ID,
					},
					{
						MatchType:       config.CompositeMatchTypeExact,
						Pattern:         "gpt-5.1-mini",
						TargetPool:      config.CompositeTargetPoolResponses,
						TargetChannelID: channelB.ID,
					},
				},
			},
			channelA,
			channelB,
		},
		ResponsesLoadBalance: "failover",
	}
}

func keyedResponsesChannel(id, name, baseURL string, index int) config.UpstreamConfig {
	return config.UpstreamConfig{
		ID:          id,
		Name:        name,
		BaseURL:     baseURL,
		ServiceType: "responses",
		Status:      "active",
		Index:       index,
		APIKeys:     []string{"sk-" + id},
	}
}

// A rule whose assigned channel is openai-oauth must be called through the OAuth
// transport. The OAuth branch runs after composite resolution, and the keyed attempt loop
// (which keys off len(APIKeys)) must not swallow an OAuth target that has none.
func TestSingleChannelCompositeUsesOAuthTransportForTarget(t *testing.T) {
	gin.SetMode(gin.TestMode)

	oauth := newCodexOAuthStub(t)
	cfgManager := newTestConfigManagerWithConfig(t, compositeOAuthConfig(
		oauthResponsesChannel("resp-oauth", "OAuth A", "tok-a", 0),
		keyedResponsesChannel("resp-keyed", "Keyed B", "http://unused.invalid", 0),
		"gpt-5.1-codex",
	))

	rec, c, body, req := compositeRoutingRequest(t, "gpt-5.1", nil)
	runSingleChannelComposite(t, cfgManager, c, body, req, nil, nil)

	if oauth.calledWith("tok-a") != 1 {
		t.Fatalf("OAuth target calls = %d, want 1 (status=%d body=%s)", oauth.calledWith("tok-a"), rec.Code, rec.Body.String())
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", rec.Code, rec.Body.String())
	}
	// The rule's model override reaches the OAuth transport too.
	if models := oauth.modelsSeen(); len(models) != 1 || models[0] != "gpt-5.1-codex" {
		t.Fatalf("OAuth target received models %v, want [gpt-5.1-codex]", models)
	}
}

// Two rules, two OAuth channels: each model reaches its own, told apart by bearer token.
func TestCompositeRoutesModelsToDistinctOAuthChannels(t *testing.T) {
	gin.SetMode(gin.TestMode)

	oauth := newCodexOAuthStub(t)
	cfgManager := newTestConfigManagerWithConfig(t, compositeOAuthConfig(
		oauthResponsesChannel("resp-oauth-a", "OAuth A", "tok-a", 0),
		oauthResponsesChannel("resp-oauth-b", "OAuth B", "tok-b", 0),
		"",
	))

	_, c, body, req := compositeRoutingRequest(t, "gpt-5.1", nil)
	runSingleChannelComposite(t, cfgManager, c, body, req, nil, nil)
	_, c2, body2, req2 := compositeRoutingRequest(t, "gpt-5.1-mini", nil)
	runSingleChannelComposite(t, cfgManager, c2, body2, req2, nil, nil)

	if got := oauth.calledWith("tok-a"); got != 1 {
		t.Fatalf("OAuth A calls = %d, want 1", got)
	}
	if got := oauth.calledWith("tok-b"); got != 1 {
		t.Fatalf("OAuth B calls = %d, want 1", got)
	}
}

// An OAuth target that fails ends the request. The other rule's channel is never called.
func TestSingleChannelCompositeOAuthFailureContactsNoOtherChannel(t *testing.T) {
	gin.SetMode(gin.TestMode)

	oauth := newCodexOAuthStub(t)
	oauth.failToken("tok-a", http.StatusBadGateway)
	other := newResponsesUpstreamStub(t, "other")
	cfgManager := newTestConfigManagerWithConfig(t, compositeOAuthConfig(
		oauthResponsesChannel("resp-oauth-a", "OAuth A", "tok-a", 0),
		keyedResponsesChannel("resp-keyed", "Keyed B", other.server.URL, 0),
		"",
	))

	rec, c, body, req := compositeRoutingRequest(t, "gpt-5.1", nil)
	runSingleChannelComposite(t, cfgManager, c, body, req, nil, nil)

	if oauth.calledWith("tok-a") != 1 {
		t.Fatalf("assigned OAuth target calls = %d, want exactly 1", oauth.calledWith("tok-a"))
	}
	if other.hitCount() != 0 {
		t.Fatalf("another channel was contacted after the assigned OAuth channel failed (%d hits)", other.hitCount())
	}
	if rec.Code == http.StatusOK {
		t.Fatalf("expected an error status, got 200 body=%s", rec.Body.String())
	}
}

// An OAuth target the key may not use is refused before any OAuth call is made.
func TestSingleChannelCompositeOAuthTargetRespectsACL(t *testing.T) {
	gin.SetMode(gin.TestMode)

	oauth := newCodexOAuthStub(t)
	cfgManager := newTestConfigManagerWithConfig(t, compositeOAuthConfig(
		oauthResponsesChannel("resp-oauth-a", "OAuth A", "tok-a", 0),
		oauthResponsesChannel("resp-oauth-b", "OAuth B", "tok-b", 0),
		"",
	))

	allowed := []string{"composite-oauth", "resp-oauth-b"}
	key := &apikey.ValidatedKey{AllowedChannelsResp: allowed}
	rec, c, body, req := compositeRoutingRequest(t, "gpt-5.1", key)
	runSingleChannelComposite(t, cfgManager, c, body, req, allowed, nil)

	if oauth.calledWith("tok-a") != 0 {
		t.Fatalf("denied OAuth target was called (%d times)", oauth.calledWith("tok-a"))
	}
	if oauth.calledWith("tok-b") != 0 {
		t.Fatalf("an allowed but unassigned OAuth channel was substituted (%d calls)", oauth.calledWith("tok-b"))
	}
	if rec.Code == http.StatusOK {
		t.Fatalf("expected an error status, got 200 body=%s", rec.Body.String())
	}
}

// The resolved target's own RPM budget is charged, not just the composite's.
func TestSingleChannelCompositeAppliesTargetRateLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)

	channelA := newResponsesUpstreamStub(t, "a")
	channelB := newResponsesUpstreamStub(t, "b")
	cfg := aclCompositeConfig(channelA.server.URL, channelB.server.URL)
	// Only the resolved target is limited; the composite itself has no budget.
	cfg.ResponsesUpstream[1].RateLimitRpm = 1
	cfgManager := newTestConfigManagerWithConfig(t, cfg)
	limiter := middleware.NewChannelRateLimiter()

	// First request consumes the target's single permit.
	_, c, body, req := compositeRoutingRequest(t, "gpt-5.1", nil)
	runSingleChannelCompositeWithLimiter(t, cfgManager, c, body, req, nil, nil, limiter)
	if channelA.hitCount() != 1 {
		t.Fatalf("first request hits = %d, want 1", channelA.hitCount())
	}

	// Second is refused by the target's limiter, and must not be sent elsewhere.
	rec, c2, body2, req2 := compositeRoutingRequest(t, "gpt-5.1", nil)
	runSingleChannelCompositeWithLimiter(t, cfgManager, c2, body2, req2, nil, nil, limiter)

	if channelA.hitCount() != 1 {
		t.Fatalf("rate-limited target was called again (hits=%d)", channelA.hitCount())
	}
	if channelB.hitCount() != 0 {
		t.Fatalf("a rate-limited target was substituted with another channel (%d hits)", channelB.hitCount())
	}
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429 (body=%s)", rec.Code, rec.Body.String())
	}
}

func compositeContinuationRequest(t *testing.T, model string, stateField string) (*httptest.ResponseRecorder, *gin.Context, []byte, types.ResponsesRequest) {
	t.Helper()
	bodyBytes := []byte(`{"model":"` + model + `","stream":false,` + stateField + `}`)
	var responsesReq types.ResponsesRequest
	if err := json.Unmarshal(bodyBytes, &responsesReq); err != nil {
		t.Fatalf("unmarshal request: %v", err)
	}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	httpReq := httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(bodyBytes))
	httpReq.Header.Set("Content-Type", "application/json")
	c.Request = httpReq
	return rec, c, bodyBytes, responsesReq
}

// Legacy Responses composites keep their historical chain and failover behaviour.
func TestMultiChannelLegacyCompositeStillFailsOver(t *testing.T) {
	gin.SetMode(gin.TestMode)

	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := dead.URL
	dead.Close()

	backup := newResponsesUpstreamStub(t, "backup")
	cfg := aclCompositeConfig(deadURL, backup.server.URL)
	// A record written before match types existed: one legacy rule with a backup chain.
	cfg.ResponsesUpstream[0].CompositeMappings = []config.CompositeMapping{{
		Pattern:         "gpt-5",
		TargetPool:      config.CompositeTargetPoolResponses,
		TargetChannelID: "resp-a",
		FailoverTargets: []config.CompositeTargetRef{{Pool: config.CompositeTargetPoolResponses, ChannelID: "resp-b"}},
	}}
	cfgManager := newTestConfigManagerWithConfig(t, cfg)

	_, c, body, req := compositeRoutingRequest(t, "gpt-5.1", nil)
	runMultiChannelComposite(t, cfgManager, c, body, req, nil, nil)

	if backup.hitCount() != 1 {
		t.Fatalf("legacy composite backup hits = %d, want 1 (historical behaviour must be unchanged)", backup.hitCount())
	}
}

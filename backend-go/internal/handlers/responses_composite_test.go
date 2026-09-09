package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/scheduler"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func responsesCompositeTestConfig() config.Config {
	return config.Config{
		ResponsesUpstream: []config.UpstreamConfig{
			{ID: "resp-a", Name: "Codex A", ServiceType: "responses", Status: "active", APIKeys: []string{"sk-a"}, ResponsesWebSocketEnabled: true},
			{ID: "resp-b", Name: "Codex B", ServiceType: "responses", Status: "active", APIKeys: []string{"sk-b"}},
			{
				ID:                        "composite-1",
				Name:                      "Codex Router",
				ServiceType:               "composite",
				Status:                    "active",
				ResponsesWebSocketEnabled: true,
				CompositeMappings: []config.CompositeMapping{
					{
						MatchType:       config.CompositeMatchTypeExact,
						Pattern:         "gpt-5.1-codex-max",
						TargetPool:      config.CompositeTargetPoolResponses,
						TargetChannelID: "resp-a",
					},
					{
						MatchType:       config.CompositeMatchTypePrefix,
						Pattern:         "gpt-5",
						TargetModel:     "gpt-5.1-codex",
						TargetPool:      config.CompositeTargetPoolResponses,
						TargetChannelID: "resp-b",
					},
				},
			},
		},
	}
}

func TestTestResponsesCompositeMapping(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfgManager := createTestConfigManager(t, responsesCompositeTestConfig())

	newRequest := func(id, model string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: id}}
		c.Request = httptest.NewRequest(http.MethodGet, "/api/responses/channels/"+id+"/test-mapping?model="+model, nil)
		TestResponsesCompositeMapping(cfgManager)(c)
		return w
	}

	t.Run("exact rule preview names the assigned channel", func(t *testing.T) {
		w := newRequest("2", "gpt-5.1-codex-max")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
		}
		body := w.Body.String()
		if !gjson.Get(body, "matched").Bool() {
			t.Fatalf("matched = false, want true; body=%s", body)
		}
		if got := gjson.Get(body, "rule.matchType").String(); got != config.CompositeMatchTypeExact {
			t.Fatalf("rule.matchType = %q, want exact", got)
		}
		if got := gjson.Get(body, "resolvedModel").String(); got != "gpt-5.1-codex-max" {
			t.Fatalf("resolvedModel = %q, want the incoming model", got)
		}
		if got := gjson.Get(body, "target.name").String(); got != "Codex A" {
			t.Fatalf("target.name = %q, want Codex A; body=%s", got, body)
		}
		if !gjson.Get(body, "target.found").Bool() {
			t.Fatalf("target.found = false, want true; body=%s", body)
		}
		// A rule routes to exactly one channel, so no chain is reported at all.
		if gjson.Get(body, "chain").Exists() {
			t.Fatalf("preview still reports a chain; body=%s", body)
		}
	})

	t.Run("prefix rule preview reports the target model override", func(t *testing.T) {
		w := newRequest("2", "gpt-5.2-turbo")
		if got := gjson.Get(w.Body.String(), "resolvedModel").String(); got != "gpt-5.1-codex" {
			t.Fatalf("resolvedModel = %q, want gpt-5.1-codex", got)
		}
	})

	t.Run("unmatched model previews the rejection", func(t *testing.T) {
		w := newRequest("2", "claude-opus-4")
		body := w.Body.String()
		if gjson.Get(body, "matched").Bool() {
			t.Fatalf("matched = true, want false; body=%s", body)
		}
		if !gjson.Get(body, "rejected").Bool() {
			t.Fatalf("rejected = false, want true; body=%s", body)
		}
	})

	t.Run("non-composite channel is rejected", func(t *testing.T) {
		if w := newRequest("0", "gpt-5.1"); w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", w.Code)
		}
	})

	t.Run("unknown channel is rejected", func(t *testing.T) {
		if w := newRequest("99", "gpt-5.1"); w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404", w.Code)
		}
	})
}

func TestGetResponsesUpstreamsExposesCompositeRules(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfgManager := createTestConfigManager(t, responsesCompositeTestConfig())

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/responses/channels", nil)
	GetResponsesUpstreams(cfgManager)(c)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	rules := gjson.Get(w.Body.String(), "channels.2.compositeMappings").Array()
	if len(rules) != 2 {
		t.Fatalf("composite rules = %d, want 2; body=%s", len(rules), w.Body.String())
	}
	if rules[0].Get("matchType").String() != config.CompositeMatchTypeExact {
		t.Fatalf("first rule matchType = %q, want exact", rules[0].Get("matchType").String())
	}
}

func TestApplyCompositeTargetModel(t *testing.T) {
	body := []byte(`{"model":"gpt-5.1","stream":true}`)

	t.Run("rewrites the model once when overridden", func(t *testing.T) {
		rewritten, applied := applyCompositeTargetModel(body, "gpt-5.1", "gpt-5.1-codex")
		if !applied {
			t.Fatal("applied = false, want true")
		}
		if got := gjson.GetBytes(rewritten, "model").String(); got != "gpt-5.1-codex" {
			t.Fatalf("rewritten model = %q, want gpt-5.1-codex", got)
		}
		if got := gjson.GetBytes(body, "model").String(); got != "gpt-5.1" {
			t.Fatalf("original body model = %q, want it left untouched for later attempts", got)
		}
		if !gjson.GetBytes(rewritten, "stream").Bool() {
			t.Fatal("rewriting the model dropped other request fields")
		}
	})

	t.Run("leaves the body alone without an override", func(t *testing.T) {
		if _, applied := applyCompositeTargetModel(body, "gpt-5.1", "gpt-5.1"); applied {
			t.Fatal("applied = true for an unchanged model, want false")
		}
		if _, applied := applyCompositeTargetModel(body, "gpt-5.1", ""); applied {
			t.Fatal("applied = true for an empty override, want false")
		}
	})
}

func TestResponsesWebSocketCompositeSelectability(t *testing.T) {
	cfg := responsesCompositeTestConfig()

	composite := &cfg.ResponsesUpstream[2]
	if !isResponsesWebSocketSelectable(cfg, composite) {
		t.Fatal("composite with a WebSocket-eligible target is not selectable, want selectable")
	}
	if isResponsesWebSocketEligible(composite) {
		t.Fatal("composite reported as a direct WebSocket target, want false")
	}

	composite.ResponsesWebSocketEnabled = false
	if isResponsesWebSocketSelectable(cfg, composite) {
		t.Fatal("composite without the WebSocket opt-in is selectable, want false")
	}

	composite.ResponsesWebSocketEnabled = true
	cfg.ResponsesUpstream[0].ResponsesWebSocketEnabled = false
	if isResponsesWebSocketSelectable(cfg, composite) {
		t.Fatal("composite with no WebSocket-eligible target is selectable, want false")
	}

	excluded := responsesWebSocketExcludedChannels(cfg)
	if !excluded[2] {
		t.Fatal("unroutable composite was not excluded from WebSocket selection")
	}
}

func TestResponsesWebSocketRouteGuard(t *testing.T) {
	cfg := responsesCompositeTestConfig()
	composite := &cfg.ResponsesUpstream[2]

	guard := &responsesWebSocketRouteGuard{composite: composite, targetChannelID: "resp-a"}

	t.Run("allows a model that keeps the connected target in its chain", func(t *testing.T) {
		payload := []byte(`{"type":"response.create","model":"gpt-5.1-codex-max"}`)
		routed, _, ok := guard.apply(payload)
		if !ok {
			t.Fatal("apply() ok = false, want true")
		}
		if got := gjson.GetBytes(routed, "model").String(); got != "gpt-5.1-codex-max" {
			t.Fatalf("model = %q, want it preserved", got)
		}
	})

	t.Run("rejects a model that routes to a different channel", func(t *testing.T) {
		// gpt-5.2 matches the prefix rule, which only targets resp-b.
		payload := []byte(`{"type":"response.create","model":"gpt-5.2"}`)
		_, errFrame, ok := guard.apply(payload)
		if ok {
			t.Fatal("apply() ok = true, want a reconnect rejection")
		}
		if got := gjson.GetBytes(errFrame, "error.code").String(); got != "composite_reconnect_required" {
			t.Fatalf("error code = %q, want composite_reconnect_required", got)
		}
		if got := gjson.GetBytes(errFrame, "type").String(); got != "error" {
			t.Fatalf("frame type = %q, want error", got)
		}
	})

	t.Run("rejects an unmatched model", func(t *testing.T) {
		payload := []byte(`{"type":"response.create","model":"claude-opus-4"}`)
		_, errFrame, ok := guard.apply(payload)
		if ok {
			t.Fatal("apply() ok = true, want a no-route rejection")
		}
		if got := gjson.GetBytes(errFrame, "error.code").String(); got != "composite_no_route" {
			t.Fatalf("error code = %q, want composite_no_route", got)
		}
	})

	t.Run("applies the target model override on the bound connection", func(t *testing.T) {
		bBound := &responsesWebSocketRouteGuard{composite: composite, targetChannelID: "resp-b"}
		payload := []byte(`{"type":"response.create","model":"gpt-5.2"}`)
		routed, _, ok := bBound.apply(payload)
		if !ok {
			t.Fatal("apply() ok = false, want true")
		}
		if got := gjson.GetBytes(routed, "model").String(); got != "gpt-5.1-codex" {
			t.Fatalf("model = %q, want gpt-5.1-codex", got)
		}
	})

	t.Run("passes non-request frames through untouched", func(t *testing.T) {
		payload := []byte(`{"type":"response.cancel"}`)
		routed, _, ok := guard.apply(payload)
		if !ok || string(routed) != string(payload) {
			t.Fatalf("apply() = (%s, %v), want the frame untouched", routed, ok)
		}
	})

	t.Run("redacts details for portal users but keeps the code", func(t *testing.T) {
		sanitized := &responsesWebSocketRouteGuard{composite: composite, targetChannelID: "resp-a", sanitize: true}
		_, errFrame, ok := sanitized.apply([]byte(`{"type":"response.create","model":"gpt-5.2"}`))
		if ok {
			t.Fatal("apply() ok = true, want a rejection")
		}
		message := gjson.GetBytes(errFrame, "error.message").String()
		if message != upstreamErrorUserMessage {
			t.Fatalf("message = %q, want the generic user message", message)
		}
		if json.Valid(errFrame) && gjson.GetBytes(errFrame, "error.code").String() != "composite_reconnect_required" {
			t.Fatal("sanitized frame lost its machine-readable code")
		}
	})
}

func TestWriteCompositeNoRouteErrorRedactsForPortalUsers(t *testing.T) {
	gin.SetMode(gin.TestMode)

	detail := "composite channel 'Codex Router' has no rule for model 'gpt-4o'"

	t.Run("admin sees the detail", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		c.Set(middleware.ContextKeyAPIKeyOwnerRole, webauth.RoleAdmin)

		writeCompositeNoRouteError(c, nil, nil, "", detail)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400", w.Code)
		}
		if got := gjson.Get(w.Body.String(), "details").String(); got != detail {
			t.Fatalf("details = %q, want the full detail for admins", got)
		}
	})

	t.Run("portal user gets a redacted detail", func(t *testing.T) {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
		c.Set(middleware.ContextKeyAPIKeyOwnerRole, webauth.RoleUser)

		writeCompositeNoRouteError(c, nil, nil, "", detail)
		body := w.Body.String()
		if got := gjson.Get(body, "details").String(); got == detail {
			t.Fatal("details leaked the composite channel name to a portal user")
		}
		if got := gjson.Get(body, "code").String(); got != "NO_COMPOSITE_MAPPING" {
			t.Fatalf("code = %q, want NO_COMPOSITE_MAPPING", got)
		}
	})
}

func TestResponsesWebSocketMetricsIndexUsesComposite(t *testing.T) {
	composite := &config.UpstreamConfig{Name: "Codex Router", ServiceType: "composite"}

	compositeSelection := &scheduler.SelectionResult{
		ChannelIndex:          1,
		CompositeUpstream:     composite,
		CompositeChannelIndex: 2,
	}
	if got := responsesWebSocketMetricsIndex(compositeSelection); got != 2 {
		t.Fatalf("composite metrics index = %d, want the composite index 2", got)
	}

	directSelection := &scheduler.SelectionResult{ChannelIndex: 1, CompositeChannelIndex: -1}
	if got := responsesWebSocketMetricsIndex(directSelection); got != 1 {
		t.Fatalf("direct metrics index = %d, want 1", got)
	}
}

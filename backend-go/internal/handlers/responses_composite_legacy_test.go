package handlers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// legacyCompositeConfig is a Responses composite written before explicit match types
// existed: contains-style patterns, no matchType.
func legacyCompositeConfig() config.Config {
	return config.Config{
		ResponsesUpstream: []config.UpstreamConfig{
			{ID: "resp-a", Name: "Codex A", ServiceType: "responses", Status: "active", APIKeys: []string{"sk-a"}, ResponsesWebSocketEnabled: true, Index: 0},
			{ID: "resp-b", Name: "Codex B", ServiceType: "responses", Status: "active", APIKeys: []string{"sk-b"}, ResponsesWebSocketEnabled: true, Index: 1},
			{
				ID:                        "composite-legacy",
				Name:                      "Legacy Router",
				ServiceType:               "composite",
				Status:                    "active",
				ResponsesWebSocketEnabled: true,
				Index:                     2,
				CompositeMappings: []config.CompositeMapping{
					{
						Pattern:         "codex",
						TargetPool:      config.CompositeTargetPoolResponses,
						TargetChannelID: "resp-a",
						FailoverTargets: []config.CompositeTargetRef{{Pool: config.CompositeTargetPoolResponses, ChannelID: "resp-b"}},
					},
					{
						Pattern:         "mini",
						TargetPool:      config.CompositeTargetPoolResponses,
						TargetChannelID: "resp-b",
					},
				},
			},
		},
		ResponsesLoadBalance: "failover",
	}
}

// The WebSocket route guard must read legacy rules the same way the scheduler does:
// "contains" matching, and no rejection for a model that simply matches no rule the way
// an explicit rule set would.
func TestResponsesWebSocketRouteGuardHonoursLegacyRules(t *testing.T) {
	cfg := legacyCompositeConfig()
	composite := &cfg.ResponsesUpstream[2]

	guard := &responsesWebSocketRouteGuard{composite: composite, targetChannelID: "resp-a"}

	t.Run("legacy contains rule keeps the session on its bound target", func(t *testing.T) {
		payload := []byte(`{"type":"response.create","model":"gpt-5.1-codex-max"}`)
		routed, errFrame, ok := guard.apply(payload)
		if !ok {
			t.Fatalf("legacy contains rule rejected; frame=%s", errFrame)
		}
		if gjson.GetBytes(routed, "model").String() != "gpt-5.1-codex-max" {
			t.Fatalf("model was rewritten to %q", gjson.GetBytes(routed, "model").String())
		}
	})

	t.Run("legacy rule routing elsewhere requires a reconnect", func(t *testing.T) {
		payload := []byte(`{"type":"response.create","model":"gpt-5-mini"}`)
		_, errFrame, ok := guard.apply(payload)
		if ok {
			t.Fatal("expected a model bound to another target to be rejected")
		}
		if got := gjson.GetBytes(errFrame, "error.code").String(); got != "composite_reconnect_required" {
			t.Fatalf("error.code = %q, want composite_reconnect_required", got)
		}
	})

	t.Run("unmatched model on a legacy channel reports no route", func(t *testing.T) {
		payload := []byte(`{"type":"response.create","model":"claude-opus-4"}`)
		_, errFrame, ok := guard.apply(payload)
		if ok {
			t.Fatal("expected an unmatched model to be rejected on this connection")
		}
		if got := gjson.GetBytes(errFrame, "error.code").String(); got != "composite_no_route" {
			t.Fatalf("error.code = %q, want composite_no_route", got)
		}
	})
}

// The admin preview must agree with the scheduler about which target a model reaches,
// for legacy records as well as explicit ones.
func TestResponsesCompositeMappingPreviewMatchesScheduler(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := legacyCompositeConfig()
	cfgManager := createTestConfigManager(t, cfg)
	sched := newTestScheduler(t, cfgManager)

	preview := func(model string) string {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Params = gin.Params{{Key: "id", Value: "2"}}
		c.Request = httptest.NewRequest(http.MethodGet, "/api/responses/channels/2/test-mapping?model="+model, nil)
		TestResponsesCompositeMapping(cfgManager)(c)
		if w.Code != http.StatusOK {
			t.Fatalf("preview status = %d for model %q; body=%s", w.Code, model, w.Body.String())
		}
		return w.Body.String()
	}

	for _, tc := range []struct {
		model string
		want  string
	}{
		{"gpt-5.1-codex-max", "Codex A"},
		{"gpt-5-mini", "Codex B"},
	} {
		t.Run(tc.model, func(t *testing.T) {
			body := preview(tc.model)
			if !gjson.Get(body, "matched").Bool() {
				t.Fatalf("preview did not match the legacy rule; body=%s", body)
			}
			// Legacy records report an empty match type: they behave as "contains".
			if got := gjson.Get(body, "rule.matchType").String(); got != "" {
				t.Fatalf("rule.matchType = %q, want empty for a legacy record", got)
			}
			previewed := gjson.Get(body, "target.name").String()
			if previewed != tc.want {
				t.Fatalf("preview target = %q, want %q", previewed, tc.want)
			}

			selection, err := sched.SelectChannel(context.Background(), "", map[int]bool{}, true, []string{"composite-legacy"}, tc.model)
			if err != nil {
				t.Fatalf("SelectChannel() error = %v", err)
			}
			if selection.Upstream.Name != previewed {
				t.Fatalf("scheduler routed to %q but the preview showed %q", selection.Upstream.Name, previewed)
			}
		})
	}

	t.Run("unmatched model on a legacy channel is not reported as rejected", func(t *testing.T) {
		body := preview("claude-opus-4")
		if gjson.Get(body, "matched").Bool() {
			t.Fatalf("matched = true, want false; body=%s", body)
		}
		// Legacy rule sets fall through to other channels; only explicit sets reject.
		if gjson.Get(body, "rejected").Bool() {
			t.Fatalf("rejected = true, but a legacy rule set falls through; body=%s", body)
		}
	})
}

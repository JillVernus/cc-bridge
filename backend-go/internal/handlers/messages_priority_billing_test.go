package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/pricing"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func TestMessagesBridgeEffectivePriorityBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, service := range []string{"responses", "openai-oauth"} {
		for _, single := range []bool{false, true} {
			for _, stream := range []bool{false, true} {
				for _, tc := range []struct {
					name, mode, speed, tier string
					standard, overridden    bool
					cost                    float64
				}{
					{"forced ultrafast", "force_ultrafast", "", "ultrafast", false, true, 11},
					{"forced priority", "force_fast", "", "priority", false, true, 5},
					{"forced standard billing", "force_fast", "", "priority", true, true, 2},
					{"explicit priority standard billing", "force_fast", "fast", "priority", true, false, 2},
					{"forced downgrade", "force_default", "fast", "default", false, true, 2},
					{"explicit priority", "off", "fast", "priority", true, false, 5},
				} {
					t.Run(fmt.Sprintf("%s/single=%v/stream=%v/%s", service, single, stream, tc.name), func(t *testing.T) {
						ensureChatTestPricingManager(t)
						pm := pricing.GetManager()
						before := pm.GetConfig()
						t.Cleanup(func() { pm.UpdateConfigFromDB(before) })
						rate, ultra := 5.0, 11.0
						pm.UpdateConfigFromDB(pricing.PricingConfig{Models: map[string]pricing.ModelPricing{"B": {InputPrice: 2, Ultrafast: &pricing.PriorityPricing{InputPrice: &ultra}, Priority: &pricing.PriorityPricing{InputPrice: &rate}}}})
						var oauth *codexOAuthStub
						if service == "openai-oauth" {
							oauth = newCodexOAuthStub(t)
						}
						server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
							body, err := io.ReadAll(r.Body)
							if err != nil {
								t.Error(err)
								return
							}
							if tier := gjson.GetBytes(body, "service_tier").String(); tier != tc.tier {
								t.Errorf("sent tier=%q want %q", tier, tc.tier)
							}
							if oauth != nil {
								oauth.mu.Lock()
								oauth.pendingRefreshes++
								oauth.mu.Unlock()
							}
							if stream {
								w.Header().Set("Content-Type", "text/event-stream")
								fmt.Fprint(w, "event: response.created\ndata: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_test\",\"model\":\"B\"}}\n\n")
								fmt.Fprintf(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":%s}\n\n", billingCompletion)
							} else {
								w.Header().Set("Content-Type", "application/json")
								fmt.Fprint(w, billingCompletion)
							}
						}))
						defer server.Close()
						if oauth != nil {
							codexOAuthResponsesEndpoint = server.URL
						}
						target := config.UpstreamConfig{ID: "target", Name: "Target", Index: 0, BaseURL: server.URL, ServiceType: service, Status: "active", APIKeys: []string{"test"}, CodexServiceTierOverride: tc.mode, CodexPriorityStandardBilling: tc.standard}
						if oauth != nil {
							target.OAuthTokens = &config.OAuthTokens{AccessToken: "test-token", AccountID: "test-account"}
						}
						cfg := newTestConfigManagerWithConfig(t, config.Config{Upstream: []config.UpstreamConfig{{ID: "router", Name: "Router", ServiceType: "composite", Status: "active", CompositeMappings: []config.CompositeMapping{{Pattern: "A", TargetPool: "responses", TargetChannelID: "target"}}}}, ResponsesUpstream: []config.UpstreamConfig{target}})
						logs := newTestRequestLogManager(t)
						start := time.Now()
						pending := &requestlog.RequestLog{Status: requestlog.StatusPending, InitialTime: start, Model: "A", ServiceTier: serviceTierForFastMode(tc.speed == "fast"), Endpoint: "/v1/messages"}
						if err := logs.Add(pending); err != nil {
							t.Fatal(err)
						}
						req := types.ClaudeRequest{Model: "A", Speed: tc.speed, Stream: stream, MaxTokens: 128, Messages: []types.ClaudeMessage{{Role: "user", Content: "hi"}}}
						body, err := json.Marshal(req)
						if err != nil {
							t.Fatal(err)
						}
						rec := newCloseNotifyRecorder()
						c, _ := gin.CreateTestContext(rec)
						c.Request = httptest.NewRequest("POST", "/v1/messages", bytes.NewReader(body))
						env := &config.EnvConfig{LogLevel: "error", RequestTimeout: 5000}
						if single {
							handleSingleChannelProxy(c, env, cfg, newTestScheduler(t, cfg), body, req, start, logs, pending.ID, nil, nil, nil, nil, "", "", nil, nil)
						} else {
							ok, failure, _ := tryChannelWithAllKeys(c, env, cfg, &target, body, req, &start, logs, pending.ID, nil, nil, 0, "Target", "", "", nil)
							if !ok || failure != nil {
								t.Fatalf("request failed: ok=%v failure=%+v", ok, failure)
							}
						}
						if oauth != nil {
							oauth.drainQuotaRefreshes(t)
						}
						row, err := logs.GetByID(pending.ID)
						if err != nil {
							t.Fatal(err)
						}
						if row.Price != tc.cost || row.ServiceTier != tc.tier || row.ServiceTierOverridden != tc.overridden || row.HTTPStatus != http.StatusOK {
							t.Fatalf("got price=%v tier=%q overridden=%v status=%d; want price=%v tier=%q overridden=%v", row.Price, row.ServiceTier, row.ServiceTierOverridden, row.HTTPStatus, tc.cost, tc.tier, tc.overridden)
						}
					})
				}
			}
		}
	}
}

package handlers

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/pricing"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

const billingCompletion = `{"id":"resp_test","model":"B","status":"completed","output":[],"usage":{"input_tokens":1000000,"output_tokens":0}}`

func setCompositeTestPricing(t *testing.T, byRequest bool) {
	t.Helper()
	ensureChatTestPricingManager(t)
	pm := pricing.GetManager()
	before := pm.GetConfig()
	t.Cleanup(func() { pm.UpdateConfigFromDB(before) })
	pm.UpdateConfigFromDB(pricing.PricingConfig{PriceByRequestModel: byRequest, Models: map[string]pricing.ModelPricing{"A": {InputPrice: 2}, "B": {InputPrice: 5}}})
}

func billingCompositeConfig(url string, fold bool) config.Config {
	return config.Config{ResponsesUpstream: []config.UpstreamConfig{
		{ID: "router", Name: "Router", ServiceType: "composite", Status: "active", ResponsesWebSocketEnabled: true, CompositeMappings: []config.CompositeMapping{{MatchType: config.CompositeMatchTypeExact, Pattern: "A", TargetModel: "B", TargetPool: config.CompositeTargetPoolResponses, TargetChannelID: "target"}}},
		{ID: "target", Name: "Target", BaseURL: url, ServiceType: "responses", Status: "disabled", APIKeys: []string{"test"}, ResponsesWebSocketEnabled: true, ContinueThinkingEnabled: fold},
	}, ResponsesLoadBalance: "failover"}
}

func assertCompositeBillingLog(t *testing.T, logs *requestlog.Manager, count int, cost float64) {
	t.Helper()
	recent, err := logs.GetRecent(&requestlog.RequestLogFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(recent.Requests) != count {
		t.Fatalf("logs=%d want %d", len(recent.Requests), count)
	}
	for _, row := range recent.Requests {
		if row.Model != "A" || row.ResponseModel != "B" || row.Price != cost || row.Status != requestlog.StatusCompleted {
			t.Fatalf("wrong billing/log: %+v", row)
		}
		hidden, err := logs.GetByIDScoped(row.ID, &requestlog.RequestLogFilter{RedactChannel: true, IncludeMaster: true})
		if err != nil {
			t.Fatal(err)
		}
		if hidden.Model != "A" || hidden.ResponseModel != "" {
			t.Fatalf("mapping exposed: %+v", hidden)
		}
	}
}

func TestCompositeHTTPBillingPreservesClientModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, multi := range []bool{false, true} {
		for _, mode := range []string{"json", "sse", "fold"} {
			for _, byRequest := range []bool{false, true} {
				t.Run(fmt.Sprintf("multi=%v/%s/A=%v", multi, mode, byRequest), func(t *testing.T) {
					setCompositeTestPricing(t, byRequest)
					upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
						body, err := io.ReadAll(r.Body)
						if err != nil {
							t.Error(err)
							return
						}
						if gjson.GetBytes(body, "model").String() != "B" {
							t.Errorf("upstream model: %s", body)
						}
						if mode == "json" {
							w.Header().Set("Content-Type", "application/json")
							fmt.Fprint(w, billingCompletion)
						} else {
							w.Header().Set("Content-Type", "text/event-stream")
							fmt.Fprintf(w, "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":%s}\n\n", billingCompletion)
						}
					}))
					defer upstream.Close()
					cfg := newTestConfigManagerWithConfig(t, billingCompositeConfig(upstream.URL, mode == "fold"))
					logs := newTestRequestLogManager(t)
					rec, c, body, req := compositeRoutingRequest(t, "A", nil)
					if mode != "json" {
						body = []byte(`{"model":"A","stream":true,"input":[]}`)
						req.Stream = true
					}
					start := time.Now()
					id := addPendingLogForTest(t, logs, start, "/v1/responses", "responses", "A", req.Stream, 0, "Router")
					env := &config.EnvConfig{LogLevel: "error", RequestTimeout: 5000}
					sessions := session.NewSessionManager(24*time.Hour, 100, 100000)
					sch := newTestScheduler(t, cfg)
					if multi {
						handleMultiChannelResponses(c, env, cfg, sch, sessions, body, req, "test", "", nil, "", "", false, start, logs, id, nil, nil, nil, nil, nil)
					} else {
						handleSingleChannelResponses(c, env, cfg, sch, sessions, body, req, start, logs, id, nil, nil, nil, nil, "test", "", nil, nil, "", false)
					}
					if rec.Code != 200 {
						t.Fatalf("HTTP %d: %s", rec.Code, rec.Body.String())
					}
					cost := 5.0
					if byRequest {
						cost = 2
					}
					assertCompositeBillingLog(t, logs, 1, cost)
				})
			}
		}
	}
}

func TestCompositeWebSocketBillingPreservesClientModel(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, mode := range []string{"composite", "assigned", "assigned-fold"} {
		for _, byRequest := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/A=%v", mode, byRequest), func(t *testing.T) {
				setCompositeTestPricing(t, byRequest)
				upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					conn, err := relayTestUpgrader.Upgrade(w, r, nil)
					if err != nil {
						return
					}
					defer conn.Close()
					for {
						_, body, err := conn.ReadMessage()
						if err != nil {
							return
						}
						if gjson.GetBytes(body, "model").String() != "B" {
							t.Errorf("upstream model: %s", body)
						}
						if err := conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":`+billingCompletion+`}`)); err != nil {
							return
						}
					}
				}))
				defer upstream.Close()
				cfg := newTestConfigManagerWithConfig(t, billingCompositeConfig(upstream.URL, mode == "assigned-fold"))
				logs := newTestRequestLogManager(t)
				handler := ResponsesWebSocketHandler(nil, cfg, newTestScheduler(t, cfg), logs, nil, nil, nil, nil, nil)
				done := make(chan struct{})
				router := gin.New()
				router.GET("/v1/responses", func(c *gin.Context) {
					defer close(done)
					if mode != "composite" {
						c.Set(middleware.ContextKeyValidatedKey, &apikey.ValidatedKey{ModelAssignments: []apikey.ModelAssignment{{Pool: "responses", Model: "other", ChannelID: "target"}}})
					}
					handler(c)
				})
				bridge := httptest.NewServer(router)
				defer bridge.Close()
				client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(bridge.URL, "http")+"/v1/responses", nil)
				if err != nil {
					t.Fatal(err)
				}
				defer client.Close()
				if err := client.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
					t.Fatal(err)
				}
				// First frame exercises buffered replay; the second exercises the connected relay.
				for i := 0; i < 2; i++ {
					if err := client.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.create","model":"A","input":[]}`)); err != nil {
						t.Fatal(err)
					}
					for {
						_, payload, err := client.ReadMessage()
						if err != nil {
							t.Fatal(err)
						}
						kind := gjson.GetBytes(payload, "type").String()
						if kind == "error" {
							t.Fatalf("proxy error: %s", payload)
						}
						if kind == "response.completed" {
							break
						}
					}
				}
				if err := client.Close(); err != nil {
					t.Fatal(err)
				}
				select {
				case <-done:
				case <-time.After(10 * time.Second):
					t.Fatal("WebSocket handler did not exit")
				}
				cost := 5.0
				if byRequest {
					cost = 2
				}
				assertCompositeBillingLog(t, logs, 2, cost)
			})
		}
	}
}

package handlers

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/continuethinking"
	"github.com/JillVernus/cc-bridge/internal/database"
	"github.com/JillVernus/cc-bridge/internal/pricing"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/types"
	"github.com/JillVernus/cc-bridge/internal/utils"
	"github.com/gin-gonic/gin"
)

func TestBillingModelPolicyAPIAndCosts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ensureChatTestPricingManager(t)
	pm := pricing.GetManager()
	before := pm.GetConfig()
	db, err := database.New(database.Config{Type: database.DialectSQLite, URL: filepath.Join(t.TempDir(), "policy.db")})
	if err != nil {
		t.Fatal(err)
	}
	if err := database.RunMigrations(db); err != nil {
		t.Fatal(err)
	}
	pm.SetDBStorage(pricing.NewDBPricingStorage(db, time.Second))
	t.Cleanup(func() {
		pm.SetDBStorage(nil)
		pm.UpdateConfigFromDB(before)
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := pm.UpdateConfig(pricing.PricingConfig{Models: map[string]pricing.ModelPricing{"A": {InputPrice: 2}, "B": {InputPrice: 5}}}); err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.PUT("/policy", SetPricingModelPolicy())
	for _, tc := range []struct {
		body     string
		status   int
		wantCost float64
		target   bool
	}{
		{`{}`, 400, 5, true},
		{`{"priceByRequestModel":"yes"}`, 400, 5, true},
		{`{"priceByRequestModel":true}`, 200, 2, false},
		{`{"priceByRequestModel":false}`, 200, 5, true},
	} {
		req := httptest.NewRequest(http.MethodPut, "/policy", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Fatalf("%s: %d %s", tc.body, rec.Code, rec.Body.String())
		}
		record := &requestlog.RequestLog{}
		applyChatPricing(record, "A", &config.UpstreamConfig{}, &chatUsageMetrics{ResponseModel: "B", InputTokens: 1000000})
		if record.Price != tc.wantCost || record.PricedByTargetModel != tc.target {
			t.Fatalf("chat cost/flag: %+v", record)
		}
		cost := computeContinueThinkingCost(&config.UpstreamConfig{}, &types.ResponsesRequest{Model: "A"}, continuethinking.RoundUsage{ResponseModel: "B"}, utils.OpenAIInputTokenBreakdown{InputTokens: 1000000}, "")
		manager := newTestRequestLogManager(t)
		tracker := newResponsesWebSocketLogTracker(nil, nil, manager, &config.UpstreamConfig{ServiceType: "responses"}, nil, nil)
		tracker.observeClientMessage([]byte(`{"type":"response.create","model":"A","input":[]}`), "A", false)
		tracker.observeUpstreamMessage([]byte(`{"type":"response.completed","response":{"id":"test","model":"B","output":[],"usage":{"input_tokens":1000000,"output_tokens":0}}}`))
		log, err := manager.GetByID(tracker.requestLogID)
		if err != nil {
			t.Fatal(err)
		}
		if log.Price != tc.wantCost || log.PricedByTargetModel != tc.target {
			t.Fatalf("websocket cost/flag: %+v", log)
		}
		if cost.TotalCost != tc.wantCost {
			t.Fatalf("continuation cost: %+v", cost)
		}
	}
}

func TestPriorityBillingUsesSelectedModelAndStandardFallback(t *testing.T) {
	ensureChatTestPricingManager(t)
	pm := pricing.GetManager()
	before := pm.GetConfig()
	t.Cleanup(func() { pm.UpdateConfigFromDB(before) })
	rate := 9.0
	for _, tc := range []struct {
		name      string
		byRequest bool
		priority  *pricing.PriorityPricing
		want      float64
		standard  bool
	}{
		{"B priority", false, &pricing.PriorityPricing{InputPrice: &rate}, 9, false},
		{"A without priority", true, &pricing.PriorityPricing{InputPrice: &rate}, 2, false},
		{"B without priority", false, nil, 5, false},
		{"forced B standard", false, &pricing.PriorityPricing{InputPrice: &rate}, 5, true},
		{"forced A standard", true, &pricing.PriorityPricing{InputPrice: &rate}, 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pm.UpdateConfigFromDB(pricing.PricingConfig{PriceByRequestModel: tc.byRequest, Models: map[string]pricing.ModelPricing{"A": {InputPrice: 2}, "B": {InputPrice: 5, Priority: tc.priority}}})
			upstream := &config.UpstreamConfig{ServiceType: "responses", CodexServiceTierOverride: config.CodexServiceTierOverrideForceFast, CodexPriorityStandardBilling: tc.standard}
			cost := computeContinueThinkingCost(upstream, &types.ResponsesRequest{Model: "A"}, continuethinking.RoundUsage{ResponseModel: "B"}, utils.OpenAIInputTokenBreakdown{InputTokens: 1000000}, "priority")
			if cost.TotalCost != tc.want {
				t.Fatalf("continuation = %v want %v", cost.TotalCost, tc.want)
			}
			manager := newTestRequestLogManager(t)
			tracker := newResponsesWebSocketLogTracker(nil, nil, manager, upstream, nil, nil)
			tracker.observeClientMessage([]byte(`{"type":"response.create","model":"A","service_tier":"priority","input":[]}`), "A", false)
			tracker.observeUpstreamMessage([]byte(`{"type":"response.completed","response":{"id":"test","model":"B","output":[],"usage":{"input_tokens":1000000,"output_tokens":0}}}`))
			record, err := manager.GetByID(tracker.requestLogID)
			if err != nil {
				t.Fatal(err)
			}
			if record.ServiceTier != "priority" {
				t.Fatalf("actual service tier lost: %q", record.ServiceTier)
			}
			if record.Price != tc.want {
				t.Fatalf("websocket = %v want %v", record.Price, tc.want)
			}
		})
	}
}

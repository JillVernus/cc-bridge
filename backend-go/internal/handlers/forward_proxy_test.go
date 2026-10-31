package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/JillVernus/cc-bridge/internal/forwardproxy"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/quota"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/gin-gonic/gin"
)

type forwardProxyConfigResponse struct {
	Enabled             bool                                         `json:"enabled"`
	InterceptDomains    []string                                     `json:"interceptDomains"`
	DomainAliases       map[string]string                            `json:"domainAliases"`
	CodexAccountAliases map[string]string                            `json:"codexAccountAliases"`
	XInitiatorOverride  forwardproxy.XInitiatorOverrideConfig        `json:"xInitiatorOverride"`
	Runtime             forwardproxy.XInitiatorOverrideRuntimeStatus `json:"xInitiatorOverrideRuntime"`
	Running             bool                                         `json:"running"`
	Port                int                                          `json:"port"`
	Message             string                                       `json:"message"`
}

func TestForwardProxyConfig_GetDefaults(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("nil server response includes x-initiator defaults", func(t *testing.T) {
		r := gin.New()
		r.GET("/forward-proxy", GetForwardProxyConfig(nil))

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/forward-proxy", nil)
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d body=%s", w.Code, w.Body.String())
		}

		var resp forwardProxyConfigResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("failed to decode response: %v", err)
		}

		if resp.XInitiatorOverride.Mode != forwardproxy.XInitiatorOverrideModeFixedWindow {
			t.Fatalf("expected default mode %q, got %q", forwardproxy.XInitiatorOverrideModeFixedWindow, resp.XInitiatorOverride.Mode)
		}
		if resp.XInitiatorOverride.DurationSeconds != 300 {
			t.Fatalf("expected default durationSeconds 300, got %d", resp.XInitiatorOverride.DurationSeconds)
		}
		if resp.XInitiatorOverride.OverrideTimes != 1 {
			t.Fatalf("expected default overrideTimes 1, got %d", resp.XInitiatorOverride.OverrideTimes)
		}
		if resp.XInitiatorOverride.TotalCost != 1 {
			t.Fatalf("expected default totalCost 1, got %v", resp.XInitiatorOverride.TotalCost)
		}
	})

	t.Run("persisted cost config missing totalCost is normalized", func(t *testing.T) {
		fpServer := newTestForwardProxyServer(t, `{
			"enabled": true,
			"interceptDomains": ["api.example.com"],
			"domainAliases": {},
			"xInitiatorOverride": {
				"enabled": true,
				"mode": "windowed_cost",
				"durationSeconds": 120
			}
		}`)

		r := gin.New()
		r.GET("/forward-proxy", GetForwardProxyConfig(fpServer))

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/forward-proxy", nil)
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d body=%s", w.Code, w.Body.String())
		}

		var resp forwardProxyConfigResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("failed to decode response: %v", err)
		}

		if resp.XInitiatorOverride.Mode != forwardproxy.XInitiatorOverrideModeWindowedCost {
			t.Fatalf("expected mode %q, got %q", forwardproxy.XInitiatorOverrideModeWindowedCost, resp.XInitiatorOverride.Mode)
		}
		if resp.XInitiatorOverride.DurationSeconds != 120 {
			t.Fatalf("expected durationSeconds 120, got %d", resp.XInitiatorOverride.DurationSeconds)
		}
		if resp.XInitiatorOverride.TotalCost != 1 {
			t.Fatalf("expected normalized totalCost 1, got %v", resp.XInitiatorOverride.TotalCost)
		}
	})
}

func TestForwardProxyConfig_UpdateReturnsDefaults(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fpServer := newTestForwardProxyServer(t, "")

	r := gin.New()
	r.PUT("/forward-proxy", UpdateForwardProxyConfig(fpServer))

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/forward-proxy", strings.NewReader(`{"enabled":true}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d body=%s", w.Code, w.Body.String())
	}

	var resp forwardProxyConfigResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if resp.XInitiatorOverride.Mode != forwardproxy.XInitiatorOverrideModeFixedWindow {
		t.Fatalf("expected default mode %q, got %q", forwardproxy.XInitiatorOverrideModeFixedWindow, resp.XInitiatorOverride.Mode)
	}
	if resp.XInitiatorOverride.DurationSeconds != 300 {
		t.Fatalf("expected default durationSeconds 300, got %d", resp.XInitiatorOverride.DurationSeconds)
	}
	if resp.XInitiatorOverride.OverrideTimes != 1 {
		t.Fatalf("expected default overrideTimes 1, got %d", resp.XInitiatorOverride.OverrideTimes)
	}
	if resp.XInitiatorOverride.TotalCost != 1 {
		t.Fatalf("expected default totalCost 1, got %v", resp.XInitiatorOverride.TotalCost)
	}
}

func TestForwardProxyConfig_UpdateRejectsInvalidXInitiatorOverride(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name      string
		body      string
		wantError string
	}{
		{
			name: "windowed quota with zero override times returns bad request",
			body: `{
				"xInitiatorOverride": {
					"enabled": true,
					"mode": "windowed_quota",
					"durationSeconds": 300,
					"overrideTimes": 0
				}
			}`,
			wantError: "overrideTimes",
		},
		{
			name: "invalid mode returns bad request",
			body: `{
				"xInitiatorOverride": {
					"enabled": true,
					"mode": "not_a_mode",
					"durationSeconds": 300,
					"overrideTimes": 1
				}
			}`,
			wantError: "mode",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fpServer := newTestForwardProxyServer(t, "")

			r := gin.New()
			r.PUT("/forward-proxy", UpdateForwardProxyConfig(fpServer))

			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPut, "/forward-proxy", strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")
			r.ServeHTTP(w, req)

			if w.Code != http.StatusBadRequest {
				t.Fatalf("expected status 400, got %d body=%s", w.Code, w.Body.String())
			}
			if !strings.Contains(w.Body.String(), tt.wantError) {
				t.Fatalf("expected error body to mention %q, got %s", tt.wantError, w.Body.String())
			}
		})
	}
}

func TestForwardProxyConfig_RuntimeStatusDomains(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("get response returns windowed cost runtime status domain details", func(t *testing.T) {
		fpServer := newTestForwardProxyServer(t, "")
		current := time.Date(2026, 3, 29, 12, 0, 0, 0, time.UTC)
		if err := fpServer.UpdateConfig(forwardproxy.Config{
			Enabled:          true,
			InterceptDomains: []string{"api.a.com", "api.b.com"},
			DomainAliases: map[string]string{
				"api.b.com": "Beta API",
			},
			XInitiatorOverride: forwardproxy.XInitiatorOverrideConfig{
				Enabled:         true,
				Mode:            forwardproxy.XInitiatorOverrideModeWindowedCost,
				DurationSeconds: 300,
				TotalCost:       2.5,
			},
		}); err != nil {
			t.Fatalf("failed to update config: %v", err)
		}
		setForwardProxyServerNow(t, fpServer, func() time.Time { return current })
		setForwardProxyServerCostState(t, fpServer, current)

		r := gin.New()
		r.GET("/forward-proxy", GetForwardProxyConfig(fpServer))

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/forward-proxy", nil)
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d body=%s", w.Code, w.Body.String())
		}

		var resp forwardProxyConfigResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("failed to decode response: %v", err)
		}

		assertWindowedCostRuntimeStatus(t, resp.Runtime)
		assertRuntimeStatusCostPayload(t, w.Body.Bytes())
	})

	t.Run("update response returns runtime status snapshot fields", func(t *testing.T) {
		fpServer := newTestForwardProxyServer(t, "")

		r := gin.New()
		r.PUT("/forward-proxy", UpdateForwardProxyConfig(fpServer))

		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPut, "/forward-proxy", strings.NewReader(`{
			"enabled": true,
			"interceptDomains": ["api.a.com", "api.b.com"],
			"domainAliases": {"api.b.com": "Beta API"},
			"xInitiatorOverride": {
				"enabled": true,
				"mode": "windowed_cost",
				"durationSeconds": 300,
				"totalCost": 2.5
			}
		}`))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d body=%s", w.Code, w.Body.String())
		}

		var resp forwardProxyConfigResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("failed to decode response: %v", err)
		}

		if len(resp.Runtime.Domains) != 0 {
			t.Fatalf("expected update to reset runtime domain state, got %#v", resp.Runtime.Domains)
		}
		if resp.Runtime.Mode != resp.XInitiatorOverride.Mode {
			t.Fatalf("expected runtime mode to match config mode, got runtime=%q config=%q", resp.Runtime.Mode, resp.XInitiatorOverride.Mode)
		}
		if resp.XInitiatorOverride.TotalCost != 2.5 {
			t.Fatalf("expected update response totalCost 2.5, got %v", resp.XInitiatorOverride.TotalCost)
		}
	})
}

func setForwardProxyServerNow(t *testing.T, server *forwardproxy.Server, now func() time.Time) {
	t.Helper()
	setUnexportedField(t, server, "now", now)
}

func setForwardProxyServerQuotaState(t *testing.T, server *forwardproxy.Server, current time.Time) {
	t.Helper()

	serverValue := reflect.ValueOf(server).Elem()
	quotaStateField := serverValue.FieldByName("xInitiatorQuotaDomainState")
	stateType := quotaStateField.Type().Elem()
	quotaStateMap := reflect.MakeMap(quotaStateField.Type())
	makeState := func(expiresAt time.Time, remainingOverrides int, totalOverrides int) reflect.Value {
		state := reflect.New(stateType).Elem()
		setReflectValue(state.FieldByName("expiresAt"), reflect.ValueOf(expiresAt))
		setReflectValue(state.FieldByName("remainingOverrides"), reflect.ValueOf(remainingOverrides))
		setReflectValue(state.FieldByName("totalOverrides"), reflect.ValueOf(totalOverrides))
		return state
	}
	quotaStateMap.SetMapIndex(reflect.ValueOf("api.a.com"), makeState(current.Add(21*time.Second), 2, 3))
	quotaStateMap.SetMapIndex(reflect.ValueOf("api.b.com"), makeState(current.Add(9*time.Second), 1, 3))
	quotaStateMap.SetMapIndex(reflect.ValueOf("api.c.com"), makeState(current.Add(-5*time.Second), 3, 3))
	setUnexportedField(t, server, "xInitiatorQuotaDomainState", quotaStateMap.Interface())
}

func setForwardProxyServerCostState(t *testing.T, server *forwardproxy.Server, current time.Time) {
	t.Helper()

	serverValue := reflect.ValueOf(server).Elem()
	costStateField := serverValue.FieldByName("xInitiatorCostDomainState")
	stateType := costStateField.Type().Elem()
	costStateMap := reflect.MakeMap(costStateField.Type())
	makeState := func(expiresAt time.Time, accumulatedCost float64, budgetCost float64) reflect.Value {
		state := reflect.New(stateType).Elem()
		setReflectValue(state.FieldByName("expiresAt"), reflect.ValueOf(expiresAt))
		setReflectValue(state.FieldByName("accumulatedCost"), reflect.ValueOf(accumulatedCost))
		setReflectValue(state.FieldByName("budgetCost"), reflect.ValueOf(budgetCost))
		return state
	}
	costStateMap.SetMapIndex(reflect.ValueOf("api.a.com"), makeState(current.Add(21*time.Second), 1.3, 2.5))
	costStateMap.SetMapIndex(reflect.ValueOf("api.b.com"), makeState(current.Add(9*time.Second), 1.84, 2.0))
	costStateMap.SetMapIndex(reflect.ValueOf("api.c.com"), makeState(current.Add(-5*time.Second), 0.4, 2.0))
	setUnexportedField(t, server, "xInitiatorCostDomainState", costStateMap.Interface())
}

func setUnexportedField(t *testing.T, target any, fieldName string, value any) {
	t.Helper()

	v := reflect.ValueOf(target).Elem().FieldByName(fieldName)
	if !v.IsValid() {
		t.Fatalf("missing field %q", fieldName)
	}
	setReflectValue(v, reflect.ValueOf(value))
}

func setReflectValue(field reflect.Value, value reflect.Value) {
	reflect.NewAt(field.Type(), unsafe.Pointer(field.UnsafeAddr())).Elem().Set(value)
}

func assertWindowedCostRuntimeStatus(t *testing.T, status forwardproxy.XInitiatorOverrideRuntimeStatus) {
	t.Helper()

	if status.ActiveDomains != 2 {
		t.Fatalf("expected 2 active domains, got %d", status.ActiveDomains)
	}
	if status.NearestRemainingSeconds != 9 {
		t.Fatalf("expected nearest remaining 9 seconds, got %d", status.NearestRemainingSeconds)
	}
	if len(status.Domains) != 2 {
		t.Fatalf("expected 2 runtime domains, got %d", len(status.Domains))
	}
	if status.Domains[0].Domain != "api.b.com" {
		t.Fatalf("expected nearest-expiry domain first, got %q", status.Domains[0].Domain)
	}
	if status.Domains[0].DisplayName != "Beta API" {
		t.Fatalf("expected aliased display name, got %q", status.Domains[0].DisplayName)
	}
	if status.Domains[0].RemainingOverrides != nil || status.Domains[0].TotalOverrides != nil {
		t.Fatalf("expected windowed_cost not to expose override counts")
	}
}

func assertRuntimeStatusCostPayload(t *testing.T, body []byte) {
	t.Helper()

	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("failed to decode raw response payload: %v", err)
	}

	runtimePayload, ok := payload["xInitiatorOverrideRuntime"].(map[string]any)
	if !ok {
		t.Fatalf("expected xInitiatorOverrideRuntime object, got %#v", payload["xInitiatorOverrideRuntime"])
	}
	domains, ok := runtimePayload["domains"].([]any)
	if !ok {
		t.Fatalf("expected runtime domains array, got %#v", runtimePayload["domains"])
	}
	if len(domains) != 2 {
		t.Fatalf("expected 2 runtime domains in raw payload, got %d", len(domains))
	}

	firstDomain, ok := domains[0].(map[string]any)
	if !ok {
		t.Fatalf("expected first runtime domain object, got %#v", domains[0])
	}
	if got := firstDomain["domain"]; got != "api.b.com" {
		t.Fatalf("expected first raw runtime domain api.b.com, got %#v", got)
	}
	if got := firstDomain["displayName"]; got != "Beta API" {
		t.Fatalf("expected first raw displayName Beta API, got %#v", got)
	}
	if got := firstDomain["accumulatedCost"]; got != 1.84 {
		t.Fatalf("expected first raw accumulatedCost 1.84, got %#v", got)
	}
	if got := firstDomain["budgetCost"]; got != 2.0 {
		t.Fatalf("expected first raw budgetCost 2.0, got %#v", got)
	}

	secondDomain, ok := domains[1].(map[string]any)
	if !ok {
		t.Fatalf("expected second runtime domain object, got %#v", domains[1])
	}
	if got := secondDomain["accumulatedCost"]; got != 1.3 {
		t.Fatalf("expected second raw accumulatedCost 1.3, got %#v", got)
	}
	if got := secondDomain["budgetCost"]; got != 2.5 {
		t.Fatalf("expected second raw budgetCost 2.5, got %#v", got)
	}
}

func TestGetForwardProxyCodexUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)

	type codexUsageResponse struct {
		Accounts []forwardproxy.InterceptedCodexQuota `json:"accounts"`
		Running  bool                                 `json:"running"`
	}

	get := func(t *testing.T, server *forwardproxy.Server) codexUsageResponse {
		t.Helper()

		r := gin.New()
		r.GET("/forward-proxy/codex-usage", GetForwardProxyCodexUsage(server, nil))

		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/forward-proxy/codex-usage", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
		}

		var resp codexUsageResponse
		if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
			t.Fatalf("failed to decode response: %v", err)
		}
		return resp
	}

	t.Run("no forward proxy", func(t *testing.T) {
		resp := get(t, nil)
		if resp.Running {
			t.Fatal("expected running=false without a forward proxy")
		}
		// An empty array, never null: the UI renders the list without a nil guard.
		if resp.Accounts == nil || len(resp.Accounts) != 0 {
			t.Fatalf("expected an empty account list, got %#v", resp.Accounts)
		}
	})

	t.Run("no traffic observed yet", func(t *testing.T) {
		resp := get(t, newTestForwardProxyServer(t, ""))
		if resp.Accounts == nil || len(resp.Accounts) != 0 {
			t.Fatalf("expected an empty account list, got %#v", resp.Accounts)
		}
	})

	t.Run("observed accounts newest first", func(t *testing.T) {
		fpServer := newTestForwardProxyServer(t, "")
		older := time.Now().Add(-10 * time.Minute)
		newer := time.Now().Add(-1 * time.Minute)
		setUnexportedField(t, fpServer, "codexQuota", map[string]forwardproxy.InterceptedCodexQuota{
			"acct-older": {
				AccountID:       "acct-older",
				MaskedAccountID: "acct-old...lder",
				PlanType:        "plus",
				Domain:          "chatgpt.com",
				Source:          "headers",
				Quota: &quota.CodexQuotaInfo{
					PrimaryUsedPercent:     12,
					PrimaryWindowMinutes:   300,
					SecondaryUsedPercent:   34,
					SecondaryWindowMinutes: 10080,
					UpdatedAt:              older,
				},
				UpdatedAt: older,
			},
			"acct-newer": {
				AccountID:       "acct-newer",
				MaskedAccountID: "acct-new...ewer",
				PlanType:        "team",
				Domain:          "chatgpt.com",
				Source:          "websocket",
				Quota: &quota.CodexQuotaInfo{
					PrimaryUsedPercent:     56,
					PrimaryWindowMinutes:   300,
					SecondaryUsedPercent:   78,
					SecondaryWindowMinutes: 10080,
					UpdatedAt:              newer,
				},
				UpdatedAt: newer,
			},
		})

		resp := get(t, fpServer)
		if len(resp.Accounts) != 2 {
			t.Fatalf("expected 2 accounts, got %d", len(resp.Accounts))
		}
		if resp.Accounts[0].AccountID != "acct-newer" {
			t.Fatalf("expected the newest account first, got %q", resp.Accounts[0].AccountID)
		}
		if resp.Accounts[0].PlanType != "team" || resp.Accounts[0].Source != "websocket" {
			t.Fatalf("unexpected first account: %#v", resp.Accounts[0])
		}
		if resp.Accounts[0].Quota == nil || resp.Accounts[0].Quota.PrimaryUsedPercent != 56 {
			t.Fatalf("expected the primary window percentage to survive the round trip: %#v", resp.Accounts[0].Quota)
		}
		if resp.Accounts[0].Quota.SecondaryWindowMinutes != 10080 {
			t.Fatalf("expected the weekly window length to survive the round trip: %#v", resp.Accounts[0].Quota)
		}
		if resp.Accounts[1].AccountID != "acct-older" {
			t.Fatalf("expected the older account second, got %q", resp.Accounts[1].AccountID)
		}
	})
}

func newTestForwardProxyServer(t *testing.T, persistedConfig string) *forwardproxy.Server {
	t.Helper()

	baseDir := t.TempDir()
	certDir := filepath.Join(baseDir, "certs")
	configDir := filepath.Join(baseDir, "config")

	if persistedConfig != "" {
		if err := os.MkdirAll(configDir, 0o755); err != nil {
			t.Fatalf("failed to create config dir: %v", err)
		}
		configPath := filepath.Join(configDir, "forward-proxy.json")
		if err := os.WriteFile(configPath, []byte(persistedConfig), 0o644); err != nil {
			t.Fatalf("failed to write persisted config: %v", err)
		}
	}

	fpServer, err := forwardproxy.NewServer(forwardproxy.ServerConfig{
		Port:        8443,
		BindAddress: "127.0.0.1",
		CertDir:     certDir,
		ConfigDir:   configDir,
	})
	if err != nil {
		t.Fatalf("failed to create forward proxy server: %v", err)
	}

	return fpServer
}

func TestForwardProxyCodexAccountAliases(t *testing.T) {
	gin.SetMode(gin.TestMode)

	fpServer := newTestForwardProxyServer(t, "")
	accountID := "00000000-0000-4000-8000-000000000001"
	setUnexportedField(t, fpServer, "codexQuota", map[string]forwardproxy.InterceptedCodexQuota{
		accountID: {
			AccountID:       accountID,
			MaskedAccountID: "00000000...0001",
			PlanType:        "team",
			Quota:           &quota.CodexQuotaInfo{PrimaryUsedPercent: 12, SecondaryUsedPercent: 34},
			UpdatedAt:       time.Now(),
		},
	})

	r := gin.New()
	r.PUT("/forward-proxy", UpdateForwardProxyConfig(fpServer))
	r.GET("/forward-proxy/codex-usage", GetForwardProxyCodexUsage(fpServer, nil))

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPut, "/forward-proxy",
		strings.NewReader(`{"codexAccountAliases":{"`+accountID+`":"Company"}}`))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 from the config update, got %d: %s", w.Code, w.Body.String())
	}

	var saved forwardProxyConfigResponse
	if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil {
		t.Fatalf("failed to decode config response: %v", err)
	}
	if saved.CodexAccountAliases[accountID] != "Company" {
		t.Fatalf("expected the alias in the config response, got %#v", saved.CodexAccountAliases)
	}

	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/forward-proxy/codex-usage", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200 from the usage endpoint, got %d: %s", w.Code, w.Body.String())
	}

	var usage struct {
		Accounts []forwardproxy.InterceptedCodexQuota `json:"accounts"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &usage); err != nil {
		t.Fatalf("failed to decode usage response: %v", err)
	}
	if len(usage.Accounts) != 1 {
		t.Fatalf("expected 1 account, got %d", len(usage.Accounts))
	}
	if usage.Accounts[0].Alias != "Company" {
		t.Fatalf("expected the usage entry to carry the alias, got %#v", usage.Accounts[0])
	}
	// The alias labels the account; it must not replace what identifies it.
	if usage.Accounts[0].MaskedAccountID != "00000000...0001" || usage.Accounts[0].PlanType != "team" {
		t.Fatalf("unexpected account identity: %#v", usage.Accounts[0])
	}
}

func TestHideForwardProxySubscriptionAccount(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	manager, err := requestlog.NewManagerWithDB(fixture.db, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := manager.Close(); err != nil {
			t.Error(err)
		}
	})
	group := fixture.router.Group("/api/forward-proxy")
	group.Use(middleware.RequireAdminWebAuth(fixture.svc), middleware.RequireCSRF(fixture.svc))
	group.POST("/subscription-quota/hide", HideForwardProxySubscriptionAccount(manager))
	group.GET("/codex-usage", GetForwardProxyCodexUsage(nil, manager))
	adminCookie, adminCSRF, _ := loginViaHandler(t, fixture, "admin", "admin-password")
	userCookie, userCSRF, _ := loginViaHandler(t, fixture, "user", "user-password")
	valid := gin.H{"provider": "claude", "accountId": "org-1"}
	for _, tt := range []struct {
		name   string
		cookie *http.Cookie
		csrf   string
		body   any
		status int
	}{
		{"anonymous", nil, "", valid, http.StatusUnauthorized},
		{"user", userCookie, userCSRF, valid, http.StatusForbidden},
		{"missing csrf", adminCookie, "", valid, http.StatusForbidden},
		{"invalid provider", adminCookie, adminCSRF, gin.H{"provider": "other", "accountId": "org-1"}, http.StatusBadRequest},
		{"blank identity", adminCookie, adminCSRF, gin.H{"provider": "claude", "accountId": " "}, http.StatusBadRequest},
		{"long identity", adminCookie, adminCSRF, gin.H{"provider": "claude", "accountId": strings.Repeat("x", 257)}, http.StatusBadRequest},
		{"admin", adminCookie, adminCSRF, valid, http.StatusOK},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w := performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/forward-proxy/subscription-quota/hide", tt.body, tt.cookie, tt.csrf)
			if w.Code != tt.status {
				t.Fatalf("status=%d want=%d body=%s", w.Code, tt.status, w.Body.String())
			}
		})
	}
	w := performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/forward-proxy/codex-usage", nil, adminCookie, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"claude:org-1"`) {
		t.Fatalf("refresh lost hidden account: %d %s", w.Code, w.Body.String())
	}
}

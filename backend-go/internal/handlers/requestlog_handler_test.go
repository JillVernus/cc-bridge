package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
)

type fakeRequestLogScopeResolver struct {
	owned map[string][]int64
	admin []int64
}

func (r fakeRequestLogScopeResolver) OwnedAPIKeyIDs(ctx context.Context, userID string) ([]int64, error) {
	_ = ctx
	return append([]int64(nil), r.owned[userID]...), nil
}

func (r fakeRequestLogScopeResolver) AdminOwnedAPIKeyIDs(ctx context.Context) ([]int64, error) {
	_ = ctx
	return append([]int64(nil), r.admin...), nil
}

func newRequestLogHandlerScopeTest(t *testing.T) (*RequestLogHandler, *requestlog.Manager) {
	t.Helper()

	dbPath := filepath.Join(t.TempDir(), "request_logs.db")
	mgr, err := requestlog.NewManager(dbPath)
	if err != nil {
		t.Fatalf("failed to create request log manager: %v", err)
	}
	t.Cleanup(func() {
		_ = mgr.Close()
	})

	resolver := fakeRequestLogScopeResolver{
		owned: map[string][]int64{
			"user-1":  {101},
			"user-2":  {202},
			"admin-1": {303},
		},
		admin: []int64{303},
	}
	return NewRequestLogHandlerWithScopeResolver(mgr, resolver), mgr
}

func addRequestLogHandlerTestLog(t *testing.T, mgr *requestlog.Manager, record *requestlog.RequestLog) {
	t.Helper()
	if record.Status == "" {
		record.Status = requestlog.StatusCompleted
	}
	if record.InitialTime.IsZero() {
		record.InitialTime = time.Now().UTC()
	}
	if !record.CompleteTime.IsZero() || record.Status == requestlog.StatusPending {
		// keep caller-provided value
	} else {
		record.CompleteTime = record.InitialTime
	}
	if record.Type == "" {
		record.Type = "claude"
	}
	if record.ProviderName == "" {
		record.ProviderName = "messages-primary"
	}
	if record.Model == "" {
		record.Model = "claude-sonnet"
	}
	if record.HTTPStatus == 0 {
		record.HTTPStatus = http.StatusOK
	}
	if record.ChannelID == 0 && record.ChannelName == "" {
		record.ChannelID = 1
	}
	if record.ChannelName == "" {
		record.ChannelName = "messages-primary"
	}
	if record.Endpoint == "" {
		record.Endpoint = "/v1/messages"
	}
	if err := mgr.Add(record); err != nil {
		t.Fatalf("failed to add request log: %v", err)
	}
}

func performRequestLogHandlerRequest(handler *RequestLogHandler, current webauth.CurrentUser, method, path string, body any) *httptest.ResponseRecorder {
	router := gin.New()
	router.Use(func(c *gin.Context) {
		if current.ID != "" {
			c.Set(middleware.ContextKeyWebUserID, current.ID)
			c.Set(middleware.ContextKeyWebUsername, current.Username)
			c.Set(middleware.ContextKeyWebUserRole, current.Role)
			c.Set(middleware.ContextKeyWebUser, current)
		}
		c.Next()
	})
	router.GET("/api/logs", handler.GetLogs)
	router.GET("/api/logs/stats", handler.GetStats)
	router.GET("/api/logs/stats/daily", handler.GetDailyStats)
	router.GET("/api/logs/stats/history", handler.GetStatsHistory)
	router.GET("/api/logs/providers/stats/history", handler.GetProviderStatsHistory)
	router.GET("/api/logs/channels/:id/stats/history", handler.GetChannelStatsHistory)
	router.GET("/api/logs/sessions/active", handler.GetActiveSessions)
	router.GET("/api/logs/:id", handler.GetLogByID)
	router.DELETE("/api/logs", handler.ClearLogs)
	router.POST("/api/logs/cleanup", handler.CleanupLogs)
	router.GET("/api/logs/:id/debug", handler.GetDebugLog)
	router.DELETE("/api/logs/debug", handler.PurgeDebugLogs)
	router.DELETE("/api/logs/debug/headers", handler.PurgeDebugLogHeaders)
	router.GET("/api/logs/debug/stats", handler.GetDebugLogStats)
	router.POST("/api/logs/hooks/anthropic", handler.IngestAnthropicHookLog)

	var reader *bytes.Reader
	if body == nil {
		reader = bytes.NewReader(nil)
	} else {
		data, _ := json.Marshal(body)
		reader = bytes.NewReader(data)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	return rec
}

func TestRequestLogHandlerUserSeesOnlyOwnLogsWithChannelRedacted(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler, mgr := newRequestLogHandlerScopeTest(t)

	userKey := int64(101)
	otherKey := int64(202)
	now := time.Now().UTC()
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "owned", InitialTime: now, APIKeyID: &userKey})
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "other", InitialTime: now.Add(time.Second), APIKeyID: &otherKey})

	rec := performRequestLogHandlerRequest(handler, webauth.CurrentUser{ID: "user-1", Username: "user", Role: webauth.RoleUser}, http.MethodGet, "/api/logs", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	requests := payload["requests"].([]any)
	if len(requests) != 1 {
		t.Fatalf("expected one visible request, got %d: %s", len(requests), rec.Body.String())
	}
	request := requests[0].(map[string]any)
	if request["id"] != "owned" {
		t.Fatalf("expected owned log, got %#v", request)
	}
	for _, hidden := range []string{"channelUid", "channelName"} {
		if _, exists := request[hidden]; exists {
			t.Fatalf("expected %s to be hidden for user, got %#v", hidden, request)
		}
	}
	if request["channelId"] != float64(0) {
		t.Fatalf("expected channelId to be redacted to 0 for user, got %#v", request)
	}
	if request["providerName"] == "messages-primary" {
		t.Fatalf("expected providerName to be neutralized for user, got %#v", request)
	}
}

func TestRequestLogHandlerUserCannotFetchOtherUsersLog(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler, mgr := newRequestLogHandlerScopeTest(t)

	otherKey := int64(202)
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "other", APIKeyID: &otherKey})

	rec := performRequestLogHandlerRequest(handler, webauth.CurrentUser{ID: "user-1", Username: "user", Role: webauth.RoleUser}, http.MethodGet, "/api/logs/other", nil)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for out-of-scope log, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRequestLogHandlerAdminGetByIDScopedModes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler, mgr := newRequestLogHandlerScopeTest(t)

	adminKey := int64(303)
	userKey := int64(101)
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "admin-owned", APIKeyID: &adminKey})
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "user-owned", APIKeyID: &userKey})
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "bootstrap", APIKeyID: nil})

	admin := webauth.CurrentUser{ID: "admin-1", Username: "admin", Role: webauth.RoleAdmin}
	for _, path := range []string{"/api/logs/admin-owned", "/api/logs/bootstrap"} {
		rec := performRequestLogHandlerRequest(handler, admin, http.MethodGet, path, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 for %s, got %d body=%s", path, rec.Code, rec.Body.String())
		}
	}

	defaultRec := performRequestLogHandlerRequest(handler, admin, http.MethodGet, "/api/logs/user-owned", nil)
	if defaultRec.Code != http.StatusNotFound {
		t.Fatalf("expected default admin scope to hide user-owned log, got %d body=%s", defaultRec.Code, defaultRec.Body.String())
	}

	allRec := performRequestLogHandlerRequest(handler, admin, http.MethodGet, "/api/logs/user-owned?scope=all", nil)
	if allRec.Code != http.StatusOK {
		t.Fatalf("expected admin scope=all to see user-owned log, got %d body=%s", allRec.Code, allRec.Body.String())
	}
}

func TestRequestLogHandlerAdminAllSeesAllRowsWithChannelFields(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler, mgr := newRequestLogHandlerScopeTest(t)

	adminKey := int64(303)
	userKey := int64(101)
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "admin-owned", APIKeyID: &adminKey, ChannelName: "admin-channel"})
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "user-owned", APIKeyID: &userKey, ChannelName: "user-channel"})

	rec := performRequestLogHandlerRequest(handler, webauth.CurrentUser{ID: "admin-1", Username: "admin", Role: webauth.RoleAdmin}, http.MethodGet, "/api/logs?scope=all", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	requests := payload["requests"].([]any)
	if len(requests) != 2 {
		t.Fatalf("expected two requests, got %d: %s", len(requests), rec.Body.String())
	}
	request := requests[0].(map[string]any)
	for _, field := range []string{"channelId", "channelName"} {
		if _, exists := request[field]; !exists {
			t.Fatalf("expected admin all response to include %s, got %#v", field, request)
		}
	}
}

func TestRequestLogHandlerAdminSeesChannelIDZero(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler, mgr := newRequestLogHandlerScopeTest(t)

	adminKey := int64(303)
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{
		ID:          "channel-zero",
		APIKeyID:    &adminKey,
		ChannelID:   0,
		ChannelName: "zero-channel",
	})

	rec := performRequestLogHandlerRequest(handler, webauth.CurrentUser{ID: "admin-1", Username: "admin", Role: webauth.RoleAdmin}, http.MethodGet, "/api/logs?scope=all", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	request := payload["requests"].([]any)[0].(map[string]any)
	channelID, exists := request["channelId"]
	if !exists {
		t.Fatalf("expected admin response to include channelId 0, got %#v", request)
	}
	if channelID != float64(0) {
		t.Fatalf("channelId = %#v, want 0", channelID)
	}
}

func TestRequestLogHandlerAdminDefaultScopeSeesAdminOwnedAndBootstrapRows(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler, mgr := newRequestLogHandlerScopeTest(t)

	adminKey := int64(303)
	userKey := int64(101)
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "admin-owned", APIKeyID: &adminKey})
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "user-owned", APIKeyID: &userKey})
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "bootstrap", APIKeyID: nil})

	rec := performRequestLogHandlerRequest(handler, webauth.CurrentUser{ID: "admin-1", Username: "admin", Role: webauth.RoleAdmin}, http.MethodGet, "/api/logs", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	requests := payload["requests"].([]any)
	got := map[string]bool{}
	for _, raw := range requests {
		got[raw.(map[string]any)["id"].(string)] = true
	}
	if !got["admin-owned"] || !got["bootstrap"] || got["user-owned"] {
		t.Fatalf("unexpected default admin scoped rows: %#v", got)
	}
}

func TestRequestLogHandlerUserHiddenFiltersReturnBadRequest(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler, _ := newRequestLogHandlerScopeTest(t)
	user := webauth.CurrentUser{ID: "user-1", Username: "user", Role: webauth.RoleUser}

	for _, path := range []string{
		"/api/logs?channel=messages-primary",
		"/api/logs?provider=messages-primary",
		"/api/logs/stats?channel=messages-primary",
		"/api/logs/stats?provider=messages-primary",
		"/api/logs/stats/daily?channel=messages-primary",
		"/api/logs/stats/history?provider=messages-primary",
		"/api/logs/sessions/active?channel=messages-primary",
	} {
		rec := performRequestLogHandlerRequest(handler, user, http.MethodGet, path, nil)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("expected 400 for %s, got %d body=%s", path, rec.Code, rec.Body.String())
		}
	}
}

func TestRequestLogHandlerAdminProviderHistoryUsesScopedModes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler, mgr := newRequestLogHandlerScopeTest(t)

	adminKey := int64(303)
	userKey := int64(101)
	now := time.Now().UTC()
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{
		ID:           "admin-provider",
		InitialTime:  now.Add(-3 * time.Minute),
		APIKeyID:     &adminKey,
		ProviderName: "admin-provider",
		Price:        1,
	})
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{
		ID:           "user-provider",
		InitialTime:  now.Add(-2 * time.Minute),
		APIKeyID:     &userKey,
		ProviderName: "user-provider",
		Price:        10,
	})
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{
		ID:           "bootstrap-provider",
		InitialTime:  now.Add(-1 * time.Minute),
		APIKeyID:     nil,
		ProviderName: "bootstrap-provider",
		Price:        2,
	})

	admin := webauth.CurrentUser{ID: "admin-1", Username: "admin", Role: webauth.RoleAdmin}
	for _, path := range []string{"/api/logs/providers/stats/history?duration=today", "/api/logs/providers/stats/history?duration=today&scope=admin"} {
		rec := performRequestLogHandlerRequest(handler, admin, http.MethodGet, path, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 for %s, got %d body=%s", path, rec.Code, rec.Body.String())
		}
		providers := providerHistoryNames(t, rec)
		if !providers["admin-provider"] || !providers["bootstrap-provider"] || providers["user-provider"] {
			t.Fatalf("unexpected providers for %s: %#v", path, providers)
		}
	}

	rec := performRequestLogHandlerRequest(handler, admin, http.MethodGet, "/api/logs/providers/stats/history?duration=today&scope=all", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for scope=all, got %d body=%s", rec.Code, rec.Body.String())
	}
	providers := providerHistoryNames(t, rec)
	if !providers["admin-provider"] || !providers["bootstrap-provider"] || !providers["user-provider"] {
		t.Fatalf("expected all providers for scope=all, got %#v", providers)
	}
}

func TestRequestLogHandlerAdminChannelHistoryUsesScopedModes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler, mgr := newRequestLogHandlerScopeTest(t)

	adminKey := int64(303)
	userKey := int64(101)
	now := time.Now().UTC()
	for _, tc := range []struct {
		id       string
		apiKeyID *int64
	}{
		{id: "admin-channel-history", apiKeyID: &adminKey},
		{id: "user-channel-history", apiKeyID: &userKey},
		{id: "bootstrap-channel-history", apiKeyID: nil},
	} {
		addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{
			ID:          tc.id,
			InitialTime: now.Add(-time.Duration(len(tc.id)) * time.Minute),
			APIKeyID:    tc.apiKeyID,
			ChannelID:   7,
			ChannelName: "shared-channel",
		})
	}

	admin := webauth.CurrentUser{ID: "admin-1", Username: "admin", Role: webauth.RoleAdmin}
	for _, path := range []string{"/api/logs/channels/7/stats/history?duration=today", "/api/logs/channels/7/stats/history?duration=today&scope=admin"} {
		rec := performRequestLogHandlerRequest(handler, admin, http.MethodGet, path, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 for %s, got %d body=%s", path, rec.Code, rec.Body.String())
		}
		if total := channelHistoryTotalRequests(t, rec); total != 2 {
			t.Fatalf("total requests for %s = %d, want 2", path, total)
		}
	}

	rec := performRequestLogHandlerRequest(handler, admin, http.MethodGet, "/api/logs/channels/7/stats/history?duration=today&scope=all", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for scope=all, got %d body=%s", rec.Code, rec.Body.String())
	}
	if total := channelHistoryTotalRequests(t, rec); total != 3 {
		t.Fatalf("total requests for scope=all = %d, want 3", total)
	}
}

func providerHistoryNames(t *testing.T, rec *httptest.ResponseRecorder) map[string]bool {
	t.Helper()

	var payload struct {
		Providers []struct {
			Provider string `json:"provider"`
		} `json:"providers"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode provider history: %v", err)
	}
	got := map[string]bool{}
	for _, provider := range payload.Providers {
		got[provider.Provider] = true
	}
	return got
}

func channelHistoryTotalRequests(t *testing.T, rec *httptest.ResponseRecorder) int64 {
	t.Helper()

	var payload struct {
		Summary struct {
			TotalRequests int64 `json:"totalRequests"`
		} `json:"summary"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode channel history: %v", err)
	}
	return payload.Summary.TotalRequests
}

func TestRequestLogHandlerUserForbiddenEndpoints(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler, _ := newRequestLogHandlerScopeTest(t)
	user := webauth.CurrentUser{ID: "user-1", Username: "user", Role: webauth.RoleUser}

	tests := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/logs/providers/stats/history"},
		{http.MethodGet, "/api/logs/channels/1/stats/history"},
		{http.MethodGet, "/api/logs/owned/debug"},
		{http.MethodDelete, "/api/logs"},
		{http.MethodPost, "/api/logs/cleanup?days=30"},
		{http.MethodDelete, "/api/logs/debug"},
		{http.MethodDelete, "/api/logs/debug/headers"},
		{http.MethodGet, "/api/logs/debug/stats"},
	}
	for _, tt := range tests {
		rec := performRequestLogHandlerRequest(handler, user, tt.method, tt.path, nil)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("expected 403 for %s %s, got %d body=%s", tt.method, tt.path, rec.Code, rec.Body.String())
		}
	}
}

func TestRequestLogHandlerHookIngestDoesNotRequireWebSession(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler, mgr := newRequestLogHandlerScopeTest(t)

	rec := performRequestLogHandlerRequest(handler, webauth.CurrentUser{}, http.MethodPost, "/api/logs/hooks/anthropic", gin.H{
		"requestId":   "hook-without-web-session",
		"status":      "completed",
		"model":       "claude-sonnet",
		"inputTokens": 1,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected hook ingest to accept API-key-authenticated context without web user, got %d body=%s", rec.Code, rec.Body.String())
	}

	log, err := mgr.GetByID("hook-without-web-session")
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if log == nil {
		t.Fatalf("expected hook log to be stored")
	}
}

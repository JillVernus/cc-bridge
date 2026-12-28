package handlers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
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
	router.GET("/api/logs/stream", handler.StreamLogs)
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

func TestRequestLogHandlerEventAllowedForScopeFiltersByAPIKey(t *testing.T) {
	userAKey := int64(101)
	userBKey := int64(202)
	adminKey := int64(303)
	masterKey := int64(0)

	events := map[string]*requestlog.LogEvent{
		"user-a": requestlog.NewLogCreatedEvent(&requestlog.RequestLog{ID: "user-a", APIKeyID: &userAKey}),
		"user-b": requestlog.NewLogCreatedEvent(&requestlog.RequestLog{ID: "user-b", APIKeyID: &userBKey}),
		"admin":  requestlog.NewLogUpdatedEvent("admin", &requestlog.RequestLog{ID: "admin", APIKeyID: &adminKey}),
		"master": requestlog.NewLogCreatedEvent(&requestlog.RequestLog{ID: "master", APIKeyID: &masterKey}),
		"nil":    requestlog.NewLogCreatedEvent(&requestlog.RequestLog{ID: "nil", APIKeyID: nil}),
	}

	tests := []struct {
		name  string
		scope *requestlog.RequestLogFilter
		want  map[string]bool
	}{
		{
			name:  "user A",
			scope: &requestlog.RequestLogFilter{APIKeyIDs: []int64{userAKey}, RedactChannel: true},
			want:  map[string]bool{"user-a": true},
		},
		{
			name:  "user B",
			scope: &requestlog.RequestLogFilter{APIKeyIDs: []int64{userBKey}, RedactChannel: true},
			want:  map[string]bool{"user-b": true},
		},
		{
			name:  "admin all",
			scope: &requestlog.RequestLogFilter{},
			want:  map[string]bool{"user-a": true, "user-b": true, "admin": true, "master": true, "nil": true},
		},
		{
			name:  "admin admin-scope",
			scope: &requestlog.RequestLogFilter{APIKeyIDs: []int64{adminKey}, IncludeMaster: true},
			want:  map[string]bool{"admin": true, "master": true, "nil": true},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for id, event := range events {
				got := eventAllowedForScope(event, tt.scope)
				if got != tt.want[id] {
					t.Fatalf("eventAllowedForScope(%s) = %v, want %v", id, got, tt.want[id])
				}
			}
		})
	}
}

func TestRequestLogEventsOfChecksAreHiddenFromUsers(t *testing.T) {
	key := int64(101)
	record := &requestlog.RequestLog{ID: "check", APIKeyID: &key, ClientID: requestlog.DegradeCheckClient}
	for _, event := range []*requestlog.LogEvent{requestlog.NewLogCreatedEvent(record), requestlog.NewLogUpdatedEvent("check", record)} {
		if eventAllowedForScope(event, &requestlog.RequestLogFilter{APIKeyIDs: []int64{key}, RedactChannel: true}) {
			t.Errorf("%s reaches the user", event.Type)
		}
		if !eventAllowedForScope(event, &requestlog.RequestLogFilter{APIKeyIDs: []int64{key}, IncludeMaster: true}) {
			t.Errorf("%s does not reach the administrator", event.Type)
		}
	}
}

func TestRequestLogHandlerDebugDataEventAllowedForScopeUsesLogScope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler, mgr := newRequestLogHandlerScopeTest(t)

	userKey := int64(101)
	otherKey := int64(202)
	adminKey := int64(303)
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "debug-user", APIKeyID: &userKey})
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "debug-other", APIKeyID: &otherKey})
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "debug-admin", APIKeyID: &adminKey})
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "debug-bootstrap", APIKeyID: nil})

	userScope := &requestlog.RequestLogFilter{APIKeyIDs: []int64{userKey}, RedactChannel: true}
	adminAllScope := &requestlog.RequestLogFilter{}
	adminDefaultScope := &requestlog.RequestLogFilter{APIKeyIDs: []int64{adminKey}, IncludeMaster: true}

	if !handler.debugDataEventAllowedForScope(context.Background(), requestlog.NewLogDebugDataEvent("debug-user"), userScope) {
		t.Fatalf("expected user scope to allow own debug-data event")
	}
	if handler.debugDataEventAllowedForScope(context.Background(), requestlog.NewLogDebugDataEvent("debug-other"), userScope) {
		t.Fatalf("expected user scope to reject other user's debug-data event")
	}
	if !handler.debugDataEventAllowedForScope(context.Background(), requestlog.NewLogDebugDataEvent("debug-other"), adminAllScope) {
		t.Fatalf("expected admin all scope to allow other user's debug-data event")
	}
	if !handler.debugDataEventAllowedForScope(context.Background(), requestlog.NewLogDebugDataEvent("debug-admin"), adminDefaultScope) {
		t.Fatalf("expected admin default scope to allow admin-owned debug-data event")
	}
	if !handler.debugDataEventAllowedForScope(context.Background(), requestlog.NewLogDebugDataEvent("debug-bootstrap"), adminDefaultScope) {
		t.Fatalf("expected admin default scope to allow bootstrap debug-data event")
	}
	if handler.debugDataEventAllowedForScope(context.Background(), requestlog.NewLogDebugDataEvent("debug-user"), adminDefaultScope) {
		t.Fatalf("expected admin default scope to reject user-owned debug-data event")
	}
}

func TestRequestLogHandlerUserStreamReceivesOnlyOwnRedactedEvents(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler, mgr := newRequestLogHandlerScopeTest(t)

	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Set(middleware.ContextKeyWebUserID, "user-1")
		c.Set(middleware.ContextKeyWebUsername, "user")
		c.Set(middleware.ContextKeyWebUserRole, webauth.RoleUser)
		c.Set(middleware.ContextKeyWebUser, webauth.CurrentUser{ID: "user-1", Username: "user", Role: webauth.RoleUser})
		c.Next()
	})
	router.GET("/api/logs/stream", handler.StreamLogs)

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/api/logs/stream", nil).WithContext(ctx)
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		router.ServeHTTP(rec, req)
	}()

	deadline := time.Now().Add(time.Second)
	for mgr.GetBroadcaster().ClientCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if mgr.GetBroadcaster().ClientCount() == 0 {
		cancel()
		<-done
		t.Fatal("stream client did not connect")
	}

	userKey := int64(101)
	otherKey := int64(202)
	mgr.GetBroadcaster().Broadcast(requestlog.NewLogCreatedEvent(&requestlog.RequestLog{
		ID:            "stream-owned",
		HTTPStatus:    http.StatusInternalServerError,
		APIKeyID:      &userKey,
		Type:          "claude",
		ProviderName:  "secret-channel",
		ChannelID:     7,
		ChannelUID:    "secret-uid",
		ChannelName:   "secret-channel",
		Domain:        "secret-domain.example.com",
		Endpoint:      "/v1/messages",
		Error:         "500 timeout from secret-channel",
		UpstreamError: `{"error":"contact vendor-support@secret.example.com"}`,
		FailoverInfo:  "500:TIMEOUT > return_error > secret-channel",
	}))
	mgr.GetBroadcaster().Broadcast(requestlog.NewLogCreatedEvent(&requestlog.RequestLog{
		ID:           "stream-other",
		APIKeyID:     &otherKey,
		Type:         "claude",
		ProviderName: "other-secret-channel",
		ChannelID:    8,
		ChannelUID:   "other-secret-uid",
		ChannelName:  "other-secret-channel",
		Endpoint:     "/v1/messages",
	}))

	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done

	body := rec.Body.String()
	if !strings.Contains(body, "stream-owned") {
		t.Fatalf("expected stream to include owned event, body=%s", body)
	}
	for _, forbidden := range []string{"stream-other", "secret-channel", "secret-uid", "secret-domain.example.com", "other-secret-channel", "other-secret-uid"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("expected stream body not to contain %q, body=%s", forbidden, body)
		}
	}
	if !strings.Contains(body, `"channelId":0`) {
		t.Fatalf("expected stream event channelId to be redacted, body=%s", body)
	}
	if !strings.Contains(body, `"error":"upstream_500"`) || strings.Contains(body, "vendor-support") || strings.Contains(body, "return_error") {
		t.Fatalf("expected stream event to expose only the upstream error code, body=%s", body)
	}
}

func TestRequestLogHandlerStreamDoesNotReflectDisallowedCredentialedOrigin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler, mgr := newRequestLogHandlerScopeTest(t)

	router := gin.New()
	router.Use(middleware.CORSMiddleware(&config.EnvConfig{
		Env:        "production",
		EnableCORS: true,
		CORSOrigin: "https://portal.example.com",
	}))
	router.Use(func(c *gin.Context) {
		c.Set(middleware.ContextKeyWebUserID, "user-1")
		c.Set(middleware.ContextKeyWebUsername, "user")
		c.Set(middleware.ContextKeyWebUserRole, webauth.RoleUser)
		c.Set(middleware.ContextKeyWebUser, webauth.CurrentUser{ID: "user-1", Username: "user", Role: webauth.RoleUser})
		c.Next()
	})
	router.GET("/api/logs/stream", handler.StreamLogs)

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "/api/logs/stream", nil).WithContext(ctx)
	req.Header.Set("Origin", "https://evil.example.com")
	rec := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		router.ServeHTTP(rec, req)
	}()

	deadline := time.Now().Add(time.Second)
	for mgr.GetBroadcaster().ClientCount() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done

	if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
		t.Fatalf("disallowed stream origin was reflected: %q", got)
	}
	if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Fatalf("disallowed stream origin received credentials header: %q", got)
	}
}

func TestRequestLogHandlerUserSeesOnlyOwnLogsWithChannelAndDomainRedacted(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler, mgr := newRequestLogHandlerScopeTest(t)

	userKey := int64(101)
	otherKey := int64(202)
	now := time.Now().UTC()
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{
		ID:            "owned",
		InitialTime:   now,
		HTTPStatus:    http.StatusInternalServerError,
		APIKeyID:      &userKey,
		ProviderName:  "messages-primary",
		ChannelName:   "messages-primary",
		Domain:        "secret-user.example.com",
		Error:         "500 timeout from messages-primary",
		UpstreamError: `{"error":"contact vendor-support@secret.example.com"}`,
		FailoverInfo:  "500:TIMEOUT > return_error > messages-primary",
	})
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
	if _, exists := request["domain"]; exists {
		t.Fatalf("expected domain to be hidden for user, got %#v", request)
	}
	if request["channelId"] != float64(0) {
		t.Fatalf("expected channelId to be redacted to 0 for user, got %#v", request)
	}
	if request["error"] != "upstream_500" {
		t.Fatalf("expected only upstream error code for user, got %#v", request)
	}
	if _, exists := request["upstreamError"]; exists {
		t.Fatalf("expected upstreamError details to be hidden for user, got %#v", request)
	}
	if _, exists := request["failoverInfo"]; exists {
		t.Fatalf("expected failoverInfo details to be hidden for user, got %#v", request)
	}
	if request["providerName"] == "messages-primary" {
		t.Fatalf("expected providerName to be neutralized for user, got %#v", request)
	}
	for _, leaked := range []string{"messages-primary", "secret-user.example.com", "vendor-support@secret.example.com"} {
		if strings.Contains(rec.Body.String(), leaked) {
			t.Fatalf("expected user response not to leak %q in error text, body=%s", leaked, rec.Body.String())
		}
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

func TestRequestLogHandlerUserCanFetchOwnDebugBodyOnly(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler, mgr := newRequestLogHandlerScopeTest(t)

	userKey := int64(101)
	otherKey := int64(202)
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "owned-debug", HTTPStatus: http.StatusInternalServerError, APIKeyID: &userKey})
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "other-debug", APIKeyID: &otherKey})

	if err := mgr.AddDebugLog(&requestlog.DebugLogEntry{
		RequestID:       "owned-debug",
		RequestMethod:   http.MethodPost,
		RequestPath:     "/v1/messages",
		RequestHeaders:  map[string]string{"Authorization": "Bearer secret", "Content-Type": "application/json"},
		RequestBody:     `{"messages":[{"role":"user","content":"hello"}]}`,
		ResponseStatus:  http.StatusOK,
		ResponseHeaders: map[string]string{"X-Upstream": "secret-channel", "Content-Type": "application/json"},
		ResponseBody:    `{"error":"contact vendor-support@secret.example.com"}`,
		CreatedAt:       time.Now().UTC(),
	}); err != nil {
		t.Fatalf("failed to add owned debug log: %v", err)
	}
	if err := mgr.AddDebugLog(&requestlog.DebugLogEntry{
		RequestID:       "other-debug",
		RequestHeaders:  map[string]string{"Authorization": "Bearer other"},
		RequestBody:     `{"secret":"other"}`,
		ResponseStatus:  http.StatusOK,
		ResponseHeaders: map[string]string{"X-Upstream": "other-secret"},
		ResponseBody:    `{"secret":"other-response"}`,
		CreatedAt:       time.Now().UTC(),
	}); err != nil {
		t.Fatalf("failed to add other debug log: %v", err)
	}

	user := webauth.CurrentUser{ID: "user-1", Username: "user", Role: webauth.RoleUser}
	rec := performRequestLogHandlerRequest(handler, user, http.MethodGet, "/api/logs/owned-debug/debug", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	var payload map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload["requestId"] != "owned-debug" {
		t.Fatalf("unexpected requestId: %#v", payload)
	}
	if payload["requestBody"] == "" || payload["responseBody"] == "" {
		t.Fatalf("expected request and response bodies, got %#v", payload)
	}
	for _, hidden := range []string{"requestHeaders", "requestHeadersRaw", "requestRemovedHeaders", "requestModifiedHeaders", "responseHeaders", "responseHeadersRaw"} {
		if _, exists := payload[hidden]; exists {
			t.Fatalf("expected %s to be hidden for regular user, got %#v", hidden, payload)
		}
	}
	if strings.Contains(rec.Body.String(), "secret-channel") || strings.Contains(rec.Body.String(), "Bearer secret") {
		t.Fatalf("debug response leaked headers: %s", rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "messages-primary") {
		t.Fatalf("debug response leaked channel name from stored body: %s", rec.Body.String())
	}
	if payload["responseBody"] != `{"error":{"code":"upstream_500"}}` {
		t.Fatalf("expected debug response to expose only the upstream error code, got %#v", payload)
	}

	otherRec := performRequestLogHandlerRequest(handler, user, http.MethodGet, "/api/logs/other-debug/debug", nil)
	if otherRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for out-of-scope debug log, got %d body=%s", otherRec.Code, otherRec.Body.String())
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
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "admin-owned", APIKeyID: &adminKey, ChannelName: "admin-channel", Domain: "admin-domain.example.com"})
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{ID: "user-owned", APIKeyID: &userKey, ChannelName: "user-channel", Domain: "admin-visible.example.com"})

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
	for _, field := range []string{"channelId", "channelName", "domain"} {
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
		"/api/logs?search=messages-primary",
		"/api/logs?view=unknown",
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

func TestRequestLogHandlerUserStatsAreShapedWithoutProviderLabels(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler, mgr := newRequestLogHandlerScopeTest(t)

	userKey := int64(101)
	otherKey := int64(202)
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{
		ID:           "user-stats",
		APIKeyID:     &userKey,
		ProviderName: "secret-user-channel",
		ChannelName:  "secret-user-channel",
		Price:        1,
	})
	addRequestLogHandlerTestLog(t, mgr, &requestlog.RequestLog{
		ID:           "other-stats",
		APIKeyID:     &otherKey,
		ProviderName: "secret-other-channel",
		ChannelName:  "secret-other-channel",
		Price:        10,
	})

	rec := performRequestLogHandlerRequest(handler, webauth.CurrentUser{ID: "user-1", Username: "user", Role: webauth.RoleUser}, http.MethodGet, "/api/logs/stats", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	var payload struct {
		TotalRequests int64                               `json:"totalRequests"`
		ByProvider    map[string]requestlog.ProviderStats `json:"byProvider"`
		ByAPIKey      map[string]requestlog.GroupStats    `json:"byApiKey"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode stats response: %v", err)
	}
	if payload.TotalRequests != 1 {
		t.Fatalf("totalRequests = %d, want 1", payload.TotalRequests)
	}
	if len(payload.ByProvider) != 0 {
		t.Fatalf("expected byProvider to be empty for normal user, got %#v", payload.ByProvider)
	}
	if len(payload.ByAPIKey) != 1 || payload.ByAPIKey["101"].Count != 1 {
		t.Fatalf("expected byApiKey to contain only own key 101, got %#v", payload.ByAPIKey)
	}
	if strings.Contains(rec.Body.String(), "secret-user-channel") || strings.Contains(rec.Body.String(), "secret-other-channel") {
		t.Fatalf("stats response leaked channel label: %s", rec.Body.String())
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

func TestPortalResponseModelSetting(t *testing.T) {
	gin.SetMode(gin.TestMode)
	handler, manager := newRequestLogHandlerScopeTest(t)
	cfg := newTestConfigManagerWithConfig(t, config.Config{})
	handler.configManager = cfg
	userKey := int64(101)
	addRequestLogHandlerTestLog(t, manager, &requestlog.RequestLog{
		ID: "mapped", InitialTime: time.Now().UTC(), APIKeyID: &userKey,
		Model: "requested", ResponseModel: "returned", ChannelName: "private-channel",
	})
	if err := manager.AddDebugLog(&requestlog.DebugLogEntry{
		RequestID: "mapped", RequestBody: `{"model":"returned"}`, ResponseBody: "{\"type\":\"response.created\",\"response\":{\"model\":\"returned\"}}\n{\"type\":\"response.completed\",\"response\":{\"model\":\"returned\",\"output\":[{\"model\":\"Civic\"}]}}", CreatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	user := webauth.CurrentUser{ID: "user-1", Role: webauth.RoleUser}
	for _, enabled := range []bool{false, true, false} {
		body, err := json.Marshal(map[string]bool{"showResponseModelToUsers": enabled})
		if err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		ctx, _ := gin.CreateTestContext(rec)
		ctx.Request = httptest.NewRequest(http.MethodPut, "/api/config/debug-log", bytes.NewReader(body))
		ctx.Request.Header.Set("Content-Type", "application/json")
		UpdateDebugLogConfig(cfg)(ctx)
		if rec.Code != http.StatusOK {
			t.Fatalf("save: %d %s", rec.Code, rec.Body.String())
		}
		if handler.showResponseModelToUsers() != enabled {
			t.Fatal("setting did not refresh")
		}
		logs := performRequestLogHandlerRequest(handler, user, http.MethodGet, "/api/logs", nil)
		var payload struct {
			Requests []requestlog.RequestLog `json:"requests"`
		}
		if err := json.Unmarshal(logs.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		if logs.Code != http.StatusOK || len(payload.Requests) != 1 {
			t.Fatalf("logs: %s", logs.Body.String())
		}
		want := ""
		if enabled {
			want = "returned"
		}
		debug := performRequestLogHandlerRequest(handler, user, http.MethodGet, "/api/logs/mapped/debug", nil)
		var bodies struct {
			RequestBody  string `json:"requestBody"`
			ResponseBody string `json:"responseBody"`
		}
		if err := json.Unmarshal(debug.Body.Bytes(), &bodies); err != nil {
			t.Fatal(err)
		}
		visibleModel := "requested"
		if enabled {
			visibleModel = "returned"
		}
		if debug.Code != http.StatusOK || !strings.Contains(bodies.RequestBody, visibleModel) || !strings.Contains(bodies.ResponseBody, visibleModel) {
			t.Fatalf("debug visibility: %s", debug.Body.String())
		}
		if !enabled && strings.Contains(bodies.ResponseBody, "returned") {
			t.Fatalf("later WebSocket frame exposed mapping: %s", bodies.ResponseBody)
		}
		if !strings.Contains(bodies.ResponseBody, "Civic") {
			t.Fatalf("tool data changed: %s", bodies.ResponseBody)
		}
		admin := webauth.CurrentUser{ID: "admin", Role: webauth.RoleAdmin}
		adminDebug := performRequestLogHandlerRequest(handler, admin, http.MethodGet, "/api/logs/mapped/debug", nil)
		if adminDebug.Code != http.StatusOK || !strings.Contains(adminDebug.Body.String(), "returned") {
			t.Fatalf("admin debug: %s", adminDebug.Body.String())
		}
		if payload.Requests[0].ResponseModel != want || payload.Requests[0].ChannelName != "" {
			t.Fatalf("unexpected visibility: %+v", payload.Requests[0])
		}
	}
}

func TestRequestLogHandlerSubscriptionQuotaStreamIsAdminOnly(t *testing.T) {
	for _, role := range []string{webauth.RoleAdmin, webauth.RoleUser} {
		t.Run(role, func(t *testing.T) {
			handler, manager := newRequestLogHandlerScopeTest(t)
			router := gin.New()
			router.Use(func(c *gin.Context) {
				c.Set(middleware.ContextKeyWebUserID, "user-1")
				c.Set(middleware.ContextKeyWebUserRole, role)
				c.Next()
			})
			router.GET("/stream", handler.StreamLogs)
			server := httptest.NewServer(router)
			defer server.Close()
			client := &http.Client{Timeout: 3 * time.Second}
			for _, scope := range []string{"all", "admin"} {
				response, err := client.Get(server.URL + "/stream?scope=" + scope)
				if err != nil {
					t.Fatal(err)
				}
				reader := bufio.NewReader(response.Body)
				// Headers are flushed only after the broadcaster subscription exists.
				if err := manager.BroadcastSubscriptionQuota("codex", []map[string]int{{"used": 37}}); err != nil {
					t.Fatal(err)
				}
				manager.GetBroadcaster().Broadcast(requestlog.NewHeartbeatEvent())
				var body strings.Builder
				for {
					line, err := reader.ReadString('\n')
					if err != nil {
						response.Body.Close()
						t.Fatal(err)
					}
					body.WriteString(line)
					if strings.HasPrefix(line, "event: heartbeat") {
						break
					}
				}
				response.Body.Close()
				containsQuota := strings.Contains(body.String(), "event: subscription:quota")
				if containsQuota != (role == webauth.RoleAdmin) {
					t.Fatalf("%s scope %s received wrong events: %s", role, scope, body.String())
				}
				if containsQuota && !strings.Contains(body.String(), `"used":37`) {
					t.Fatalf("missing quota data: %s", body.String())
				}
			}
		})
	}
}

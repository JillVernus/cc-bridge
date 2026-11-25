package handlers

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
	_ "modernc.org/sqlite"
)

func newAPIKeyHandlerTestManager(t *testing.T) *apikey.Manager {
	t.Helper()

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	manager, err := apikey.NewManager(db)
	if err != nil {
		t.Fatalf("new api key manager: %v", err)
	}
	return manager
}

func TestAPIKeyHandlerRotateKeyReturnsNewSecretAndInvalidatesOldSecret(t *testing.T) {
	gin.SetMode(gin.TestMode)
	manager := newAPIKeyHandlerTestManager(t)
	created, err := manager.Create(&apikey.CreateAPIKeyRequest{
		Name:             "client-key",
		AllowedEndpoints: []string{"messages"},
	})
	if err != nil {
		t.Fatalf("create key: %v", err)
	}

	router := gin.New()
	handler := NewAPIKeyHandler(manager)
	router.POST("/api/keys/:id/rotate", handler.RotateKey)

	req := httptest.NewRequest(http.MethodPost, fmt.Sprintf("/api/keys/%d/rotate", created.ID), nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	var response apikey.CreateAPIKeyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	if response.ID != created.ID {
		t.Fatalf("expected same key id %d, got %d", created.ID, response.ID)
	}
	if response.Key == "" || response.Key == created.Key {
		t.Fatalf("expected a new one-time key in response")
	}
	if manager.Validate(created.Key) != nil {
		t.Fatal("expected old key to be invalidated immediately")
	}
	if manager.Validate(response.Key) == nil {
		t.Fatal("expected rotated key to validate")
	}
}

func TestAPIKeyHandlerAdminListsAllKeys(t *testing.T) {
	gin.SetMode(gin.TestMode)
	manager := newAPIKeyHandlerTestManager(t)
	handler := NewAPIKeyHandlerWithOwnerResolver(manager, testOwnerResolver())
	if _, err := manager.Create(&apikey.CreateAPIKeyRequest{Name: "admin-key", OwnerUserID: "admin-1"}); err != nil {
		t.Fatalf("create admin key: %v", err)
	}
	if _, err := manager.Create(&apikey.CreateAPIKeyRequest{Name: "user-key", OwnerUserID: "user-1"}); err != nil {
		t.Fatalf("create user key: %v", err)
	}

	rec := performAPIKeyRequest(handler, webauth.CurrentUser{ID: "admin-1", Username: "admin", Role: webauth.RoleAdmin}, http.MethodGet, "/api/keys", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	var response apikey.APIKeyListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.Total != 2 || len(response.Keys) != 2 {
		t.Fatalf("expected admin to list all keys, total=%d len=%d", response.Total, len(response.Keys))
	}
}

func TestAPIKeyHandlerUserListsOwnKeysOnly(t *testing.T) {
	gin.SetMode(gin.TestMode)
	manager := newAPIKeyHandlerTestManager(t)
	handler := NewAPIKeyHandlerWithOwnerResolver(manager, testOwnerResolver())
	if _, err := manager.Create(&apikey.CreateAPIKeyRequest{Name: "own-key", OwnerUserID: "user-1"}); err != nil {
		t.Fatalf("create own key: %v", err)
	}
	if _, err := manager.Create(&apikey.CreateAPIKeyRequest{Name: "other-key", OwnerUserID: "user-2"}); err != nil {
		t.Fatalf("create other key: %v", err)
	}

	rec := performAPIKeyRequest(handler, webauth.CurrentUser{ID: "user-1", Username: "user", Role: webauth.RoleUser}, http.MethodGet, "/api/keys", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	var response apikey.APIKeyListResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.Total != 1 || len(response.Keys) != 1 || response.Keys[0].OwnerUserID != "user-1" {
		t.Fatalf("expected user to list own keys only, got %#v", response.Keys)
	}
}

func TestAPIKeyHandlerUserCreateForcesOwnerNonAdminAndDefaultsToProxyAccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	manager := newAPIKeyHandlerTestManager(t)
	handler := NewAPIKeyHandlerWithOwnerResolver(manager, testOwnerResolver())
	body := gin.H{
		"name":             "client",
		"ownerUserId":      "user-2",
		"isAdmin":          true,
		"rateLimitRpm":     99,
		"allowedEndpoints": []string{"messages_current_channel"},
		"modelAssignments": []apikey.ModelAssignment{{Pool: "responses", Model: "model-a", ChannelID: "private"}},
	}

	rec := performAPIKeyRequest(handler, webauth.CurrentUser{ID: "user-1", Username: "user", Role: webauth.RoleUser}, http.MethodPost, "/api/keys", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected status 201, got %d body=%s", rec.Code, rec.Body.String())
	}

	var response apikey.CreateAPIKeyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.OwnerUserID != "user-1" || response.IsAdmin || response.RateLimitRPM != 0 {
		t.Fatalf("expected forced user owner/non-admin/default rate limit, got %#v", response.APIKey)
	}
	if len(response.AllowedEndpoints) != 0 {
		t.Fatalf("expected unrestricted default endpoints, got %v", response.AllowedEndpoints)
	}
	if len(response.ModelAssignments) != 0 {
		t.Fatal("normal user assigned an upstream")
	}
	validated := manager.Validate(response.Key)
	if validated == nil {
		t.Fatal("expected created API key to validate")
	}
	for _, endpoint := range []string{"messages", "responses", "gemini", "chat"} {
		if !validated.CheckEndpointPermission(endpoint) {
			t.Fatalf("expected user-created key to allow endpoint %q by default, got %v", endpoint, validated.AllowedEndpoints)
		}
	}
	if !validated.CheckModelPermission("claude-sonnet-4-5-20250514") || !validated.CheckModelPermission("gpt-5.2") {
		t.Fatalf("expected user-created key to allow all models by default, got %v", validated.AllowedModels)
	}
}

func TestAPIKeyHandlerAdminCannotCreateAdminKeyForNormalOwner(t *testing.T) {
	gin.SetMode(gin.TestMode)
	manager := newAPIKeyHandlerTestManager(t)
	handler := NewAPIKeyHandlerWithOwnerResolver(manager, testOwnerResolver())

	rec := performAPIKeyRequest(handler, webauth.CurrentUser{ID: "admin-1", Username: "admin", Role: webauth.RoleAdmin}, http.MethodPost, "/api/keys", gin.H{
		"name":        "admin-owned-by-user",
		"ownerUserId": "user-1",
		"isAdmin":     true,
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAPIKeyHandlerAdminCannotUpdateNormalUserOwnedKeyToAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	manager := newAPIKeyHandlerTestManager(t)
	handler := NewAPIKeyHandlerWithOwnerResolver(manager, testOwnerResolver())
	created, err := manager.Create(&apikey.CreateAPIKeyRequest{Name: "user-key", OwnerUserID: "user-1"})
	if err != nil {
		t.Fatalf("create key: %v", err)
	}

	rec := performAPIKeyRequest(handler, webauth.CurrentUser{ID: "admin-1", Username: "admin", Role: webauth.RoleAdmin}, http.MethodPut, fmt.Sprintf("/api/keys/%d", created.ID), gin.H{"isAdmin": true})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAPIKeyHandlerUserCannotManageAnotherUsersKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	manager := newAPIKeyHandlerTestManager(t)
	handler := NewAPIKeyHandlerWithOwnerResolver(manager, testOwnerResolver())
	other, err := manager.Create(&apikey.CreateAPIKeyRequest{Name: "other-key", OwnerUserID: "user-2"})
	if err != nil {
		t.Fatalf("create other key: %v", err)
	}
	if err := manager.Disable(other.ID); err != nil {
		t.Fatalf("disable other key: %v", err)
	}

	current := webauth.CurrentUser{ID: "user-1", Username: "user", Role: webauth.RoleUser}
	tests := []struct {
		name   string
		method string
		path   string
		body   any
	}{
		{name: "get", method: http.MethodGet, path: fmt.Sprintf("/api/keys/%d", other.ID)},
		{name: "rotate", method: http.MethodPost, path: fmt.Sprintf("/api/keys/%d/rotate", other.ID)},
		{name: "disable", method: http.MethodPost, path: fmt.Sprintf("/api/keys/%d/disable", other.ID)},
		{name: "revoke", method: http.MethodPost, path: fmt.Sprintf("/api/keys/%d/revoke", other.ID)},
		{name: "enable", method: http.MethodPost, path: fmt.Sprintf("/api/keys/%d/enable", other.ID)},
		{name: "delete", method: http.MethodDelete, path: fmt.Sprintf("/api/keys/%d", other.ID)},
		{name: "update", method: http.MethodPut, path: fmt.Sprintf("/api/keys/%d", other.ID), body: gin.H{"name": "stolen"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			rec := performAPIKeyRequest(handler, current, tc.method, tc.path, tc.body)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("expected status 404, got %d body=%s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestAPIKeyHandlerUserPutOnlyChangesNameAndDescription(t *testing.T) {
	gin.SetMode(gin.TestMode)
	manager := newAPIKeyHandlerTestManager(t)
	handler := NewAPIKeyHandlerWithOwnerResolver(manager, testOwnerResolver())
	created, err := manager.Create(&apikey.CreateAPIKeyRequest{
		Name:             "owned",
		Description:      "old",
		OwnerUserID:      "user-1",
		AllowedEndpoints: []string{"messages", "responses", "gemini", "chat"},
	})
	if err != nil {
		t.Fatalf("create key: %v", err)
	}

	rec := performAPIKeyRequest(handler, webauth.CurrentUser{ID: "user-1", Username: "user", Role: webauth.RoleUser}, http.MethodPut, fmt.Sprintf("/api/keys/%d", created.ID), gin.H{
		"name":             "renamed",
		"description":      "new",
		"isAdmin":          true,
		"rateLimitRpm":     500,
		"allowedEndpoints": []string{"messages_current_channel"},
		"modelAssignments": []apikey.ModelAssignment{{Pool: "responses", Model: "model-a", ChannelID: "private"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d body=%s", rec.Code, rec.Body.String())
	}

	var response apikey.APIKey
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response.Name != "renamed" || response.Description != "new" {
		t.Fatalf("expected name/description update, got %#v", response)
	}
	if len(response.ModelAssignments) != 0 {
		t.Fatal("normal user changed assignments")
	}
	if response.IsAdmin || response.RateLimitRPM != 0 || !sameStrings(response.AllowedEndpoints, []string{"messages", "responses", "gemini", "chat"}) {
		t.Fatalf("expected user PUT to leave admin/rate/permissions unchanged, got %#v", response)
	}
}

func performAPIKeyRequest(handler *APIKeyHandler, current webauth.CurrentUser, method, path string, body any) *httptest.ResponseRecorder {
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
	router.GET("/api/keys", handler.ListKeys)
	router.POST("/api/keys", handler.CreateKey)
	router.GET("/api/keys/:id", handler.GetKey)
	router.PUT("/api/keys/:id", handler.UpdateKey)
	router.DELETE("/api/keys/:id", handler.DeleteKey)
	router.POST("/api/keys/:id/rotate", handler.RotateKey)
	router.POST("/api/keys/:id/enable", handler.EnableKey)
	router.POST("/api/keys/:id/disable", handler.DisableKey)
	router.POST("/api/keys/:id/revoke", handler.RevokeKey)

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

func testOwnerResolver() APIKeyOwnerResolver {
	users := map[string]*webauth.User{
		"admin-1": {ID: "admin-1", Username: "admin", Role: webauth.RoleAdmin, Status: webauth.UserStatusActive},
		"user-1":  {ID: "user-1", Username: "user", Role: webauth.RoleUser, Status: webauth.UserStatusActive},
		"user-2":  {ID: "user-2", Username: "other", Role: webauth.RoleUser, Status: webauth.UserStatusActive},
	}
	return func(ctx context.Context, userID string) (*webauth.User, error) {
		_ = ctx
		user, ok := users[userID]
		if !ok {
			return nil, webauth.ErrNotFound
		}
		return user, nil
	}
}

func sameStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

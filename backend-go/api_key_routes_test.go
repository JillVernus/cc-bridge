package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/database"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
)

func TestPortalAPIKeyRoutesAllowAuthenticatedUsersWithoutOpeningAdminRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)

	db, err := database.New(database.Config{
		Type: database.DialectSQLite,
		URL:  filepath.Join(t.TempDir(), "portal-api-key-routes.db"),
	})
	if err != nil {
		t.Fatalf("create database: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Fatalf("close database: %v", err)
		}
	})
	if err := database.RunMigrations(db); err != nil {
		t.Fatalf("run migrations: %v", err)
	}

	authSvc := webauth.NewService(webauth.NewStore(db))
	if _, err := authSvc.CreateUser(context.Background(), "admin", "strong-password", webauth.RoleAdmin); err != nil {
		t.Fatalf("create admin: %v", err)
	}
	user, err := authSvc.CreateUser(context.Background(), "user", "strong-password", webauth.RoleUser)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	sessionToken, csrfToken, _, err := authSvc.Login(context.Background(), "user", "strong-password")
	if err != nil {
		t.Fatalf("login user: %v", err)
	}

	apiKeyManager, err := apikey.NewManagerWithDB(db)
	if err != nil {
		t.Fatalf("new api key manager: %v", err)
	}

	router := gin.New()
	apiGroup := router.Group("/api")
	webGroup := apiGroup.Group("/")
	webGroup.Use(middleware.RequireWebAuth(authSvc))
	registerPortalAPIKeyRoutes(webGroup, apiKeyManager, authSvc)

	adminGroup := apiGroup.Group("/")
	adminGroup.Use(middleware.RequireAdminWebAuth(authSvc))
	adminGroup.GET("/users", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	body, err := json.Marshal(map[string]any{
		"name":        "user-key",
		"ownerUserId": "admin",
		"isAdmin":     true,
	})
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/keys", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-CSRF-Token", csrfToken)
	req.AddCookie(&http.Cookie{Name: middleware.WebSessionCookieName, Value: sessionToken})
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected normal user to create own API key, got %d body=%s", rec.Code, rec.Body.String())
	}

	var created apikey.CreateAPIKeyResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created key: %v", err)
	}
	if created.OwnerUserID != user.ID || created.IsAdmin {
		t.Fatalf("expected normal user key to be forced to user owner/non-admin, got %#v", created.APIKey)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/users", nil)
	req.AddCookie(&http.Cookie{Name: middleware.WebSessionCookieName, Value: sessionToken})
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected unrelated admin route to remain forbidden, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestAPIOnlyModeBlocksPortalRoutesButKeepsKeyIntegrations(t *testing.T) {
	gin.SetMode(gin.TestMode)

	envCfg := &config.EnvConfig{
		EnableWebUI:     false,
		ProxyAccessKey:  "bootstrap-secret-key",
		HealthCheckPath: "/health",
	}

	router := gin.New()
	router.Use(middleware.BlockPortalRoutesWhenWebUIDisabled(envCfg))
	apiKeyOnlyAuth := middleware.WebAuthMiddlewareWithAPIKeyAndFailureLimiter(envCfg, nil, nil, nil)
	router.POST("/api/auth/login", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	router.GET("/api/keys", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	router.GET("/api/logs", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	router.GET("/api/messages/channels/current", apiKeyOnlyAuth, func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	router.POST("/api/logs/hooks/anthropic", apiKeyOnlyAuth, func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	for _, path := range []string{"/api/auth/login", "/api/keys", "/api/logs"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if path == "/api/auth/login" {
			req.Method = http.MethodPost
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("%s status = %d, want %d; body=%s", path, rec.Code, http.StatusNotFound, rec.Body.String())
		}
	}

	req := httptest.NewRequest(http.MethodGet, "/api/messages/channels/current", nil)
	req.Header.Set("x-api-key", envCfg.ProxyAccessKey)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("api-key current channel status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/logs/hooks/anthropic", nil)
	req.Header.Set("x-api-key", envCfg.ProxyAccessKey)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("api-key hook status = %d, want %d; body=%s", rec.Code, http.StatusOK, rec.Body.String())
	}
}

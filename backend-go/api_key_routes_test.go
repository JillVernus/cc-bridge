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
	if _, err := authSvc.CreateUser(context.Background(), "admin", "password", webauth.RoleAdmin); err != nil {
		t.Fatalf("create admin: %v", err)
	}
	user, err := authSvc.CreateUser(context.Background(), "user", "password", webauth.RoleUser)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	sessionToken, csrfToken, _, err := authSvc.Login(context.Background(), "user", "password")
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

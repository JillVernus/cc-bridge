package middleware

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/credit"
	"github.com/JillVernus/cc-bridge/internal/database"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
)

// setupRouterWithAuth builds a minimal router with the auth middleware wired.
func setupRouterWithAuth(envCfg *config.EnvConfig) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(WebAuthMiddleware(envCfg, nil))

	// Protected management API
	r.GET("/api/channels", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	// SPA routes should pass through without access key
	r.GET("/", func(c *gin.Context) {
		c.String(http.StatusOK, "home")
	})
	r.GET("/dashboard", func(c *gin.Context) {
		c.String(http.StatusOK, "dashboard")
	})

	return r
}

func setupRouterWithAuthAndAPIKeyManager(envCfg *config.EnvConfig, apiKeyManager *apikey.Manager) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(WebAuthMiddlewareWithAPIKey(envCfg, nil, apiKeyManager))

	// Protected management APIs
	r.GET("/api/channels", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	r.GET("/api/messages/channels/current", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	return r
}

func newTestAPIKeyManager(t *testing.T) *apikey.Manager {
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

func createTestAPIKey(t *testing.T, manager *apikey.Manager, name string, isAdmin bool, allowedEndpoints []string) string {
	t.Helper()

	resp, err := manager.Create(&apikey.CreateAPIKeyRequest{
		Name:             name,
		IsAdmin:          isAdmin,
		AllowedEndpoints: allowedEndpoints,
	})
	if err != nil {
		t.Fatalf("create api key %s: %v", name, err)
	}
	return resp.Key
}

type testWebSessionAuthRouter struct {
	router         *gin.Engine
	userSession    string
	adminSession   string
	adminCSRFToken string
	adminAPIKey    string
	allowedAPIKey  string
	envCfg         *config.EnvConfig
}

func setupWebSessionAuthRouter(t *testing.T) testWebSessionAuthRouter {
	t.Helper()

	gin.SetMode(gin.TestMode)

	db, err := database.New(database.Config{
		Type: database.DialectSQLite,
		URL:  filepath.Join(t.TempDir(), "auth-router-test.db"),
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
	if _, err := authSvc.CreateUser(context.Background(), "portal-user", "strong-password", webauth.RoleUser); err != nil {
		t.Fatalf("create portal user: %v", err)
	}
	if _, err := authSvc.CreateUser(context.Background(), "portal-admin", "strong-password", webauth.RoleAdmin); err != nil {
		t.Fatalf("create portal admin: %v", err)
	}
	userSession, _, _, err := authSvc.Login(context.Background(), "portal-user", "strong-password")
	if err != nil {
		t.Fatalf("login user: %v", err)
	}
	adminSession, adminCSRFToken, _, err := authSvc.Login(context.Background(), "portal-admin", "strong-password")
	if err != nil {
		t.Fatalf("login admin: %v", err)
	}

	apiKeyManager, err := apikey.NewManagerWithDB(db)
	if err != nil {
		t.Fatalf("new api key manager: %v", err)
	}
	adminAPIKey := createTestAPIKey(t, apiKeyManager, "admin-api-key", true, nil)
	allowedAPIKey := createTestAPIKey(t, apiKeyManager, "messages-current-api-key", false, []string{EndpointPermissionMessagesChannelCurrent})

	envCfg := &config.EnvConfig{
		Env:              "development",
		ProxyAccessKey:   "bootstrap-secret-key",
		EnableWebUI:      true,
		HealthCheckPath:  "/health",
		EnableRateLimit:  false,
		ForwardProxyPort: 3001,
	}

	r := gin.New()
	r.POST("/api/auth/login", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	authGroup := r.Group("/api/auth")
	authGroup.Use(WebSessionMiddleware(authSvc), RequireWebAuth(authSvc))
	authGroup.GET("/me", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"id":       c.GetString(ContextKeyWebUserID),
			"username": c.GetString(ContextKeyWebUsername),
			"role":     c.GetString(ContextKeyWebUserRole),
		})
	})

	userGroup := r.Group("/api/users")
	userGroup.Use(WebSessionMiddleware(authSvc), RequireAdminWebAuth(authSvc))
	userGroup.GET("", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	userGroup.POST("", RequireCSRF(authSvc), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	adminGroup := r.Group("/api")
	adminGroup.Use(WebSessionMiddleware(authSvc), RequireAdminWebAuth(authSvc), RequireCSRF(authSvc))
	for _, route := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/channels"},
		{http.MethodGet, "/responses/channels"},
		{http.MethodGet, "/responses/channels/:id/test-mapping"},
		{http.MethodGet, "/gemini/channels"},
		{http.MethodGet, "/chat/channels"},
		{http.MethodGet, "/pricing"},
		{http.MethodGet, "/model-aliases"},
		{http.MethodGet, "/ratelimit"},
		{http.MethodGet, "/health/details"},
		{http.MethodGet, "/config/debug-log"},
		{http.MethodDelete, "/logs/debug"},
		{http.MethodGet, "/config/responses-websocket"},
		{http.MethodGet, "/config/user-agent"},
		{http.MethodGet, "/config/outbound-header-policy"},
		{http.MethodGet, "/config/failover"},
		{http.MethodPost, "/config/backup"},
		{http.MethodGet, "/config/backups"},
		{http.MethodPost, "/config/restore/snapshot.json"},
		{http.MethodGet, "/forward-proxy/config"},
		{http.MethodGet, "/forward-proxy/discovery"},
		{http.MethodGet, "/aliases"},
		{http.MethodGet, "/channels/usage"},
		{http.MethodPost, "/logs/cleanup"},
	} {
		route := route
		adminGroup.Handle(route.method, route.path, func(c *gin.Context) {
			c.JSON(http.StatusOK, gin.H{"ok": true})
		})
	}

	apiKeyOnly := WebAuthMiddlewareWithAPIKey(envCfg, nil, apiKeyManager)
	r.POST("/api/logs/hooks/anthropic", apiKeyOnly, func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	r.GET("/api/messages/channels/current", apiKeyOnly, func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	r.POST("/admin/config/reload", apiKeyOnly, func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	r.GET("/admin/dev/info", apiKeyOnly, func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})
	r.POST("/v1/messages", ProxyAuthMiddlewareWithAPIKey(envCfg, apiKeyManager), func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	return testWebSessionAuthRouter{
		router:         r,
		userSession:    userSession,
		adminSession:   adminSession,
		adminCSRFToken: adminCSRFToken,
		adminAPIKey:    adminAPIKey,
		allowedAPIKey:  allowedAPIKey,
		envCfg:         envCfg,
	}
}

func performRequest(router *gin.Engine, method, path string, headers map[string]string, sessionToken string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	if sessionToken != "" {
		req.AddCookie(&http.Cookie{Name: "cc_bridge_session", Value: sessionToken})
	}
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

type fakeCreditChecker struct {
	user       *webauth.User
	resolveErr error
	checkErr   error
	checkFunc  func(userID, role string) error

	resolveCalls int
	checkCalls   int
}

func (f *fakeCreditChecker) ResolveUser(ctx context.Context, userID string) (*webauth.User, error) {
	f.resolveCalls++
	if f.resolveErr != nil {
		return nil, f.resolveErr
	}
	if f.user != nil {
		return f.user, nil
	}
	return &webauth.User{ID: userID, Role: webauth.RoleUser}, nil
}

func (f *fakeCreditChecker) CheckUserCanSpend(ctx context.Context, userID, role string) error {
	f.checkCalls++
	if f.checkFunc != nil {
		return f.checkFunc(userID, role)
	}
	return f.checkErr
}

func TestCreditBalanceMiddlewareRejectsNormalUserAtZero(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(ContextKeyValidatedKey, &apikey.ValidatedKey{ID: 7, OwnerUserID: "user-1"})
		c.Next()
	})
	r.Use(CreditBalanceMiddleware(&fakeCreditChecker{checkErr: credit.ErrInsufficientCredit}))
	r.GET("/v1/messages", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/messages", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusPaymentRequired {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusPaymentRequired)
	}
	if !strings.Contains(w.Body.String(), "INSUFFICIENT_CREDIT") {
		t.Fatalf("body = %s", w.Body.String())
	}
}

func TestCreditBalanceMiddlewareAllowsNormalUserWithCredit(t *testing.T) {
	gin.SetMode(gin.TestMode)
	checker := &fakeCreditChecker{}
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(ContextKeyValidatedKey, &apikey.ValidatedKey{ID: 7, OwnerUserID: "user-1"})
		c.Next()
	})
	r.Use(CreditBalanceMiddleware(checker))
	r.GET("/v1/messages", func(c *gin.Context) {
		if got := c.GetString(ContextKeyAPIKeyOwnerRole); got != webauth.RoleUser {
			t.Fatalf("owner role = %q, want %q", got, webauth.RoleUser)
		}
		c.Status(http.StatusOK)
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/messages", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if checker.resolveCalls != 1 {
		t.Fatalf("resolve calls = %d, want 1", checker.resolveCalls)
	}
	if checker.checkCalls != 1 {
		t.Fatalf("check calls = %d, want 1", checker.checkCalls)
	}
}

func TestCreditBalanceMiddlewareAllowsAdminViaCreditServiceBypass(t *testing.T) {
	gin.SetMode(gin.TestMode)
	checker := &fakeCreditChecker{
		user: &webauth.User{ID: "admin-1", Role: webauth.RoleAdmin},
		checkFunc: func(userID, role string) error {
			if role == webauth.RoleAdmin {
				return nil
			}
			return credit.ErrInsufficientCredit
		},
	}
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(ContextKeyValidatedKey, &apikey.ValidatedKey{ID: 8, OwnerUserID: "admin-1"})
		c.Next()
	})
	r.Use(CreditBalanceMiddleware(checker))
	r.GET("/v1/messages", func(c *gin.Context) {
		if got := c.GetString(ContextKeyAPIKeyOwnerRole); got != webauth.RoleAdmin {
			t.Fatalf("owner role = %q, want %q", got, webauth.RoleAdmin)
		}
		c.Status(http.StatusOK)
	})

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/messages", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if checker.checkCalls != 1 {
		t.Fatalf("check calls = %d, want 1", checker.checkCalls)
	}
}

func TestCreditBalanceMiddlewareAllowsUnownedKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	checker := &fakeCreditChecker{checkErr: credit.ErrInsufficientCredit}
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(ContextKeyValidatedKey, &apikey.ValidatedKey{ID: 0, OwnerUserID: ""})
		c.Next()
	})
	r.Use(CreditBalanceMiddleware(checker))
	r.GET("/v1/messages", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/messages", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if checker.resolveCalls != 0 {
		t.Fatalf("resolve calls = %d, want 0", checker.resolveCalls)
	}
	if checker.checkCalls != 0 {
		t.Fatalf("check calls = %d, want 0", checker.checkCalls)
	}
}

func TestCreditBalanceMiddlewareAllowsNilChecker(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(ContextKeyValidatedKey, &apikey.ValidatedKey{ID: 7, OwnerUserID: "user-1"})
		c.Next()
	})
	r.Use(CreditBalanceMiddleware(nil))
	r.GET("/v1/messages", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/messages", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
}

func TestCreditBalanceMiddlewareResolveUserErrorFailsClosed(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set(ContextKeyValidatedKey, &apikey.ValidatedKey{ID: 7, OwnerUserID: "user-1"})
		c.Next()
	})
	r.Use(CreditBalanceMiddleware(&fakeCreditChecker{resolveErr: errors.New("user lookup failed")}))
	r.GET("/v1/messages", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/v1/messages", nil)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
	if !strings.Contains(w.Body.String(), "Invalid proxy access key") {
		t.Fatalf("body = %s", w.Body.String())
	}
}

func TestProxyRouteGroupUsesCreditMiddlewareAfterAPIKeyAuth(t *testing.T) {
	gin.SetMode(gin.TestMode)
	apiKeyManager := newTestAPIKeyManager(t)
	created, err := apiKeyManager.Create(&apikey.CreateAPIKeyRequest{
		Name:        "owned-proxy-key",
		OwnerUserID: "user-1",
	})
	if err != nil {
		t.Fatalf("create owned api key: %v", err)
	}

	r := gin.New()
	group := r.Group("/v1")
	UseProxyAuthAndCreditMiddleware(group, &config.EnvConfig{ProxyAccessKey: "bootstrap-secret-key"}, apiKeyManager, &fakeCreditChecker{checkErr: credit.ErrInsufficientCredit})
	group.POST("/messages", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	req.Header.Set("Authorization", "Bearer "+created.Key)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusPaymentRequired {
		t.Fatalf("status = %d, want %d; body=%s", w.Code, http.StatusPaymentRequired, w.Body.String())
	}
}

func TestProxyRouteGroupAllowsTypedNilCreditService(t *testing.T) {
	gin.SetMode(gin.TestMode)
	apiKeyManager := newTestAPIKeyManager(t)
	created, err := apiKeyManager.Create(&apikey.CreateAPIKeyRequest{
		Name:        "owned-proxy-key",
		OwnerUserID: "user-1",
	})
	if err != nil {
		t.Fatalf("create owned api key: %v", err)
	}

	var nilCreditService *credit.Service
	r := gin.New()
	group := r.Group("/v1")
	UseProxyAuthAndCreditMiddleware(group, &config.EnvConfig{ProxyAccessKey: "bootstrap-secret-key"}, apiKeyManager, nilCreditService)
	group.POST("/messages", func(c *gin.Context) { c.Status(http.StatusOK) })

	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	req.Header.Set("Authorization", "Bearer "+created.Key)
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d; body=%s", w.Code, http.StatusOK, w.Body.String())
	}
}

func TestWebAuthMiddleware_APIRequiresKey(t *testing.T) {
	envCfg := &config.EnvConfig{
		ProxyAccessKey:  "secret-key",
		EnableWebUI:     true,
		HealthCheckPath: "/health",
	}
	router := setupRouterWithAuth(envCfg)

	t.Run("missing key returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/channels", nil)
		w := httptest.NewRecorder()

		router.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
		}
	})

	t.Run("wrong key returns 401", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/channels", nil)
		req.Header.Set("x-api-key", "wrong")
		w := httptest.NewRecorder()

		router.ServeHTTP(w, req)

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
		}
	})

	t.Run("correct key allows access", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/channels", nil)
		req.Header.Set("x-api-key", envCfg.ProxyAccessKey)
		w := httptest.NewRecorder()

		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}
	})
}

func TestWebAuthMiddleware_SPAPassesThrough(t *testing.T) {
	envCfg := &config.EnvConfig{
		ProxyAccessKey:  "secret-key",
		EnableWebUI:     true,
		HealthCheckPath: "/health",
	}
	router := setupRouterWithAuth(envCfg)

	req := httptest.NewRequest(http.MethodGet, "/dashboard", nil)
	w := httptest.NewRecorder()

	router.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
}

func TestWebAuthMiddleware_MessagesCurrentChannelPermission(t *testing.T) {
	envCfg := &config.EnvConfig{
		ProxyAccessKey:  "secret-bootstrap-key",
		EnableWebUI:     true,
		HealthCheckPath: "/health",
	}
	apiKeyManager := newTestAPIKeyManager(t)
	router := setupRouterWithAuthAndAPIKeyManager(envCfg, apiKeyManager)

	nonAdminNoPerm := createTestAPIKey(t, apiKeyManager, "no-perm", false, nil)
	nonAdminMessagesOnly := createTestAPIKey(t, apiKeyManager, "messages-only", false, []string{"messages"})
	nonAdminCurrentOnly := createTestAPIKey(t, apiKeyManager, "messages-current-only", false, []string{EndpointPermissionMessagesChannelCurrent})
	adminNoPerm := createTestAPIKey(t, apiKeyManager, "admin", true, nil)

	t.Run("non-admin key without explicit permission denied", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/messages/channels/current", nil)
		req.Header.Set("x-api-key", nonAdminNoPerm)
		w := httptest.NewRecorder()

		router.ServeHTTP(w, req)

		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusForbidden)
		}
	})

	t.Run("non-admin key with messages permission only denied", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/messages/channels/current", nil)
		req.Header.Set("x-api-key", nonAdminMessagesOnly)
		w := httptest.NewRecorder()

		router.ServeHTTP(w, req)

		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusForbidden)
		}
	})

	t.Run("non-admin key with messages_current_channel permission allowed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/messages/channels/current", nil)
		req.Header.Set("x-api-key", nonAdminCurrentOnly)
		w := httptest.NewRecorder()

		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}
	})

	t.Run("admin key allowed", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/messages/channels/current", nil)
		req.Header.Set("x-api-key", adminNoPerm)
		w := httptest.NewRecorder()

		router.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}
	})

	t.Run("messages_current_channel key cannot access other admin API", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/channels", nil)
		req.Header.Set("x-api-key", nonAdminCurrentOnly)
		w := httptest.NewRecorder()

		router.ServeHTTP(w, req)

		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusForbidden)
		}
	})
}

func TestWebSessionMiddleware_RouteBoundaries(t *testing.T) {
	fixture := setupWebSessionAuthRouter(t)

	t.Run("valid web session reaches me endpoint", func(t *testing.T) {
		w := performRequest(fixture.router, http.MethodGet, "/api/auth/me", nil, fixture.userSession)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}
	})

	t.Run("user session cannot reach admin users endpoint", func(t *testing.T) {
		w := performRequest(fixture.router, http.MethodGet, "/api/users", nil, fixture.userSession)

		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusForbidden)
		}
	})

	t.Run("admin session reaches admin users endpoint", func(t *testing.T) {
		w := performRequest(fixture.router, http.MethodGet, "/api/users", nil, fixture.adminSession)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}
	})

	t.Run("mutating portal route without csrf token is forbidden", func(t *testing.T) {
		w := performRequest(fixture.router, http.MethodPost, "/api/users", nil, fixture.adminSession)

		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusForbidden)
		}
	})

	t.Run("mutating portal route with invalid csrf token is forbidden", func(t *testing.T) {
		w := performRequest(fixture.router, http.MethodPost, "/api/users", map[string]string{
			"X-CSRF-Token": "invalid-token",
		}, fixture.adminSession)

		if w.Code != http.StatusForbidden {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusForbidden)
		}
	})

	t.Run("mutating portal route with matching csrf token succeeds", func(t *testing.T) {
		w := performRequest(fixture.router, http.MethodPost, "/api/users", map[string]string{
			"X-CSRF-Token": fixture.adminCSRFToken,
		}, fixture.adminSession)

		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
		}
	})

	t.Run("route matrix protects admin-only portal families", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			method string
			path   string
		}{
			{name: "channels", method: http.MethodGet, path: "/api/channels"},
			{name: "responses channels", method: http.MethodGet, path: "/api/responses/channels"},
			{name: "responses composite routing preview", method: http.MethodGet, path: "/api/responses/channels/0/test-mapping?model=gpt-5.1"},
			{name: "gemini channels", method: http.MethodGet, path: "/api/gemini/channels"},
			{name: "chat channels", method: http.MethodGet, path: "/api/chat/channels"},
			{name: "pricing", method: http.MethodGet, path: "/api/pricing"},
			{name: "model aliases", method: http.MethodGet, path: "/api/model-aliases"},
			{name: "rate limit config", method: http.MethodGet, path: "/api/ratelimit"},
			{name: "health details", method: http.MethodGet, path: "/api/health/details"},
			{name: "debug log config", method: http.MethodGet, path: "/api/config/debug-log"},
			{name: "debug log maintenance", method: http.MethodDelete, path: "/api/logs/debug"},
			{name: "responses websocket config", method: http.MethodGet, path: "/api/config/responses-websocket"},
			{name: "user agent config", method: http.MethodGet, path: "/api/config/user-agent"},
			{name: "outbound header config", method: http.MethodGet, path: "/api/config/outbound-header-policy"},
			{name: "failover config", method: http.MethodGet, path: "/api/config/failover"},
			{name: "backup create", method: http.MethodPost, path: "/api/config/backup"},
			{name: "backup list", method: http.MethodGet, path: "/api/config/backups"},
			{name: "backup restore", method: http.MethodPost, path: "/api/config/restore/snapshot.json"},
			{name: "forward proxy config", method: http.MethodGet, path: "/api/forward-proxy/config"},
			{name: "forward proxy discovery", method: http.MethodGet, path: "/api/forward-proxy/discovery"},
			{name: "user aliases", method: http.MethodGet, path: "/api/aliases"},
			{name: "usage quota", method: http.MethodGet, path: "/api/channels/usage"},
			{name: "log maintenance", method: http.MethodPost, path: "/api/logs/cleanup"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				userResp := performRequest(fixture.router, tc.method, tc.path, nil, fixture.userSession)
				if userResp.Code != http.StatusForbidden {
					t.Fatalf("user status = %d, want %d", userResp.Code, http.StatusForbidden)
				}

				adminResp := performRequest(fixture.router, tc.method, tc.path, map[string]string{
					"X-CSRF-Token": fixture.adminCSRFToken,
				}, fixture.adminSession)
				if adminResp.Code != http.StatusOK {
					t.Fatalf("admin status = %d, want %d; body=%s", adminResp.Code, http.StatusOK, adminResp.Body.String())
				}
			})
		}
	})

	t.Run("api key cannot reach web-session portal endpoint", func(t *testing.T) {
		w := performRequest(fixture.router, http.MethodGet, "/api/auth/me", map[string]string{
			"x-api-key": fixture.adminAPIKey,
		}, "")

		if w.Code != http.StatusUnauthorized {
			t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
		}
	})

	t.Run("web session cannot reach api-key-only integration endpoints", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			method string
			path   string
		}{
			{name: "anthropic hook", method: http.MethodPost, path: "/api/logs/hooks/anthropic"},
			{name: "current messages channel", method: http.MethodGet, path: "/api/messages/channels/current"},
			{name: "config reload", method: http.MethodPost, path: "/admin/config/reload"},
			{name: "dev info", method: http.MethodGet, path: "/admin/dev/info"},
			{name: "proxy messages", method: http.MethodPost, path: "/v1/messages"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				w := performRequest(fixture.router, tc.method, tc.path, nil, fixture.adminSession)

				if w.Code != http.StatusUnauthorized {
					t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
				}
			})
		}
	})

	t.Run("api-key integration endpoints accept admin api key or allowed key", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			method string
			path   string
			key    string
		}{
			{name: "anthropic hook admin key", method: http.MethodPost, path: "/api/logs/hooks/anthropic", key: fixture.adminAPIKey},
			{name: "current messages channel admin key", method: http.MethodGet, path: "/api/messages/channels/current", key: fixture.adminAPIKey},
			{name: "current messages channel allowed key", method: http.MethodGet, path: "/api/messages/channels/current", key: fixture.allowedAPIKey},
			{name: "config reload admin key", method: http.MethodPost, path: "/admin/config/reload", key: fixture.adminAPIKey},
			{name: "dev info admin key", method: http.MethodGet, path: "/admin/dev/info", key: fixture.adminAPIKey},
			{name: "proxy messages admin key", method: http.MethodPost, path: "/v1/messages", key: fixture.adminAPIKey},
		} {
			t.Run(tc.name, func(t *testing.T) {
				w := performRequest(fixture.router, tc.method, tc.path, map[string]string{
					"x-api-key": tc.key,
				}, "")

				if w.Code != http.StatusOK {
					t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
				}
			})
		}
	})
}

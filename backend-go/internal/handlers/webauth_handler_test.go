package handlers

import (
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
	"github.com/JillVernus/cc-bridge/internal/credit"
	"github.com/JillVernus/cc-bridge/internal/database"
	"github.com/JillVernus/cc-bridge/internal/invoice"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/ratelimit"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
)

type webAuthHandlerFixture struct {
	router    *gin.Engine
	db        database.DB
	svc       *webauth.Service
	credit    *credit.Store
	creditSvc *credit.Service

	adminID string
	userID  string
}

func setupWebAuthHandlerFixture(t *testing.T, env string) webAuthHandlerFixture {
	t.Helper()

	gin.SetMode(gin.TestMode)

	db, err := database.New(database.Config{
		Type: database.DialectSQLite,
		URL:  filepath.Join(t.TempDir(), "webauth-handler-test.db"),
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

	svc := webauth.NewService(webauth.NewStore(db))
	admin, err := svc.CreateUser(context.Background(), "admin", "admin-password", webauth.RoleAdmin)
	if err != nil {
		t.Fatalf("create admin: %v", err)
	}
	user, err := svc.CreateUser(context.Background(), "user", "user-password", webauth.RoleUser)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	creditStore := credit.NewStore(db)
	creditSvc := credit.NewService(creditStore, svc.GetUserByID)
	authHandler := NewAuthHandler(svc, &config.EnvConfig{Env: env})
	userHandler := NewUserHandler(svc, creditSvc)
	creditHandler := NewCreditHandler(creditSvc, svc)
	invoiceSvc, err := invoice.NewService(db)
	if err != nil {
		t.Fatalf("create invoice service: %v", err)
	}
	invoiceHandler := NewInvoiceHandler(invoiceSvc)

	r := gin.New()
	apiGroup := r.Group("/api")
	apiGroup.POST("/auth/login", authHandler.Login)

	webGroup := apiGroup.Group("/")
	webGroup.Use(middleware.RequireWebAuth(svc))
	webGroup.GET("/auth/me", authHandler.Me)
	webGroup.POST("/auth/logout", middleware.RequireCSRF(svc), authHandler.Logout)
	webGroup.POST("/auth/change-password", middleware.RequireCSRF(svc), authHandler.ChangePassword)
	RegisterPortalInvoiceRoutes(webGroup, invoiceHandler, svc)

	adminGroup := apiGroup.Group("/")
	adminGroup.Use(middleware.RequireAdminWebAuth(svc))
	adminGroup.GET("/users", userHandler.ListUsers)
	adminGroup.POST("/users", middleware.RequireCSRF(svc), userHandler.CreateUser)
	adminGroup.POST("/users/:id/disable", middleware.RequireCSRF(svc), userHandler.DisableUser)
	adminGroup.POST("/users/:id/enable", middleware.RequireCSRF(svc), userHandler.EnableUser)
	adminGroup.PUT("/users/:id/role", middleware.RequireCSRF(svc), userHandler.SetRole)
	adminGroup.PUT("/users/:id/permissions", middleware.RequireCSRF(svc), userHandler.SetPermissions)
	adminGroup.PUT("/users/:id/billing", middleware.RequireCSRF(svc), userHandler.SetBillingProfile)
	adminGroup.POST("/users/:id/reset-password", middleware.RequireCSRF(svc), userHandler.ResetPassword)
	adminGroup.POST("/users/:id/revoke-sessions", middleware.RequireCSRF(svc), userHandler.RevokeSessions)

	creditAdminGroup := apiGroup.Group("/")
	creditAdminGroup.Use(middleware.RequireAdminWebAuth(svc))
	creditAdminGroup.Use(middleware.RequireCSRF(svc))
	RegisterPortalCreditRoutes(webGroup, creditAdminGroup, creditHandler)
	RegisterAdminInvoiceRoutes(creditAdminGroup, invoiceHandler)

	return webAuthHandlerFixture{
		router:    r,
		db:        db,
		svc:       svc,
		credit:    creditStore,
		creditSvc: creditSvc,
		adminID:   admin.ID,
		userID:    user.ID,
	}
}

func TestPortalCreditMeRouteRequiresWebSession(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/credits/me", nil, nil, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d; body=%s", w.Code, http.StatusUnauthorized, w.Body.String())
	}
}

func TestPortalCreditGrantRouteRequiresAdminWebAuthAndCSRF(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	userCookie, userCSRF, _ := loginViaHandler(t, fixture, "user", "user-password")

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/users/"+fixture.userID+"/credits", gin.H{
		"amount": 10,
		"remark": "non-admin",
	}, userCookie, userCSRF)
	if w.Code != http.StatusForbidden {
		t.Fatalf("non-admin status = %d, want %d; body=%s", w.Code, http.StatusForbidden, w.Body.String())
	}

	adminCookie, _, _ := loginViaHandler(t, fixture, "admin", "admin-password")
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/users/"+fixture.userID+"/credits", gin.H{
		"amount": 10,
		"remark": "missing csrf",
	}, adminCookie, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("missing csrf status = %d, want %d; body=%s", w.Code, http.StatusForbidden, w.Body.String())
	}
}

func performWebAuthJSONRequest(t *testing.T, router *gin.Engine, method, path string, body any, sessionCookie *http.Cookie, csrfToken string) *httptest.ResponseRecorder {
	t.Helper()

	var reader *bytes.Reader
	if body == nil {
		reader = bytes.NewReader(nil)
	} else {
		payload, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(payload)
	}

	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if sessionCookie != nil {
		req.AddCookie(sessionCookie)
	}
	if csrfToken != "" {
		req.Header.Set("X-CSRF-Token", csrfToken)
	}

	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	return w
}

func loginViaHandler(t *testing.T, fixture webAuthHandlerFixture, username, password string) (*http.Cookie, string, webauth.CurrentUser) {
	t.Helper()

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/auth/login", gin.H{
		"username": username,
		"password": password,
	}, nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("login status = %d, body=%s", w.Code, w.Body.String())
	}

	var body struct {
		User      webauth.CurrentUser `json:"user"`
		CSRFToken string              `json:"csrfToken"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode login response: %v", err)
	}
	if body.CSRFToken == "" {
		t.Fatal("expected csrf token")
	}

	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == middleware.WebSessionCookieName {
			return cookie, body.CSRFToken, body.User
		}
	}
	t.Fatalf("expected %s cookie", middleware.WebSessionCookieName)
	return nil, "", webauth.CurrentUser{}
}

func TestWebAuthLoginSetsCookieAndReturnsUserAndCSRFToken(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")

	cookie, csrfToken, user := loginViaHandler(t, fixture, "admin", "admin-password")

	if user.ID != fixture.adminID || user.Username != "admin" || user.Role != webauth.RoleAdmin || user.Status != webauth.UserStatusActive {
		t.Fatalf("unexpected user response: %+v", user)
	}
	if csrfToken == "" {
		t.Fatal("expected csrf token")
	}
	if cookie.Value == "" {
		t.Fatal("expected session cookie value")
	}
	if !cookie.HttpOnly {
		t.Fatal("expected HttpOnly cookie")
	}
	if cookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("sameSite = %v, want %v", cookie.SameSite, http.SameSiteLaxMode)
	}
	if cookie.MaxAge != int((7*24*time.Hour)/time.Second) {
		t.Fatalf("maxAge = %d, want 7 days", cookie.MaxAge)
	}

	minExpires := time.Now().UTC().Add(7 * 24 * time.Hour).Add(-10 * time.Second)
	maxExpires := time.Now().UTC().Add(7 * 24 * time.Hour).Add(10 * time.Second)
	if cookie.Expires.Before(minExpires) || cookie.Expires.After(maxExpires) {
		t.Fatalf("cookie expiry %s outside expected window [%s, %s]", cookie.Expires, minExpires, maxExpires)
	}
	if cookie.Secure {
		t.Fatal("development cookie should not be secure")
	}
}

func TestWebAuthLoginCookieIsSecureInProduction(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "production")

	cookie, _, _ := loginViaHandler(t, fixture, "admin", "admin-password")

	if !cookie.Secure {
		t.Fatal("expected production session cookie to be secure")
	}
}

func TestWebAuthLoginDisabledUserReturnsGenericUnauthorized(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")

	if err := fixture.svc.DisableUser(context.Background(), fixture.adminID, fixture.userID); err != nil {
		t.Fatalf("disable user: %v", err)
	}

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/auth/login", gin.H{
		"username": "user",
		"password": "user-password",
	}, nil, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("disabled login status = %d, want %d; body=%s", w.Code, http.StatusUnauthorized, w.Body.String())
	}
	if strings.Contains(strings.ToLower(w.Body.String()), "disabled") {
		t.Fatalf("disabled login response is enumerable: %s", w.Body.String())
	}
	for _, cookie := range w.Result().Cookies() {
		if cookie.Name == middleware.WebSessionCookieName && cookie.Value != "" {
			t.Fatalf("disabled login set session cookie: %+v", cookie)
		}
	}
}

func TestWebAuthLoginRecordsFailuresAndClearsOnSuccess(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	limiter := middleware.NewAuthFailureRateLimiterWithConfig(ratelimit.AuthFailureConfig{
		Enabled: true,
		Thresholds: []ratelimit.AuthFailureThreshold{
			{Failures: 2, BlockMinutes: 5},
		},
	})
	t.Cleanup(limiter.Stop)
	clientIP := "192.0.2.10"

	authHandler := NewAuthHandler(fixture.svc, &config.EnvConfig{Env: "development"})
	authHandler.SetFailureLimiter(limiter)
	router := gin.New()
	router.POST("/api/auth/login", authHandler.Login)

	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"wrong"}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = clientIP + ":1234"
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusUnauthorized {
			t.Fatalf("failed login %d status = %d, want %d", i+1, w.Code, http.StatusUnauthorized)
		}
	}
	if !limiter.IsBlocked(clientIP) {
		t.Fatalf("expected failed portal logins to block %s", clientIP)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"admin-password"}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = clientIP + ":1234"
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("blocked login status = %d, want %d; body=%s", w.Code, http.StatusTooManyRequests, w.Body.String())
	}

	limiter.ClearFailures(clientIP, middleware.PortalLoginCredential("admin"))
	req = httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"username":"admin","password":"admin-password"}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = clientIP + ":1234"
	w = httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("successful login status = %d, want %d; body=%s", w.Code, http.StatusOK, w.Body.String())
	}
	if limiter.IsBlocked(clientIP) {
		t.Fatalf("expected successful portal login to clear failures for %s", clientIP)
	}
}

func TestWebAuthMeReturnsCurrentUserAndKeepsExistingCSRFTokenValid(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	cookie, firstCSRFToken, _ := loginViaHandler(t, fixture, "user", "user-password")

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/auth/me", nil, cookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("me status = %d, body=%s", w.Code, w.Body.String())
	}

	var body struct {
		User      webauth.CurrentUser `json:"user"`
		CSRFToken string              `json:"csrfToken"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode me response: %v", err)
	}
	if body.User.ID != fixture.userID || body.User.Username != "user" || body.User.Role != webauth.RoleUser {
		t.Fatalf("unexpected user response: %+v", body.User)
	}
	if body.CSRFToken == "" {
		t.Fatal("expected csrf token")
	}

	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/auth/change-password", gin.H{
		"oldPassword": "user-password",
		"newPassword": "new-user-password",
	}, cookie, firstCSRFToken)
	if w.Code != http.StatusOK {
		t.Fatalf("original csrf status = %d, body=%s", w.Code, w.Body.String())
	}
}

func TestWebAuthLogoutClearsCookieAndRevokesSession(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	cookie, csrfToken, _ := loginViaHandler(t, fixture, "user", "user-password")

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/auth/logout", nil, cookie, csrfToken)
	if w.Code != http.StatusOK {
		t.Fatalf("logout status = %d, body=%s", w.Code, w.Body.String())
	}

	var cleared *http.Cookie
	for _, responseCookie := range w.Result().Cookies() {
		if responseCookie.Name == middleware.WebSessionCookieName {
			cleared = responseCookie
			break
		}
	}
	if cleared == nil {
		t.Fatalf("expected cleared %s cookie", middleware.WebSessionCookieName)
	}
	if cleared.Value != "" || cleared.MaxAge >= 0 || cleared.Expires.After(time.Now()) {
		t.Fatalf("expected clearing cookie, got %+v", cleared)
	}

	w = performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/auth/me", nil, cookie, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("me after logout status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestWebAuthExpiredSessionIsRejected(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	cookie, _, _ := loginViaHandler(t, fixture, "user", "user-password")

	if _, err := fixture.db.ExecContext(context.Background(), `UPDATE web_sessions SET expires_at = ?`, time.Now().UTC().Add(-time.Minute)); err != nil {
		t.Fatalf("expire sessions: %v", err)
	}

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/auth/me", nil, cookie, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expired session status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestWebAuthChangePasswordRequiresOldPassword(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	cookie, csrfToken, _ := loginViaHandler(t, fixture, "user", "user-password")

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/auth/change-password", gin.H{
		"oldPassword": "wrong-password",
		"newPassword": "new-user-password",
	}, cookie, csrfToken)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusUnauthorized)
	}

	if _, _, _, err := fixture.svc.Login(context.Background(), "user", "new-user-password"); err == nil {
		t.Fatal("password changed despite wrong old password")
	}
}

func TestWebAuthChangePasswordRejectsBlankNewPassword(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	cookie, csrfToken, _ := loginViaHandler(t, fixture, "user", "user-password")

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/auth/change-password", gin.H{
		"oldPassword": "user-password",
		"newPassword": " ",
	}, cookie, csrfToken)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d; body=%s", w.Code, http.StatusBadRequest, w.Body.String())
	}

	if _, _, _, err := fixture.svc.Login(context.Background(), "user", "user-password"); err != nil {
		t.Fatalf("expected old password to remain valid: %v", err)
	}
}

func TestWebAuthMutatingRoutesRequireValidCSRFToken(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	cookie, csrfToken, _ := loginViaHandler(t, fixture, "admin", "admin-password")

	routes := []struct {
		method string
		path   string
		body   any
	}{
		{method: http.MethodPost, path: "/api/auth/logout"},
		{method: http.MethodPost, path: "/api/auth/change-password", body: gin.H{"oldPassword": "admin-password", "newPassword": "new-admin-password"}},
		{method: http.MethodPost, path: "/api/users", body: gin.H{"username": "new-user", "password": "strong-password", "role": webauth.RoleUser}},
		{method: http.MethodPost, path: "/api/users/" + fixture.userID + "/disable"},
		{method: http.MethodPost, path: "/api/users/" + fixture.userID + "/enable"},
		{method: http.MethodPut, path: "/api/users/" + fixture.userID + "/role", body: gin.H{"role": webauth.RoleAdmin}},
		{method: http.MethodPut, path: "/api/users/" + fixture.userID + "/permissions", body: gin.H{"allowedEndpoints": []string{"messages"}, "allowedModels": []string{"gpt-*"}}},
		{method: http.MethodPut, path: "/api/users/" + fixture.userID + "/billing", body: gin.H{"companyName": "CSRF Co", "address": "123 St", "attn": "Tester"}},
		{method: http.MethodPost, path: "/api/users/" + fixture.userID + "/reset-password", body: gin.H{"password": "reset-password"}},
		{method: http.MethodPost, path: "/api/users/" + fixture.userID + "/revoke-sessions"},
		{method: http.MethodPost, path: "/api/users/" + fixture.userID + "/credits", body: gin.H{"amount": 10, "remark": "csrf check"}},
		{method: http.MethodPut, path: "/api/invoice/settings", body: gin.H{"companyName": "Provider Co"}},
		{method: http.MethodPost, path: "/api/invoice/settings/assets/logo"},
		{method: http.MethodDelete, path: "/api/invoice/settings/assets/logo"},
	}

	for _, route := range routes {
		t.Run(route.method+" "+route.path+" missing csrf", func(t *testing.T) {
			w := performWebAuthJSONRequest(t, fixture.router, route.method, route.path, route.body, cookie, "")
			if w.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want %d", w.Code, http.StatusForbidden)
			}
		})
		t.Run(route.method+" "+route.path+" invalid csrf", func(t *testing.T) {
			w := performWebAuthJSONRequest(t, fixture.router, route.method, route.path, route.body, cookie, "invalid")
			if w.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want %d", w.Code, http.StatusForbidden)
			}
		})
	}

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/users", gin.H{
		"username": "valid-csrf-user",
		"password": "strong-password",
		"role":     webauth.RoleUser,
	}, cookie, csrfToken)
	if w.Code != http.StatusCreated {
		t.Fatalf("valid csrf status = %d, body=%s", w.Code, w.Body.String())
	}
}

func TestUserManagementAdminLifecycle(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	cookie, csrfToken, _ := loginViaHandler(t, fixture, "admin", "admin-password")

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/users", nil, cookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("list users status = %d, body=%s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "passwordHash") ||
		strings.Contains(w.Body.String(), "PasswordHash") ||
		strings.Contains(w.Body.String(), "admin-password") ||
		strings.Contains(w.Body.String(), "$2") {
		t.Fatalf("list users leaked password data: %s", w.Body.String())
	}

	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/users", gin.H{
		"username": "managed",
		"password": "managed-password",
		"role":     webauth.RoleUser,
	}, cookie, csrfToken)
	if w.Code != http.StatusCreated {
		t.Fatalf("create user status = %d, body=%s", w.Code, w.Body.String())
	}
	var createBody struct {
		User webauth.CurrentUser `json:"user"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &createBody); err != nil {
		t.Fatalf("decode created user: %v", err)
	}
	if createBody.User.Username != "managed" || createBody.User.Role != webauth.RoleUser || createBody.User.Status != webauth.UserStatusActive {
		t.Fatalf("unexpected created user: %+v", createBody.User)
	}

	managedCookie, _, _ := loginViaHandler(t, fixture, "managed", "managed-password")

	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/users/"+createBody.User.ID+"/disable", nil, cookie, csrfToken)
	if w.Code != http.StatusOK {
		t.Fatalf("disable user status = %d, body=%s", w.Code, w.Body.String())
	}
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/auth/me", nil, managedCookie, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("disabled user session status = %d, want %d", w.Code, http.StatusUnauthorized)
	}

	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/users/"+createBody.User.ID+"/enable", nil, cookie, csrfToken)
	if w.Code != http.StatusOK {
		t.Fatalf("enable user status = %d, body=%s", w.Code, w.Body.String())
	}

	managedCookie, _, _ = loginViaHandler(t, fixture, "managed", "managed-password")
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPut, "/api/users/"+createBody.User.ID+"/role", gin.H{
		"role": webauth.RoleAdmin,
	}, cookie, csrfToken)
	if w.Code != http.StatusOK {
		t.Fatalf("promote user status = %d, body=%s", w.Code, w.Body.String())
	}

	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPut, "/api/users/"+createBody.User.ID+"/role", gin.H{
		"role": webauth.RoleUser,
	}, cookie, csrfToken)
	if w.Code != http.StatusOK {
		t.Fatalf("demote user status = %d, body=%s", w.Code, w.Body.String())
	}
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/auth/me", nil, managedCookie, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("demoted user session status = %d, want %d", w.Code, http.StatusUnauthorized)
	}

	managedCookie, _, _ = loginViaHandler(t, fixture, "managed", "managed-password")
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/users/"+createBody.User.ID+"/reset-password", gin.H{
		"password": "reset-password",
	}, cookie, csrfToken)
	if w.Code != http.StatusOK {
		t.Fatalf("reset password status = %d, body=%s", w.Code, w.Body.String())
	}
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/auth/me", nil, managedCookie, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("reset password session status = %d, want %d", w.Code, http.StatusUnauthorized)
	}

	managedCookie, _, _ = loginViaHandler(t, fixture, "managed", "reset-password")
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/users/"+createBody.User.ID+"/revoke-sessions", nil, cookie, csrfToken)
	if w.Code != http.StatusOK {
		t.Fatalf("revoke sessions status = %d, body=%s", w.Code, w.Body.String())
	}
	w = performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/auth/me", nil, managedCookie, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("revoked session status = %d, want %d", w.Code, http.StatusUnauthorized)
	}
}

func TestUserManagementCanUpdateUserPermissionPolicy(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	cookie, csrfToken, _ := loginViaHandler(t, fixture, "admin", "admin-password")

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodPut, "/api/users/"+fixture.userID+"/permissions", gin.H{
		"allowedEndpoints": []string{"messages", "responses"},
		"allowedModels":    []string{"gpt-*"},
	}, cookie, csrfToken)
	if w.Code != http.StatusOK {
		t.Fatalf("set permissions status = %d, body=%s", w.Code, w.Body.String())
	}

	var body struct {
		User webauth.CurrentUser `json:"user"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode permissions response: %v", err)
	}
	if !sameStrings(body.User.AllowedEndpoints, []string{"messages", "responses"}) {
		t.Fatalf("allowed endpoints = %#v", body.User.AllowedEndpoints)
	}
	if !sameStrings(body.User.AllowedModels, []string{"gpt-*"}) {
		t.Fatalf("allowed models = %#v", body.User.AllowedModels)
	}

	w = performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/users", nil, cookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("list users status = %d, body=%s", w.Code, w.Body.String())
	}
	var listBody struct {
		Users []webauth.CurrentUser `json:"users"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &listBody); err != nil {
		t.Fatalf("decode users response: %v", err)
	}
	user := findCurrentUserByID(t, listBody.Users, fixture.userID)
	if !sameStrings(user.AllowedEndpoints, []string{"messages", "responses"}) || !sameStrings(user.AllowedModels, []string{"gpt-*"}) {
		t.Fatalf("listed user permissions endpoints=%#v models=%#v", user.AllowedEndpoints, user.AllowedModels)
	}
}

func TestUserManagementListIncludesCreditFields(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	cookie, _, _ := loginViaHandler(t, fixture, "admin", "admin-password")

	if _, _, err := fixture.creditSvc.GrantCredit(context.Background(), credit.GrantCreditCommand{
		ActorUserID:  fixture.adminID,
		TargetUserID: fixture.userID,
		Amount:       12.5,
		Remark:       "seed balance",
	}); err != nil {
		t.Fatalf("grant seed credit: %v", err)
	}

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/users", nil, cookie, "")
	if w.Code != http.StatusOK {
		t.Fatalf("list users status = %d, body=%s", w.Code, w.Body.String())
	}

	var body struct {
		Users []webauth.CurrentUser `json:"users"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode users response: %v", err)
	}

	admin := findCurrentUserByID(t, body.Users, fixture.adminID)
	if !admin.CreditUnlimited || admin.CreditBalance != nil {
		t.Fatalf("admin credit fields = balance:%v unlimited:%v, want unlimited only", admin.CreditBalance, admin.CreditUnlimited)
	}

	user := findCurrentUserByID(t, body.Users, fixture.userID)
	if user.CreditUnlimited || user.CreditBalance == nil || *user.CreditBalance != 12.5 {
		t.Fatalf("user credit fields = balance:%v unlimited:%v, want balance 12.5", user.CreditBalance, user.CreditUnlimited)
	}
}

func TestUserManagementRejectsBlankPasswords(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	cookie, csrfToken, _ := loginViaHandler(t, fixture, "admin", "admin-password")

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/users", gin.H{
		"username": "blank-password",
		"password": " ",
		"role":     webauth.RoleUser,
	}, cookie, csrfToken)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("create blank password status = %d, want %d; body=%s", w.Code, http.StatusBadRequest, w.Body.String())
	}

	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/users/"+fixture.userID+"/reset-password", gin.H{
		"password": " ",
	}, cookie, csrfToken)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("reset blank password status = %d, want %d; body=%s", w.Code, http.StatusBadRequest, w.Body.String())
	}
}

func TestUserManagementRejectsWeakPasswords(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	cookie, csrfToken, _ := loginViaHandler(t, fixture, "admin", "admin-password")

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/users", gin.H{
		"username": "weak-password",
		"password": "short",
		"role":     webauth.RoleUser,
	}, cookie, csrfToken)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("create weak password status = %d, want %d; body=%s", w.Code, http.StatusBadRequest, w.Body.String())
	}

	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/users/"+fixture.userID+"/reset-password", gin.H{
		"password": "short",
	}, cookie, csrfToken)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("reset weak password status = %d, want %d; body=%s", w.Code, http.StatusBadRequest, w.Body.String())
	}
}

func TestUserCannotAccessUsersAPI(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	cookie, _, _ := loginViaHandler(t, fixture, "user", "user-password")

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/users", nil, cookie, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusForbidden)
	}
}

func TestUserManagementRejectsInvalidRole(t *testing.T) {
	fixture := setupWebAuthHandlerFixture(t, "development")
	cookie, csrfToken, _ := loginViaHandler(t, fixture, "admin", "admin-password")

	w := performWebAuthJSONRequest(t, fixture.router, http.MethodPost, "/api/users", gin.H{
		"username": "bad-role",
		"password": "password",
		"role":     "owner",
	}, cookie, csrfToken)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("create invalid role status = %d, want %d", w.Code, http.StatusBadRequest)
	}

	w = performWebAuthJSONRequest(t, fixture.router, http.MethodPut, "/api/users/"+fixture.userID+"/role", gin.H{
		"role": "owner",
	}, cookie, csrfToken)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("set invalid role status = %d, want %d", w.Code, http.StatusBadRequest)
	}
}

func findCurrentUserByID(t *testing.T, users []webauth.CurrentUser, userID string) webauth.CurrentUser {
	t.Helper()

	for _, user := range users {
		if user.ID == userID {
			return user
		}
	}
	t.Fatalf("user %s not found in %+v", userID, users)
	return webauth.CurrentUser{}
}

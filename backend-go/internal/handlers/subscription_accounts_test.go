package handlers

import (
	"net/http"
	"strings"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/gin-gonic/gin"
)

func TestSetForwardProxySubscriptionAlias(t *testing.T) {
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
	group.PUT("/subscription-accounts/alias", SetForwardProxySubscriptionAlias(manager))
	group.GET("/config", GetForwardProxyConfig(nil, manager))
	adminCookie, adminCSRF, _ := loginViaHandler(t, fixture, "admin", "admin-password")
	userCookie, userCSRF, _ := loginViaHandler(t, fixture, "user", "user-password")
	valid := gin.H{"provider": "claude", "accountId": "org-a", "alias": "Engineering"}
	for _, tc := range []struct {
		name   string
		cookie *http.Cookie
		csrf   string
		body   any
		status int
	}{
		{"anonymous", nil, "", valid, http.StatusUnauthorized},
		{"normal user", userCookie, userCSRF, valid, http.StatusForbidden},
		{"missing CSRF", adminCookie, "", valid, http.StatusForbidden},
		{"bad provider", adminCookie, adminCSRF, gin.H{"provider": "other", "accountId": "a"}, http.StatusBadRequest},
		{"blank identity", adminCookie, adminCSRF, gin.H{"provider": "claude", "accountId": " "}, http.StatusBadRequest},
		{"long identity", adminCookie, adminCSRF, gin.H{"provider": "claude", "accountId": strings.Repeat("a", 257)}, http.StatusBadRequest},
		{"valid", adminCookie, adminCSRF, valid, http.StatusOK},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response := performWebAuthJSONRequest(t, fixture.router, http.MethodPut, "/api/forward-proxy/subscription-accounts/alias", tc.body, tc.cookie, tc.csrf)
			if response.Code != tc.status {
				t.Fatalf("got %d, want %d: %s", response.Code, tc.status, response.Body.String())
			}
		})
	}
	response := performWebAuthJSONRequest(t, fixture.router, http.MethodGet, "/api/forward-proxy/config", nil, adminCookie, "")
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"claudeAccountAliases":{"org-a":"Engineering"}`) || !strings.Contains(response.Body.String(), `"available":false`) {
		t.Fatalf("disabled proxy did not retain labels: %d %s", response.Code, response.Body.String())
	}
	response = performWebAuthJSONRequest(t, fixture.router, http.MethodPut, "/api/forward-proxy/subscription-accounts/alias", gin.H{"provider": "claude", "accountId": "org-a", "alias": ""}, adminCookie, adminCSRF)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"claude:org-a":""`) {
		t.Fatal("clearing label failed")
	}
}

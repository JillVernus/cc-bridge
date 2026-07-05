package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
)

func TestWriteUpstreamErrorResponseSanitizesNormalUserOwnedKey(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/proxy", func(c *gin.Context) {
		c.Set(middleware.ContextKeyAPIKeyOwnerRole, webauth.RoleUser)
		writeUpstreamErrorResponse(c, http.StatusTooManyRequests, []byte(`{"error":{"message":"quota exceeded for secret-channel"}}`))
	})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/proxy", nil))

	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusTooManyRequests)
	}
	body := w.Body.String()
	if strings.Contains(body, "quota exceeded") || strings.Contains(body, "secret-channel") {
		t.Fatalf("sanitized user response leaked upstream body: %s", body)
	}
	if !strings.Contains(body, "Please try again later") || !strings.Contains(body, "upstream_429") {
		t.Fatalf("sanitized user response missing generic message/code: %s", body)
	}
}

func TestWriteUpstreamErrorResponseKeepsAdminOwnedKeyBody(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	router.GET("/proxy", func(c *gin.Context) {
		c.Set(middleware.ContextKeyAPIKeyOwnerRole, webauth.RoleAdmin)
		writeUpstreamErrorResponse(c, http.StatusForbidden, []byte(`{"error":{"message":"admin-visible upstream detail"}}`))
	})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/proxy", nil))

	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusForbidden)
	}
	if !strings.Contains(w.Body.String(), "admin-visible upstream detail") {
		t.Fatalf("admin response should keep upstream body, got: %s", w.Body.String())
	}
}

package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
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

func TestWriteUpstreamErrorWithOptionalDebugLogSanitizesNormalUserDebugBody(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfgManager := newTestConfigManagerWithConfig(t, config.Config{
		DebugLog: config.DebugLogConfig{
			Enabled:        true,
			RetentionHours: 24,
			MaxBodySize:    1024 * 1024,
		},
	})
	reqLogManager := newTestRequestLogManager(t)
	requestLogID := addPendingLogForTest(t, reqLogManager, time.Now(), "/v1/messages", "claude", "claude-sonnet-4", false, 1, "secret-channel")

	router := gin.New()
	router.GET("/proxy", func(c *gin.Context) {
		c.Set(middleware.ContextKeyAPIKeyOwnerRole, webauth.RoleUser)
		StoreDebugRequestData(c, []byte(`{"model":"claude-sonnet-4"}`))
		WriteUpstreamErrorWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, http.StatusInternalServerError, []byte(`{"error":{"message":"500 timeout from secret-channel"}}`))
	})

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/proxy", nil))

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusInternalServerError)
	}
	if strings.Contains(w.Body.String(), "secret-channel") || strings.Contains(w.Body.String(), "500 timeout") {
		t.Fatalf("sanitized user response leaked failover body: %s", w.Body.String())
	}

	debugEntry := waitForDebugLogForTest(t, reqLogManager, requestLogID)
	if strings.Contains(debugEntry.ResponseBody, "secret-channel") || strings.Contains(debugEntry.ResponseBody, "500 timeout") {
		t.Fatalf("sanitized user debug response body leaked failover body: %s", debugEntry.ResponseBody)
	}
	if !strings.Contains(debugEntry.ResponseBody, "Please try again later") || !strings.Contains(debugEntry.ResponseBody, "upstream_500") {
		t.Fatalf("sanitized user debug response missing generic message/code: %s", debugEntry.ResponseBody)
	}
}

func waitForDebugLogForTest(t *testing.T, manager *requestlog.Manager, requestLogID string) *requestlog.DebugLogEntry {
	t.Helper()

	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		entry, err := manager.GetDebugLog(requestLogID)
		if err != nil {
			t.Fatalf("GetDebugLog failed: %v", err)
		}
		if entry != nil {
			return entry
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("expected debug log for %s", requestLogID)
	return nil
}

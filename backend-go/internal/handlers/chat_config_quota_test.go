package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/gin-gonic/gin"
)

// The Chat pool has no quota storage, so its channels must not carry quota settings.
func TestChatChannelsHaveNoQuotaSettings(t *testing.T) {
	gin.SetMode(gin.TestMode)
	resetAt := time.Now().Add(24 * time.Hour)
	const quotaFields = `"quotaType":"requests","quotaLimit":10,"quotaResetInterval":1,"quotaResetUnit":"days","quotaResetAt":"2030-01-01T00:00:00Z","quotaModels":["gpt"],"quotaResetMode":"rolling"`

	tests := []struct {
		name    string
		method  string
		path    string
		body    string
		channel int
	}{
		{"add ignores them", http.MethodPost, "/api/chat/channels", `{"name":"New","baseUrl":"https://example.com",` + quotaFields + `}`, 1},
		{"update ignores them", http.MethodPut, "/api/chat/channels/0", `{"name":"Old",` + quotaFields + `}`, 0},
		{"any update clears saved ones", http.MethodPut, "/api/chat/channels/0", `{"description":"x"}`, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := createTestConfigManager(t, config.Config{ChatUpstream: []config.UpstreamConfig{{
				ID: "old", Name: "Old", BaseURL: "https://example.com", ServiceType: "openai", APIKeys: []string{"k"},
				QuotaType: "credit", QuotaLimit: 5, QuotaResetAt: &resetAt, QuotaResetInterval: 1, QuotaResetUnit: "days",
				QuotaModels: []string{"gpt"}, QuotaResetMode: "fixed",
			}}})
			router := gin.New()
			router.GET("/api/chat/channels", GetChatUpstreams(cfg))
			router.POST("/api/chat/channels", AddChatUpstream(cfg))
			router.PUT("/api/chat/channels/:id", UpdateChatUpstream(cfg, nil))
			send := func(method, path, body string) *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
				if rec.Code != http.StatusOK {
					t.Fatalf("%s %s: status %d body=%s", method, path, rec.Code, rec.Body.String())
				}
				return rec
			}

			send(tt.method, tt.path, tt.body)

			got := cfg.GetConfig().ChatUpstream[tt.channel]
			if got.QuotaType != "" || got.QuotaLimit != 0 || got.QuotaResetAt != nil || got.QuotaResetInterval != 0 ||
				got.QuotaResetUnit != "" || len(got.QuotaModels) != 0 || got.QuotaResetMode != "" {
				t.Fatalf("quota settings remain: %+v", got)
			}
			if body := send(http.MethodGet, "/api/chat/channels", "").Body.String(); strings.Contains(body, "quota") {
				t.Fatalf("list still contains quota settings: %s", body)
			}
		})
	}
}

package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/gin-gonic/gin"
)

// What the form of a new channel sends has to be there when the channel is opened again.
func TestCreatedChannelKeepsPriceMultipliersAndStreamUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)

	pools := map[string]struct {
		add, list func(*config.ConfigManager) gin.HandlerFunc
	}{
		"gemini": {AddGeminiUpstream, GetGeminiUpstreams},
		"chat":   {AddChatUpstream, GetChatUpstreams},
	}
	for name, pool := range pools {
		t.Run(name, func(t *testing.T) {
			cfgManager := createTestConfigManager(t, config.Config{})
			router := gin.New()
			router.POST("/channels", pool.add(cfgManager))
			router.GET("/channels", pool.list(cfgManager))

			body := `{"name":"Relay","baseUrl":"https://relay.example","serviceType":"openai","apiKeys":["k"],` +
				`"priceMultipliers":{"_default":{"outputMultiplier":0.5}},"streamUsageUnsupported":true}`
			created := httptest.NewRecorder()
			router.ServeHTTP(created, httptest.NewRequest(http.MethodPost, "/channels", strings.NewReader(body)))
			if created.Code != http.StatusOK {
				t.Fatalf("create: status %d, body %s", created.Code, created.Body.String())
			}

			listed := httptest.NewRecorder()
			router.ServeHTTP(listed, httptest.NewRequest(http.MethodGet, "/channels", nil))
			var answer struct {
				Channels []struct {
					PriceMultipliers       map[string]config.TokenPriceMultipliers `json:"priceMultipliers"`
					StreamUsageUnsupported bool                                    `json:"streamUsageUnsupported"`
				} `json:"channels"`
			}
			if err := json.Unmarshal(listed.Body.Bytes(), &answer); err != nil {
				t.Fatalf("list: %v", err)
			}
			if len(answer.Channels) != 1 {
				t.Fatalf("listed %d channels, want 1", len(answer.Channels))
			}
			channel := answer.Channels[0]
			if got := channel.PriceMultipliers["_default"].OutputMultiplier; got != 0.5 {
				t.Errorf("output multiplier = %v, want 0.5", got)
			}
			if !channel.StreamUsageUnsupported {
				t.Error("streamUsageUnsupported was lost")
			}
		})
	}
}

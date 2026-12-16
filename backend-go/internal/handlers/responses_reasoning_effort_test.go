package handlers

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/metrics"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/scheduler"
	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func TestResponsesHandler_RecordsCodexPersistentAndConfigUpdateEfforts(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var lastUpstreamWireEffort string
	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read upstream body: %v", err)
			http.Error(w, "read error", http.StatusInternalServerError)
			return
		}
		lastUpstreamWireEffort = gjson.GetBytes(body, "reasoning.effort").String()

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{
			"id":"resp_persistent_test",
			"object":"response",
			"model":"gpt-6.3-astra",
			"output":[{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],
			"usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}
		}`)
	}))
	defer upstreamServer.Close()

	cfgManager := newTestConfigManagerWithConfig(t, config.Config{
		ResponsesUpstream: []config.UpstreamConfig{
			{
				ID:          "resp-persistent",
				Name:        "responses-persistent",
				BaseURL:     upstreamServer.URL,
				ServiceType: "responses",
				Status:      "active",
				APIKeys:     []string{"sk-upstream"},
				Index:       0,
			},
		},
		ResponsesLoadBalance: "failover",
	})

	traceAffinity := session.NewTraceAffinityManager()
	t.Cleanup(traceAffinity.Stop)
	channelScheduler := scheduler.NewChannelScheduler(
		cfgManager,
		metrics.NewMetricsManager(),
		metrics.NewMetricsManager(),
		traceAffinity,
	)
	sessionManager := session.NewSessionManager(time.Hour, 10, 100)

	reqLogManager := newTestRequestLogManager(t)
	envCfg := &config.EnvConfig{
		ProxyAccessKey: "test-proxy-key",
	}

	router := gin.New()
	router.POST("/v1/responses", ResponsesHandler(envCfg, cfgManager, sessionManager, channelScheduler, reqLogManager))

	tests := []struct {
		name               string
		body               string
		turnMetadataHeader string
		wantLoggedEffort   string
		wantUpstreamEffort string
	}{
		{
			name:               "codex persistent mode via header and wire disabled",
			body:               `{"model":"gpt-6.3-astra","input":"hello","reasoning":{"effort":"disabled","context":"all_turns"}}`,
			turnMetadataHeader: `{"model":"gpt-6.3-astra","reasoning_effort":"persistent","thread_source":"thread_title"}`,
			wantLoggedEffort:   "persistent",
			wantUpstreamEffort: "disabled",
		},
		{
			name:               "codex mid-conversation configuration_update switch",
			body:               `{"model":"gpt-6.3-astra","input":[{"type":"configuration_update","reasoning":{"effort":"low"}},{"type":"configuration_update","reasoning":{"effort":"medium"}}],"reasoning":{"effort":"low","context":"all_turns"}}`,
			turnMetadataHeader: `{"model":"gpt-6.3-astra","reasoning_effort":"medium","thread_source":"user"}`,
			wantLoggedEffort:   "medium",
			wantUpstreamEffort: "low",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			lastUpstreamWireEffort = ""
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewBufferString(tc.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("x-api-key", "test-proxy-key")
			if tc.turnMetadataHeader != "" {
				req.Header.Set("X-Codex-Turn-Metadata", tc.turnMetadataHeader)
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200; body=%s", w.Code, w.Body.String())
			}
			if lastUpstreamWireEffort != tc.wantUpstreamEffort {
				t.Fatalf("upstream wire reasoning.effort = %q, want %q", lastUpstreamWireEffort, tc.wantUpstreamEffort)
			}

			resp, err := reqLogManager.GetRecent(&requestlog.RequestLogFilter{Limit: 1})
			if err != nil || len(resp.Requests) == 0 {
				t.Fatalf("GetRecent() = %+v, err=%v", resp, err)
			}
			if got := resp.Requests[0].ReasoningEffort; got != tc.wantLoggedEffort {
				t.Fatalf("logged ReasoningEffort = %q, want %q", got, tc.wantLoggedEffort)
			}
		})
	}
}

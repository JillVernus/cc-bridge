package handlers

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/JillVernus/cc-bridge/internal/types"
	"github.com/gin-gonic/gin"
)

// A channel answering with a model its rule does not accept must be reported as a failure so
// the composite chain moves on — and it must be reported once, without walking the channel's
// remaining keys, since the substitution belongs to the channel and not to any one key.
func TestTryResponsesChannelWithAllKeys_SubstitutedModelFailsOverWithoutRotatingKeys(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name   string
		stream bool
		body   string
	}{
		{
			name:   "non-streaming",
			stream: false,
			body: `{"id":"resp_sub","object":"response","model":"gpt-4o-mini",
				"output":[{"id":"m1","type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}],
				"usage":{"input_tokens":5,"output_tokens":3,"total_tokens":8}}`,
		},
		{
			name:   "streaming",
			stream: true,
			body: "event: response.created\n" +
				`data: {"type":"response.created","response":{"id":"resp_sub","model":"gpt-4o-mini"}}` + "\n\n" +
				`data: {"type":"response.output_text.delta","delta":"hi"}` + "\n\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var callCount int32
			upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				atomic.AddInt32(&callCount, 1)
				if tt.stream {
					w.Header().Set("Content-Type", "text/event-stream")
				} else {
					w.Header().Set("Content-Type", "application/json")
				}
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, tt.body)
			}))
			defer upstreamServer.Close()

			// Three keys, so a check that rotated them would show up as three calls.
			cfgManager := newTestConfigManagerWithConfig(t, config.Config{
				ResponsesUpstream: []config.UpstreamConfig{
					{
						ID:          "resp-sub",
						Name:        "responses-substitute",
						BaseURL:     upstreamServer.URL,
						ServiceType: "responses",
						Status:      "active",
						APIKeys:     []string{"sk-one", "sk-two", "sk-three"},
						Index:       0,
					},
				},
				ResponsesLoadBalance: "failover",
			})

			upstream, err := cfgManager.GetCurrentResponsesUpstream()
			if err != nil {
				t.Fatalf("GetCurrentResponsesUpstream failed: %v", err)
			}

			bodyBytes := []byte(`{"model":"gpt-5.1","stream":` + boolLiteral(tt.stream) +
				`,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}]}`)
			var responsesReq types.ResponsesRequest
			if err := json.Unmarshal(bodyBytes, &responsesReq); err != nil {
				t.Fatalf("unmarshal responses request: %v", err)
			}

			reqLogManager := newTestRequestLogManager(t)
			initialStart := time.Now().Add(-200 * time.Millisecond)
			logID := addPendingLogForTest(t, reqLogManager, initialStart, "/v1/responses", "responses", "gpt-5.1", tt.stream, 0, "responses-substitute")

			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			req := httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(bodyBytes))
			req.Header.Set("Content-Type", "application/json")
			c.Request = req

			startTime := initialStart
			recorded := make([]string, 0, 1)
			check := &responsesModelCheck{
				Mapping: &config.CompositeMapping{
					MatchType:              config.CompositeMatchTypeExact,
					Pattern:                "gpt-5.1",
					AcceptedResponseModels: []string{"gpt-5.1-codex"},
				},
				SentModel:  "gpt-5.1-codex",
				onMismatch: func(served string) { recorded = append(recorded, served) },
			}

			success, failoverErr, _ := tryResponsesChannelWithAllKeys(
				c,
				&config.EnvConfig{LogLevel: "error", RequestTimeout: 30000},
				cfgManager,
				session.NewSessionManager(24*time.Hour, 100, 100000),
				upstream,
				bodyBytes,
				responsesReq,
				&startTime,
				reqLogManager,
				logID,
				nil,
				nil,
				"user-test",
				"",
				nil,
				0,
				"responses-substitute",
				false,
				check,
			)

			if success {
				t.Fatal("a substituted model was treated as success")
			}
			if failoverErr == nil {
				t.Fatal("failoverErr = nil, want a failover for the substituted model")
			}
			if !strings.Contains(failoverErr.FailoverInfo, "model_mismatch") {
				t.Fatalf("FailoverInfo = %q, want it to name model_mismatch", failoverErr.FailoverInfo)
			}
			if !strings.Contains(failoverErr.FailoverInfo, "gpt-4o-mini") {
				t.Fatalf("FailoverInfo = %q, want it to name the served model", failoverErr.FailoverInfo)
			}

			// The whole point: one call, not one per key.
			if got := atomic.LoadInt32(&callCount); got != 1 {
				t.Fatalf("upstream calls = %d, want exactly 1 — keys must not be rotated", got)
			}
			if len(recorded) != 1 || recorded[0] != "gpt-4o-mini" {
				t.Fatalf("recorded = %v, want exactly one gpt-4o-mini", recorded)
			}

			// Nothing may have reached the client: failover is only possible while the
			// response is still entirely ours to discard.
			if rec.Body.Len() != 0 {
				t.Fatalf("client body = %q, want nothing written before failover", rec.Body.String())
			}
		})
	}
}

// The same upstream answer is served normally once the rule accepts it, so the failover above
// is attributable to the check and not to anything else in the path.
func TestTryResponsesChannelWithAllKeys_AcceptedModelIsServed(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, `{"id":"resp_ok","object":"response","model":"gpt-5.1-codex-2026-01-01",
			"output":[{"id":"m1","type":"message","role":"assistant","content":[{"type":"output_text","text":"hi"}]}],
			"usage":{"input_tokens":5,"output_tokens":3,"total_tokens":8}}`)
	}))
	defer upstreamServer.Close()

	cfgManager := newTestConfigManagerWithConfig(t, config.Config{
		ResponsesUpstream: []config.UpstreamConfig{
			{
				ID:          "resp-ok",
				Name:        "responses-accepted",
				BaseURL:     upstreamServer.URL,
				ServiceType: "responses",
				Status:      "active",
				APIKeys:     []string{"sk-one"},
				Index:       0,
			},
		},
		ResponsesLoadBalance: "failover",
	})

	upstream, err := cfgManager.GetCurrentResponsesUpstream()
	if err != nil {
		t.Fatalf("GetCurrentResponsesUpstream failed: %v", err)
	}

	bodyBytes := []byte(`{"model":"gpt-5.1","stream":false,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hello"}]}]}`)
	var responsesReq types.ResponsesRequest
	if err := json.Unmarshal(bodyBytes, &responsesReq); err != nil {
		t.Fatalf("unmarshal responses request: %v", err)
	}

	reqLogManager := newTestRequestLogManager(t)
	initialStart := time.Now().Add(-200 * time.Millisecond)
	logID := addPendingLogForTest(t, reqLogManager, initialStart, "/v1/responses", "responses", "gpt-5.1", false, 0, "responses-accepted")

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	req := httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	c.Request = req

	startTime := initialStart
	check := &responsesModelCheck{
		Mapping: &config.CompositeMapping{
			MatchType:              config.CompositeMatchTypeExact,
			Pattern:                "gpt-5.1",
			AcceptedResponseModels: []string{"gpt-5.1-codex"},
		},
		SentModel: "gpt-5.1-codex",
	}

	success, failoverErr, finalLogID := tryResponsesChannelWithAllKeys(
		c,
		&config.EnvConfig{LogLevel: "error", RequestTimeout: 30000},
		cfgManager,
		session.NewSessionManager(24*time.Hour, 100, 100000),
		upstream,
		bodyBytes,
		responsesReq,
		&startTime,
		reqLogManager,
		logID,
		nil,
		nil,
		"user-test",
		"",
		nil,
		0,
		"responses-accepted",
		false,
		check,
	)

	if !success || failoverErr != nil {
		t.Fatalf("success=%v failoverErr=%+v, want a served response", success, failoverErr)
	}
	// A dated snapshot of the accepted model is not a substitution, and the peek must have
	// handed the body back whole for the response to reach the client.
	if !strings.Contains(rec.Body.String(), "resp_ok") {
		t.Fatalf("client body = %q, want the upstream response", rec.Body.String())
	}
	recent := mustGetRecentLogByID(t, reqLogManager, finalLogID)
	if recent.Status != requestlog.StatusCompleted {
		t.Fatalf("log status = %s, want completed", recent.Status)
	}
}

func boolLiteral(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

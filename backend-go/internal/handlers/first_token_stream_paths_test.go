package handlers

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/providers"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/JillVernus/cc-bridge/internal/types"
	"github.com/JillVernus/cc-bridge/internal/utils"
	"github.com/gin-gonic/gin"
)

func TestHandleStreamResponse_RecordsFirstTokenForMessagesPath(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfgManager := newTestConfigManager(t)
	reqLogManager := newTestRequestLogManager(t)

	startTime := time.Now().Add(-150 * time.Millisecond)
	requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/messages", "claude", "claude-sonnet-4", true, 1, "messages-1")

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"stream":true}`))

	sseBody := strings.Join([]string{
		"event: message_start",
		`data: {"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet-4-20250514","usage":{"input_tokens":5,"output_tokens":1}}}`,
		"",
		"event: content_block_delta",
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello"}}`,
		"",
		"event: message_delta",
		`data: {"type":"message_delta","usage":{"output_tokens":7}}`,
		"",
		"event: message_stop",
		`data: {"type":"message_stop"}`,
		"",
	}, "\n")

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
		},
		Body: io.NopCloser(strings.NewReader(sseBody)),
	}

	upstream := &config.UpstreamConfig{
		Index:       1,
		Name:        "messages-1",
		ServiceType: "claude",
	}
	envCfg := &config.EnvConfig{LogLevel: "error"}

	handleStreamResponse(
		c,
		resp,
		providers.GetProvider("claude"),
		envCfg,
		cfgManager,
		startTime,
		upstream,
		reqLogManager,
		requestLogID,
		"claude-sonnet-4",
		nil,
		1,
		"messages-1",
		"",
		false,
	)

	got, err := reqLogManager.GetByID(requestLogID)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if got == nil {
		t.Fatalf("expected request log")
	}
	if got.FirstTokenTime == nil {
		t.Fatalf("expected firstTokenTime to be captured for messages stream path")
	}
	if got.FirstTokenDurationMs <= 0 {
		t.Fatalf("expected positive firstTokenDurationMs, got %d", got.FirstTokenDurationMs)
	}
}

func TestHandleStreamResponse_FallsBackToFirstPayloadForMessagesPath(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfgManager := newTestConfigManager(t)
	reqLogManager := newTestRequestLogManager(t)

	startTime := time.Now().Add(-150 * time.Millisecond)
	requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/messages", "claude", "claude-sonnet-4", true, 1, "messages-1")

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"stream":true}`))

	sseBody := strings.Join([]string{
		"event: message_start",
		`data: {"type":"message_start","message":{"id":"msg_1","model":"claude-sonnet-4-20250514","usage":{"input_tokens":5,"output_tokens":1}}}`,
		"",
		"event: message_stop",
		`data: {"type":"message_stop"}`,
		"",
	}, "\n")

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
		},
		Body: io.NopCloser(strings.NewReader(sseBody)),
	}

	upstream := &config.UpstreamConfig{
		Index:       1,
		Name:        "messages-1",
		ServiceType: "claude",
	}
	envCfg := &config.EnvConfig{LogLevel: "error"}

	handleStreamResponse(
		c,
		resp,
		providers.GetProvider("claude"),
		envCfg,
		cfgManager,
		startTime,
		upstream,
		reqLogManager,
		requestLogID,
		"claude-sonnet-4",
		nil,
		1,
		"messages-1",
		"",
		false,
	)

	got, err := reqLogManager.GetByID(requestLogID)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if got == nil {
		t.Fatalf("expected request log")
	}
	if got.FirstTokenTime == nil {
		t.Fatalf("expected firstTokenTime captured via payload fallback for messages stream path")
	}
	if got.FirstTokenDurationMs <= 0 {
		t.Fatalf("expected positive firstTokenDurationMs, got %d", got.FirstTokenDurationMs)
	}
}

func TestHandleResponsesSuccess_StreamRecordsFirstToken(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfgManager := newTestConfigManager(t)
	reqLogManager := newTestRequestLogManager(t)
	envCfg := &config.EnvConfig{LogLevel: "error"}
	upstream := &config.UpstreamConfig{
		Index:       2,
		Name:        "responses-2",
		ServiceType: "responses",
	}

	tests := []struct {
		name    string
		stream  string
		wantMsg string
	}{
		{
			name: "detects from output_text.delta",
			stream: strings.Join([]string{
				`data: {"type":"response.output_text.delta","delta":"hello"}`,
				`data: {"type":"response.completed"}`,
				"data: [DONE]",
				"",
			}, "\n"),
			wantMsg: "delta",
		},
		{
			name: "detects from content_part.added fallback",
			stream: strings.Join([]string{
				`data: {"type":"response.content_part.added","part":{"type":"output_text","text":"final answer"}}`,
				`data: {"type":"response.completed"}`,
				"data: [DONE]",
				"",
			}, "\n"),
			wantMsg: "content part added fallback",
		},
		{
			name: "falls back to first payload for tool-call-only stream",
			stream: strings.Join([]string{
				`data: {"type":"response.output_item.added","item":{"type":"function_call","id":"fc_1","name":"search","arguments":"{\"q\":\"a\"}"}}`,
				`data: {"type":"response.completed","response":{"id":"resp_1","output":[{"type":"function_call","id":"fc_1","name":"search","arguments":"{\"q\":\"a\"}"}],"usage":{"input_tokens":10,"output_tokens":5}}}`,
				"data: [DONE]",
				"",
			}, "\n"),
			wantMsg: "payload fallback",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			startTime := time.Now().Add(-120 * time.Millisecond)
			requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/responses", "responses", "gpt-5", true, 2, "responses-2")

			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"stream":true}`))

			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header: http.Header{
					"Content-Type": []string{"text/event-stream"},
				},
				Body: io.NopCloser(strings.NewReader(tc.stream)),
			}

			handleResponsesSuccess(
				c,
				resp,
				nil,
				upstream,
				envCfg,
				cfgManager,
				nil,
				startTime,
				&types.ResponsesRequest{Model: "gpt-5", Stream: true},
				nil,
				reqLogManager,
				requestLogID,
				nil,
				2,
				"responses-2",
				false,
				false,
				nil,
			)

			got, err := reqLogManager.GetByID(requestLogID)
			if err != nil {
				t.Fatalf("GetByID failed: %v", err)
			}
			if got == nil {
				t.Fatalf("expected request log")
			}
			if got.FirstTokenTime == nil {
				t.Fatalf("expected firstTokenTime captured via %s", tc.wantMsg)
			}
			if got.FirstTokenDurationMs <= 0 {
				t.Fatalf("expected positive firstTokenDurationMs, got %d", got.FirstTokenDurationMs)
			}
		})
	}
}

func TestHandleResponsesSuccess_UsesFirstStreamPayloadWhenResponsesDeltaArrivesLate(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfgManager := newTestConfigManager(t)
	reqLogManager := newTestRequestLogManager(t)
	envCfg := &config.EnvConfig{LogLevel: "error"}
	upstream := &config.UpstreamConfig{
		Index:       2,
		Name:        "responses-2",
		ServiceType: "responses",
	}

	delayBeforeDelta := 80 * time.Millisecond
	body := &delayedHandlerReadCloser{
		segments: []delayedHandlerSegment{
			{
				data: strings.Join([]string{
					`data: {"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}`,
					``,
				}, "\n"),
			},
			{
				delay: delayBeforeDelta,
				data: strings.Join([]string{
					`data: {"type":"response.output_text.delta","delta":"hello"}`,
					`data: {"type":"response.completed","response":{"id":"resp_1","model":"gpt-5-codex","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"hello"}]}],"usage":{"input_tokens":10,"output_tokens":1,"total_tokens":11}}}`,
					``,
				}, "\n"),
			},
		},
	}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"stream":true}`))

	startTime := time.Now()
	requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/responses", "responses", "gpt-5", true, 2, "responses-2")

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
		},
		Body: body,
	}

	handleResponsesSuccess(
		c,
		resp,
		nil,
		upstream,
		envCfg,
		cfgManager,
		nil,
		startTime,
		&types.ResponsesRequest{Model: "gpt-5", Stream: true},
		nil,
		reqLogManager,
		requestLogID,
		nil,
		2,
		"responses-2",
		false,
		false,
		nil,
	)

	got := mustGetRecentLogByID(t, reqLogManager, requestLogID)
	if got.FirstTokenTime == nil {
		t.Fatalf("expected firstTokenTime captured from early stream payload")
	}
	if got.DurationMs < delayBeforeDelta.Milliseconds() {
		t.Fatalf("expected durationMs to include delayed delta, got %d", got.DurationMs)
	}
	maxEarlyPayloadDurationMs := (delayBeforeDelta / 2).Milliseconds()
	if got.FirstTokenDurationMs > maxEarlyPayloadDurationMs {
		t.Fatalf("expected firstTokenDurationMs to use early stream payload <= %dms, got %dms", maxEarlyPayloadDurationMs, got.FirstTokenDurationMs)
	}
}

func TestHandleResponsesSuccess_FinalizationOnlyStreamDoesNotRecordFirstToken(t *testing.T) {
	gin.SetMode(gin.TestMode)

	tests := []struct {
		name   string
		events []string
	}{
		{
			name: "output text done only",
			events: []string{
				`data: {"type":"response.output_text.done","text":"Hi"}`,
				`data: {"type":"response.completed","response":{"id":"resp_1","model":"gpt-5-codex","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"Hi"}]}],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}`,
				``,
			},
		},
		{
			name: "content part done only",
			events: []string{
				`data: {"type":"response.content_part.done","part":{"type":"output_text","text":"Hi"}}`,
				`data: {"type":"response.completed","response":{"id":"resp_1","model":"gpt-5-codex","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"Hi"}]}],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}`,
				``,
			},
		},
		{
			name: "output item done only",
			events: []string{
				`data: {"type":"response.output_item.done","item":{"type":"message","content":[{"type":"output_text","text":"Hi"}]}}`,
				`data: {"type":"response.completed","response":{"id":"resp_1","model":"gpt-5-codex","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"Hi"}]}],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}`,
				``,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfgManager := newTestConfigManager(t)
			reqLogManager := newTestRequestLogManager(t)

			startTime := time.Now().Add(-120 * time.Millisecond)
			requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/responses", "responses", "gpt-5", true, 2, "responses-2")

			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"stream":true}`))

			resp := &http.Response{
				StatusCode: http.StatusOK,
				Header: http.Header{
					"Content-Type": []string{"text/event-stream"},
				},
				Body: io.NopCloser(strings.NewReader(strings.Join(tc.events, "\n"))),
			}

			upstream := &config.UpstreamConfig{
				Index:       2,
				Name:        "responses-2",
				ServiceType: "responses",
			}
			envCfg := &config.EnvConfig{LogLevel: "error"}

			handleResponsesSuccess(
				c,
				resp,
				nil,
				upstream,
				envCfg,
				cfgManager,
				nil,
				startTime,
				&types.ResponsesRequest{Model: "gpt-5", Stream: true},
				nil,
				reqLogManager,
				requestLogID,
				nil,
				2,
				"responses-2",
				false,
				false,
				nil,
			)

			got := mustGetRecentLogByID(t, reqLogManager, requestLogID)
			if got.Status != requestlog.StatusCompleted {
				t.Fatalf("expected completed status, got %s", got.Status)
			}
			if got.FirstTokenTime != nil {
				t.Fatalf("finalization-only stream must not set firstTokenTime")
			}
			if got.FirstTokenDurationMs != 0 {
				t.Fatalf("expected firstTokenDurationMs 0 for missing first token, got %d", got.FirstTokenDurationMs)
			}
			if got.DurationMs <= 0 {
				t.Fatalf("expected positive durationMs, got %d", got.DurationMs)
			}
		})
	}
}

func TestHandleResponsesSuccess_TerminalCompletedOutputDoesNotRecordFirstToken(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfgManager := newTestConfigManager(t)
	reqLogManager := newTestRequestLogManager(t)

	startTime := time.Now().Add(-120 * time.Millisecond)
	requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/responses", "responses", "gpt-5", true, 2, "responses-2")

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"stream":true}`))

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
		},
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			`data: {"type":"response.completed","response":{"id":"resp_1","model":"gpt-5-codex","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"Hi"}]}],"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}`,
			``,
		}, "\n"))),
	}

	upstream := &config.UpstreamConfig{
		Index:       2,
		Name:        "responses-2",
		ServiceType: "responses",
	}
	envCfg := &config.EnvConfig{LogLevel: "error"}

	handleResponsesSuccess(
		c,
		resp,
		nil,
		upstream,
		envCfg,
		cfgManager,
		nil,
		startTime,
		&types.ResponsesRequest{Model: "gpt-5", Stream: true},
		nil,
		reqLogManager,
		requestLogID,
		nil,
		2,
		"responses-2",
		false,
		false,
		nil,
	)

	got := mustGetRecentLogByID(t, reqLogManager, requestLogID)
	if got.Status != requestlog.StatusCompleted {
		t.Fatalf("expected completed status, got %s", got.Status)
	}
	if got.FirstTokenTime != nil {
		t.Fatalf("terminal-only completed output must not set firstTokenTime")
	}
	if got.FirstTokenDurationMs != 0 {
		t.Fatalf("expected firstTokenDurationMs 0 for missing first token, got %d", got.FirstTokenDurationMs)
	}
	if got.DurationMs <= 0 {
		t.Fatalf("expected positive durationMs, got %d", got.DurationMs)
	}
}

func TestHandleResponsesSuccess_CompletesAfterResponsesTerminalEventWithoutEOF(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfgManager := newTestConfigManager(t)
	reqLogManager := newTestRequestLogManager(t)

	startTime := time.Now().Add(-150 * time.Millisecond)
	requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/responses", "responses", "gpt-5.6", true, 2, "responses-2")

	body := newBlockingHandlerReadCloser(strings.Join([]string{
		`event: response.output_text.delta`,
		`data: {"type":"response.output_text.delta","delta":"Hi"}`,
		``,
		`event: response.completed`,
		`data: {"type":"response.completed","response":{"id":"resp_1","model":"gpt-5.6-sol","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"Hi"}]}],"usage":{"input_tokens":10,"input_tokens_details":{"cached_tokens":3,"cache_write_tokens":2},"output_tokens":2,"total_tokens":12}}}`,
		``,
	}, "\n"))
	t.Cleanup(func() {
		_ = body.Close()
	})

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"stream":true}`))

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
		},
		Body: body,
	}

	upstream := &config.UpstreamConfig{
		Index:       2,
		Name:        "responses-2",
		ServiceType: "responses",
	}
	envCfg := &config.EnvConfig{LogLevel: "error"}

	done := make(chan struct{})
	go func() {
		handleResponsesSuccess(
			c,
			resp,
			nil,
			upstream,
			envCfg,
			cfgManager,
			nil,
			startTime,
			&types.ResponsesRequest{Model: "gpt-5.6", Stream: true},
			[]byte(`{"model":"gpt-5.6","stream":true}`),
			reqLogManager,
			requestLogID,
			nil,
			2,
			"responses-2",
			false,
			false,
			nil,
		)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(300 * time.Millisecond):
		_ = body.Close()
		<-done
		t.Fatal("expected Responses stream log to complete after response.completed without waiting for EOF")
	}

	got := mustGetRecentLogByID(t, reqLogManager, requestLogID)
	if got.Status != requestlog.StatusCompleted {
		t.Fatalf("expected completed status, got %s", got.Status)
	}
	if got.InputTokens != 5 || got.CacheCreationInputTokens != 2 || got.CacheReadInputTokens != 3 || got.OutputTokens != 2 {
		t.Fatalf("expected usage input/create/read/output 5/2/3/2, got %d/%d/%d/%d", got.InputTokens, got.CacheCreationInputTokens, got.CacheReadInputTokens, got.OutputTokens)
	}
	if got.ResponseModel != "gpt-5.6-sol" {
		t.Fatalf("expected responseModel gpt-5.6-sol, got %q", got.ResponseModel)
	}

	responseBody := rec.Body.String()
	completedIndex := strings.Index(responseBody, `"type":"response.completed"`)
	if completedIndex < 0 {
		t.Fatalf("expected response.completed to be forwarded, body=%q", responseBody)
	}
	if !strings.Contains(responseBody[completedIndex:], "\n\n") {
		t.Fatalf("expected response.completed SSE frame delimiter to be forwarded before closing, body=%q", responseBody)
	}
}

func TestHandleResponsesSuccess_ForwardsNativeResponsesStreamLineLargerThanScannerLimit(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfgManager := newTestConfigManager(t)
	reqLogManager := newTestRequestLogManager(t)

	startTime := time.Now().Add(-150 * time.Millisecond)
	requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/responses", "responses", "gpt-5", true, 2, "responses-2")

	largeDelta := strings.Repeat("x", 1024*1024+128)
	sseBody := strings.Join([]string{
		`event: response.output_text.delta`,
		`data: {"type":"response.output_text.delta","delta":"` + largeDelta + `"}`,
		``,
		`event: response.completed`,
		`data: {"type":"response.completed","response":{"id":"resp_1","model":"gpt-5","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"done"}]}],"usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}}`,
		``,
	}, "\n")

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"stream":true}`))

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
		},
		Body: io.NopCloser(strings.NewReader(sseBody)),
	}

	upstream := &config.UpstreamConfig{
		Index:       2,
		Name:        "responses-2",
		ServiceType: "responses",
	}
	envCfg := &config.EnvConfig{LogLevel: "error"}

	handleResponsesSuccess(
		c,
		resp,
		nil,
		upstream,
		envCfg,
		cfgManager,
		nil,
		startTime,
		&types.ResponsesRequest{Model: "gpt-5", Stream: true},
		[]byte(`{"model":"gpt-5","stream":true}`),
		reqLogManager,
		requestLogID,
		nil,
		2,
		"responses-2",
		false,
		false,
		nil,
	)

	responseBody := rec.Body.String()
	if !strings.Contains(responseBody, largeDelta) {
		t.Fatal("expected oversized stream delta to be forwarded")
	}
	if !strings.Contains(responseBody, `"type":"response.completed"`) {
		tailStart := len(responseBody) - 500
		if tailStart < 0 {
			tailStart = 0
		}
		t.Fatalf("expected response.completed after oversized stream line, body tail=%q", responseBody[tailStart:])
	}

	got := mustGetRecentLogByID(t, reqLogManager, requestLogID)
	if got.Status != requestlog.StatusCompleted {
		t.Fatalf("expected completed status, got %s error=%q", got.Status, got.Error)
	}
}

func TestHandleResponsesSuccess_DebugLogCapturesOnlyWrittenNativeResponsesStream(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfgManager := newTestConfigManagerWithConfig(t, config.Config{
		DebugLog: config.DebugLogConfig{
			Enabled:              true,
			FullRetentionHours:   24,
			HeaderRetentionHours: 168,
			MaxBodySize:          1024 * 1024,
		},
	})
	reqLogManager := newTestRequestLogManager(t)

	startTime := time.Now().Add(-150 * time.Millisecond)
	requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/responses", "responses", "gpt-5", true, 2, "responses-2")

	sseBody := strings.Join([]string{
		`event: response.output_text.delta`,
		`data: {"type":"response.output_text.delta","delta":"partial"}`,
		``,
		`event: response.completed`,
		`data: {"type":"response.completed","response":{"id":"resp_1","model":"gpt-5","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"partial final"}]}],"usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}}`,
		``,
	}, "\n")

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Writer = &failAfterWritesResponseWriter{ResponseWriter: c.Writer, failAfter: 4}
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"stream":true}`))
	StoreDebugRequestData(c, []byte(`{"stream":true}`))

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
		},
		Body: io.NopCloser(strings.NewReader(sseBody)),
	}

	upstream := &config.UpstreamConfig{
		Index:       2,
		Name:        "responses-2",
		ServiceType: "responses",
	}
	envCfg := &config.EnvConfig{LogLevel: "error"}

	handleResponsesSuccess(
		c,
		resp,
		nil,
		upstream,
		envCfg,
		cfgManager,
		nil,
		startTime,
		&types.ResponsesRequest{Model: "gpt-5", Stream: true},
		[]byte(`{"model":"gpt-5","stream":true}`),
		reqLogManager,
		requestLogID,
		nil,
		2,
		"responses-2",
		false,
		false,
		nil,
	)

	var debugEntry *requestlog.DebugLogEntry
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		var err error
		debugEntry, err = reqLogManager.GetDebugLog(requestLogID)
		if err != nil {
			t.Fatalf("GetDebugLog failed: %v", err)
		}
		if debugEntry != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if debugEntry == nil {
		t.Fatal("expected debug log")
	}
	if strings.Contains(debugEntry.ResponseBody, `"type":"response.completed"`) {
		t.Fatalf("debug log must not include terminal event that failed downstream write, body=%q", debugEntry.ResponseBody)
	}
	if !strings.Contains(debugEntry.ResponseBody, `"delta":"partial"`) {
		t.Fatalf("debug log should include successfully written delta, body=%q", debugEntry.ResponseBody)
	}

	got := mustGetRecentLogByID(t, reqLogManager, requestLogID)
	if got.Status != requestlog.StatusError {
		t.Fatalf("expected request log error after downstream write failure, got %s", got.Status)
	}
}

func TestTryResponsesChannelWithAllKeys_ContinueThinkingFoldsSSE(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var upstreamCalls int32
	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		call := atomic.AddInt32(&upstreamCalls, 1)
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)

		var body string
		if call == 1 {
			body = strings.Join([]string{
				`event: response.created`,
				`data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-5","status":"in_progress"}}`,
				``,
				`event: response.output_item.added`,
				`data: {"type":"response.output_item.added","output_index":0,"item":{"id":"rs_1","type":"reasoning","content":[]}}`,
				``,
				`event: response.output_item.done`,
				`data: {"type":"response.output_item.done","output_index":0,"item":{"id":"rs_1","type":"reasoning","content":[],"encrypted_content":"enc-round-1"}}`,
				``,
				`event: response.output_item.added`,
				`data: {"type":"response.output_item.added","output_index":1,"item":{"id":"msg_1","type":"message","role":"assistant","content":[]}}`,
				``,
				`event: response.content_part.added`,
				`data: {"type":"response.content_part.added","output_index":1,"content_index":0,"item_id":"msg_1","part":{"type":"output_text","text":""}}`,
				``,
				`event: response.output_text.delta`,
				`data: {"type":"response.output_text.delta","output_index":1,"content_index":0,"item_id":"msg_1","delta":"BAD_TRUNCATED_ANSWER"}`,
				``,
				`event: response.output_text.done`,
				`data: {"type":"response.output_text.done","output_index":1,"content_index":0,"item_id":"msg_1","text":"BAD_TRUNCATED_ANSWER"}`,
				``,
				`event: response.output_item.done`,
				`data: {"type":"response.output_item.done","output_index":1,"item":{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"BAD_TRUNCATED_ANSWER"}]}}`,
				``,
				`event: response.completed`,
				`data: {"type":"response.completed","response":{"id":"resp_1","model":"gpt-5","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"BAD_TRUNCATED_ANSWER"}]}],"usage":{"input_tokens":100,"output_tokens":516,"total_tokens":616,"output_tokens_details":{"reasoning_tokens":516}}}}`,
				``,
			}, "\n")
		} else {
			body = strings.Join([]string{
				`event: response.output_item.added`,
				`data: {"type":"response.output_item.added","output_index":0,"item":{"id":"msg_2","type":"message","role":"assistant","content":[]}}`,
				``,
				`event: response.content_part.added`,
				`data: {"type":"response.content_part.added","output_index":0,"content_index":0,"item_id":"msg_2","part":{"type":"output_text","text":""}}`,
				``,
				`event: response.output_text.delta`,
				`data: {"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_2","delta":"GOOD_FINAL_ANSWER"}`,
				``,
				`event: response.output_text.done`,
				`data: {"type":"response.output_text.done","output_index":0,"content_index":0,"item_id":"msg_2","text":"GOOD_FINAL_ANSWER"}`,
				``,
				`event: response.output_item.done`,
				`data: {"type":"response.output_item.done","output_index":0,"item":{"id":"msg_2","type":"message","role":"assistant","content":[{"type":"output_text","text":"GOOD_FINAL_ANSWER"}]}}`,
				``,
				`event: response.completed`,
				`data: {"type":"response.completed","response":{"id":"resp_2","model":"gpt-5","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"GOOD_FINAL_ANSWER"}]}],"usage":{"input_tokens":110,"output_tokens":20,"total_tokens":130,"output_tokens_details":{"reasoning_tokens":0}}}}`,
				``,
			}, "\n")
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(upstreamServer.Close)

	cfgManager := newTestConfigManager(t)
	reqLogManager := newTestRequestLogManager(t)

	startTime := time.Now().Add(-150 * time.Millisecond)
	requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/responses", "responses", "gpt-5", true, 4, "responses-4")
	requestBody := []byte(`{"model":"gpt-5","stream":true,"reasoning":{"effort":"high"},"input":[]}`)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(requestBody))

	upstream := &config.UpstreamConfig{
		Index:                   4,
		Name:                    "responses-4",
		ServiceType:             "responses",
		BaseURL:                 upstreamServer.URL,
		APIKeys:                 []string{"sk-test"},
		ContinueThinkingEnabled: true,
	}
	envCfg := &config.EnvConfig{LogLevel: "error"}

	success, failoverErr, _ := tryResponsesChannelWithAllKeys(
		c,
		envCfg,
		cfgManager,
		nil,
		upstream,
		requestBody,
		types.ResponsesRequest{Model: "gpt-5", Stream: true},
		&startTime,
		reqLogManager,
		requestLogID,
		nil,
		nil,
		"",
		"",
		nil,
		4,
		"responses-4",
		false,
		nil,
	)

	if !success || failoverErr != nil {
		t.Fatalf("expected successful folded response, success=%v failoverErr=%v", success, failoverErr)
	}
	if got := atomic.LoadInt32(&upstreamCalls); got != 2 {
		t.Fatalf("expected continuation round to be opened, got %d upstream calls", got)
	}
	body := rec.Body.String()
	if strings.Contains(body, ": continue-thinking") {
		t.Fatalf("folded Responses stream must not inject comment frames, got %s", body)
	}
	if !strings.Contains(body, "GOOD_FINAL_ANSWER") {
		t.Fatalf("expected folded final answer in downstream body, got %s", body)
	}
	if strings.Contains(body, "BAD_TRUNCATED_ANSWER") {
		t.Fatalf("expected truncated round answer to be held back, got %s", body)
	}
	if !strings.Contains(body, "proxy_rounds") {
		t.Fatalf("expected continue-thinking proxy metadata in downstream body, got %s", body)
	}
}

func TestTryResponsesChannelWithAllKeys_ContinueThinkingWritesFoldedSSEInFrames(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		body := strings.Join([]string{
			`event: response.created`,
			`data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-5","status":"in_progress"}}`,
			``,
			`event: response.output_item.added`,
			`data: {"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","content":[]}}`,
			``,
			`event: response.content_part.added`,
			`data: {"type":"response.content_part.added","output_index":0,"content_index":0,"item_id":"msg_1","part":{"type":"output_text","text":""}}`,
			``,
			`event: response.output_text.delta`,
			`data: {"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":"COMPLETE_ANSWER"}`,
			``,
			`event: response.output_text.done`,
			`data: {"type":"response.output_text.done","output_index":0,"content_index":0,"item_id":"msg_1","text":"COMPLETE_ANSWER"}`,
			``,
			`event: response.output_item.done`,
			`data: {"type":"response.output_item.done","output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"COMPLETE_ANSWER"}]}}`,
			``,
			`event: response.completed`,
			`data: {"type":"response.completed","response":{"id":"resp_1","model":"gpt-5","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"COMPLETE_ANSWER"}]}],"usage":{"input_tokens":10,"output_tokens":10,"total_tokens":20,"output_tokens_details":{"reasoning_tokens":0}}}}`,
			``,
		}, "\n")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(upstreamServer.Close)

	cfgManager := newTestConfigManager(t)
	reqLogManager := newTestRequestLogManager(t)

	startTime := time.Now().Add(-150 * time.Millisecond)
	requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/responses", "responses", "gpt-5", true, 4, "responses-4")
	requestBody := []byte(`{"model":"gpt-5","stream":true,"reasoning":{"effort":"high"},"input":[]}`)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	countingWriter := &countingResponseWriter{ResponseWriter: c.Writer}
	c.Writer = countingWriter
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(requestBody))

	upstream := &config.UpstreamConfig{
		Index:                   4,
		Name:                    "responses-4",
		ServiceType:             "responses",
		BaseURL:                 upstreamServer.URL,
		APIKeys:                 []string{"sk-test"},
		ContinueThinkingEnabled: true,
	}
	envCfg := &config.EnvConfig{LogLevel: "error"}

	success, failoverErr, _ := tryResponsesChannelWithAllKeys(
		c,
		envCfg,
		cfgManager,
		nil,
		upstream,
		requestBody,
		types.ResponsesRequest{Model: "gpt-5", Stream: true},
		&startTime,
		reqLogManager,
		requestLogID,
		nil,
		nil,
		"",
		"",
		nil,
		4,
		"responses-4",
		false,
		nil,
	)

	if !success || failoverErr != nil {
		t.Fatalf("expected successful folded response, success=%v failoverErr=%v", success, failoverErr)
	}
	if got := countingWriter.writes; got < 3 {
		t.Fatalf("expected folded SSE to be written in multiple frames, got %d write(s)", got)
	}
	body := rec.Body.String()
	if strings.Contains(body, ": continue-thinking") {
		t.Fatalf("clean single-round continue-thinking stream must preserve upstream framing without injected comments, got %s", body)
	}
	if !strings.Contains(body, "COMPLETE_ANSWER") || !strings.Contains(body, `"type":"response.completed"`) {
		t.Fatalf("expected complete folded response body, got %s", body)
	}
}

func TestTryResponsesChannelWithAllKeys_ContinueThinkingDebugCapturesFoldedDownstreamSSE(t *testing.T) {
	gin.SetMode(gin.TestMode)

	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		body := strings.Join([]string{
			`event: response.created`,
			`data: {"type":"response.created","response":{"id":"resp_1","model":"gpt-5","status":"in_progress","output":[],"metadata":{}}}`,
			``,
			`event: response.output_item.added`,
			`data: {"type":"response.output_item.added","output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","content":[]}}`,
			``,
			`event: response.output_text.delta`,
			`data: {"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":"FINAL"}`,
			``,
			`event: response.output_item.done`,
			`data: {"type":"response.output_item.done","output_index":0,"item":{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"output_text","text":"FINAL"}]}}`,
			``,
			`event: response.completed`,
			`data: {"type":"response.completed","response":{"id":"resp_1","model":"gpt-5","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"FINAL"}]}],"metadata":{},"usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15,"output_tokens_details":{"reasoning_tokens":0}}}}`,
			``,
		}, "\n")
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(upstreamServer.Close)

	cfgManager := newTestConfigManagerWithConfig(t, config.Config{
		DebugLog: config.DebugLogConfig{
			Enabled:              true,
			FullRetentionHours:   24,
			HeaderRetentionHours: 168,
			MaxBodySize:          1024 * 1024,
		},
	})
	reqLogManager := newTestRequestLogManager(t)

	startTime := time.Now().Add(-150 * time.Millisecond)
	requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/responses", "responses", "gpt-5", true, 4, "responses-4")
	requestBody := []byte(`{"model":"gpt-5","stream":true,"input":[]}`)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", bytes.NewReader(requestBody))
	StoreDebugRequestData(c, requestBody)

	upstream := &config.UpstreamConfig{
		Index:                   4,
		Name:                    "responses-4",
		ServiceType:             "responses",
		BaseURL:                 upstreamServer.URL,
		APIKeys:                 []string{"sk-test"},
		ContinueThinkingEnabled: true,
	}
	envCfg := &config.EnvConfig{LogLevel: "error"}

	success, failoverErr, _ := tryResponsesChannelWithAllKeys(
		c,
		envCfg,
		cfgManager,
		nil,
		upstream,
		requestBody,
		types.ResponsesRequest{Model: "gpt-5", Stream: true},
		&startTime,
		reqLogManager,
		requestLogID,
		nil,
		nil,
		"",
		"",
		nil,
		4,
		"responses-4",
		false,
		nil,
	)

	if !success || failoverErr != nil {
		t.Fatalf("expected successful folded response, success=%v failoverErr=%v", success, failoverErr)
	}

	var debugEntry *requestlog.DebugLogEntry
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		var err error
		debugEntry, err = reqLogManager.GetDebugLog(requestLogID)
		if err != nil {
			t.Fatalf("GetDebugLog failed: %v", err)
		}
		if debugEntry != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if debugEntry == nil {
		t.Fatal("expected debug log")
	}
	if strings.Contains(debugEntry.ResponseBody, ": continue-thinking") {
		t.Fatalf("clean single-round continue-thinking debug body must not inject comment frames, body=%s", debugEntry.ResponseBody)
	}
	if strings.Contains(debugEntry.ResponseBody, `"proxy_rounds"`) {
		t.Fatalf("clean single-round continue-thinking debug body should preserve upstream stream shape, body=%s", debugEntry.ResponseBody)
	}
	if !strings.Contains(debugEntry.ResponseBody, "FINAL") {
		t.Fatalf("expected primary debug body to contain folded final text, body=%s", debugEntry.ResponseBody)
	}
}

func TestWriteFoldedSSEFramesCapturesSuccessfulBytesAndDetectsShortWrite(t *testing.T) {
	gin.SetMode(gin.TestMode)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Writer = &shortWriteResponseWriter{ResponseWriter: c.Writer, limit: 9}

	out := []byte("event: one\ndata: 1\n\nevent: two\ndata: 2\n\n")
	var captured bytes.Buffer
	err := writeFoldedSSEFrames(c, out, nil, &captured)

	if !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("expected short write error, got %v", err)
	}
	if got := captured.String(); got != "event: on" {
		t.Fatalf("captured bytes = %q, want first successfully written bytes", got)
	}
	if got := rec.Body.String(); got != captured.String() {
		t.Fatalf("recorder body = %q, captured = %q", got, captured.String())
	}
}

func TestHandleResponsesSuccess_FirstTokenDurationUsesUpstreamDispatchTime(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfgManager := newTestConfigManager(t)
	reqLogManager := newTestRequestLogManager(t)

	startTime := time.Now().Add(-20 * time.Second)
	requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/responses", "responses", "gpt-5", true, 2, "responses-2")

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"stream":true}`))

	upstreamRequest := httptest.NewRequest(http.MethodPost, "https://upstream.example/v1/responses", nil)
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
		},
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			`event: response.output_text.delta`,
			`data: {"type":"response.output_text.delta","delta":"Hi"}`,
			``,
			`event: response.completed`,
			`data: {"type":"response.completed","response":{"id":"resp_1","model":"gpt-5","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"Hi"}]}],"usage":{"input_tokens":10,"output_tokens":2,"total_tokens":12}}}`,
			``,
		}, "\n"))),
		Request: requestWithUpstreamRequestSentAt(upstreamRequest, time.Now().Add(-10*time.Millisecond)),
	}

	upstream := &config.UpstreamConfig{
		Index:       2,
		Name:        "responses-2",
		ServiceType: "responses",
	}
	envCfg := &config.EnvConfig{LogLevel: "error"}

	handleResponsesSuccess(
		c,
		resp,
		nil,
		upstream,
		envCfg,
		cfgManager,
		nil,
		startTime,
		&types.ResponsesRequest{Model: "gpt-5", Stream: true},
		[]byte(`{"model":"gpt-5","stream":true}`),
		reqLogManager,
		requestLogID,
		nil,
		2,
		"responses-2",
		false,
		false,
		nil,
	)

	got := mustGetRecentLogByID(t, reqLogManager, requestLogID)
	if got.FirstTokenDurationMs > 500 {
		t.Fatalf("firstTokenDurationMs should use upstream dispatch time, got %dms", got.FirstTokenDurationMs)
	}
	if got.DurationMs > 500 {
		t.Fatalf("durationMs should use upstream dispatch time, got %dms", got.DurationMs)
	}
	if got.DurationMs < got.FirstTokenDurationMs {
		t.Fatalf("durationMs (%dms) < firstTokenDurationMs (%dms)", got.DurationMs, got.FirstTokenDurationMs)
	}
}

func TestHandleResponsesSuccess_StoresPriorityServiceTierForFastMode(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfgManager := newTestConfigManager(t)
	reqLogManager := newTestRequestLogManager(t)

	startTime := time.Now().Add(-120 * time.Millisecond)
	requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/responses", "responses", "gpt-5", true, 2, "responses-2")

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"stream":true}`))

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
		},
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			`data: {"type":"response.output_text.delta","delta":"Hi"}`,
			`data: {"type":"response.completed","response":{"id":"resp_1","model":"gpt-5","output":[{"type":"message","content":[{"type":"output_text","text":"Hi"}]}],"usage":{"input_tokens":10,"output_tokens":5,"cached_tokens":2}}}`,
			`data: [DONE]`,
			"",
		}, "\n"))),
	}

	upstream := &config.UpstreamConfig{
		Index:       2,
		Name:        "responses-2",
		ServiceType: "responses",
	}
	envCfg := &config.EnvConfig{LogLevel: "error"}

	handleResponsesSuccess(
		c,
		resp,
		nil,
		upstream,
		envCfg,
		cfgManager,
		nil,
		startTime,
		&types.ResponsesRequest{Model: "gpt-5", Stream: true},
		nil,
		reqLogManager,
		requestLogID,
		nil,
		2,
		"responses-2",
		true,
		false,
		nil,
	)

	got, err := reqLogManager.GetByID(requestLogID)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if got == nil {
		t.Fatalf("expected request log")
	}
	if got.ServiceTier != "priority" {
		t.Fatalf("expected serviceTier priority, got %q", got.ServiceTier)
	}
}

func TestHandleResponsesSuccess_PreservesDowngradedDefaultServiceTier(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfgManager := newTestConfigManager(t)
	reqLogManager := newTestRequestLogManager(t)

	startTime := time.Now().Add(-120 * time.Millisecond)
	requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/responses", "responses", "gpt-5", true, 2, "responses-2")

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"stream":true,"service_tier":"priority"}`))

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
		},
		Body: io.NopCloser(strings.NewReader(strings.Join([]string{
			`data: {"type":"response.output_text.delta","delta":"Hi"}`,
			`data: {"type":"response.completed","response":{"id":"resp_2","model":"gpt-5","output":[{"type":"message","content":[{"type":"output_text","text":"Hi"}]}],"usage":{"input_tokens":10,"output_tokens":5,"cached_tokens":2}}}`,
			`data: [DONE]`,
			"",
		}, "\n"))),
	}

	upstream := &config.UpstreamConfig{
		Index:                    2,
		Name:                     "responses-2",
		ServiceType:              "responses",
		CodexServiceTierOverride: config.CodexServiceTierOverrideForceDefault,
	}
	envCfg := &config.EnvConfig{LogLevel: "error"}

	handleResponsesSuccess(
		c,
		resp,
		nil,
		upstream,
		envCfg,
		cfgManager,
		nil,
		startTime,
		&types.ResponsesRequest{Model: "gpt-5", Stream: true},
		[]byte(`{"model":"gpt-5","stream":true,"service_tier":"default"}`),
		reqLogManager,
		requestLogID,
		nil,
		2,
		"responses-2",
		false,
		true,
		nil,
	)

	got, err := reqLogManager.GetByID(requestLogID)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if got == nil {
		t.Fatalf("expected request log")
	}
	if got.ServiceTier != "default" {
		t.Fatalf("expected serviceTier=default, got %q", got.ServiceTier)
	}
	if !got.ServiceTierOverridden {
		t.Fatalf("expected serviceTierOverridden=true")
	}
}

func TestHandleGeminiSuccess_StreamRecordsFirstToken(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfgManager := newTestConfigManager(t)
	reqLogManager := newTestRequestLogManager(t)

	startTime := time.Now().Add(-120 * time.Millisecond)
	requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/gemini/models/generateContent", "gemini", "gemini-2.5-pro", true, 3, "gemini-3")

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/gemini/models/generateContent", strings.NewReader(`{}`))

	streamBody := strings.Join([]string{
		`data: {"candidates":[{"content":{"parts":[{"text":"hello gemini"}]}}]}`,
		`data: {"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":5,"totalTokenCount":8},"modelVersion":"gemini-2.5-pro"}`,
		"",
	}, "\n")

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
		},
		Body: io.NopCloser(strings.NewReader(streamBody)),
	}

	upstream := &config.UpstreamConfig{
		Index:       3,
		Name:        "gemini-3",
		ServiceType: "gemini",
	}
	envCfg := &config.EnvConfig{LogLevel: "error"}

	if failoverErr := handleGeminiSuccess(
		c,
		resp,
		upstream,
		envCfg,
		cfgManager,
		true,
		startTime,
		"gemini-2.5-pro",
		reqLogManager,
		requestLogID,
		nil,
		3,
		"gemini-3",
	); failoverErr != nil {
		t.Fatalf("expected nil failover error, got %+v", failoverErr)
	}

	got, err := reqLogManager.GetByID(requestLogID)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if got == nil {
		t.Fatalf("expected request log")
	}
	if got.FirstTokenTime == nil {
		t.Fatalf("expected firstTokenTime captured for gemini stream path")
	}
	if got.FirstTokenDurationMs <= 0 {
		t.Fatalf("expected positive firstTokenDurationMs, got %d", got.FirstTokenDurationMs)
	}
}

func TestHandleGeminiSuccess_StreamFallsBackToFirstChunk(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfgManager := newTestConfigManager(t)
	reqLogManager := newTestRequestLogManager(t)

	startTime := time.Now().Add(-120 * time.Millisecond)
	requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/gemini/models/generateContent", "gemini", "gemini-2.5-pro", true, 3, "gemini-3")

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/gemini/models/generateContent", strings.NewReader(`{}`))

	streamBody := strings.Join([]string{
		`data: {"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":0,"totalTokenCount":3},"modelVersion":"gemini-2.5-pro"}`,
		"",
	}, "\n")

	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
		},
		Body: io.NopCloser(strings.NewReader(streamBody)),
	}

	upstream := &config.UpstreamConfig{
		Index:       3,
		Name:        "gemini-3",
		ServiceType: "gemini",
	}
	envCfg := &config.EnvConfig{LogLevel: "error"}

	if failoverErr := handleGeminiSuccess(
		c,
		resp,
		upstream,
		envCfg,
		cfgManager,
		true,
		startTime,
		"gemini-2.5-pro",
		reqLogManager,
		requestLogID,
		nil,
		3,
		"gemini-3",
	); failoverErr != nil {
		t.Fatalf("expected nil failover error, got %+v", failoverErr)
	}

	got, err := reqLogManager.GetByID(requestLogID)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if got == nil {
		t.Fatalf("expected request log")
	}
	if got.FirstTokenTime == nil {
		t.Fatalf("expected firstTokenTime captured via chunk fallback for gemini stream path")
	}
	if got.FirstTokenDurationMs <= 0 {
		t.Fatalf("expected positive firstTokenDurationMs, got %d", got.FirstTokenDurationMs)
	}
}

func TestChatStreamAndFinalize_PropagatesFirstTokenToRequestLog(t *testing.T) {
	gin.SetMode(gin.TestMode)

	reqLogManager := newTestRequestLogManager(t)
	startTime := time.Now().Add(-150 * time.Millisecond)
	requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/chat/completions", "openai_chat", "gpt-5", true, 4, "chat-4")

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{}`))

	detector := utils.NewFirstTokenDetector(utils.FirstTokenProtocolOpenAIChatSSE)
	var capture bytes.Buffer
	firstTokenTime, err := streamReaderToClient(
		c,
		strings.NewReader("data: {\"choices\":[{\"delta\":{\"content\":\"hello chat\"}}]}\n"),
		&capture,
		detector,
	)
	if err != nil {
		t.Fatalf("streamReaderToClient failed: %v", err)
	}
	if firstTokenTime == nil {
		t.Fatalf("expected firstTokenTime from chat stream helper")
	}

	upstream := &config.UpstreamConfig{
		Index:       4,
		Name:        "chat-4",
		ServiceType: "openai_chat",
	}
	finalizeChatSuccessLog(reqLogManager, requestLogID, startTime, startTime, "gpt-5", upstream, http.StatusOK, firstTokenTime, nil)

	got, err := reqLogManager.GetByID(requestLogID)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if got == nil {
		t.Fatalf("expected request log")
	}
	if got.FirstTokenTime == nil {
		t.Fatalf("expected firstTokenTime propagated by finalizeChatSuccessLog")
	}
	if got.FirstTokenDurationMs <= 0 {
		t.Fatalf("expected positive firstTokenDurationMs, got %d", got.FirstTokenDurationMs)
	}
}

func TestChatStreamAndFinalize_FirstTokenDurationUsesUpstreamDispatchTime(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfgManager := newTestConfigManager(t)
	reqLogManager := newTestRequestLogManager(t)

	startTime := time.Now().Add(-20 * time.Second)
	requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/chat/completions", "openai_chat", "gpt-5", true, 4, "chat-4")

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"stream":true}`))

	upstreamRequestSentAt := time.Now().Add(-10 * time.Millisecond)
	upstreamRequest := httptest.NewRequest(http.MethodPost, "https://upstream.example/v1/chat/completions", nil)
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Header: http.Header{
			"Content-Type": []string{"text/event-stream"},
		},
		Body:    io.NopCloser(strings.NewReader("data: {\"choices\":[{\"delta\":{\"content\":\"hello chat\"}}]}\n\ndata: [DONE]\n\n")),
		Request: requestWithUpstreamRequestSentAt(upstreamRequest, upstreamRequestSentAt),
	}

	upstream := &config.UpstreamConfig{
		Index:       4,
		Name:        "chat-4",
		ServiceType: "openai_chat",
	}
	req := &types.ChatCompletionsRequest{Model: "gpt-5", Stream: true}

	statusCode, firstTokenTime, firstTokenBase, usage, err := handleChatUpstreamResponse(c, cfgManager, upstream, req, resp, requestLogID, reqLogManager)
	if err != nil {
		t.Fatalf("handleChatUpstreamResponse failed: %v", err)
	}
	if statusCode != http.StatusOK {
		t.Fatalf("statusCode = %d, want %d", statusCode, http.StatusOK)
	}
	if firstTokenTime == nil {
		t.Fatalf("expected firstTokenTime from chat stream")
	}
	if !firstTokenBase.Equal(upstreamRequestSentAt) {
		t.Fatalf("firstTokenBase = %v, want %v", firstTokenBase, upstreamRequestSentAt)
	}

	finalizeChatSuccessLog(reqLogManager, requestLogID, startTime, firstTokenBase, "gpt-5", upstream, statusCode, firstTokenTime, usage)

	got := mustGetRecentLogByID(t, reqLogManager, requestLogID)
	if got.FirstTokenDurationMs > 500 {
		t.Fatalf("firstTokenDurationMs should use upstream dispatch time, got %dms", got.FirstTokenDurationMs)
	}
	if got.DurationMs > 500 {
		t.Fatalf("durationMs should use upstream dispatch time, got %dms", got.DurationMs)
	}
	if got.DurationMs < got.FirstTokenDurationMs {
		t.Fatalf("durationMs (%dms) < firstTokenDurationMs (%dms)", got.DurationMs, got.FirstTokenDurationMs)
	}
}

func TestDurationMsFromStart_ZeroAndNegativeClamped(t *testing.T) {
	now := time.Now()
	if got := durationMsFromStart(time.Time{}, now); got != 0 {
		t.Fatalf("zero start = %d, want 0", got)
	}
	if got := durationMsFromStart(now, time.Time{}); got != 0 {
		t.Fatalf("zero end = %d, want 0", got)
	}
	if got := durationMsFromStart(now.Add(10*time.Millisecond), now); got != 0 {
		t.Fatalf("negative diff = %d, want 0", got)
	}
	if got := firstTokenDurationFromStart(time.Time{}, &now); got != 0 {
		t.Fatalf("firstTokenDurationFromStart zero start = %d, want 0", got)
	}
}

func TestDurationUsesUpstreamDispatchTimeAcrossHandlers(t *testing.T) {
	gin.SetMode(gin.TestMode)

	t.Run("messages stream", func(t *testing.T) {
		cfgManager := newTestConfigManager(t)
		reqLogManager := newTestRequestLogManager(t)

		startTime := time.Now().Add(-20 * time.Second)
		requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/messages", "claude", "claude-sonnet-4", true, 1, "messages-1")

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"stream":true}`))

		upstreamReq := httptest.NewRequest(http.MethodPost, "https://upstream.example/v1/messages", nil)
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body: io.NopCloser(strings.NewReader(strings.Join([]string{
				`event: content_block_delta`,
				`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`,
				``,
				`event: message_stop`,
				`data: {"type":"message_stop"}`,
				``,
			}, "\n"))),
			Request: requestWithUpstreamRequestSentAt(upstreamReq, time.Now().Add(-15*time.Millisecond)),
		}
		upstream := &config.UpstreamConfig{Index: 1, Name: "messages-1", ServiceType: "claude"}
		provider := providers.GetProvider("claude")

		handleStreamResponse(c, resp, provider, &config.EnvConfig{LogLevel: "error"}, cfgManager, startTime, upstream, reqLogManager, requestLogID, "claude-sonnet-4", nil, 1, "messages-1", "", false)

		got := mustGetRecentLogByID(t, reqLogManager, requestLogID)
		if got.FirstTokenDurationMs <= 0 || got.FirstTokenDurationMs > 500 {
			t.Fatalf("firstTokenDurationMs = %dms, want (0, 500]", got.FirstTokenDurationMs)
		}
		if got.DurationMs < got.FirstTokenDurationMs || got.DurationMs > 500 {
			t.Fatalf("durationMs = %dms (firstToken=%dms), want [firstToken, 500]", got.DurationMs, got.FirstTokenDurationMs)
		}
	})

	t.Run("messages non-stream", func(t *testing.T) {
		cfgManager := newTestConfigManager(t)
		reqLogManager := newTestRequestLogManager(t)

		startTime := time.Now().Add(-20 * time.Second)
		requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/messages", "claude", "claude-sonnet-4", false, 1, "messages-1")

		rec := newCloseNotifyRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(`{"stream":false}`))

		upstreamReq := httptest.NewRequest(http.MethodPost, "https://upstream.example/v1/messages", nil)
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4","content":[{"type":"text","text":"ok"}],"usage":{"input_tokens":5,"output_tokens":2}}`)),
			Request:    requestWithUpstreamRequestSentAt(upstreamReq, time.Now().Add(-15*time.Millisecond)),
		}
		upstream := &config.UpstreamConfig{Index: 1, Name: "messages-1", ServiceType: "claude"}
		provider := providers.GetProvider("claude")

		handleNormalResponse(c, resp, provider, &config.EnvConfig{LogLevel: "error"}, cfgManager, startTime, upstream, reqLogManager, requestLogID, "claude-sonnet-4", nil, 1, "messages-1", "", false)

		got := mustGetRecentLogByID(t, reqLogManager, requestLogID)
		if got.DurationMs <= 0 || got.DurationMs > 500 {
			t.Fatalf("durationMs = %dms, want (0, 500]", got.DurationMs)
		}
	})

	t.Run("responses non-stream", func(t *testing.T) {
		cfgManager := newTestConfigManager(t)
		reqLogManager := newTestRequestLogManager(t)

		startTime := time.Now().Add(-20 * time.Second)
		requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/responses", "responses", "gpt-5", false, 2, "responses-2")

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(`{"stream":false}`))

		upstreamReq := httptest.NewRequest(http.MethodPost, "https://upstream.example/v1/responses", nil)
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"id":"resp_1","object":"response","model":"gpt-5","status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":5,"output_tokens":2,"total_tokens":7}}`)),
			Request:    requestWithUpstreamRequestSentAt(upstreamReq, time.Now().Add(-15*time.Millisecond)),
		}
		upstream := &config.UpstreamConfig{Index: 2, Name: "responses-2", ServiceType: "responses"}
		sessionMgr := session.NewSessionManager(time.Hour, 100, 100000)
		provider := &providers.ResponsesProvider{SessionManager: sessionMgr}

		handleResponsesSuccess(c, resp, provider, upstream, &config.EnvConfig{LogLevel: "error"}, cfgManager, sessionMgr, startTime, &types.ResponsesRequest{Model: "gpt-5", Stream: false}, []byte(`{"model":"gpt-5","stream":false}`), reqLogManager, requestLogID, nil, 2, "responses-2", false, false, nil)

		got := mustGetRecentLogByID(t, reqLogManager, requestLogID)
		if got.DurationMs <= 0 || got.DurationMs > 500 {
			t.Fatalf("durationMs = %dms, want (0, 500]", got.DurationMs)
		}
	})

	t.Run("gemini stream", func(t *testing.T) {
		cfgManager := newTestConfigManager(t)
		reqLogManager := newTestRequestLogManager(t)

		startTime := time.Now().Add(-20 * time.Second)
		requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/gemini", "gemini", "gemini-2.5-pro", true, 3, "gemini-3")

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/gemini", strings.NewReader(`{}`))

		upstreamReq := httptest.NewRequest(http.MethodPost, "https://upstream.example/v1beta/models/gemini-2.5-pro:streamGenerateContent", nil)
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader("data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"hi\"}]}}],\"usageMetadata\":{\"promptTokenCount\":5,\"candidatesTokenCount\":2,\"totalTokenCount\":7}}\n\n")),
			Request:    requestWithUpstreamRequestSentAt(upstreamReq, time.Now().Add(-15*time.Millisecond)),
		}
		upstream := &config.UpstreamConfig{Index: 3, Name: "gemini-3", ServiceType: "gemini"}

		if failoverErr := handleGeminiSuccess(c, resp, upstream, &config.EnvConfig{LogLevel: "error"}, cfgManager, true, startTime, "gemini-2.5-pro", reqLogManager, requestLogID, nil, 3, "gemini-3"); failoverErr != nil {
			t.Fatalf("handleGeminiSuccess unexpected error: %+v", failoverErr)
		}

		got := mustGetRecentLogByID(t, reqLogManager, requestLogID)
		if got.FirstTokenDurationMs <= 0 || got.FirstTokenDurationMs > 500 {
			t.Fatalf("firstTokenDurationMs = %dms, want (0, 500]", got.FirstTokenDurationMs)
		}
		if got.DurationMs < got.FirstTokenDurationMs || got.DurationMs > 500 {
			t.Fatalf("durationMs = %dms (firstToken=%dms), want [firstToken, 500]", got.DurationMs, got.FirstTokenDurationMs)
		}
	})

	t.Run("gemini non-stream", func(t *testing.T) {
		cfgManager := newTestConfigManager(t)
		reqLogManager := newTestRequestLogManager(t)

		startTime := time.Now().Add(-20 * time.Second)
		requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/gemini", "gemini", "gemini-2.5-pro", false, 3, "gemini-3")

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/gemini", strings.NewReader(`{}`))

		upstreamReq := httptest.NewRequest(http.MethodPost, "https://upstream.example/v1beta/models/gemini-2.5-pro:generateContent", nil)
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(`{"candidates":[{"content":{"parts":[{"text":"ok"}]}}],"usageMetadata":{"promptTokenCount":5,"candidatesTokenCount":2,"totalTokenCount":7}}`)),
			Request:    requestWithUpstreamRequestSentAt(upstreamReq, time.Now().Add(-15*time.Millisecond)),
		}
		upstream := &config.UpstreamConfig{Index: 3, Name: "gemini-3", ServiceType: "gemini"}

		if failoverErr := handleGeminiSuccess(c, resp, upstream, &config.EnvConfig{LogLevel: "error"}, cfgManager, false, startTime, "gemini-2.5-pro", reqLogManager, requestLogID, nil, 3, "gemini-3"); failoverErr != nil {
			t.Fatalf("handleGeminiSuccess unexpected error: %+v", failoverErr)
		}

		got := mustGetRecentLogByID(t, reqLogManager, requestLogID)
		if got.DurationMs <= 0 || got.DurationMs > 500 {
			t.Fatalf("durationMs = %dms, want (0, 500]", got.DurationMs)
		}
	})
}

func TestChatStreamAndFinalize_FallsBackToFirstPayloadToRequestLog(t *testing.T) {
	gin.SetMode(gin.TestMode)

	reqLogManager := newTestRequestLogManager(t)
	startTime := time.Now().Add(-150 * time.Millisecond)
	requestLogID := addPendingLogForTest(t, reqLogManager, startTime, "/v1/chat/completions", "openai_chat", "gpt-5", true, 4, "chat-4")

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{}`))

	detector := utils.NewFirstTokenDetector(utils.FirstTokenProtocolOpenAIChatSSE)
	var capture bytes.Buffer
	firstTokenTime, err := streamReaderToClient(
		c,
		strings.NewReader("data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n"),
		&capture,
		detector,
	)
	if err != nil {
		t.Fatalf("streamReaderToClient failed: %v", err)
	}
	if firstTokenTime == nil {
		t.Fatalf("expected firstTokenTime from chat stream payload fallback")
	}

	upstream := &config.UpstreamConfig{
		Index:       4,
		Name:        "chat-4",
		ServiceType: "openai_chat",
	}
	finalizeChatSuccessLog(reqLogManager, requestLogID, startTime, startTime, "gpt-5", upstream, http.StatusOK, firstTokenTime, nil)

	got, err := reqLogManager.GetByID(requestLogID)
	if err != nil {
		t.Fatalf("GetByID failed: %v", err)
	}
	if got == nil {
		t.Fatalf("expected request log")
	}
	if got.FirstTokenTime == nil {
		t.Fatalf("expected firstTokenTime propagated by finalizeChatSuccessLog")
	}
	if got.FirstTokenDurationMs <= 0 {
		t.Fatalf("expected positive firstTokenDurationMs, got %d", got.FirstTokenDurationMs)
	}
}

func TestStreamChunkChannelToClient_FallsBackToFirstPayload(t *testing.T) {
	gin.SetMode(gin.TestMode)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{}`))

	detector := utils.NewFirstTokenDetector(utils.FirstTokenProtocolOpenAIChatSSE)
	var capture bytes.Buffer

	outCh := make(chan string, 1)
	errCh := make(chan error)
	outCh <- "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\n"
	close(outCh)
	close(errCh)

	firstTokenTime, err := streamChunkChannelToClient(c, outCh, errCh, &capture, detector, false, false)
	if err != nil {
		t.Fatalf("streamChunkChannelToClient failed: %v", err)
	}
	if firstTokenTime == nil {
		t.Fatalf("expected firstTokenTime from chunk-channel payload fallback")
	}
}

func TestTryMessagesChannelWithAllKeys_RetryWaitUsesNewPendingInitialTime(t *testing.T) {
	gin.SetMode(gin.TestMode)

	var callCount int32
	upstreamServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		current := atomic.AddInt32(&callCount, 1)
		if current == 1 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{"error":{"message":"temporary failure"}}`)
			return
		}

		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "event: message_start\n")
		_, _ = io.WriteString(w, `data: {"type":"message_start","message":{"id":"msg_retry","model":"claude-sonnet-4-20250514","usage":{"input_tokens":5,"output_tokens":1}}}`+"\n\n")
		_, _ = io.WriteString(w, "event: content_block_delta\n")
		_, _ = io.WriteString(w, `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"retry success"}}`+"\n\n")
		_, _ = io.WriteString(w, "event: message_stop\n")
		_, _ = io.WriteString(w, `data: {"type":"message_stop"}`+"\n\n")
	}))
	defer upstreamServer.Close()

	cfgManager := newTestConfigManagerWithConfig(t, config.Config{
		Failover: config.FailoverConfig{
			Rules: []config.FailoverRule{
				{
					ErrorCodes: "500",
					ActionChain: []config.ActionStep{
						{Action: config.ActionRetry, WaitSeconds: 0, MaxAttempts: 1},
					},
				},
			},
		},
		Upstream: []config.UpstreamConfig{
			{
				ID:          "msg-retry",
				Name:        "messages-retry",
				BaseURL:     upstreamServer.URL,
				ServiceType: "claude",
				Status:      "active",
				APIKeys:     []string{"sk-retry"},
				Index:       0,
			},
		},
		LoadBalance: "failover",
	})

	upstream, err := cfgManager.GetCurrentUpstream()
	if err != nil {
		t.Fatalf("GetCurrentUpstream failed: %v", err)
	}

	reqLogManager := newTestRequestLogManager(t)
	initialStart := time.Now().Add(-300 * time.Millisecond)
	initialLogID := addPendingLogForTest(t, reqLogManager, initialStart, "/v1/messages", "claude", "claude-sonnet-4", true, 0, "messages-retry")

	bodyBytes := []byte(`{"model":"claude-sonnet-4","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hello"}]}`)
	var claudeReq types.ClaudeRequest
	if err := json.Unmarshal(bodyBytes, &claudeReq); err != nil {
		t.Fatalf("unmarshal claude request: %v", err)
	}

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", bytes.NewReader(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	c.Request = req

	envCfg := &config.EnvConfig{
		LogLevel:       "error",
		RequestTimeout: 30000,
	}
	startTime := initialStart
	failoverTracker := config.NewFailoverTracker()

	success, failoverErr, finalLogID := tryChannelWithAllKeys(
		c,
		envCfg,
		cfgManager,
		upstream,
		bodyBytes,
		claudeReq,
		&startTime,
		reqLogManager,
		initialLogID,
		nil,
		failoverTracker,
		0,
		"messages-retry",
		"user-test",
		"",
		nil,
	)

	if !success {
		t.Fatalf("expected success after retry_wait, got failoverErr=%+v", failoverErr)
	}
	if finalLogID == initialLogID {
		t.Fatalf("expected retry_wait flow to create a new pending log id")
	}
	if atomic.LoadInt32(&callCount) < 2 {
		t.Fatalf("expected at least two upstream calls (retry), got %d", callCount)
	}

	initialLog, err := reqLogManager.GetByID(initialLogID)
	if err != nil {
		t.Fatalf("GetByID(initial) failed: %v", err)
	}
	finalLog, err := reqLogManager.GetByID(finalLogID)
	if err != nil {
		t.Fatalf("GetByID(final) failed: %v", err)
	}
	if initialLog == nil || finalLog == nil {
		t.Fatalf("expected both initial and final request logs")
	}

	initialRecent := mustGetRecentLogByID(t, reqLogManager, initialLogID)
	finalRecent := mustGetRecentLogByID(t, reqLogManager, finalLogID)
	if initialRecent.Status != requestlog.StatusRetryWait {
		t.Fatalf("expected initial log status retry_wait, got %s", initialRecent.Status)
	}
	if finalRecent.Status != requestlog.StatusCompleted {
		t.Fatalf("expected final log status completed, got %s", finalRecent.Status)
	}
	if !finalLog.InitialTime.After(initialLog.InitialTime) {
		t.Fatalf("expected final log InitialTime to be newer after retry_wait pending recreation")
	}
	if finalLog.FirstTokenTime == nil {
		t.Fatalf("expected final log to capture first-token time after retry_wait, got nil")
	}
	if startTime.Before(finalLog.InitialTime) {
		t.Fatalf("expected startTime baseline to be >= final pending initial time (retry starts after wait), got startTime=%v InitialTime=%v", startTime, finalLog.InitialTime)
	}
}

func newTestConfigManager(t *testing.T) *config.ConfigManager {
	t.Helper()
	return newTestConfigManagerWithConfig(t, config.Config{
		LoadBalance:          "failover",
		ResponsesLoadBalance: "failover",
		GeminiLoadBalance:    "failover",
	})
}

func newTestConfigManagerWithConfig(t *testing.T, cfg config.Config) *config.ConfigManager {
	t.Helper()

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	cfgBytes, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatalf("marshal config: %v", err)
	}
	if err := os.WriteFile(cfgPath, cfgBytes, 0644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	cfgManager, err := config.NewConfigManager(cfgPath)
	if err != nil {
		t.Fatalf("NewConfigManager failed: %v", err)
	}
	t.Cleanup(func() { _ = cfgManager.Close() })
	return cfgManager
}

func newTestRequestLogManager(t *testing.T) *requestlog.Manager {
	t.Helper()

	dbPath := filepath.Join(t.TempDir(), "request_logs.db")
	manager, err := requestlog.NewManager(dbPath)
	if err != nil {
		t.Fatalf("NewManager failed: %v", err)
	}
	t.Cleanup(func() { _ = manager.Close() })
	return manager
}

func addPendingLogForTest(t *testing.T, manager *requestlog.Manager, startTime time.Time, endpoint, providerType, model string, stream bool, channelID int, channelName string) string {
	t.Helper()

	record := &requestlog.RequestLog{
		Status:       requestlog.StatusPending,
		InitialTime:  startTime,
		Type:         providerType,
		ProviderName: channelName,
		Model:        model,
		Stream:       stream,
		Endpoint:     endpoint,
		ChannelID:    channelID,
		ChannelName:  channelName,
	}
	if err := manager.Add(record); err != nil {
		t.Fatalf("failed to add pending log: %v", err)
	}
	return record.ID
}

func mustGetRecentLogByID(t *testing.T, manager *requestlog.Manager, id string) requestlog.RequestLog {
	t.Helper()

	recent, err := manager.GetRecent(&requestlog.RequestLogFilter{Limit: 100})
	if err != nil {
		t.Fatalf("GetRecent failed: %v", err)
	}
	for _, record := range recent.Requests {
		if record.ID == id {
			return record
		}
	}
	t.Fatalf("record %s not found in recent logs", id)
	return requestlog.RequestLog{}
}

type blockingHandlerReadCloser struct {
	reader *strings.Reader
	done   chan struct{}
	once   sync.Once
}

func newBlockingHandlerReadCloser(data string) *blockingHandlerReadCloser {
	return &blockingHandlerReadCloser{
		reader: strings.NewReader(data),
		done:   make(chan struct{}),
	}
}

func (b *blockingHandlerReadCloser) Read(p []byte) (int, error) {
	if b.reader.Len() > 0 {
		return b.reader.Read(p)
	}
	<-b.done
	return 0, io.EOF
}

func (b *blockingHandlerReadCloser) Close() error {
	b.once.Do(func() {
		close(b.done)
	})
	return nil
}

type delayedHandlerSegment struct {
	data  string
	delay time.Duration
}

type delayedHandlerReadCloser struct {
	segments []delayedHandlerSegment
	index    int
}

func (d *delayedHandlerReadCloser) Read(p []byte) (int, error) {
	for d.index < len(d.segments) && d.segments[d.index].data == "" {
		d.index++
	}
	if d.index >= len(d.segments) {
		return 0, io.EOF
	}

	segment := &d.segments[d.index]
	if segment.delay > 0 {
		time.Sleep(segment.delay)
		segment.delay = 0
	}

	n := copy(p, segment.data)
	segment.data = segment.data[n:]
	if segment.data == "" {
		d.index++
	}
	return n, nil
}

func (d *delayedHandlerReadCloser) Close() error {
	return nil
}

type failAfterWritesResponseWriter struct {
	gin.ResponseWriter
	writes    int
	failAfter int
}

func (w *failAfterWritesResponseWriter) Write(data []byte) (int, error) {
	if w.writes >= w.failAfter {
		return 0, errors.New("forced downstream write failure")
	}
	w.writes++
	return w.ResponseWriter.Write(data)
}

type countingResponseWriter struct {
	gin.ResponseWriter
	writes int
}

func (w *countingResponseWriter) Write(data []byte) (int, error) {
	w.writes++
	return w.ResponseWriter.Write(data)
}

type shortWriteResponseWriter struct {
	gin.ResponseWriter
	limit int
}

func (w *shortWriteResponseWriter) Write(data []byte) (int, error) {
	if len(data) > w.limit {
		_, err := w.ResponseWriter.Write(data[:w.limit])
		if err != nil {
			return 0, err
		}
		return w.limit, nil
	}
	return w.ResponseWriter.Write(data)
}

package handlers

import (
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/continuethinking"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/types"
)

func TestContinueThinkingLog_CacheWriteUsage(t *testing.T) {
	start := time.Date(2026, 7, 10, 0, 0, 0, 0, time.UTC)
	manager := newTestRequestLogManager(t)
	upstream := &config.UpstreamConfig{Name: "codex", ServiceType: "openai-oauth", Index: 1}
	request := &types.ResponsesRequest{Model: "gpt-5.6"}
	usage := continuethinking.RoundUsage{
		Round:            1,
		InputTokens:      100,
		OutputTokens:     10,
		CachedTokens:     20,
		CacheWriteTokens: 30,
		TotalTokens:      110,
		ResponseModel:    "gpt-5.6-sol",
		HTTPStatus:       200,
		Status:           requestlog.StatusCompleted,
		RequestSentAt:    start,
		RoundCompleteAt:  start.Add(time.Second),
	}

	id := finalizeContinueThinkingRoundLog(
		manager, "", 1, usage, upstream, request,
		1, "codex", false, "", false, start, "ws", clientAttribution{},
	)
	if id == "" {
		t.Fatal("expected request log id")
	}
	record, err := manager.GetByID(id)
	if err != nil {
		t.Fatalf("GetByID: %v", err)
	}
	if record.InputTokens != 50 || record.CacheCreationInputTokens != 30 || record.CacheReadInputTokens != 20 {
		t.Fatalf("record usage = input:%d create:%d read:%d", record.InputTokens, record.CacheCreationInputTokens, record.CacheReadInputTokens)
	}
}

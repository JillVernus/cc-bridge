package handlers

import (
	"fmt"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/utils"
)

func TestExtractCodexUsage_CacheWriteModelGate(t *testing.T) {
	tests := []struct {
		name, requestModel, responseModel string
		wantInput, wantCreate, wantRead   int
	}{
		{name: "gpt56", requestModel: "gpt-5.6", responseModel: "gpt-5.6-sol", wantInput: 50, wantCreate: 30, wantRead: 20},
		{name: "request fallback", requestModel: "gpt-5.6", wantInput: 50, wantCreate: 30, wantRead: 20},
		{name: "older", requestModel: "gpt-5.5", responseModel: "gpt-5.5", wantInput: 80, wantCreate: 0, wantRead: 20},
		{name: "response precedence", requestModel: "gpt-5.6", responseModel: "gpt-5.5", wantInput: 80, wantCreate: 0, wantRead: 20},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			responseJSON := fmt.Sprintf(`{"model":%q,"usage":{"input_tokens":100,"input_tokens_details":{"cached_tokens":20,"cache_write_tokens":30},"output_tokens":10,"total_tokens":110}}`, tt.responseModel)
			usage, responseModel := extractCodexUsageFromJSON([]byte(responseJSON))
			assertCodexCacheWriteUsage(t, usage, responseModel, tt.requestModel, tt.wantInput, tt.wantCreate, tt.wantRead)

			sse := fmt.Sprintf(`data: {"type":"response.completed","response":%s}`, responseJSON)
			usage, responseModel = extractCodexUsageFromSSE(sse)
			assertCodexCacheWriteUsage(t, usage, responseModel, tt.requestModel, tt.wantInput, tt.wantCreate, tt.wantRead)
		})
	}
}

func assertCodexCacheWriteUsage(t *testing.T, usage *CodexUsage, responseModel, requestModel string, wantInput, wantCreate, wantRead int) {
	t.Helper()
	if usage == nil {
		t.Fatal("expected usage")
	}
	tokens := utils.NormalizeOpenAIInputTokens(usage.InputTokens, usage.CachedTokens, usage.CacheWriteTokens, responseModel, requestModel)
	if tokens.InputTokens != wantInput || tokens.CacheCreationInputTokens != wantCreate || tokens.CacheReadInputTokens != wantRead {
		t.Fatalf("tokens = %+v", tokens)
	}
}

package providers

import (
	"io"
	"strings"
	"testing"
)

func TestConvertResponsesUsageToClaudeUsage_CacheWriteGPT56(t *testing.T) {
	usageMap := map[string]interface{}{
		"input_tokens":  float64(100),
		"output_tokens": float64(10),
		"total_tokens":  float64(110),
		"input_tokens_details": map[string]interface{}{
			"cached_tokens":      float64(20),
			"cache_write_tokens": float64(30),
		},
	}

	tests := []struct {
		name, responseModel, requestModel string
		wantInput, wantCreate, wantRead   int
	}{
		{name: "gpt56", responseModel: "gpt-5.6-sol", requestModel: "gpt-5.5", wantInput: 50, wantCreate: 30, wantRead: 20},
		{name: "request fallback", requestModel: "gpt-5.6", wantInput: 50, wantCreate: 30, wantRead: 20},
		{name: "response precedence", responseModel: "gpt-5.5", requestModel: "gpt-5.6", wantInput: 80, wantCreate: 0, wantRead: 20},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			usage := convertResponsesUsageToClaudeUsage(usageMap, tt.responseModel, tt.requestModel)
			if usage == nil {
				t.Fatal("expected usage")
			}
			if usage.InputTokens != tt.wantInput || usage.CacheCreationInputTokens != tt.wantCreate || usage.CacheReadInputTokens != tt.wantRead {
				t.Fatalf("usage = %+v", usage)
			}
		})
	}
}

func TestHandleStreamResponse_CacheWriteGPT56(t *testing.T) {
	provider := &ResponsesUpstreamProvider{requestModel: "gpt-5.6"}
	sse := `data: {"type":"response.completed","response":{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"done"}]}],"usage":{"input_tokens":100,"input_tokens_details":{"cached_tokens":20,"cache_write_tokens":30},"output_tokens":10,"total_tokens":110}}}` + "\n\n"

	events, errs, err := provider.HandleStreamResponse(io.NopCloser(strings.NewReader(sse)))
	if err != nil {
		t.Fatalf("HandleStreamResponse: %v", err)
	}
	var output strings.Builder
	for event := range events {
		output.WriteString(event)
	}
	for streamErr := range errs {
		if streamErr != nil {
			t.Fatalf("stream error: %v", streamErr)
		}
	}
	got := output.String()
	for _, want := range []string{`"input_tokens":50`, `"cache_creation_input_tokens":30`, `"cache_read_input_tokens":20`} {
		if !strings.Contains(got, want) {
			t.Fatalf("expected %s in output: %s", want, got)
		}
	}
}

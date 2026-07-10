package utils

import "testing"

func TestNormalizeOpenAIInputTokens(t *testing.T) {
	tests := []struct {
		name                        string
		input, cached, written      int
		responseModel, requestModel string
		wantInput, wantCreate       int
		wantRead                    int
	}{
		{name: "gpt-5.6 response", input: 100, cached: 20, written: 30, responseModel: "gpt-5.6-sol", requestModel: "gpt-5.5", wantInput: 50, wantCreate: 30, wantRead: 20},
		{name: "request fallback", input: 100, cached: 20, written: 30, requestModel: " GPT-5.6-CODEX ", wantInput: 50, wantCreate: 30, wantRead: 20},
		{name: "response wins", input: 100, cached: 20, written: 30, responseModel: "gpt-5.5", requestModel: "gpt-5.6", wantInput: 80, wantCreate: 0, wantRead: 20},
		{name: "older model", input: 100, cached: 20, written: 30, responseModel: "gpt-5.5", wantInput: 80, wantCreate: 0, wantRead: 20},
		{name: "negative details", input: 10, cached: -4, written: -8, responseModel: "gpt-5.6", wantInput: 10, wantCreate: 0, wantRead: 0},
		{name: "clamped", input: 10, cached: 8, written: 9, responseModel: "gpt-5.6", wantInput: 0, wantCreate: 9, wantRead: 8},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := NormalizeOpenAIInputTokens(tt.input, tt.cached, tt.written, tt.responseModel, tt.requestModel)
			if got.InputTokens != tt.wantInput || got.CacheCreationInputTokens != tt.wantCreate || got.CacheReadInputTokens != tt.wantRead {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

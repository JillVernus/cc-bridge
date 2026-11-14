package utils

import "testing"

func TestStreamSynthesizer_GeminiUsage(t *testing.T) {
	for _, tc := range []struct {
		name  string
		lines []string
		want  StreamUsage
		text  string
	}{
		{
			name: "antigravity cumulative wrapped events",
			lines: []string{
				`data: {"response":{"candidates":[{"content":{"parts":[{"text":"Hello"}]}}],"usageMetadata":{"promptTokenCount":8411,"candidatesTokenCount":16,"totalTokenCount":8450,"thoughtsTokenCount":23},"modelVersion":"gemini-4-hydrogen"}}`,
				`data: {"response":{"candidates":[{"content":{"parts":[{"text":" world","thoughtSignature":"test-signature"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":9476,"candidatesTokenCount":20,"totalTokenCount":9519,"thoughtsTokenCount":23},"modelVersion":"gemini-4-hydrogen"}}`,
			},
			want: StreamUsage{InputTokens: 9476, OutputTokens: 43, TotalTokens: 9519, Model: "gemini-4-hydrogen"},
			text: "Hello world",
		},
		{
			name: "native Gemini usage-only trailer",
			lines: []string{
				`data: {"candidates":[{"content":{"parts":[{"text":"Hello"}]}}],"modelVersion":"gemini-test"}`,
				`data: {"usageMetadata":{"promptTokenCount":100,"cachedContentTokenCount":20,"candidatesTokenCount":5,"thoughtsTokenCount":3,"totalTokenCount":108}}`,
				`data: {"candidates":[{"finishReason":"STOP"}]}`,
			},
			want: StreamUsage{InputTokens: 80, CacheReadInputTokens: 20, OutputTokens: 8, TotalTokens: 108, Model: "gemini-test"},
			text: "Hello",
		},
		{
			name:  "tool-use prompt tokens",
			lines: []string{`data: {"usageMetadata":{"promptTokenCount":10,"toolUsePromptTokenCount":2,"candidatesTokenCount":4,"totalTokenCount":16}}`},
			want:  StreamUsage{InputTokens: 12, OutputTokens: 4, TotalTokens: 16},
		},
		{
			name:  "cpa usage metadata",
			lines: []string{`data: {"cpaUsageMetadata":{"promptTokenCount":10,"candidatesTokenCount":4,"thoughtsTokenCount":1,"totalTokenCount":15}}`},
			want:  StreamUsage{InputTokens: 10, OutputTokens: 5, TotalTokens: 15},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synth := NewStreamSynthesizer("gemini")
			for _, line := range tc.lines {
				synth.ProcessLine(line)
			}
			if got := *synth.GetUsage(); got != tc.want {
				t.Errorf("usage = %+v, want %+v", got, tc.want)
			}
			if got := synth.GetSynthesizedContent(); got != tc.text {
				t.Errorf("content = %q, want %q", got, tc.text)
			}
		})
	}
}

func TestStreamSynthesizer_ResponsesUsageFromResponseCompleted(t *testing.T) {
	synth := NewStreamSynthesizer("responses")

	synth.ProcessLine(`data: {"type":"response.completed","response":{"model":"gpt-5-codex","usage":{"input_tokens":120,"input_tokens_details":{"cached_tokens":20},"output_tokens":30,"total_tokens":150}}}`)

	usage := synth.GetUsage()
	if usage.InputTokens != 100 {
		t.Fatalf("expected input_tokens=100 (input-cached), got %d", usage.InputTokens)
	}
	if usage.OutputTokens != 30 {
		t.Fatalf("expected output_tokens=30, got %d", usage.OutputTokens)
	}
	if usage.CacheReadInputTokens != 20 {
		t.Fatalf("expected cache_read_input_tokens=20, got %d", usage.CacheReadInputTokens)
	}
	if usage.TotalTokens != 150 {
		t.Fatalf("expected total_tokens=150, got %d", usage.TotalTokens)
	}
	if usage.Model != "gpt-5-codex" {
		t.Fatalf("expected model=gpt-5-codex, got %q", usage.Model)
	}
}

func TestStreamSynthesizer_ResponsesCacheWriteGPT56(t *testing.T) {
	synth := NewStreamSynthesizerForModel("responses", "gpt-5.6")

	synth.ProcessLine(`data: {"type":"response.completed","response":{"model":"gpt-5.6-sol","usage":{"input_tokens":120,"input_tokens_details":{"cached_tokens":20,"cache_write_tokens":30},"output_tokens":10,"total_tokens":130}}}`)

	usage := synth.GetUsage()
	if usage.InputTokens != 70 || usage.CacheCreationInputTokens != 30 || usage.CacheReadInputTokens != 20 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestStreamSynthesizer_ResponsesCacheWriteIgnoredBeforeGPT56(t *testing.T) {
	synth := NewStreamSynthesizerForModel("responses", "gpt-5.5")

	synth.ProcessLine(`data: {"type":"response.completed","response":{"model":"gpt-5.5","usage":{"input_tokens":120,"input_tokens_details":{"cached_tokens":20,"cache_write_tokens":30},"output_tokens":10,"total_tokens":130}}}`)

	usage := synth.GetUsage()
	if usage.InputTokens != 100 || usage.CacheCreationInputTokens != 0 || usage.CacheReadInputTokens != 20 {
		t.Fatalf("usage = %+v", usage)
	}
}

func TestStreamSynthesizer_OpenAIOAuthUsesResponsesParser(t *testing.T) {
	synth := NewStreamSynthesizer("openai-oauth")

	synth.ProcessLine(`data: {"type":"response.completed","response":{"model":"gpt-5-codex","usage":{"prompt_tokens":12,"completion_tokens":8,"total_tokens":20}}}`)

	usage := synth.GetUsage()
	if usage.InputTokens != 12 {
		t.Fatalf("expected input_tokens=12 from prompt_tokens fallback, got %d", usage.InputTokens)
	}
	if usage.OutputTokens != 8 {
		t.Fatalf("expected output_tokens=8 from completion_tokens fallback, got %d", usage.OutputTokens)
	}
	if usage.TotalTokens != 20 {
		t.Fatalf("expected total_tokens=20, got %d", usage.TotalTokens)
	}
	if usage.Model != "gpt-5-codex" {
		t.Fatalf("expected model=gpt-5-codex, got %q", usage.Model)
	}
}

func TestStreamSynthesizer_OpenAIOAuthSynthesizesResponsesText(t *testing.T) {
	synth := NewStreamSynthesizer("openai-oauth")

	synth.ProcessLine(`data: {"type":"response.output_text.delta","output_index":0,"delta":"hello "}`)
	synth.ProcessLine(`data: {"type":"response.output_text.delta","output_index":0,"delta":"world"}`)

	content := synth.GetSynthesizedContent()
	if content != "hello world" {
		t.Fatalf("expected synthesized content 'hello world', got %q", content)
	}
}

func TestStreamSynthesizer_ResponsesServiceParsesConvertedClaudeEvents(t *testing.T) {
	synth := NewStreamSynthesizer("responses")

	synth.ProcessLine(`data: {"type":"message_start","message":{"model":"gpt-5.3-codex","usage":{"input_tokens":120,"cache_read_input_tokens":20,"output_tokens":0}}}`)
	synth.ProcessLine(`data: {"type":"message_delta","usage":{"output_tokens":30}}`)

	usage := synth.GetUsage()
	if usage.Model != "gpt-5.3-codex" {
		t.Fatalf("expected model=gpt-5.3-codex, got %q", usage.Model)
	}
	if usage.InputTokens != 120 {
		t.Fatalf("expected input_tokens=120 from converted Claude event, got %d", usage.InputTokens)
	}
	if usage.CacheReadInputTokens != 20 {
		t.Fatalf("expected cache_read_input_tokens=20, got %d", usage.CacheReadInputTokens)
	}
	if usage.OutputTokens != 30 {
		t.Fatalf("expected output_tokens=30, got %d", usage.OutputTokens)
	}
}

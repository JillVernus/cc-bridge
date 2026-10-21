package converters

import (
	"context"
	"strings"
	"testing"
	"time"
)

// collectChunks drains a stream conversion to completion.
func collectChunks(t *testing.T, outCh <-chan string, errCh <-chan error) []string {
	t.Helper()

	chunks := make([]string, 0, 8)
	for chunk := range outCh {
		chunks = append(chunks, chunk)
	}
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("stream error: %v", err)
		}
	default:
	}
	return chunks
}

// claudeUsageStream puts input and cache tokens only in message_start and the
// output count only in message_delta, which is how Anthropic reports them.
const claudeUsageStream = `event: message_start
data: {"type":"message_start","message":{"id":"msg_usage","type":"message","role":"assistant","usage":{"input_tokens":1234,"cache_read_input_tokens":200,"cache_creation_input_tokens":50,"output_tokens":1}}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":42}}

event: message_stop
data: {"type":"message_stop"}
`

// TestClaudeStreamFillsUsageCollectorRegardlessOfIncludeUsage covers the case
// that used to bill zero: a client that never asked for a usage chunk.
func TestClaudeStreamFillsUsageCollectorRegardlessOfIncludeUsage(t *testing.T) {
	for _, includeUsage := range []bool{true, false} {
		name := "include_usage_false"
		if includeUsage {
			name = "include_usage_true"
		}

		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			usage := &ChatStreamUsage{}
			outCh, errCh := ConvertClaudeToChatStream(ctx, strings.NewReader(claudeUsageStream), "claude-3-5-sonnet", includeUsage, usage)
			chunks := collectChunks(t, outCh, errCh)

			got := usage.Snapshot()
			if !got.Seen {
				t.Fatal("expected usage to be observed")
			}
			if got.InputTokens != 1234 {
				t.Fatalf("expected input tokens 1234 from message_start, got %d", got.InputTokens)
			}
			if got.OutputTokens != 42 {
				t.Fatalf("expected output tokens 42 from message_delta, got %d", got.OutputTokens)
			}
			if got.CacheReadInputTokens != 200 {
				t.Fatalf("expected cache read tokens 200, got %d", got.CacheReadInputTokens)
			}
			if got.CacheCreationInputTokens != 50 {
				t.Fatalf("expected cache creation tokens 50, got %d", got.CacheCreationInputTokens)
			}

			// The client-visible chunk must only appear when it was requested,
			// but when it does it must not report zero input tokens.
			usageChunks := 0
			for _, chunk := range chunks {
				if strings.Contains(chunk, `"usage"`) {
					usageChunks++
					if !strings.Contains(chunk, `"prompt_tokens":1234`) {
						t.Fatalf("usage chunk lost the input tokens: %s", chunk)
					}
				}
			}
			wantUsageChunks := 0
			if includeUsage {
				wantUsageChunks = 1
			}
			if usageChunks != wantUsageChunks {
				t.Fatalf("expected %d usage chunks, got %d", wantUsageChunks, usageChunks)
			}
		})
	}
}

// geminiUsageStream reports usage on its final segment, as Gemini does.
const geminiUsageStream = `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"hi"}]},"finishReason":""}]}

data: {"candidates":[{"content":{"role":"model","parts":[{"text":"!"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":900,"candidatesTokenCount":30,"thoughtsTokenCount":12,"totalTokenCount":942}}

data: [DONE]
`

// TestGeminiStreamFillsUsageCollectorRegardlessOfIncludeUsage covers the case
// that used to bill zero: Gemini usage was never read from the stream at all.
func TestGeminiStreamFillsUsageCollectorRegardlessOfIncludeUsage(t *testing.T) {
	for _, includeUsage := range []bool{true, false} {
		name := "include_usage_false"
		if includeUsage {
			name = "include_usage_true"
		}

		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			usage := &ChatStreamUsage{}
			outCh, errCh := ConvertGeminiStreamToChat(ctx, strings.NewReader(geminiUsageStream), "gemini-pro", includeUsage, usage)
			chunks := collectChunks(t, outCh, errCh)

			got := usage.Snapshot()
			if !got.Seen {
				t.Fatal("expected usage to be observed")
			}
			if got.InputTokens != 900 {
				t.Fatalf("expected input tokens 900, got %d", got.InputTokens)
			}
			// Thinking tokens are billed as output.
			if got.OutputTokens != 42 {
				t.Fatalf("expected output tokens 42 (30 candidates + 12 thoughts), got %d", got.OutputTokens)
			}

			usageChunks := 0
			for _, chunk := range chunks {
				if strings.Contains(chunk, `"usage"`) {
					usageChunks++
					if !strings.Contains(chunk, `"choices":[]`) {
						t.Fatalf("usage chunk must carry no choices: %s", chunk)
					}
				}
			}
			wantUsageChunks := 0
			if includeUsage {
				wantUsageChunks = 1
			}
			if usageChunks != wantUsageChunks {
				t.Fatalf("expected %d usage chunks, got %d", wantUsageChunks, usageChunks)
			}
		})
	}
}

// TestGeminiStreamUsageReadsCPAFallback covers the cpaUsageMetadata variant some
// upstreams emit instead of usageMetadata.
func TestGeminiStreamUsageReadsCPAFallback(t *testing.T) {
	stream := `data: {"candidates":[{"content":{"parts":[{"text":"hi"}]},"finishReason":"STOP"}],"cpaUsageMetadata":{"promptTokenCount":10,"candidatesTokenCount":4,"thoughtsTokenCount":1}}

data: [DONE]
`

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	usage := &ChatStreamUsage{}
	outCh, errCh := ConvertGeminiStreamToChat(ctx, strings.NewReader(stream), "gemini-pro", false, usage)
	collectChunks(t, outCh, errCh)

	got := usage.Snapshot()
	if got.InputTokens != 10 || got.OutputTokens != 5 {
		t.Fatalf("expected 10 input and 5 output, got %d and %d", got.InputTokens, got.OutputTokens)
	}
}

// TestGeminiNonStreamCountsThinkingAsOutput keeps the non-streaming path
// consistent with the stream path and the Gemini pool.
func TestGeminiNonStreamCountsThinkingAsOutput(t *testing.T) {
	body := []byte(`{"candidates":[{"content":{"parts":[{"text":"hi"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":900,"candidatesTokenCount":30,"thoughtsTokenCount":12,"totalTokenCount":942}}`)

	resp, err := ConvertGeminiToChatResponse(body, "gemini-pro")
	if err != nil {
		t.Fatalf("convert: %v", err)
	}
	if resp.Usage == nil {
		t.Fatal("expected usage")
	}
	if resp.Usage.PromptTokens != 900 {
		t.Fatalf("expected 900 prompt tokens, got %d", resp.Usage.PromptTokens)
	}
	if resp.Usage.CompletionTokens != 42 {
		t.Fatalf("expected 42 completion tokens (30 candidates + 12 thoughts), got %d", resp.Usage.CompletionTokens)
	}
}

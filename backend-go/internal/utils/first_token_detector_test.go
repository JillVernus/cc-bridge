package utils

import (
	"strings"
	"testing"
)

func TestFirstTokenDetector_ClaudeSSE_DetectsContentDelta(t *testing.T) {
	d := NewFirstTokenDetector(FirstTokenProtocolClaudeSSE)

	if d.ObserveLine("event: content_block_start") {
		t.Fatalf("should not detect on non-delta event")
	}
	if d.ObserveLine(`data: {"type":"content_block_start","index":0}`) {
		t.Fatalf("should not detect on non-delta payload")
	}
	if d.ObserveLine("event: content_block_delta") {
		t.Fatalf("should not detect on event line alone")
	}
	if !d.ObserveLine(`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hello"}}`) {
		t.Fatalf("expected detection on first content_block_delta payload")
	}
	if !d.Done() {
		t.Fatalf("detector should be marked done after first token")
	}
}

func TestFirstTokenDetector_OpenAIChat_IgnoresWhitespaceAndDetectsFirstOutput(t *testing.T) {
	d := NewFirstTokenDetector(FirstTokenProtocolOpenAIChatSSE)

	if !d.ObserveLine(`data: {"choices":[{"delta":{"tool_calls":[{"id":"call_1"}]}}]}`) {
		t.Fatalf("tool-call-only chunk should count as first streamed output")
	}

	d = NewFirstTokenDetector(FirstTokenProtocolOpenAIChatSSE)
	if d.ObserveLine(`data: {"choices":[{"delta":{"content":"   "}}]}`) {
		t.Fatalf("whitespace-only content must not count as first token")
	}
	if !d.ObserveLine(`data: {"choices":[{"delta":{"content":"hi"}}]}`) {
		t.Fatalf("non-empty content should count as first token")
	}
}

func TestFirstTokenDetector_OpenAIChat_ToolCallsCountAsFirstStreamedOutput(t *testing.T) {
	d := NewFirstTokenDetector(FirstTokenProtocolOpenAIChatSSE)

	if !d.ObserveLine(`data: {"choices":[{"delta":{"content":null,"tool_calls":[{"function":{"name":"bash"},"id":"call_1","index":0,"type":"function"}]}}]}`) {
		t.Fatalf("tool call delta should count as first streamed output")
	}
}

func TestFirstTokenDetector_ResponsesSSE_DeltaAcrossChunkBoundaries(t *testing.T) {
	d := NewFirstTokenDetector(FirstTokenProtocolResponsesSSE)

	if d.ObserveBytes([]byte("event: response.output_text.delta\n")) {
		t.Fatalf("event line alone must not detect")
	}
	if d.ObserveBytes([]byte(`data: {"type":"response.output_text.delta","delta":"Hel`)) {
		t.Fatalf("partial payload must not detect before newline completes line")
	}
	if !d.ObserveBytes([]byte("lo\"}\n\n")) {
		t.Fatalf("expected detection once split delta payload is completed")
	}
}

func TestFirstTokenDetector_ResponsesSSE_FinalizationEventsDoNotCountAsFirstToken(t *testing.T) {
	d := NewFirstTokenDetector(FirstTokenProtocolResponsesSSE)
	if d.ObserveLine(`data: {"type":"response.output_text.done","text":"   "}`) {
		t.Fatalf("whitespace done text must not count as first token")
	}

	tests := []struct {
		name string
		line string
	}{
		{
			name: "output text done",
			line: `data: {"type":"response.output_text.done","text":"final text"}`,
		},
		{
			name: "content part done",
			line: `data: {"type":"response.content_part.done","part":{"type":"output_text","text":"final text"}}`,
		},
		{
			name: "output item done",
			line: `data: {"type":"response.output_item.done","item":{"type":"message","content":[{"type":"output_text","text":"final text"}]}}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d := NewFirstTokenDetector(FirstTokenProtocolResponsesSSE)
			if d.ObserveLine(tc.line) {
				t.Fatalf("%s must not count as first token", tc.name)
			}
		})
	}
}

func TestFirstTokenDetector_ResponsesSSE_FunctionCallArgumentDeltaCountsAsFirstOutput(t *testing.T) {
	d := NewFirstTokenDetector(FirstTokenProtocolResponsesSSE)

	if d.ObserveLine(`data: {"type":"response.function_call_arguments.delta","delta":"   "}`) {
		t.Fatalf("whitespace function call delta must not count as first output")
	}
	if !d.ObserveLine(`data: {"type":"response.function_call_arguments.delta","delta":"{\"cmd\""}`) {
		t.Fatalf("non-empty function call delta should count as first output")
	}
}

func TestFirstTokenDetector_ResponsesSSE_PayloadTypeWinsOverStaleEvent(t *testing.T) {
	d := NewFirstTokenDetector(FirstTokenProtocolResponsesSSE)
	_ = d.ObserveLine("event: response.output_item.added")

	if !d.ObserveLine(`data: {"type":"response.output_text.delta","delta":"hello"}`) {
		t.Fatalf("expected detection from payload type even with stale/irrelevant last event")
	}
}

func TestFirstTokenDetector_ResponsesSSE_ContentPartAddedFallback(t *testing.T) {
	d := NewFirstTokenDetector(FirstTokenProtocolResponsesSSE)

	if d.ObserveLine(`data: {"type":"response.content_part.added","part":{"type":"output_text","text":"   "}}`) {
		t.Fatalf("whitespace output_text in content_part.added must not count as first token")
	}
	if !d.ObserveLine(`data: {"type":"response.content_part.added","part":{"type":"output_text","text":"hello"}}`) {
		t.Fatalf("non-empty output_text in content_part.added should count as first token")
	}
}

func TestFirstTokenDetector_ResponsesSSE_ContentPartAdded_IgnoresNonOutputTextPart(t *testing.T) {
	d := NewFirstTokenDetector(FirstTokenProtocolResponsesSSE)

	if d.ObserveLine(`data: {"type":"response.content_part.added","part":{"type":"refusal","text":"hello"}}`) {
		t.Fatalf("non-output_text content_part must not count as first token")
	}
}

func TestFirstTokenDetector_ResponsesSSE_CompletedOutputDoesNotCountAsFirstToken(t *testing.T) {
	d := NewFirstTokenDetector(FirstTokenProtocolResponsesSSE)

	if d.ObserveLine(`data: {"type":"response.completed","response":{"output":[{"type":"message","content":[{"type":"output_text","text":"   "}]}]}}`) {
		t.Fatalf("whitespace-only completed output text must not count as first token")
	}
	if d.ObserveLine(`data: {"type":"response.completed","response":{"output":[{"type":"message","content":[{"type":"output_text","text":"hello"}]}]}}`) {
		t.Fatalf("terminal completed output text must not count as first token")
	}
}

func TestFirstTokenDetector_ResponsesSSE_OutputItemFallback(t *testing.T) {
	d := NewFirstTokenDetector(FirstTokenProtocolResponsesSSE)

	if !d.ObserveLine(`data: {"type":"response.output_item.added","item":{"type":"message","content":[{"type":"output_text","text":"hello"}]}}`) {
		t.Fatalf("non-empty output_item output_text should count as first token")
	}
}

func TestFirstTokenDetector_ResponsesSSE_OutputItemAndCompleted_IgnoresNonTextShapes(t *testing.T) {
	d := NewFirstTokenDetector(FirstTokenProtocolResponsesSSE)

	if d.ObserveLine(`data: {"type":"response.output_item.added","item":{"type":"function_call","arguments":"{\"cmd\":\"echo hi\"}"}}`) {
		t.Fatalf("function_call output_item must not count as first token")
	}
	if d.ObserveLine(`data: {"type":"response.output_item.done","item":{"type":"message","content":[{"type":"refusal","text":"no"}]}}`) {
		t.Fatalf("non-output_text content block in output_item must not count as first token")
	}
	if d.ObserveLine(`data: {"type":"response.completed","response":{"output":[{"type":"function_call","name":"exec_command"}]}}`) {
		t.Fatalf("completed response without message output_text must not count as first token")
	}
}

func TestFirstTokenDetector_StopAfterDetect(t *testing.T) {
	d := NewFirstTokenDetector(FirstTokenProtocolClaudeSSE)

	_ = d.ObserveLine("event: content_block_delta")
	if !d.ObserveLine(`data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"first"}}`) {
		t.Fatalf("expected first detection")
	}
	if d.ObserveLine(`data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"second"}}`) {
		t.Fatalf("detector must stop parsing after first detection")
	}
}

func TestFirstTokenDetector_GeminiRaw_BoundedBufferAndDetection(t *testing.T) {
	d := NewFirstTokenDetector(FirstTokenProtocolGeminiRaw)

	if d.ObserveBytes([]byte(strings.Repeat("x", d.maxBufferLen*3))) {
		t.Fatalf("raw noise should not detect first token")
	}
	if len(d.pending) > d.maxBufferLen {
		t.Fatalf("pending buffer exceeded max: got=%d max=%d", len(d.pending), d.maxBufferLen)
	}

	if !d.ObserveBytes([]byte(`{"candidates":[{"content":{"parts":[{"text":"hello"}]}}]}`)) {
		t.Fatalf("expected detection for gemini text field")
	}
}

func TestFirstTokenDetector_GeminiRaw_DetectsFunctionCallAndOtherOutputParts(t *testing.T) {
	detectCases := []struct {
		name string
		line string
	}{
		{
			name: "antigravity functionCall without text",
			line: `data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"thoughtSignature":"sig","functionCall":{"id":"call_1","name":"run_command","args":{"CommandLine":"ls"}}}]}}],"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":30,"thoughtsTokenCount":20,"totalTokenCount":150},"modelVersion":"gemini-4-neon"}}`,
		},
		{
			name: "native gemini functionCall with empty args",
			line: `data: {"candidates":[{"content":{"parts":[{"functionCall":{"name":"get_time","args":{}}}]}}]}`,
		},
		{
			name: "gemini streaming partialArgs functionCall",
			line: `data: {"candidates":[{"content":{"parts":[{"functionCall":{"partialArgs":[{"jsonPath":"$.path","stringValue":"main.go"}]}}]}}]}`,
		},
		{
			name: "gemini executableCode part",
			line: `data: {"candidates":[{"content":{"parts":[{"executableCode":{"language":"PYTHON","code":"print(1)"}}]}}]}`,
		},
		{
			name: "gemini codeExecutionResult part",
			line: `data: {"candidates":[{"content":{"parts":[{"codeExecutionResult":{"outcome":"OUTCOME_OK","output":"1\n"}}]}}]}`,
		},
		{
			name: "gemini inlineData part",
			line: `data: {"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"iVBORw0KGgo="}}]}}]}`,
		},
		{
			name: "gemini fileData part",
			line: `data: {"candidates":[{"content":{"parts":[{"fileData":{"mimeType":"image/png","fileUri":"https://example.com/a.png"}}]}}]}`,
		},
		{
			name: "partial unclosed functionCall JSON chunk",
			line: `{"candidates":[{"content":{"parts":[{"functionCall":{"name":"read_file"`,
		},
		{
			name: "snake_case function_call with partial_args",
			line: `data: {"candidates":[{"content":{"parts":[{"function_call":{"partial_args":[{"json_path":"$.x"}]}}]}}]}`,
		},
		{
			name: "snake_case executable_code",
			line: `data: {"candidates":[{"content":{"parts":[{"executable_code":{"language":"PYTHON","code":"x=1"}}]}}]}`,
		},
		{
			name: "snake_case code_execution_result",
			line: `data: {"candidates":[{"content":{"parts":[{"code_execution_result":{"outcome":"OUTCOME_OK"}}]}}]}`,
		},
		{
			name: "snake_case inline_data",
			line: `data: {"candidates":[{"content":{"parts":[{"inline_data":{"mime_type":"image/png","data":"YWJj"}}]}}]}`,
		},
		{
			name: "snake_case file_data",
			line: `data: {"candidates":[{"content":{"parts":[{"file_data":{"mime_type":"image/png","file_uri":"https://example.com/b.png"}}]}}]}`,
		},
	}

	for _, tc := range detectCases {
		t.Run(tc.name, func(t *testing.T) {
			d := NewFirstTokenDetector(FirstTokenProtocolGeminiRaw)
			if !d.ObserveLine(tc.line) {
				t.Fatalf("expected first-token detection for %s", tc.name)
			}
			if !d.Done() {
				t.Fatalf("expected detector Done()=true after detecting %s", tc.name)
			}
		})
	}

	ignoreCases := []struct {
		name string
		line string
	}{
		{
			name: "empty text stop trailer",
			line: `data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"text":""}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":30,"totalTokenCount":130}}}`,
		},
		{
			name: "whitespace-only text part",
			line: `data: {"candidates":[{"content":{"parts":[{"text":"\n  "}]}}]}`,
		},
		{
			name: "metadata-only antigravity event",
			line: `data: {"response":{},"traceId":"abc","metadata":{"safetySignals":{}}}`,
		},
		{
			name: "usage-only event",
			line: `data: {"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":0,"totalTokenCount":100}}`,
		},
		{
			name: "empty functionCall object",
			line: `data: {"candidates":[{"content":{"parts":[{"functionCall":{}}]}}]}`,
		},
		{
			name: "functionCall with empty name and args",
			line: `data: {"candidates":[{"content":{"parts":[{"functionCall":{"name":"","args":{}}}]}}]}`,
		},
		{
			name: "functionCall with willContinue false only",
			line: `data: {"candidates":[{"content":{"parts":[{"functionCall":{"willContinue":false}}]}}]}`,
		},
		{
			name: "executableCode with empty code",
			line: `data: {"candidates":[{"content":{"parts":[{"executableCode":{"language":"PYTHON","code":""}}]}}]}`,
		},
		{
			name: "inlineData with empty data",
			line: `data: {"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":""}}]}}]}`,
		},
		{
			name: "thoughtSignature only without text or functionCall",
			line: `data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"thoughtSignature":"sig-only"}]}}]}}`,
		},
	}

	for _, tc := range ignoreCases {
		t.Run("ignores "+tc.name, func(t *testing.T) {
			d := NewFirstTokenDetector(FirstTokenProtocolGeminiRaw)
			if d.ObserveLine(tc.line) {
				t.Fatalf("must not detect first token for %s", tc.name)
			}
			if d.Done() {
				t.Fatalf("detector must remain not-done for %s", tc.name)
			}
			// ObserveChunk on the same SSE chunk must also respect JSON validation and not false-positive.
			dc := NewFirstTokenDetector(FirstTokenProtocolGeminiRaw)
			if dc.ObserveChunk(tc.line + "\n\n") {
				t.Fatalf("ObserveChunk must not detect first token for %s", tc.name)
			}
		})
	}
}

func TestFirstTokenDetector_GeminiRaw_ObserveBytesMultilineAndLargeChunks(t *testing.T) {
	t.Run("pretty-printed multiline functionCall JSON stream", func(t *testing.T) {
		d := NewFirstTokenDetector(FirstTokenProtocolGeminiRaw)
		chunks := []string{
			"[\n{\n  \"candidates\": [\n    {\n      \"content\": {\n        \"parts\": [\n          {\n            \"functionCall\": {\n",
			"              \"name\": \"get_weather\",\n              \"args\": { \"city\": \"Tokyo\" }\n            }\n          }\n        ]\n      }\n    }\n  ]\n}\n]\n",
		}
		if d.ObserveBytes([]byte(chunks[0])) {
			t.Fatalf("must not detect before functionCall name/args arrive")
		}
		if !d.ObserveBytes([]byte(chunks[1])) {
			t.Fatalf("expected detection on multiline functionCall JSON")
		}
		if !d.Done() {
			t.Fatalf("expected Done()=true")
		}
	})

	t.Run("pretty-printed multiline inlineData JSON stream", func(t *testing.T) {
		d := NewFirstTokenDetector(FirstTokenProtocolGeminiRaw)
		multiline := "[\n{\n  \"candidates\": [{\n    \"content\": {\n      \"parts\": [{\n        \"inlineData\": {\n          \"mimeType\": \"image/png\",\n          \"data\": \"iVBORw0KGgo=\"\n        }\n      }]\n    }\n  }]\n}\n]\n"
		if !d.ObserveBytes([]byte(multiline)) {
			t.Fatalf("expected detection on multiline inlineData JSON")
		}
	})

	t.Run("single-chunk oversized SSE inlineData event (> maxBufferLen*2)", func(t *testing.T) {
		d := NewFirstTokenDetector(FirstTokenProtocolGeminiRaw)
		largeB64 := strings.Repeat("A", d.maxBufferLen*3)
		event := `data: {"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"` + largeB64 + `"}}]}}]}` + "\n\n"
		if !d.ObserveBytes([]byte(event)) {
			t.Fatalf("expected detection on oversized single-chunk SSE inlineData event")
		}
	})

	t.Run("single-chunk oversized SSE functionCall event (> maxBufferLen*2)", func(t *testing.T) {
		d := NewFirstTokenDetector(FirstTokenProtocolGeminiRaw)
		largeContent := strings.Repeat("x", d.maxBufferLen*3)
		event := `data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"thoughtSignature":"sig","functionCall":{"name":"write_file","args":{"Content":"` + largeContent + `"}}}]}}]}}` + "\n\n"
		if !d.ObserveBytes([]byte(event)) {
			t.Fatalf("expected detection on oversized single-chunk SSE functionCall event")
		}
	})

	t.Run("multi-chunk oversized SSE inlineData event split before newline", func(t *testing.T) {
		d := NewFirstTokenDetector(FirstTokenProtocolGeminiRaw)
		part1 := `data: {"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"` + strings.Repeat("B", d.maxBufferLen*2)
		part2 := strings.Repeat("B", d.maxBufferLen) + `"}}]}}]}` + "\n\n"
		if !d.ObserveBytes([]byte(part1)) && !d.ObserveBytes([]byte(part2)) {
			t.Fatalf("expected detection on multi-chunk oversized SSE inlineData event")
		}
	})
}

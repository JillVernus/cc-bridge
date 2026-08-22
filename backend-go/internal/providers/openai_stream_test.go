package providers

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"testing"
)

// sseEvent is a parsed Anthropic SSE event from the converted stream.
type sseEvent struct {
	Name string
	Data map[string]interface{}
}

// parseSSEChunk splits one "event: X\ndata: {...}\n\n" chunk.
func parseSSEChunk(chunk string) (string, string, bool) {
	var name, data string
	for _, line := range strings.Split(chunk, "\n") {
		if strings.HasPrefix(line, "event: ") {
			name = strings.TrimPrefix(line, "event: ")
		} else if strings.HasPrefix(line, "data: ") {
			data = strings.TrimPrefix(line, "data: ")
		}
	}
	return name, data, name != "" && data != ""
}

// collectOpenAIStreamEvents drains the event channel and returns parsed
// Anthropic SSE events (event name + data JSON) in order.
func collectOpenAIStreamEvents(t *testing.T, input string) []sseEvent {
	t.Helper()
	eventCh, errCh, err := (&OpenAIProvider{}).HandleStreamResponse(io.NopCloser(strings.NewReader(input)))
	if err != nil {
		t.Fatalf("HandleStreamResponse returned error: %v", err)
	}
	var events []sseEvent
	for chunk := range eventCh {
		name, data, ok := parseSSEChunk(chunk)
		if !ok {
			t.Fatalf("unparseable SSE chunk: %q", chunk)
		}
		var payload map[string]interface{}
		if err := json.Unmarshal([]byte(data), &payload); err != nil {
			t.Fatalf("invalid JSON payload in chunk %q: %v", chunk, err)
		}
		events = append(events, sseEvent{Name: name, Data: payload})
	}
	for streamErr := range errCh {
		if streamErr != nil {
			t.Fatalf("unexpected stream error: %v", streamErr)
		}
	}
	return events
}

func openAIStreamInput(lines ...string) string {
	return strings.Join(lines, "\n") + "\n"
}

func findEvents(events []sseEvent, name string) []sseEvent {
	var out []sseEvent
	for _, ev := range events {
		if ev.Name == name {
			out = append(out, ev)
		}
	}
	return out
}

// findToolUseStarts filters content_block_start events down to tool_use blocks.
func findToolUseStarts(events []sseEvent) []sseEvent {
	var out []sseEvent
	for _, ev := range findEvents(events, "content_block_start") {
		if block, ok := ev.Data["content_block"].(map[string]interface{}); ok && block["type"] == "tool_use" {
			out = append(out, ev)
		}
	}
	return out
}

func TestOpenAIProviderStream_TextCompletionLifecycle(t *testing.T) {
	input := openAIStreamInput(
		`data: {"id":"chatcmpl-1","model":"gpt-test","choices":[{"delta":{"role":"assistant","content":"Hello"},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl-1","model":"gpt-test","choices":[{"delta":{"content":" world"},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl-1","model":"gpt-test","choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`data: [DONE]`,
		"",
	)

	events := collectOpenAIStreamEvents(t, input)

	starts := findEvents(events, "message_start")
	if len(starts) != 1 {
		t.Fatalf("expected exactly 1 message_start, got %d: %+v", len(starts), starts)
	}
	msg, _ := starts[0].Data["message"].(map[string]interface{})
	if msg["id"] != "chatcmpl-1" || msg["model"] != "gpt-test" {
		t.Fatalf("message_start should carry upstream id/model, got: %+v", msg)
	}

	deltas := findEvents(events, "content_block_delta")
	if len(deltas) != 2 {
		t.Fatalf("expected 2 content_block_delta, got %d", len(deltas))
	}

	stops := findEvents(events, "content_block_stop")
	if len(stops) != 1 {
		t.Fatalf("expected text block to be closed once, got %d content_block_stop", len(stops))
	}

	messageDeltas := findEvents(events, "message_delta")
	if len(messageDeltas) != 1 {
		t.Fatalf("expected exactly 1 message_delta, got %d", len(messageDeltas))
	}
	delta, _ := messageDeltas[0].Data["delta"].(map[string]interface{})
	if delta["stop_reason"] != "end_turn" {
		t.Fatalf("stop_reason for finish_reason=stop should be end_turn, got: %v", delta["stop_reason"])
	}
	usage, _ := messageDeltas[0].Data["usage"].(map[string]interface{})
	if usage == nil {
		t.Fatal("message_delta must include usage")
	}

	if stopEvents := findEvents(events, "message_stop"); len(stopEvents) != 1 {
		t.Fatalf("expected exactly 1 message_stop, got %d", len(stopEvents))
	}

	// Lifecycle ordering.
	last := events[len(events)-1]
	if last.Name != "message_stop" {
		t.Fatalf("stream should end with message_stop, got %s", last.Name)
	}
	first := events[0]
	if first.Name != "message_start" {
		t.Fatalf("stream should start with message_start, got %s", first.Name)
	}
}

func TestOpenAIProviderStream_ToolCallLifecycle(t *testing.T) {
	input := openAIStreamInput(
		`data: {"choices":[{"delta":{"content":"Let me check"},"finish_reason":null}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"get_weather","arguments":""}}]},"finish_reason":null}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"loc"}}]},"finish_reason":null}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"ation\":\"Tokyo\"}"}}]},"finish_reason":null}]}`,
		`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`,
		`data: [DONE]`,
		"",
	)

	events := collectOpenAIStreamEvents(t, input)

	toolStarts := findToolUseStarts(events)
	if len(toolStarts) != 1 {
		t.Fatalf("expected 1 tool_use content_block_start, got %d: %+v", len(toolStarts), toolStarts)
	}
	block, _ := toolStarts[0].Data["content_block"].(map[string]interface{})
	if block["type"] != "tool_use" || block["id"] != "call_1" || block["name"] != "get_weather" {
		t.Fatalf("tool_use block mismatch: %+v", block)
	}

	jsonDeltas := findEvents(events, "content_block_delta")
	var partial strings.Builder
	textDeltaCount := 0
	for _, ev := range jsonDeltas {
		delta, _ := ev.Data["delta"].(map[string]interface{})
		switch delta["type"] {
		case "input_json_delta":
			partial.WriteString(delta["partial_json"].(string))
		case "text_delta":
			textDeltaCount++
		}
	}
	if textDeltaCount != 1 {
		t.Fatalf("expected 1 text delta before tool call, got %d", textDeltaCount)
	}
	if partial.String() != `{"location":"Tokyo"}` {
		t.Fatalf("accumulated input_json_delta should equal full args, got: %q", partial.String())
	}

	messageDeltas := findEvents(events, "message_delta")
	if len(messageDeltas) != 1 {
		t.Fatalf("expected exactly 1 message_delta, got %d", len(messageDeltas))
	}
	delta, _ := messageDeltas[0].Data["delta"].(map[string]interface{})
	if delta["stop_reason"] != "tool_use" {
		t.Fatalf("stop_reason should be tool_use, got: %v", delta["stop_reason"])
	}
	usage, _ := messageDeltas[0].Data["usage"].(map[string]interface{})
	if usage["input_tokens"] != float64(10) || usage["output_tokens"] != float64(5) {
		t.Fatalf("usage should map prompt/completion tokens, got: %+v", usage)
	}
}

func TestOpenAIProviderStream_ParallelToolCalls(t *testing.T) {
	input := openAIStreamInput(
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"fa","arguments":"{}"}},{"index":1,"id":"call_b","type":"function","function":{"name":"fb","arguments":"{}"}}]},"finish_reason":null}]}`,
		`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`data: [DONE]`,
		"",
	)

	events := collectOpenAIStreamEvents(t, input)

	toolStarts := findToolUseStarts(events)
	if len(toolStarts) != 2 {
		t.Fatalf("expected 2 tool_use blocks, got %d", len(toolStarts))
	}
	idx0, _ := toolStarts[0].Data["index"].(float64)
	idx1, _ := toolStarts[1].Data["index"].(float64)
	if idx0 == idx1 {
		t.Fatalf("parallel tool blocks must use distinct indices, both %v", idx0)
	}
	stops := findEvents(events, "content_block_stop")
	if len(stops) < 2 {
		t.Fatalf("both tool blocks must be closed, got %d stops", len(stops))
	}
}

func TestOpenAIProviderStream_UsageAfterFinishReason(t *testing.T) {
	// Some providers send finish_reason first and a separate usage-only chunk after.
	input := openAIStreamInput(
		`data: {"choices":[{"delta":{"content":"hi"},"finish_reason":null}]}`,
		`data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`data: {"choices":[],"usage":{"prompt_tokens":100,"prompt_tokens_details":{"cached_tokens":20},"completion_tokens":7}}`,
		`data: [DONE]`,
		"",
	)

	events := collectOpenAIStreamEvents(t, input)

	messageDeltas := findEvents(events, "message_delta")
	if len(messageDeltas) != 1 {
		t.Fatalf("expected exactly 1 message_delta despite late usage chunk, got %d", len(messageDeltas))
	}
	usage, _ := messageDeltas[0].Data["usage"].(map[string]interface{})
	if usage["input_tokens"] != float64(80) {
		t.Fatalf("input_tokens should exclude cached (100-20=80), got: %v", usage["input_tokens"])
	}
	if usage["cache_read_input_tokens"] != float64(20) {
		t.Fatalf("cache_read_input_tokens should be 20, got: %v", usage["cache_read_input_tokens"])
	}
	if usage["output_tokens"] != float64(7) {
		t.Fatalf("output_tokens should be 7, got: %v", usage["output_tokens"])
	}
}

func TestOpenAIProviderStream_DuplicateFinishReasonEmitsOneMessageDelta(t *testing.T) {
	input := openAIStreamInput(
		`data: {"choices":[{"delta":{"content":"x"},"finish_reason":null}]}`,
		`data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`data: [DONE]`,
		"",
	)

	events := collectOpenAIStreamEvents(t, input)
	if n := len(findEvents(events, "message_delta")); n != 1 {
		t.Fatalf("duplicate finish_reason chunks must yield one message_delta, got %d", n)
	}
	if n := len(findEvents(events, "message_stop")); n != 1 {
		t.Fatalf("expected one message_stop, got %d", n)
	}
}

func TestOpenAIProviderStream_StreamEndWithoutFinishReasonDoesNotFakeSuccess(t *testing.T) {
	input := openAIStreamInput(
		`data: {"choices":[{"delta":{"content":"partial"},"finish_reason":null}]}`,
		"",
	)

	// Truncated EOF must not fabricate success terminals, and must surface an error.
	eventCh, errCh, err := (&OpenAIProvider{}).HandleStreamResponse(io.NopCloser(strings.NewReader(input)))
	if err != nil {
		t.Fatalf("HandleStreamResponse returned error: %v", err)
	}

	sawErrorEvent := false
	for chunk := range eventCh {
		name, _, ok := parseSSEChunk(chunk)
		if !ok {
			continue
		}
		if name == "message_delta" || name == "message_stop" {
			t.Fatalf("success terminal %q must not be emitted on truncated stream", name)
		}
		if name == "error" {
			sawErrorEvent = true
		}
	}
	streamErr := <-errCh
	if !sawErrorEvent {
		t.Fatal("expected an Anthropic error SSE event on truncated stream")
	}
	if streamErr != nil {
		t.Fatalf("errChan should stay empty when the error is delivered in-band, got %v", streamErr)
	}
}

func TestOpenAIProviderStream_UpstreamErrorEmitsAnthropicErrorEvent(t *testing.T) {
	input := openAIStreamInput(
		`data: {"choices":[{"delta":{"content":"so far"},"finish_reason":null}]}`,
		`data: {"error":{"message":"rate limited","type":"rate_limit_error"}}`,
		"",
	)

	eventCh, errCh, err := (&OpenAIProvider{}).HandleStreamResponse(io.NopCloser(strings.NewReader(input)))
	if err != nil {
		t.Fatalf("HandleStreamResponse returned error: %v", err)
	}

	var sawErrorEvent bool
	for chunk := range eventCh {
		name, data, ok := parseSSEChunk(chunk)
		if !ok {
			continue
		}
		if name == "error" {
			sawErrorEvent = true
			var payload map[string]interface{}
			json.Unmarshal([]byte(data), &payload)
			errObj, _ := payload["error"].(map[string]interface{})
			if errObj == nil || errObj["message"] != "rate limited" {
				t.Fatalf("error event should carry upstream message, got: %+v", payload)
			}
		}
		if name == "message_stop" {
			t.Fatal("success terminal events must not follow an error")
		}
	}
	streamErr := <-errCh
	if !sawErrorEvent {
		t.Fatal("expected an Anthropic error SSE event on upstream error")
	}
	if streamErr != nil {
		t.Fatalf("errChan should stay empty when the error is delivered in-band, got %v", streamErr)
	}
}

func TestOpenAIProviderStream_LateToolStartWithFallbackIdentity(t *testing.T) {
	// Arguments arrive before id/name; block start is deferred until identity is known.
	input := openAIStreamInput(
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"{\"a\":1}"}}]},"finish_reason":null}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_late","type":"function","function":{"name":"do_thing"}}]},"finish_reason":null}]}`,
		`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`data: [DONE]`,
		"",
	)

	events := collectOpenAIStreamEvents(t, input)

	toolStarts := findToolUseStarts(events)
	if len(toolStarts) != 1 {
		t.Fatalf("expected 1 deferred tool_use start, got %d", len(toolStarts))
	}
	block, _ := toolStarts[0].Data["content_block"].(map[string]interface{})
	if block["id"] != "call_late" || block["name"] != "do_thing" {
		t.Fatalf("deferred block should carry id/name once known: %+v", block)
	}

	var partial strings.Builder
	for _, ev := range findEvents(events, "content_block_delta") {
		delta, _ := ev.Data["delta"].(map[string]interface{})
		if delta["type"] == "input_json_delta" {
			partial.WriteString(delta["partial_json"].(string))
		}
	}
	if partial.String() != `{"a":1}` {
		t.Fatalf("buffered args must be flushed after late start, got: %q", partial.String())
	}
}

func TestOpenAIProviderStream_ReasoningContentBecomesThinkingBlock(t *testing.T) {
	input := openAIStreamInput(
		`data: {"choices":[{"delta":{"reasoning_content":"thinking hard"},"finish_reason":null}]}`,
		`data: {"choices":[{"delta":{"content":"answer"},"finish_reason":null}]}`,
		`data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`data: [DONE]`,
		"",
	)

	events := collectOpenAIStreamEvents(t, input)

	thinkingDeltas := 0
	textDeltas := 0
	for _, ev := range findEvents(events, "content_block_delta") {
		delta, _ := ev.Data["delta"].(map[string]interface{})
		switch delta["type"] {
		case "thinking_delta":
			thinkingDeltas++
		case "text_delta":
			textDeltas++
		}
	}
	if thinkingDeltas != 1 {
		t.Fatalf("expected reasoning_content mapped to thinking_delta, got %d", thinkingDeltas)
	}
	if textDeltas != 1 {
		t.Fatalf("expected 1 text delta, got %d", textDeltas)
	}

	// thinking block must be closed when text begins; total stops = thinking + text blocks.
	if n := len(findEvents(events, "content_block_stop")); n != 2 {
		t.Fatalf("expected 2 content_block_stop (thinking + text), got %d", n)
	}
}

func TestMapOpenAIFinishReason(t *testing.T) {
	cases := map[string]string{
		"stop":          "end_turn",
		"length":        "max_tokens",
		"tool_calls":    "tool_use",
		"function_call": "tool_use",
		"content_filter": "end_turn",
		"weird_unknown": "end_turn",
	}
	for in, want := range cases {
		if got := mapOpenAIFinishReason(in); got != want {
			t.Errorf("mapOpenAIFinishReason(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBuildAnthropicUsageJSON(t *testing.T) {
	nilOut := buildAnthropicUsageJSON(nil)
	if nilOut != nil {
		t.Fatalf("nil usage should return nil, got %+v", nilOut)
	}

	got := buildAnthropicUsageJSON(map[string]interface{}{
		"prompt_tokens":     float64(100),
		"completion_tokens": float64(8),
		"prompt_tokens_details": map[string]interface{}{
			"cached_tokens":      float64(30),
			"cache_write_tokens": float64(10),
		},
	})
	if got["input_tokens"] != 60 { // 100 - 30 - 10
		t.Errorf("input_tokens = %v, want 60", got["input_tokens"])
	}
	if got["output_tokens"] != 8 {
		t.Errorf("output_tokens = %v, want 8", got["output_tokens"])
	}
	if got["cache_read_input_tokens"] != 30 {
		t.Errorf("cache_read_input_tokens = %v, want 30", got["cache_read_input_tokens"])
	}
	if got["cache_creation_input_tokens"] != 10 {
		t.Errorf("cache_creation_input_tokens = %v, want 10", got["cache_creation_input_tokens"])
	}

	clamped := buildAnthropicUsageJSON(map[string]interface{}{
		"prompt_tokens": float64(5),
		"prompt_tokens_details": map[string]interface{}{
			"cached_tokens": float64(50),
		},
	})
	if clamped["input_tokens"] != 0 {
		t.Errorf("input_tokens should clamp to 0, got %v", clamped["input_tokens"])
	}
}

func TestOpenAIProviderStream_LargeArgsNotTruncated(t *testing.T) {
	big := strings.Repeat("x", 3*1024*1024)
	args := fmt.Sprintf(`{"data":"%s"}`, big)
	chunk := `data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"big","arguments":` +
		mustQuoteJSON(args) + `}}]},"finish_reason":null}]}` + "\n\n"

	eventCh, errCh, err := (&OpenAIProvider{}).HandleStreamResponse(io.NopCloser(strings.NewReader(chunk)))
	if err != nil {
		t.Fatalf("HandleStreamResponse returned error: %v", err)
	}
	var partial strings.Builder
	for ev := range eventCh {
		if _, data, ok := parseSSEChunk(ev); ok {
			var payload map[string]interface{}
			if json.Unmarshal([]byte(data), &payload) != nil {
				continue
			}
			if delta, ok := payload["delta"].(map[string]interface{}); ok {
				if delta["type"] == "input_json_delta" {
					partial.WriteString(delta["partial_json"].(string))
				}
			}
		}
	}
	<-errCh
	if partial.Len() != len(args) {
		t.Fatalf("large args truncated: got %d bytes, want %d", partial.Len(), len(args))
	}
}

func mustQuoteJSON(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestOpenAIProviderStream_LateStartBlocksOrderedByAnthropicIndex(t *testing.T) {
	// Tool index 1 arrives (with args) before tool index 0; both start late at
	// finish. Emitted block order must follow Anthropic index assignment order,
	// not upstream tool index.
	input := openAIStreamInput(
		`data: {"choices":[{"delta":{"tool_calls":[{"index":1,"function":{"arguments":"{}"}}]},"finish_reason":null}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":1,"id":"call_b","type":"function","function":{"name":"fb"}}]},"finish_reason":null}]}`,
		`data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"call_a","type":"function","function":{"name":"fa","arguments":"{}"}}]},"finish_reason":null}]}`,
		`data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`data: [DONE]`,
		"",
	)

	events := collectOpenAIStreamEvents(t, input)

	var toolIdxs []float64
	for _, ev := range findToolUseStarts(events) {
		idx, _ := ev.Data["index"].(float64)
		toolIdxs = append(toolIdxs, idx)
	}
	if len(toolIdxs) != 2 {
		t.Fatalf("expected 2 late-start tool blocks, got %d", len(toolIdxs))
	}
	if !(toolIdxs[0] < toolIdxs[1]) {
		t.Fatalf("late starts must emit in ascending Anthropic index order, got %v", toolIdxs)
	}

	stops := findEvents(events, "content_block_stop")
	stopIdxs := make([]float64, 0, len(stops))
	for _, ev := range stops {
		idx, _ := ev.Data["index"].(float64)
		stopIdxs = append(stopIdxs, idx)
	}
	if !(stopIdxs[0] < stopIdxs[1]) {
		t.Fatalf("block stops must also be in ascending index order, got %v", stopIdxs)
	}
}

func TestOpenAIProviderStream_ScannerErrorDeliveredInBandOnly(t *testing.T) {
	// A mid-stream transport failure (scanner error) must surface as an
	// in-band Anthropic error event with an empty errChan, so the handler's
	// SSE-error recognition deterministically drives teardown.
	input := "data: {choices:[{\"delta\":{\"content\":\"partial\"" // malformed/truncated JSON lines then a read error
	pr := io.NopCloser(strings.NewReader(input))

	// Use a reader that errors partway through.
	errReader := &failingReader{r: strings.NewReader(input), failAfter: len(input)}
	eventCh, errCh, err := (&OpenAIProvider{}).HandleStreamResponse(io.NopCloser(io.MultiReader(pr, errReader)))
	if err != nil {
		t.Fatalf("HandleStreamResponse returned error: %v", err)
	}

	sawErrorEvent := false
	for chunk := range eventCh {
		name, _, ok := parseSSEChunk(chunk)
		if !ok {
			continue
		}
		if name == "error" {
			sawErrorEvent = true
		}
		if name == "message_stop" {
			t.Fatal("success terminal must not follow a scanner error")
		}
	}
	streamErr := <-errCh
	if !sawErrorEvent {
		t.Fatal("expected in-band Anthropic error SSE event on scanner error")
	}
	if streamErr != nil {
		t.Fatalf("errChan should stay empty when the error is delivered in-band, got %v", streamErr)
	}
}

type failingReader struct {
	r         *strings.Reader
	failAfter int
	read      int
}

func (f *failingReader) Read(p []byte) (int, error) {
	if f.read >= f.failAfter {
		return 0, fmt.Errorf("simulated connection reset")
	}
	n, err := f.r.Read(p)
	f.read += n
	return n, err
}

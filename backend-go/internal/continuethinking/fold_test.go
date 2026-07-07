package continuethinking

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// sseStream builds an SSE byte stream from the given data payloads. Each `data:`
// line is terminated by a blank line.
func sseStream(datas ...string) io.ReadCloser {
	var b strings.Builder
	for _, d := range datas {
		b.WriteString("data: ")
		b.WriteString(d)
		b.WriteString("\n\n")
	}
	return io.NopCloser(strings.NewReader(b.String()))
}

// usageEvent builds a response.completed event with the given reasoning token
// count (and output_tokens = reasoning + extraOutput for non-reasoning output).
func usageEvent(reasoning, extraOutput int, model string) string {
	out := reasoning + extraOutput
	return `{"type":"response.completed","response":{"id":"resp_x","model":"` + model + `","usage":{"input_tokens":100,"output_tokens":` + itoa(out) + `,"total_tokens":` + itoa(100+out) + `,"output_tokens_details":{"reasoning_tokens":` + itoa(reasoning) + `}}}}`
}

// reasoningItemEvents returns a reasoning output_item.added+done pair carrying
// encrypted_content (so the round is replayable), as separate data events.
func reasoningItemEvents(oi int) []string {
	idx := itoa(oi)
	return []string{
		`{"type":"response.output_item.added","output_index":` + idx + `,"item":{"type":"reasoning","id":"rs_` + idx + `","encrypted_content":"ENC"}}`,
		`{"type":"response.output_item.done","output_index":` + idx + `,"item":{"type":"reasoning","id":"rs_` + idx + `","encrypted_content":"ENC"}}`,
	}
}

// messageItemEvents returns a buffered message item's added + delta + done.
func messageItemEvents(oi int, text string) []string {
	idx := itoa(oi)
	return []string{
		`{"type":"response.output_item.added","output_index":` + idx + `,"item":{"type":"message","role":"assistant","content":[]}}`,
		`{"type":"response.output_text.delta","output_index":` + idx + `,"delta":"` + text + `"}`,
		`{"type":"response.output_item.done","output_index":` + idx + `,"item":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"` + text + `"}]}}`,
	}
}

// flatten concatenates variadic string-slices into one data list for sseStream.
func flatten(groups ...[]string) []string {
	var out []string
	for _, g := range groups {
		out = append(out, g...)
	}
	return out
}

// truncStream returns a fresh round that is truncated (516) — reused across
// continuation rounds in the cap test.
func truncStream() io.ReadCloser {
	return sseStream(flatten(reasoningItemEvents(0), []string{usageEvent(516, 0, "gpt-5")})...)
}

// TestCleanFinish_NoTruncation: round 1 finishes cleanly (500 reasoning) ->
// flush buffered message, emit one terminal. No continuation.
func TestCleanFinish_NoTruncation(t *testing.T) {
	var openedRounds int
	deps := Deps{
		Round1Body:       sseStream(flatten(reasoningItemEvents(0), messageItemEvents(1, "hello"), []string{usageEvent(500, 50, "gpt-5")})...),
		Round1StatusCode: 200,
		BaseBody:         map[string]any{"model": "gpt-5"},
		OrigInput:        []any{"orig"},
		OpenRound: func(ctx context.Context, payload map[string]any) (*http.Response, error) {
			openedRounds++
			return nil, nil
		},
	}
	out := FoldStream(context.Background(), deps)
	s := string(out)

	if openedRounds != 0 {
		t.Errorf("no continuation should open; got %d", openedRounds)
	}
	if !strings.Contains(s, `"delta":"hello"`) {
		t.Errorf("buffered message not flushed downstream")
	}
	if !strings.Contains(s, `"type":"response.completed"`) {
		t.Errorf("missing terminal response.completed")
	}
	if strings.Contains(s, "response.incomplete") {
		t.Errorf("should not be incomplete on clean finish")
	}
	// agent usage: input=100 (round1), reasoning=500, output=500+50=550
	if !strings.Contains(s, `"input_tokens":100`) || !strings.Contains(s, `"output_tokens":550`) {
		t.Errorf("agent usage wrong: %s", s)
	}
}

func TestCleanFinish_PreservesTerminalCompletedAt(t *testing.T) {
	deps := Deps{
		Round1Body: sseStream(
			`{"type":"response.created","response":{"id":"resp_x","created_at":1000,"completed_at":null,"status":"in_progress"}}`,
			`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[]}}`,
			`{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":"hello"}`,
			`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"hello"}]}}`,
			`{"type":"response.completed","response":{"id":"resp_x","created_at":1000,"completed_at":1234,"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"hello"}]}],"usage":{"input_tokens":100,"output_tokens":10,"total_tokens":110,"output_tokens_details":{"reasoning_tokens":0}}}}`,
		),
		Round1StatusCode: 200,
		BaseBody:         map[string]any{"model": "gpt-5"},
		OrigInput:        []any{"orig"},
		OpenRound: func(ctx context.Context, payload map[string]any) (*http.Response, error) {
			t.Fatal("should not open continuation")
			return nil, nil
		},
	}

	out := FoldStream(context.Background(), deps)
	s := string(out)
	terminalStart := strings.LastIndex(s, `data: {"type":"response.completed"`)
	if terminalStart < 0 {
		t.Fatalf("missing response.completed terminal, got: %s", s)
	}
	terminal := s[terminalStart:]
	if !strings.Contains(terminal, `"completed_at":1234`) {
		t.Fatalf("folded terminal should preserve completed_at from terminal event, got: %s", terminal)
	}
	if strings.Contains(terminal, `"completed_at":null`) {
		t.Fatalf("folded terminal must not keep completed_at=null from response.created, got: %s", terminal)
	}
}

func TestCleanFinish_PassthroughsOriginalRound1Stream(t *testing.T) {
	raw := strings.Join([]string{
		`event: response.created`,
		`data: {"type":"response.created","response":{"id":"resp_x","created_at":1000,"status":"in_progress"}}`,
		``,
		`event: response.output_item.added`,
		`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[]}}`,
		``,
		`event: response.content_part.added`,
		`data: {"type":"response.content_part.added","output_index":0,"content_index":0,"item_id":"msg_1","part":{"type":"output_text","text":""}}`,
		``,
		`event: response.output_text.delta`,
		`data: {"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":"hello"}`,
		``,
		`event: response.output_text.done`,
		`data: {"type":"response.output_text.done","output_index":0,"content_index":0,"item_id":"msg_1","text":"hello"}`,
		``,
		`event: response.content_part.done`,
		`data: {"type":"response.content_part.done","output_index":0,"content_index":0,"item_id":"msg_1","part":{"type":"output_text","text":"hello"}}`,
		``,
		`event: response.output_item.done`,
		`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"hello"}]}}`,
		``,
		`event: response.completed`,
		`data: {"type":"response.completed","response":{"id":"resp_x","created_at":1000,"completed_at":1234,"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hello"}]}],"usage":{"input_tokens":100,"output_tokens":10,"total_tokens":110,"output_tokens_details":{"reasoning_tokens":0}}}}`,
		``,
		`data: [DONE]`,
		``,
	}, "\n")

	deps := Deps{
		Round1Body:       io.NopCloser(strings.NewReader(raw)),
		Round1StatusCode: 200,
		BaseBody:         map[string]any{"model": "gpt-5"},
		OrigInput:        []any{"orig"},
		OpenRound: func(ctx context.Context, payload map[string]any) (*http.Response, error) {
			t.Fatal("should not open continuation")
			return nil, nil
		},
	}

	out := FoldStream(context.Background(), deps)
	if string(out) != raw {
		t.Fatalf("clean single-round fold should preserve raw upstream stream\nwant:\n%s\n\ngot:\n%s", raw, string(out))
	}
}

func TestCleanFinish_HidesInternalReasoningFromDownstream(t *testing.T) {
	raw := strings.Join([]string{
		`event: response.created`,
		`data: {"type":"response.created","response":{"id":"resp_x","created_at":1000,"status":"in_progress"}}`,
		``,
		`event: response.output_item.added`,
		`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"reasoning","id":"rs_1","encrypted_content":"ENC"}}`,
		``,
		`event: response.output_item.done`,
		`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"reasoning","id":"rs_1","encrypted_content":"ENC"}}`,
		``,
		`event: response.output_item.added`,
		`data: {"type":"response.output_item.added","output_index":1,"item":{"type":"message","id":"msg_1","role":"assistant","content":[]}}`,
		``,
		`event: response.content_part.added`,
		`data: {"type":"response.content_part.added","output_index":1,"content_index":0,"item_id":"msg_1","part":{"type":"output_text","text":""}}`,
		``,
		`event: response.output_text.delta`,
		`data: {"type":"response.output_text.delta","output_index":1,"content_index":0,"item_id":"msg_1","delta":"hello"}`,
		``,
		`event: response.output_text.done`,
		`data: {"type":"response.output_text.done","output_index":1,"content_index":0,"item_id":"msg_1","text":"hello"}`,
		``,
		`event: response.content_part.done`,
		`data: {"type":"response.content_part.done","output_index":1,"content_index":0,"item_id":"msg_1","part":{"type":"output_text","text":"hello"}}`,
		``,
		`event: response.output_item.done`,
		`data: {"type":"response.output_item.done","output_index":1,"item":{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"hello"}]}}`,
		``,
		`event: response.completed`,
		`data: {"type":"response.completed","response":{"id":"resp_x","created_at":1000,"completed_at":1234,"status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"hello"}]}],"usage":{"input_tokens":100,"output_tokens":10,"total_tokens":110,"output_tokens_details":{"reasoning_tokens":0}}}}`,
		``,
	}, "\n")

	deps := Deps{
		Round1Body:       io.NopCloser(strings.NewReader(raw)),
		Round1StatusCode: 200,
		BaseBody:         map[string]any{"model": "gpt-5"},
		OrigInput:        []any{"orig"},
		OpenRound: func(ctx context.Context, payload map[string]any) (*http.Response, error) {
			t.Fatal("should not open continuation")
			return nil, nil
		},
	}

	out := FoldStream(context.Background(), deps)
	s := string(out)
	if strings.Contains(s, `"type":"reasoning"`) || strings.Contains(s, "encrypted_content") {
		t.Fatalf("clean continue-thinking output should hide internal reasoning events, got:\n%s", s)
	}
	if strings.Contains(s, `"output_index":1`) {
		t.Fatalf("assistant message should be re-indexed as output_index 0 after hiding reasoning, got:\n%s", s)
	}
	if !strings.Contains(s, `"delta":"hello"`) || !strings.Contains(s, `"type":"response.completed"`) {
		t.Fatalf("expected assistant text and terminal response, got:\n%s", s)
	}
}

// TestSingleFold: round 1 truncated at 516 -> continue; round 2 clean.
// Round-1 buffered message must be DISCARDED; round-2 message flushed.
func TestSingleFold(t *testing.T) {
	round1 := sseStream(flatten(reasoningItemEvents(0), messageItemEvents(1, "BAD_TRUNCATED_ANSWER"), []string{usageEvent(516, 0, "gpt-5")})...)
	round2 := sseStream(flatten(messageItemEvents(0, "GOOD_FINAL_ANSWER"), []string{usageEvent(200, 100, "gpt-5")})...)

	var round int
	var gotPayload map[string]any
	deps := Deps{
		Round1Body:       round1,
		Round1StatusCode: 200,
		BaseBody:         map[string]any{"model": "gpt-5"},
		OrigInput:        []any{"orig"},
		OpenRound: func(ctx context.Context, payload map[string]any) (*http.Response, error) {
			round++
			gotPayload = payload
			return &http.Response{StatusCode: 200, Body: round2}, nil
		},
	}
	out := FoldStream(context.Background(), deps)
	s := string(out)

	if round != 1 {
		t.Errorf("expected 1 continuation round, got %d", round)
	}
	if strings.Contains(s, "BAD_TRUNCATED_ANSWER") {
		t.Errorf("round-1 tentative output should be discarded")
	}
	if !strings.Contains(s, "GOOD_FINAL_ANSWER") {
		t.Errorf("round-2 final answer should be flushed")
	}
	// Continuation payload must carry the replayed reasoning + commentary marker.
	if gotPayload != nil {
		input, _ := gotPayload["input"].([]any)
		// orig(1) + reasoning(1) + marker(1) = 3
		if len(input) != 3 {
			t.Errorf("replay tail not appended; input len=%d", len(input))
		}
		if len(input) > 0 {
			last, _ := input[len(input)-1].(map[string]any)
			if last["phase"] != "commentary" {
				t.Errorf("last replay item should be commentary marker: %+v", last)
			}
		}
		if _, ok := gotPayload["previous_response_id"]; ok {
			t.Errorf("previous_response_id should be dropped on continuation")
		}
		if gotPayload["stream"] != true {
			t.Errorf("continuation must force stream=true")
		}
	}
	if !strings.Contains(s, `"proxy_rounds"`) {
		t.Errorf("missing proxy_rounds metadata")
	}
}

func TestSingleFold_CompactsFinalMessageTextDelta(t *testing.T) {
	round1 := sseStream(flatten(reasoningItemEvents(0), messageItemEvents(1, "BAD_TRUNCATED_ANSWER"), []string{usageEvent(516, 0, "gpt-5")})...)
	round2 := sseStream(
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_final","role":"assistant","content":[]}}`,
		`{"type":"response.content_part.added","output_index":0,"content_index":0,"item_id":"msg_final","part":{"type":"output_text","text":""}}`,
		`{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_final","delta":"GOOD_"}`,
		`{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_final","delta":"FINAL_"}`,
		`{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_final","delta":"ANSWER"}`,
		`{"type":"response.output_text.done","output_index":0,"content_index":0,"item_id":"msg_final","text":"GOOD_FINAL_ANSWER"}`,
		`{"type":"response.content_part.done","output_index":0,"content_index":0,"item_id":"msg_final","part":{"type":"output_text","text":"GOOD_FINAL_ANSWER"}}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"message","id":"msg_final","role":"assistant","content":[{"type":"output_text","text":"GOOD_FINAL_ANSWER"}]}}`,
		usageEvent(200, 100, "gpt-5"),
	)

	deps := Deps{
		Round1Body:       round1,
		Round1StatusCode: 200,
		BaseBody:         map[string]any{"model": "gpt-5"},
		OrigInput:        []any{"orig"},
		OpenRound: func(ctx context.Context, payload map[string]any) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: round2}, nil
		},
	}

	out := FoldStream(context.Background(), deps)
	events := IncrementalSSE(strings.NewReader(string(out)))
	var deltas []string
	for _, ev := range events {
		if ev.Data == nil {
			continue
		}
		if ev.Data["type"] == "response.output_text.delta" {
			delta, _ := ev.Data["delta"].(string)
			deltas = append(deltas, delta)
		}
	}

	if len(deltas) != 1 || deltas[0] != "GOOD_FINAL_ANSWER" {
		t.Fatalf("folded final message should be emitted as one compact delta, got %#v\nstream:\n%s", deltas, string(out))
	}
	if strings.Contains(string(out), "BAD_TRUNCATED_ANSWER") {
		t.Fatalf("round-1 tentative output should still be discarded, got %s", string(out))
	}
}

func TestSingleFold_UsesFinalRoundResponseID(t *testing.T) {
	round1 := sseStream(
		`{"type":"response.created","response":{"id":"resp_1","created_at":1000,"status":"in_progress"}}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"reasoning","id":"rs_1","encrypted_content":"ENC1"}}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"reasoning","id":"rs_1","encrypted_content":"ENC1"}}`,
		`{"type":"response.completed","response":{"id":"resp_1","created_at":1000,"completed_at":1100,"status":"completed","output":[],"usage":{"input_tokens":100,"output_tokens":516,"total_tokens":616,"output_tokens_details":{"reasoning_tokens":516}}}}`,
	)
	round2 := sseStream(
		`{"type":"response.created","response":{"id":"resp_2","created_at":2000,"status":"in_progress"}}`,
		`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"exec_command","arguments":"{}"}}`,
		`{"type":"response.output_item.done","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"exec_command","arguments":"{}"}}`,
		`{"type":"response.completed","response":{"id":"resp_2","created_at":2000,"completed_at":2100,"status":"completed","output":[],"usage":{"input_tokens":120,"output_tokens":5,"total_tokens":125,"output_tokens_details":{"reasoning_tokens":0}}}}`,
	)
	deps := Deps{
		Round1Body:       round1,
		Round1StatusCode: 200,
		BaseBody:         map[string]any{"model": "gpt-5"},
		OrigInput:        []any{"orig"},
		OpenRound: func(ctx context.Context, payload map[string]any) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: round2}, nil
		},
	}

	out := FoldStream(context.Background(), deps)
	s := string(out)
	if !strings.Contains(s, `"id":"resp_2"`) {
		t.Fatalf("folded terminal should use final upstream response id, got: %s", s)
	}
	if strings.Contains(s, `"completed_at":2100,"created_at":1000,"id":"resp_1"`) {
		t.Fatalf("folded terminal should not combine held round-1 id with final-round completion, got: %s", s)
	}
}

func TestDoesNotContinueToolOutputInput(t *testing.T) {
	var openedRounds int
	deps := Deps{
		Round1Body:       sseStream(flatten(reasoningItemEvents(0), []string{usageEvent(516, 0, "gpt-5")})...),
		Round1StatusCode: 200,
		BaseBody:         map[string]any{"model": "gpt-5", "previous_response_id": "resp_prev"},
		OrigInput: []any{
			map[string]any{
				"type":    "function_call_output",
				"call_id": "call_1",
				"output":  "ok",
			},
		},
		OpenRound: func(ctx context.Context, payload map[string]any) (*http.Response, error) {
			openedRounds++
			return nil, nil
		},
	}

	out := FoldStream(context.Background(), deps)
	s := string(out)

	if openedRounds != 0 {
		t.Fatalf("tool output inputs depend on previous_response_id context; continuation rounds should not open, got %d", openedRounds)
	}
	if !strings.Contains(s, `"proxy_stopped_reason":"tool_output_input"`) {
		t.Fatalf("missing tool_output_input stop reason: %s", s)
	}
}

// TestMaxContinueCap: every round truncated -> stop at MaxContinue+1.
func TestMaxContinueCap(t *testing.T) {
	roundsServed := 0
	deps := Deps{
		Round1Body:       truncStream(),
		Round1StatusCode: 200,
		BaseBody:         map[string]any{"model": "gpt-5"},
		OrigInput:        []any{"orig"},
		OpenRound: func(ctx context.Context, payload map[string]any) (*http.Response, error) {
			roundsServed++
			return &http.Response{StatusCode: 200, Body: truncStream()}, nil
		},
	}
	out := FoldStream(context.Background(), deps)

	if roundsServed > MaxContinue {
		t.Errorf("continuation rounds %d exceeded cap %d", roundsServed, MaxContinue)
	}
	if !strings.Contains(string(out), "max_continue") {
		t.Errorf("expected max_continue stop reason after cap")
	}
}

// TestUpstreamEOF_NoTerminal: upstream stream ends without a terminal event.
func TestUpstreamEOF_NoTerminal(t *testing.T) {
	deps := Deps{
		Round1Body:       sseStream(flatten(reasoningItemEvents(0), messageItemEvents(1, "tentative"))...),
		Round1StatusCode: 200,
		BaseBody:         map[string]any{"model": "gpt-5"},
		OrigInput:        []any{"orig"},
		OpenRound: func(ctx context.Context, payload map[string]any) (*http.Response, error) {
			t.Fatal("should not open continuation on EOF")
			return nil, nil
		},
	}
	out := FoldStream(context.Background(), deps)
	s := string(out)
	if !strings.Contains(s, "upstream_eof") {
		t.Errorf("expected upstream_eof incomplete, got: %s", s)
	}
	if strings.Contains(s, "tentative") {
		t.Errorf("tentative output should not be flushed on EOF: %s", s)
	}
}

// TestContinuationUpstreamError: continuation round returns >= 400.
func TestContinuationUpstreamError(t *testing.T) {
	deps := Deps{
		Round1Body:       sseStream(flatten(reasoningItemEvents(0), []string{usageEvent(516, 0, "gpt-5")})...),
		Round1StatusCode: 200,
		BaseBody:         map[string]any{"model": "gpt-5"},
		OrigInput:        []any{"orig"},
		OpenRound: func(ctx context.Context, payload map[string]any) (*http.Response, error) {
			return &http.Response{StatusCode: 500, Body: io.NopCloser(strings.NewReader("err"))}, nil
		},
	}
	out := FoldStream(context.Background(), deps)
	if !strings.Contains(string(out), "upstream_error") {
		t.Errorf("expected upstream_error incomplete")
	}
}

// TestBareErrorFrame_ForwardedAndStops: a bare upstream `error` frame (credit
// exhausted / rate limited mid-connection) must be forwarded downstream, reported
// as an error round, and stop the fold — never block waiting for a terminal.
func TestBareErrorFrame_ForwardedAndStops(t *testing.T) {
	errFrame := `{"type":"error","status":429,"error":{"message":"insufficient_quota","code":"insufficient_quota"}}`
	var reports []RoundUsage
	var openedRounds int
	deps := Deps{
		Round1Body:       sseStream(flatten(reasoningItemEvents(0), []string{errFrame})...),
		Round1StatusCode: 200,
		BaseBody:         map[string]any{"model": "gpt-5"},
		OrigInput:        []any{"orig"},
		OpenRound: func(ctx context.Context, payload map[string]any) (*http.Response, error) {
			openedRounds++
			return nil, nil
		},
		OnRoundUsage: func(round int, u RoundUsage) {
			reports = append(reports, u)
		},
	}
	out := FoldStream(context.Background(), deps)
	s := string(out)

	if openedRounds != 0 {
		t.Errorf("no continuation should open on error frame; got %d", openedRounds)
	}
	if !strings.Contains(s, `"type":"error"`) || !strings.Contains(s, "insufficient_quota") {
		t.Errorf("error frame not forwarded downstream: %s", s)
	}
	if len(reports) != 1 {
		t.Fatalf("expected 1 usage report for the errored round, got %d", len(reports))
	}
	if reports[0].Status != "error" {
		t.Errorf("round status should be error, got %q", reports[0].Status)
	}
	if reports[0].HTTPStatus != 429 {
		t.Errorf("error status should be 429, got %d", reports[0].HTTPStatus)
	}
}

// TestOnRoundUsageCalledPerRound: logging callback fires once per round.
func TestOnRoundUsageCalledPerRound(t *testing.T) {
	round2 := sseStream(flatten(messageItemEvents(0, "final"), []string{usageEvent(200, 100, "gpt-5")})...)
	var reports []RoundUsage
	deps := Deps{
		Round1Body:       sseStream(flatten(reasoningItemEvents(0), []string{usageEvent(516, 0, "gpt-5")})...),
		Round1StatusCode: 200,
		BaseBody:         map[string]any{"model": "gpt-5"},
		OrigInput:        []any{"orig"},
		OpenRound: func(ctx context.Context, payload map[string]any) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: round2}, nil
		},
		OnRoundUsage: func(round int, u RoundUsage) {
			reports = append(reports, u)
		},
	}
	FoldStream(context.Background(), deps)
	if len(reports) != 2 {
		t.Fatalf("expected 2 usage reports (one per round), got %d", len(reports))
	}
	if reports[0].Round != 1 || reports[0].ReasoningTokens != 516 {
		t.Errorf("round1 report wrong: %+v", reports[0])
	}
	if reports[1].Round != 2 || reports[1].ReasoningTokens != 200 {
		t.Errorf("round2 report wrong: %+v", reports[1])
	}
}

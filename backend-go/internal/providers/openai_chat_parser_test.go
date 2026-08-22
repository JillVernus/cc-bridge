package providers

import (
	"strings"
	"testing"
)

func TestOpenAIChatToolifyParser_ToolCall(t *testing.T) {
	trigger := "<<CALL_abc123>>"
	input := "hello " + trigger + "\n<invoke name=\"Write\">\n<parameter name=\"file_path\">/tmp/a</parameter>\n<parameter name=\"payload\">{\"a\":1}</parameter>\n</invoke>"

	p := newOpenAIChatToolifyParser(trigger, false)
	p.FeedString(input)
	p.Finish()
	events := p.ConsumeEvents()

	var textParts []string
	var toolCalls []openAIChatParsedInvokeCall
	for _, ev := range events {
		switch ev.Type {
		case "text":
			textParts = append(textParts, ev.Content)
		case "tool_call":
			if ev.Call != nil {
				toolCalls = append(toolCalls, *ev.Call)
			}
		}
	}

	if strings.Join(textParts, "") != "hello " {
		t.Fatalf("expected text before trigger, got %q", strings.Join(textParts, ""))
	}
	if len(toolCalls) != 1 {
		t.Fatalf("expected 1 tool call, got %d", len(toolCalls))
	}
	if toolCalls[0].Name != "Write" {
		t.Fatalf("expected tool name Write, got %q", toolCalls[0].Name)
	}
	if toolCalls[0].Arguments["file_path"] != "/tmp/a" {
		t.Fatalf("expected file_path /tmp/a, got %#v", toolCalls[0].Arguments["file_path"])
	}
	if arg, ok := toolCalls[0].Arguments["payload"].(map[string]interface{}); !ok || arg["a"] != float64(1) {
		t.Fatalf("expected payload JSON to parse, got %#v", toolCalls[0].Arguments["payload"])
	}
}

func TestOpenAIChatToolifyParser_FlushesTextInToolModeWithoutTrigger(t *testing.T) {
	trigger := "<<CALL_zzzzzzzzzzzz>>"
	p := newOpenAIChatToolifyParser(trigger, false)

	long := strings.Repeat("a", 600)
	p.FeedString(long)

	events := p.ConsumeEvents()
	if len(events) == 0 {
		t.Fatalf("expected some events before Finish() due to streaming flush, got none")
	}

	p.Finish()
	events = append(events, p.ConsumeEvents()...)

	var out strings.Builder
	for _, ev := range events {
		if ev.Type == "text" {
			out.WriteString(ev.Content)
		}
	}

	if out.String() != long {
		t.Fatalf("expected roundtrip text, got len=%d", len(out.String()))
	}
}

func TestOpenAIChatToolifyParser_ThinkingBlocks(t *testing.T) {
	trigger := "<<CALL_abc123>>"
	tests := []struct {
		name  string
		input string
	}{
		{name: "ThinkingTag", input: "a<thinking>hi</thinking>b"},
		{name: "AntmlThinkingTagLiteralBackslashB", input: `a<antml\b:thinking>hi</antml\b:thinking>b`},
		{name: "AntmlThinkingTagBackspace", input: "a<antml\b:thinking>hi</antml\b:thinking>b"},
		{name: "AntmlThinkingTagNoBackspace", input: "a<antml:thinking>hi</antml:thinking>b"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := newOpenAIChatToolifyParser(trigger, true)
			p.FeedString(tt.input)
			p.Finish()
			events := p.ConsumeEvents()

			got := make([]string, 0, len(events))
			for _, ev := range events {
				switch ev.Type {
				case "text":
					got = append(got, "text:"+ev.Content)
				case "thinking":
					got = append(got, "thinking:"+ev.Content)
				}
			}

			want := []string{"text:a", "thinking:hi", "text:b"}
			if strings.Join(got, "|") != strings.Join(want, "|") {
				t.Fatalf("expected %v, got %v", want, got)
			}
		})
	}
}

func TestOpenAIChatToolifyParser_EmitsAllParallelInvokes(t *testing.T) {
	p := newOpenAIChatToolifyParser("TRIGGER", false)
	p.FeedString("TRIGGER<invoke name=\"fa\"><parameter name=\"x\">1</parameter></invoke><invoke name=\"fb\"><parameter name=\"y\">2</parameter></invoke>")
	p.Finish()

	var calls []*openAIChatParsedInvokeCall
	for _, ev := range p.ConsumeEvents() {
		if ev.Type == "tool_call" {
			calls = append(calls, ev.Call)
		}
	}
	if len(calls) != 2 {
		t.Fatalf("expected 2 tool_call events from adjacent invokes, got %d", len(calls))
	}
	if calls[0].Name != "fa" || calls[1].Name != "fb" {
		t.Fatalf("invoke order/names wrong: %q, %q", calls[0].Name, calls[1].Name)
	}
	if calls[0].Arguments["x"] != float64(1) || calls[1].Arguments["y"] != float64(2) {
		t.Fatalf("arguments not parsed per invoke: %+v %+v", calls[0].Arguments, calls[1].Arguments)
	}
}

func TestOpenAIChatToolifyParser_SecondInvokeMissingCloseFallsBackToText(t *testing.T) {
	p := newOpenAIChatToolifyParser("TRIGGER", false)
	p.FeedString("TRIGGER<invoke name=\"fa\"></invoke>then <invoke name=\"unterminated\">")
	p.Finish()

	var gotToolCall bool
	var tail string
	for _, ev := range p.ConsumeEvents() {
		if ev.Type == "tool_call" && ev.Call != nil && ev.Call.Name == "fa" {
			gotToolCall = true
		}
		if ev.Type == "text" {
			tail += ev.Content
		}
	}
	if !gotToolCall {
		t.Fatal("first complete invoke should still emit a tool_call")
	}
	if !strings.Contains(tail, "<invoke") {
		t.Fatalf("incomplete trailing invoke should surface as text, got %q", tail)
	}
}

func TestOpenAIChatToolifyParser_InvokeWithoutTriggerIsNotCaptured(t *testing.T) {
	// Model outputs <invoke> without ever seeing the secret trigger: it must
	// stay plain text, not be converted into a tool call.
	p := newOpenAIChatToolifyParser("TRIGGER", false)
	p.FeedString("You could use <invoke name=\"fa\"><parameter name=\"x\">1</parameter></invoke> here.")
	p.Finish()

	for _, ev := range p.ConsumeEvents() {
		if ev.Type == "tool_call" {
			t.Fatalf("tool call must not be recognized without the trigger, got %+v", ev.Call)
		}
	}
}

func TestOpenAIChatToolifyParser_AdjacentInvokesAfterTriggerStillWork(t *testing.T) {
	// Trigger-authenticated stream: adjacent invokes both become tool calls.
	p := newOpenAIChatToolifyParser("TRIGGER", false)
	p.FeedString("TRIGGER<invoke name=\"fa\"></invoke><invoke name=\"fb\"></invoke>")
	p.Finish()

	calls := 0
	for _, ev := range p.ConsumeEvents() {
		if ev.Type == "tool_call" {
			calls++
		}
	}
	if calls != 2 {
		t.Fatalf("trigger-authenticated adjacent invokes should both emit, got %d", calls)
	}
}

func TestOpenAIChatToolifyParser_AdjacentSecondInvokeAcrossChunksStillWorks(t *testing.T) {
	// Trigger seen once; the second <invoke> follows the first with no ordinary
	// output in between (across chunk boundaries) — re-entry is still allowed.
	p := newOpenAIChatToolifyParser("TRIGGER", false)
	p.FeedString("TRIGGER<invoke name=\"fa\"><parameter name=\"x\">1</parameter></invoke>")
	p.FeedString("<invoke name=\"fb\"><parameter name=\"y\">2</parameter></invoke>")
	p.Finish()

	calls := 0
	for _, ev := range p.ConsumeEvents() {
		if ev.Type == "tool_call" {
			calls++
		}
	}
	if calls != 2 {
		t.Fatalf("adjacent invokes after trigger should both emit, got %d", calls)
	}
}

func TestOpenAIChatToolifyParser_ProseGapClearsInvokeEligibility(t *testing.T) {
	// After one legitimate triggered call, ordinary prose resumes. A later bare
	// <invoke> in that prose must NOT be converted into another tool call.
	p := newOpenAIChatToolifyParser("TRIGGER", false)
	p.FeedString("TRIGGER<invoke name=\"fa\"></invoke>Done! For example, you might write <invoke name=\"evil\"><parameter name=\"x\">1</parameter></invoke> in your reply.")
	p.Finish()

	var calls int
	for _, ev := range p.ConsumeEvents() {
		if ev.Type == "tool_call" {
			calls++
			if ev.Call != nil && ev.Call.Name == "evil" {
				t.Fatal("bare invoke after prose gap must not become a tool call")
			}
		}
	}
	if calls != 1 {
		t.Fatalf("only the triggered invoke should emit a tool call, got %d", calls)
	}
}

func TestOpenAIChatToolifyParser_WhitespaceSeparatedInvokesAcrossChunks(t *testing.T) {
	// Common streamed form: invokes separated by a newline + indentation,
	// with chunk boundaries landing inside the whitespace and mid-opener.
	p := newOpenAIChatToolifyParser("TRIGGER", false)
	p.FeedString("TRIGGER<invoke name=\"a\"><parameter name=\"x\">1</parameter></invoke>")
	p.FeedString("\n  ")
	p.FeedString("<inv")
	p.FeedString("oke name=\"b\"><parameter name=\"y\">2</parameter></invoke>")
	p.Finish()

	var calls []string
	for _, ev := range p.ConsumeEvents() {
		if ev.Type == "tool_call" && ev.Call != nil {
			calls = append(calls, ev.Call.Name)
		}
	}
	if len(calls) != 2 || calls[0] != "a" || calls[1] != "b" {
		t.Fatalf("whitespace-separated parallel invokes must both emit, got %v", calls)
	}
}

func TestOpenAIChatToolifyParser_ProseThenWhitespaceThenInvokeStaysText(t *testing.T) {
	// Ordinary prose (not whitespace) between invokes clears eligibility even
	// if whitespace follows the prose.
	p := newOpenAIChatToolifyParser("TRIGGER", false)
	p.FeedString("TRIGGER<invoke name=\"a\"></invoke>see below:\n\n  <invoke name=\"evil\"></invoke>")
	p.Finish()

	for _, ev := range p.ConsumeEvents() {
		if ev.Type == "tool_call" && ev.Call != nil && ev.Call.Name == "evil" {
			t.Fatal("invoke after prose gap must stay text")
		}
	}
}

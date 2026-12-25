package forwardproxy

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Fixture files under testdata/ are sanitized captures of real
// GetChatMessage traffic (Connect-framed, per-envelope gzip). Credentials,
// account identity, session/execution ids and long prompt content were
// replaced with placeholders at capture time; wire structure, field numbers
// and envelope framing are preserved.
//
// Expected values below are what the proxy recorded/displayed for each turn —
// the token counts match both the stream's cumulative #7 stats and the
// completed request-log rows from the live runs.

func readCodeiumFixture(t *testing.T, name string) []byte {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return body
}

type codeiumFixtureCase struct {
	name        string
	reqModel    string
	respModel   string
	input       int
	output      int
	cacheCreate int
	cacheRead   int
	finish      string // "" means no finish reason on the wire
	text        string // required substring of the assembled text output; "" means none expected
	reasoning   bool
	toolName    string // expected function_call name, "" means none
}

var codeiumFixtureCases = []codeiumFixtureCase{
	{
		name:      "swe2_text",
		reqModel:  "swe-2-high",
		respModel: "swe-2-high",
		input:     10629,
		output:    36,
		cacheRead: 5120,
		finish:    "stop",
		text:      "capture probe alpha",
		reasoning: true,
	},
	{
		name:      "swe2_toolcall",
		reqModel:  "swe-2-high",
		respModel: "swe-2-high",
		input:     15760,
		output:    84,
		finish:    "tool_calls",
		reasoning: true,
		toolName:  "exec",
	},
	{
		name:      "swe2_toolresult",
		reqModel:  "swe-2-high",
		respModel: "swe-2-high",
		input:     3804,
		output:    35,
		cacheRead: 12096,
		finish:    "stop",
		text:      "capture-tool-probe-99",
		reasoning: true,
	},
	{
		name:        "claude_reasoning",
		reqModel:    "claude-fable-5-2-max",
		respModel:   "claude-fable-5-2-max",
		input:       3646,
		output:      240,
		cacheCreate: 2265,
		cacheRead:   18953,
		finish:      "stop",
		text:        "127",
		reasoning:   true,
	},
	{
		// OpenAI-backed: the stats echo openai-* upstream headers (#7.#8), so
		// #4 is additional input, not cache creation — the #28 display block
		// renders input 11388 = #2 3 + #4 11385 with zero cached.
		name:      "gpt_astra",
		reqModel:  "gpt-6-2-astra-low",
		respModel: "gpt-6-2-astra-low",
		input:     11388,
		output:    6,
		finish:    "",
		text:      "probe gamma",
	},
	{
		// Killed mid-stream (client cancel): no EOS trailer and no finish
		// reason, but the partial usage up to the cut is still recorded.
		name:      "truncated",
		respModel: "swe-2-high",
		input:     736,
		output:    1026,
		cacheRead: 15872,
		finish:    "",
	},
}

func TestCodeiumFixtureRequests(t *testing.T) {
	for _, tc := range codeiumFixtureCases {
		if tc.reqModel == "" {
			continue // response-only fixture
		}
		t.Run(tc.name, func(t *testing.T) {
			info := decodeCodeiumRequest(readCodeiumFixture(t, "getchatmessage_"+tc.name+".req.bin"), "")
			if info.err != nil {
				t.Fatalf("request decode failed: %v", info.err)
			}
			if info.model != tc.reqModel {
				t.Fatalf("model = %q, want %q", info.model, tc.reqModel)
			}
			if got := info.subscriptionKey(); got != "devin:github|000000000" {
				t.Fatalf("subscriptionKey = %q", got)
			}
			if info.sessionID != "00000000-0000-4000-8000-000000000000" {
				t.Fatalf("sessionID = %q", info.sessionID)
			}
			if info.client != "devin-cli/3000.14.30821" {
				t.Fatalf("client = %q", info.client)
			}
		})
	}
}

func TestCodeiumFixtureResponses(t *testing.T) {
	for _, tc := range codeiumFixtureCases {
		t.Run(tc.name, func(t *testing.T) {
			body := readCodeiumFixture(t, "getchatmessage_"+tc.name+".resp.bin")
			parser := newCodeiumStreamParser("application/connect+proto")
			if _, err := parser.Write(body); err != nil {
				t.Fatalf("parser.Write: %v", err)
			}
			usage := parser.GetUsage()
			if usage.Model != tc.respModel {
				t.Errorf("usage.Model = %q, want %q", usage.Model, tc.respModel)
			}
			if usage.InputTokens != tc.input || usage.OutputTokens != tc.output ||
				usage.CacheCreationInputTokens != tc.cacheCreate || usage.CacheReadInputTokens != tc.cacheRead {
				t.Errorf("usage = %d/%d/%d/%d, want %d/%d/%d/%d",
					usage.InputTokens, usage.OutputTokens, usage.CacheCreationInputTokens, usage.CacheReadInputTokens,
					tc.input, tc.output, tc.cacheCreate, tc.cacheRead)
			}
			if err := parser.DecodeError(); err != nil {
				t.Errorf("DecodeError = %v", err)
			}
			if eos := parser.EOSError(); eos != "" {
				t.Errorf("EOSError = %q", eos)
			}

			// The #28 "Response Statistics" block is the server's own render
			// of the turn's totals — an independent oracle for the #7-derived
			// split. Its input_tokens folds cache creation in, which is why
			// the check is input+creation against it.
			if display := codeiumFixtureDisplayUsage(t, body); display != nil {
				if usage.InputTokens+usage.CacheCreationInputTokens != display["input_tokens"] ||
					usage.OutputTokens != display["output_tokens"] ||
					usage.CacheReadInputTokens != display["cached_input_tokens"] {
					t.Errorf("usage split %d/%d/%d/%d contradicts #28 display %v",
						usage.InputTokens, usage.OutputTokens, usage.CacheCreationInputTokens,
						usage.CacheReadInputTokens, display)
				}
			}

			var doc map[string]any
			if err := json.Unmarshal(codeiumResponseDebugJSON(body, "application/connect+proto"), &doc); err != nil {
				t.Fatalf("debug JSON: %v", err)
			}
			if tc.finish == "" {
				if _, ok := doc["finish_reason"]; ok {
					t.Errorf("unexpected finish_reason %v", doc["finish_reason"])
				}
			} else if doc["finish_reason"] != tc.finish {
				t.Errorf("finish_reason = %v, want %q", doc["finish_reason"], tc.finish)
			}
			if doc["model"] != tc.respModel {
				t.Errorf("model = %v, want %q", doc["model"], tc.respModel)
			}

			items, _ := doc["output"].([]any)
			var text, reasoning string
			var toolNames []string
			for _, it := range items {
				m, _ := it.(map[string]any)
				switch m["type"] {
				case "message":
					for _, c := range m["content"].([]any) {
						cm, _ := c.(map[string]any)
						if cm["type"] == "output_text" {
							text += cm["text"].(string)
						}
					}
				case "reasoning":
					for _, s := range m["summary"].([]any) {
						sm, _ := s.(map[string]any)
						reasoning += sm["text"].(string)
					}
				case "function_call":
					toolNames = append(toolNames, m["name"].(string))
				}
			}
			if tc.text == "" && text != "" {
				t.Errorf("unexpected text output %q", text)
			}
			if tc.text != "" && !strings.Contains(text, tc.text) {
				t.Errorf("text output %q missing %q", text, tc.text)
			}
			if tc.reasoning && reasoning == "" {
				t.Errorf("expected reasoning output, got none")
			}
			if tc.toolName != "" && (len(toolNames) != 1 || toolNames[0] != tc.toolName) {
				t.Errorf("tool calls = %v, want [%q]", toolNames, tc.toolName)
			}
		})
	}
}

// codeiumFixtureDisplayUsage reads the #28 "Response Statistics" block as the
// server-rendered oracle for a fixture's totals, keyed by its machine-readable
// row names (input_tokens, output_tokens, cached_input_tokens, ...). Each row
// is {#5 key, #4 {#1 display name, #2 fixed32 value, #3/#4 units}}; a zero
// value omits the field. Returns nil when the stream carries no #28 block.
func codeiumFixtureDisplayUsage(t *testing.T, body []byte) map[string]int {
	t.Helper()
	envs, _, err := splitConnectEnvelopes(body)
	if err != nil {
		t.Fatalf("fixture envelopes: %v", err)
	}
	var out map[string]int
	budget := int64(maxDecodedBytes)
	for _, env := range envs {
		if env.flags&connectFlagEndOfStream != 0 {
			continue
		}
		payload, err := envelopeMessage(env, &budget)
		if err != nil {
			continue
		}
		frame, err := parseProtoMessage(payload)
		if err != nil {
			continue
		}
		for _, stats := range frame.messagesAt(28) {
			for _, row := range stats.messagesAt(2) {
				key, _ := row.stringAt(5)
				if key == "" {
					continue
				}
				var val int
				if inner := row.messageAt(4); inner != nil {
					for _, f := range inner {
						if f.num == 2 && f.wire == protoWireFixed32 {
							val = int(math.Float32frombits(uint32(f.fixed)) + 0.5)
						}
					}
				}
				if out == nil {
					out = map[string]int{}
				}
				out[key] = val
			}
		}
	}
	return out
}

// The tool-call fixture's function_call must carry the arguments Devin sent.
func TestCodeiumFixtureToolCallArguments(t *testing.T) {
	body := readCodeiumFixture(t, "getchatmessage_swe2_toolcall.resp.bin")
	var doc map[string]any
	if err := json.Unmarshal(codeiumResponseDebugJSON(body, "application/connect+proto"), &doc); err != nil {
		t.Fatalf("debug JSON: %v", err)
	}
	for _, it := range doc["output"].([]any) {
		m, _ := it.(map[string]any)
		if m["type"] != "function_call" {
			continue
		}
		if m["name"] != "exec" {
			t.Fatalf("call name = %v", m["name"])
		}
		args, _ := json.Marshal(m["arguments"])
		if !strings.Contains(string(args), "capture-tool-probe-99") {
			t.Fatalf("call arguments = %s", args)
		}
		if m["call_id"] != "exec:0#00000000" {
			t.Fatalf("call_id = %v", m["call_id"])
		}
		return
	}
	t.Fatal("no function_call in fixture output")
}

func TestCodeiumAstraFixtureEventUsage(t *testing.T) {
	body := readCodeiumFixture(t, "getchatmessage_gpt_astra.resp.bin")
	var raw struct {
		Usage  map[string]int
		Events []struct {
			ModelUsage json.RawMessage `json:"model_usage"`
		}
	}
	if err := json.Unmarshal(codeiumResponseDebugJSON(body, "application/connect+proto"), &raw); err != nil {
		t.Fatalf("debug JSON: %v", err)
	}
	if raw.Usage["input_tokens"] != 11388 || raw.Usage["cache_creation_input_tokens"] != 0 {
		t.Fatalf("unexpected Astra summary usage: %v", raw.Usage)
	}
	var last map[string]json.RawMessage
	for _, event := range raw.Events {
		var stats map[string]json.RawMessage
		if json.Unmarshal(event.ModelUsage, &stats) == nil && stats["input_tokens"] != nil {
			last = stats
		}
	}
	for _, key := range []string{"input_tokens", "output_tokens", "cache_creation_input_tokens", "cache_read_input_tokens"} {
		var count int
		if err := json.Unmarshal(last[key], &count); err != nil || count != raw.Usage[key] {
			t.Errorf("event %s = %s, want %d (decode error %v)", key, last[key], raw.Usage[key], err)
		}
	}
}

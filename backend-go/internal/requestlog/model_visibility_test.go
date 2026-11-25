package requestlog

import (
	"strings"
	"testing"
)

func TestHideDebugModelMapping(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"literal dotted key", `{"response.model":"Civic","model":"B"}`, `{"response.model":"Civic","model":"A"}`},
		{"tool input", `{"model":"B","messages":[{"content":[{"type":"tool_use","input":{"model":"Civic","modelVersion":"2026"}}]}]}`, `{"model":"A","messages":[{"content":[{"type":"tool_use","input":{"model":"Civic","modelVersion":"2026"}}]}]}`},
		{"response event", `{"response":{"model":"B","output":[{"model":"Civic"}]}}`, `{"response":{"model":"A","output":[{"model":"Civic"}]}}`},
		{"escaped key", `{"mo\u0064el":"B"}`, `{"mo\u0064el":"A"}`},
		{"duplicate keys", `{"model":"B","model":"C"}`, `{"model":"A","model":"A"}`},
		{"gemini array", `[{"modelVersion":"B"},{"modelVersion":"C"}]`, `[{"modelVersion":"A"},{"modelVersion":"A"}]`},
		{"pretty json", "{\n  \"model\": \"B\"\n}", "{\n  \"model\": \"A\"\n}"},
		{"truncated marker", "{\"model\":\"partial-B\n... [truncated]", "{\"model\":\"A\"\n... [truncated]"},
		{"json", `{"model":"B","content":"Discuss B"}`, `{"model":"A","content":"Discuss B"}`},
		{"sse", "data: {\"message\":{\"model\":\"B\"}}\n\ndata: [DONE]\n", "data: {\"message\":{\"model\":\"A\"}}\n\ndata: [DONE]\n"},
		{"gemini", `{"modelVersion":"B"}`, `{"modelVersion":"A"}`},
		{"truncated", `{"model":"partial-B`, `{"model":"A"`},
		{"escaped name", `{"model":"B\"extra"}`, `{"model":"A"}`},
		{"quoted content", `{"content":"\"model\":\"B\""}`, `{"content":"\"model\":\"B\""}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := HideDebugModelMapping(tc.body, "A"); got != tc.want {
				t.Fatalf("got %s want %s", got, tc.want)
			}
		})
	}
}

func TestHideDebugModelMappingJSONL(t *testing.T) {
	for _, suffix := range []string{`{"type":"response.completed","response":{"model":"B","output":[{"model":"Civic"}]}}`, `{"response":{"model":"partial-B` + "\n... [truncated]"} {
		first := `{"type":"response.created","response":{"model":"B"}}`
		got := HideDebugModelMapping(first+"\n"+suffix, "A")
		if strings.Contains(got, `"B"`) || strings.Contains(got, "partial-B") {
			t.Fatalf("mapping exposed: %s", got)
		}
		if strings.Count(got, `"model":"A"`) != 2 {
			t.Fatalf("expected both frames redacted: %s", got)
		}
		if strings.Contains(suffix, "Civic") && !strings.Contains(got, "Civic") {
			t.Fatalf("tool data changed: %s", got)
		}
	}
}

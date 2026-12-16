package utils

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNormalizeReasoningEffort_UTF8Boundary(t *testing.T) {
	// 15 CJK characters = 45 bytes (> MaxReasoningEffortLen = 32 bytes); must truncate cleanly at 10 chars (30 bytes).
	input := strings.Repeat("持", 15)
	got := NormalizeReasoningEffort(input)
	if !utf8.ValidString(got) {
		t.Fatalf("NormalizeReasoningEffort(%q) produced invalid UTF-8: %q", input, got)
	}
	if len(got) > MaxReasoningEffortLen {
		t.Fatalf("len(got) = %d, exceeds MaxReasoningEffortLen (%d)", len(got), MaxReasoningEffortLen)
	}
	if want := strings.Repeat("持", 10); got != want {
		t.Fatalf("NormalizeReasoningEffort() = %q, want %q", got, want)
	}
}

func TestExtractResponsesReasoningEffort(t *testing.T) {
	tests := []struct {
		name               string
		body               string
		turnMetadataHeader string
		want               string
	}{
		{
			name: "direct persistent effort in body",
			body: `{"model":"gpt-6.3-astra","reasoning":{"effort":"persistent"}}`,
			want: "persistent",
		},
		{
			name: "codex persistent user turn with wire disabled and client_metadata",
			body: `{"model":"gpt-6.3-astra","reasoning":{"effort":"disabled","summary":"auto","context":"all_turns"},"input":[{"type":"configuration_update","reasoning":{"effort":"disabled"}}],"client_metadata":{"x-codex-turn-metadata":"{\"model\":\"gpt-6.3-astra\",\"reasoning_effort\":\"persistent\",\"thread_source\":\"user\"}"}}`,
			want: "persistent",
		},
		{
			name:               "codex persistent thread_title turn with wire disabled and header metadata",
			body:               `{"model":"gpt-6.3-astra","reasoning":{"effort":"disabled","context":"all_turns"}}`,
			turnMetadataHeader: `{"model":"gpt-6.3-astra","reasoning_effort":"persistent","thread_source":"thread_title"}`,
			want:               "persistent",
		},
		{
			name: "codex persistent with omitted reasoning object",
			body: `{"model":"gpt-6.3-astra","client_metadata":{"x-codex-turn-metadata":"{\"reasoning_effort\":\"persistent\"}"}}`,
			want: "persistent",
		},
		{
			name: "codex persistent with object-valued x-codex-turn-metadata",
			body: `{"model":"gpt-6.3-astra","reasoning":{"effort":"disabled"},"client_metadata":{"x-codex-turn-metadata":{"reasoning_effort":"persistent"}}}`,
			want: "persistent",
		},
		{
			name: "codex mid-conversation effort switch via configuration_update",
			body: `{"model":"gpt-6.3-astra","reasoning":{"effort":"low","summary":"auto"},"input":[{"type":"configuration_update","reasoning":{"effort":"low"}},{"type":"message","role":"user","content":"hi"},{"type":"configuration_update","reasoning":{"effort":"medium"}}],"client_metadata":{"x-codex-turn-metadata":"{\"reasoning_effort\":\"medium\"}"}}`,
			want: "medium",
		},
		{
			name: "codex mid-conversation switch from low to persistent",
			body: `{"model":"gpt-6.3-astra","reasoning":{"effort":"low"},"input":[{"type":"configuration_update","reasoning":{"effort":"disabled"}}],"client_metadata":{"x-codex-turn-metadata":"{\"reasoning_effort\":\"persistent\"}"}}`,
			want: "persistent",
		},
		{
			name: "codex mid-conversation switch from persistent to medium",
			body: `{"model":"gpt-6.3-astra","reasoning":{"effort":"disabled"},"input":[{"type":"configuration_update","reasoning":{"effort":"medium"}}],"client_metadata":{"x-codex-turn-metadata":"{\"reasoning_effort\":\"medium\"}"}}`,
			want: "medium",
		},
		{
			name: "configuration_update without reasoning.effort preserves prior effort",
			body: `{"model":"gpt-6.3-astra","reasoning":{"effort":"high"},"input":[{"type":"configuration_update","text":{"verbosity":"low"}}]}`,
			want: "high",
		},
		{
			name: "false-positive configuration_update text in string input is ignored",
			body: `{"model":"gpt-6.3-astra","reasoning":{"effort":"low"},"input":"please explain configuration_update in responses"}`,
			want: "low",
		},
		{
			name: "false-positive configuration_update text in message item is ignored",
			body: `{"model":"gpt-6.3-astra","reasoning":{"effort":"low"},"input":[{"type":"message","role":"user","content":"{\"type\":\"configuration_update\",\"reasoning\":{\"effort\":\"high\"}}"}]}`,
			want: "low",
		},
		{
			name:               "per-request client_metadata beats stale prewarm header",
			body:               `{"model":"gpt-5.6-luna","reasoning":{"effort":"low"},"client_metadata":{"x-codex-turn-metadata":"{\"reasoning_effort\":\"low\",\"request_kind\":\"turn\"}"}}`,
			turnMetadataHeader: `{"reasoning_effort":"persistent","request_kind":"prewarm"}`,
			want:               "low",
		},
		{
			name:               "per-request client_metadata without reasoning_effort blocks stale header fallback",
			body:               `{"model":"gpt-6.3-astra","reasoning":{"effort":"disabled"},"client_metadata":{"x-codex-turn-metadata":"{\"request_kind\":\"turn\"}"}}`,
			turnMetadataHeader: `{"reasoning_effort":"persistent","request_kind":"prewarm"}`,
			want:               "disabled",
		},
		{
			name:               "explicit non-disabled wire effort is not overwritten by persistent header",
			body:               `{"model":"gpt-6.3-astra","reasoning":{"effort":"low"}}`,
			turnMetadataHeader: `{"reasoning_effort":"persistent"}`,
			want:               "low",
		},
		{
			name: "non-codex explicit disabled effort stays disabled",
			body: `{"model":"gpt-6.3-astra","reasoning":{"effort":"disabled"}}`,
			want: "disabled",
		},
		{
			name: "non-string reasoning.effort values are ignored consistently",
			body: `{"model":"gpt-6.3-astra","reasoning":{"effort":true},"input":[{"type":"configuration_update","reasoning":{"effort":100}}]}`,
			want: "",
		},
		{
			name: "standard effort normalized to lowercase and trimmed",
			body: `{"model":"gpt-6.3-astra","reasoning":{"effort":"  XHIGH  "}}`,
			want: "xhigh",
		},
		{
			name: "bounds overly long effort",
			body: `{"model":"gpt-6.3-astra","reasoning":{"effort":"` + strings.Repeat("p", 50) + `"}}`,
			want: strings.Repeat("p", MaxReasoningEffortLen),
		},
		{
			name: "empty body and header",
			body: "",
			want: "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ExtractResponsesReasoningEffort([]byte(tc.body), tc.turnMetadataHeader)
			if got != tc.want {
				t.Fatalf("ExtractResponsesReasoningEffort() = %q, want %q", got, tc.want)
			}

			// Verify map-based helper agrees when no HTTP header is involved.
			if tc.turnMetadataHeader == "" && tc.body != "" {
				var decoded map[string]any
				if err := json.Unmarshal([]byte(tc.body), &decoded); err != nil {
					t.Fatalf("unmarshal test body: %v", err)
				}
				if gotMap := ExtractResponsesReasoningEffortFromMap(decoded); gotMap != tc.want {
					t.Fatalf("ExtractResponsesReasoningEffortFromMap() = %q, want %q", gotMap, tc.want)
				}
			}
		})
	}
}

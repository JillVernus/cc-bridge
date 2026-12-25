package utils

import (
	"strings"
	"testing"
)

func TestEstimateRequestTokens(t *testing.T) {
	text := strings.Repeat("a", 400) // 100 tokens
	tests := map[string]struct {
		body string
		want int
	}{
		"chat string content":     {`{"model":"m","messages":[{"role":"user","content":"` + text + `"}]}`, 100},
		"claude blocks":           {`{"system":"` + text + `","messages":[{"role":"user","content":[{"type":"text","text":"` + text + `"}]}]}`, 200},
		"responses input":         {`{"instructions":"` + text + `","input":[{"type":"message","content":[{"type":"input_text","text":"` + text + `"}]},{"type":"function_call_output","output":"` + text + `"}]}`, 300},
		"responses string input":  {`{"input":"` + text + `"}`, 100},
		"images are not text":     {`{"input":[{"type":"input_image","image_url":"data:image/png;base64,` + text + `"}]}`, 0},
		"encrypted reasoning too": {`{"input":[{"type":"reasoning","encrypted_content":"` + text + `"}]}`, 0},
		"no body":                 {``, 0},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := EstimateRequestTokens([]byte(tt.body)); got != tt.want {
				t.Fatalf("got %d, want %d", got, tt.want)
			}
		})
	}
}

func TestOutputEstimatorReadsEveryStreamFormat(t *testing.T) {
	text := strings.Repeat("a", 40) // 10 tokens
	tests := map[string]string{
		"responses":       `data: {"type":"response.output_text.delta","delta":"` + text + `"}`,
		"claude text":     `data: {"type":"content_block_delta","delta":{"type":"text_delta","text":"` + text + `"}}`,
		"claude thinking": `data: {"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"` + text + `"}}`,
		"claude tool":     `data: {"type":"content_block_delta","delta":{"type":"input_json_delta","partial_json":"` + text + `"}}`,
		"chat":            `data: {"choices":[{"delta":{"content":"` + text + `"}}]}`,
		"chat tool":       `data: {"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"` + text + `"}}]}}]}`,
	}
	for name, line := range tests {
		t.Run(name, func(t *testing.T) {
			var e OutputEstimator
			e.ObserveSSE("event: x\n" + line + "\n\ndata: [DONE]\n\n")
			if got := e.Tokens(); got != 10 {
				t.Fatalf("got %d, want 10", got)
			}
		})
	}
}

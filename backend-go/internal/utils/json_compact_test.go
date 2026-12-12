package utils

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCompactContentArray(t *testing.T) {
	input := map[string]interface{}{
		"model": "claude-3",
		"tools": []interface{}{"Tool1", "Tool2", "Tool3"},
		"messages": []interface{}{
			map[string]interface{}{
				"role": "user",
				"content": []interface{}{
					map[string]interface{}{
						"type": "text",
						"text": strings.Repeat("This is a very long text that should be truncated. ", 10),
					},
					map[string]interface{}{
						"type": "tool_use",
						"id":   "toolu_123",
						"name": "get_weather",
						"input": map[string]interface{}{
							"location": "San Francisco",
							"unit":     "celsius",
						},
					},
				},
			},
			map[string]interface{}{
				"role": "assistant",
				"content": []interface{}{
					map[string]interface{}{
						"type":        "tool_result",
						"tool_use_id": "toolu_123",
						"content":     "Temperature: 18°C, Clear sky",
						"is_error":    false,
					},
				},
			},
		},
	}

	result := FormatJSONForLog(input, 500)

	if !strings.Contains(result, `"type": "text"`) {
		t.Error("should include type field")
	}

	if strings.Contains(result, strings.Repeat("This is a very long text", 8)) {
		t.Error("long text should be truncated to 200 characters")
	}

	if !strings.Contains(result, `"location"`) || !strings.Contains(result, `"San Francisco"`) {
		t.Error("tool_use input should show JSON content")
	}

	if strings.Contains(result, `"tools": ["Tool1", "Tool2", "Tool3"]`) ||
		strings.Contains(result, `"tools": [
  "Tool1", "Tool2", "Tool3"
]`) {
		t.Log("✓ tools array is shown compactly")
	}

	if strings.Contains(result, "�") {
		t.Error("output contains replacement characters, possibly from truncation")
	}

	t.Logf("formatted output:\n%s", result)
}

func TestContentArrayCompactFormat(t *testing.T) {
	tests := []struct {
		name    string
		content []interface{}
		checks  []string
	}{
		{
			name: "text type - long text truncation",
			content: []interface{}{
				map[string]interface{}{
					"type": "text",
					"text": strings.Repeat("This is a very long text that exceeds 200 characters and should be truncated. ", 5),
				},
			},
			checks: []string{
				`"type": "text"`,
				`...`,
			},
		},
		{
			name: "tool use type",
			content: []interface{}{
				map[string]interface{}{
					"type": "tool_use",
					"id":   "toolu_abc123",
					"name": "calculator",
					"input": map[string]interface{}{
						"expression": "2 + 2",
					},
				},
			},
			checks: []string{
				`"type": "tool_use"`,
				`"id": "toolu_abc123"`,
				`"name": "calculator"`,
				`"expression"`,
			},
		},
		{
			name: "tool result type",
			content: []interface{}{
				map[string]interface{}{
					"type":        "tool_result",
					"tool_use_id": "toolu_abc123",
					"content":     "Result: 4",
					"is_error":    false,
				},
			},
			checks: []string{
				`"type": "tool_result"`,
				`"tool_use_id": "toolu_abc123"`,
				`"content": "Result: 4"`,
				`"is_error": false`,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := map[string]interface{}{
				"messages": []interface{}{
					map[string]interface{}{
						"role":    "user",
						"content": tt.content,
					},
				},
			}

			result := FormatJSONForLog(input, 500)

			for _, check := range tt.checks {
				if !strings.Contains(result, check) {
					t.Errorf("output should contain: %s\nactual output:\n%s", check, result)
				}
			}

			if strings.Contains(result, "�") {
				t.Error("output contains replacement characters")
			}
		})
	}
}

func TestNoTruncationInMiddleOfJSON(t *testing.T) {
	largeMessages := make([]interface{}, 100)
	for i := 0; i < 100; i++ {
		largeMessages[i] = map[string]interface{}{
			"role": "user",
			"content": []interface{}{
				map[string]interface{}{
					"type": "text",
					"text": "Message " + strings.Repeat("x", 100),
				},
			},
		}
	}

	input := map[string]interface{}{
		"model":    "claude-3",
		"messages": largeMessages,
	}

	result := FormatJSONForLog(input, 500)

	if strings.Contains(result, "... (output truncated)") {
		truncateIndex := strings.Index(result, "... (output truncated)")
		beforeTruncate := result[:truncateIndex]

		if !strings.HasSuffix(strings.TrimSpace(beforeTruncate), "\n") &&
			!strings.HasSuffix(beforeTruncate, "}") &&
			!strings.HasSuffix(beforeTruncate, "]") {
			if !strings.Contains(beforeTruncate[len(beforeTruncate)-20:], "\n") {
				t.Error("truncation position is not at a suitable boundary")
			}
		}

		t.Logf("✓ oversized output was truncated correctly at position: %d", truncateIndex)
	}
}

func TestFormatJSONBytesForLog(t *testing.T) {
	input := map[string]interface{}{
		"messages": []interface{}{
			map[string]interface{}{
				"role": "user",
				"content": []interface{}{
					map[string]interface{}{
						"type": "text",
						"text": "Hello, world!",
					},
				},
			},
		},
	}

	jsonBytes, _ := json.Marshal(input)
	result := FormatJSONBytesForLog(jsonBytes, 500)

	if !strings.Contains(result, `"type": "text"`) {
		t.Error("should include type field")
	}

	if !strings.Contains(result, `"text": "Hello, world!"`) {
		t.Error("should include the full short text")
	}

	if strings.Contains(result, "�") {
		t.Error("output contains replacement characters")
	}

	t.Logf("formatted result:\n%s", result)
}

func TestCodexResponsesFormat(t *testing.T) {
	encrypted := strings.Repeat("synthetic-", 60)
	input := map[string]interface{}{
		"input": []interface{}{
			map[string]interface{}{
				"role": "assistant",
				"content": []interface{}{
					map[string]interface{}{
						"type": "output_text",
						"text": "The demo app lists tasks.",
					},
				},
			},
			map[string]interface{}{
				"role": "user",
				"content": []interface{}{
					map[string]interface{}{
						"type": "input_text",
						"text": "Show the task list in the attached example.",
					},
					map[string]interface{}{
						"type": "input_image",
					},
				},
			},
			map[string]interface{}{
				"type":              "reasoning",
				"content":           nil,
				"encrypted_content": encrypted,
				"summary": []interface{}{
					map[string]interface{}{
						"type": "summary_text",
						"text": "Inspecting the example layout",
					},
				},
			},
			map[string]interface{}{
				"call_id":   "call_example",
				"name":      "shell",
				"type":      "function_call",
				"arguments": `{"command":["ls","src"],"workdir":"/example/app"}`,
			},
		},
	}

	result := FormatJSONForLog(input, 500)

	lines := strings.Split(result, "\n")
	var inputArrayLines []string
	inInputArray := false
	for _, line := range lines {
		if strings.Contains(line, `"input":`) {
			inInputArray = true
		}
		if inInputArray {
			inputArrayLines = append(inputArrayLines, line)
			if strings.Contains(line, "]") && !strings.Contains(line, "[") {
				break
			}
		}
	}

	inputArrayStr := strings.Join(inputArrayLines, "\n")
	if !strings.Contains(inputArrayStr, `{"role": "assistant"`) {
		t.Error("message objects in the input array should be compacted to one line")
	}

	if !strings.Contains(result, `"type": "reasoning"`) {
		t.Error("should include reasoning type")
	}

	if !strings.Contains(result, `"type": "function_call"`) {
		t.Error("should include function_call type")
	}

	if !strings.Contains(result, `"encrypted_content": "`+encrypted[:100]+`..."`) {
		t.Error("encrypted_content should retain only the first 100 characters and an ellipsis")
	}

	t.Logf("Codex Responses formatted result:\n%s", result)
}

package utils

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTruncateJSONIntelligently(t *testing.T) {
	tests := []struct {
		name           string
		input          interface{}
		maxTextLength  int
		expectTruncate bool
	}{
		{
			name:           "short string is not truncated",
			input:          "Hello",
			maxTextLength:  10,
			expectTruncate: false,
		},
		{
			name:           "long string truncation",
			input:          strings.Repeat("a", 600),
			maxTextLength:  500,
			expectTruncate: true,
		},
		{
			name: "long string in nested object",
			input: map[string]interface{}{
				"short": "test",
				"long":  strings.Repeat("b", 600),
			},
			maxTextLength:  500,
			expectTruncate: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := TruncateJSONIntelligently(tt.input, tt.maxTextLength)

			jsonBytes, err := json.Marshal(result)
			if err != nil {
				t.Fatalf("Marshal failed: %v", err)
			}

			resultStr := string(jsonBytes)
			if tt.expectTruncate {
				if !strings.Contains(resultStr, "...") {
					t.Errorf("Expected truncation marker '...' not found")
				}
			}
		})
	}
}

func TestSimplifyToolsArray(t *testing.T) {
	tests := []struct {
		name     string
		input    interface{}
		expected string
	}{
		{
			name: "Claude-format tools",
			input: map[string]interface{}{
				"tools": []interface{}{
					map[string]interface{}{
						"name":        "get_weather",
						"description": "Get weather info",
					},
					map[string]interface{}{
						"name":        "search",
						"description": "Search the web",
					},
				},
			},
			expected: `["get_weather","search"]`,
		},
		{
			name: "OpenAI-format tools",
			input: map[string]interface{}{
				"tools": []interface{}{
					map[string]interface{}{
						"type": "function",
						"function": map[string]interface{}{
							"name":        "calculator",
							"description": "Calculate math",
						},
					},
				},
			},
			expected: `["calculator"]`,
		},
		{
			name: "non-tool fields are unaffected",
			input: map[string]interface{}{
				"model":    "claude-3",
				"messages": []interface{}{"hello"},
			},
			expected: `{"messages":["hello"],"model":"claude-3"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := SimplifyToolsArray(tt.input)

			if resultMap, ok := result.(map[string]interface{}); ok {
				if tools, exists := resultMap["tools"]; exists {
					toolsJSON, _ := json.Marshal(tools)
					if !strings.Contains(string(toolsJSON), tt.expected) {
						t.Errorf("Expected tools to contain %s, got %s", tt.expected, string(toolsJSON))
					}
				}
			}
		})
	}
}

func TestFormatJSONForLog(t *testing.T) {
	input := map[string]interface{}{
		"model": "claude-3",
		"tools": []interface{}{
			map[string]interface{}{
				"name":        "get_weather",
				"description": "Get weather information",
				"parameters": map[string]interface{}{
					"type": "object",
					"properties": map[string]interface{}{
						"location": map[string]interface{}{
							"type":        "string",
							"description": "City name",
						},
					},
				},
			},
		},
		"messages": []interface{}{
			map[string]interface{}{
				"role":    "user",
				"content": strings.Repeat("Hello ", 200),
			},
		},
	}

	result := FormatJSONForLog(input, 100)

	if !strings.Contains(result, `"get_weather"`) {
		t.Error("Tools should be simplified to names")
	}

	if !strings.Contains(result, "...") {
		t.Error("Long content should be truncated")
	}

	if !strings.Contains(result, "\n") {
		t.Error("Output should be formatted with newlines")
	}
}

func TestMaskAPIKey(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{
			name:     "empty string",
			input:    "",
			expected: "",
		},
		{
			name:     "short key (5 characters)",
			input:    "abc12",
			expected: "***",
		},
		{
			name:     "short key (6 characters)",
			input:    "abc123",
			expected: "abc***23",
		},
		{
			name:     "long key",
			input:    "sk-1234567890abcdef",
			expected: "sk-12345***bcdef",
		},
		{
			name:     "very short key",
			input:    "key",
			expected: "***",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := MaskAPIKey(tt.input)
			if result != tt.expected {
				t.Errorf("Expected %s, got %s", tt.expected, result)
			}
		})
	}
}

package converters

import (
	"testing"

	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/JillVernus/cc-bridge/internal/types"
)

func TestExtractTextFromContent_String(t *testing.T) {
	content := "Hello, world!"
	result := extractTextFromContent(content)

	if result != "Hello, world!" {
		t.Errorf("expected 'Hello, world!', got '%s'", result)
	}
}

func TestExtractTextFromContent_ContentBlockArray(t *testing.T) {
	content := []interface{}{
		map[string]interface{}{
			"type": "input_text",
			"text": "First message",
		},
		map[string]interface{}{
			"type": "input_text",
			"text": "Second message",
		},
	}

	result := extractTextFromContent(content)
	expected := "First message\nSecond message"

	if result != expected {
		t.Errorf("expected '%s', got '%s'", expected, result)
	}
}

func TestExtractTextFromContent_MixedTypes(t *testing.T) {
	content := []interface{}{
		map[string]interface{}{
			"type": "input_text",
			"text": "User message",
		},
		map[string]interface{}{
			"type": "output_text",
			"text": "Assistant message",
		},
		map[string]interface{}{
			"type": "unknown",
			"text": "Should be ignored",
		},
	}

	result := extractTextFromContent(content)
	expected := "User message\nAssistant message"

	if result != expected {
		t.Errorf("expected '%s', got '%s'", expected, result)
	}
}

func TestExtractTextFromContent_EmptyArray(t *testing.T) {
	content := []interface{}{}
	result := extractTextFromContent(content)

	if result != "" {
		t.Errorf("expected empty string, got '%s'", result)
	}
}

func TestOpenAIChatConverter_WithInstructions(t *testing.T) {
	converter := &OpenAIChatConverter{}
	sess := &session.Session{
		ID:       "sess_test",
		Messages: []types.ResponsesItem{},
	}

	req := &types.ResponsesRequest{
		Model:        "gpt-4",
		Instructions: "You are a helpful assistant.",
		Input:        "Hello!",
		MaxTokens:    100,
		Temperature:  0.7,
	}

	result, err := converter.ToProviderRequest(sess, req)
	if err != nil {
		t.Fatalf("conversion failed: %v", err)
	}

	resultMap, ok := result.(map[string]interface{})
	if !ok {
		t.Fatal("result is not map[string]interface{}")
	}

	if resultMap["model"] != "gpt-4" {
		t.Errorf("expected model 'gpt-4', got '%v'", resultMap["model"])
	}

	messages, ok := resultMap["messages"].([]map[string]interface{})
	if !ok {
		t.Fatal("messages is not the correct type")
	}

	if len(messages) != 2 {
		t.Fatalf("expected 2 messages (system + user), got %d", len(messages))
	}

	if messages[0]["role"] != "system" {
		t.Errorf("first message should be system, got '%v'", messages[0]["role"])
	}
	if messages[0]["content"] != "You are a helpful assistant." {
		t.Errorf("system content mismatch")
	}

	if messages[1]["role"] != "user" {
		t.Errorf("second message should be user, got '%v'", messages[1]["role"])
	}
	if messages[1]["content"] != "Hello!" {
		t.Errorf("user content mismatch")
	}

	if resultMap["max_tokens"] != 100 {
		t.Errorf("max_tokens text")
	}
	if resultMap["temperature"] != 0.7 {
		t.Errorf("temperature text")
	}
}

func TestOpenAIChatConverter_WithMessageType(t *testing.T) {
	converter := &OpenAIChatConverter{}
	sess := &session.Session{
		ID:       "sess_test",
		Messages: []types.ResponsesItem{},
	}

	req := &types.ResponsesRequest{
		Model: "gpt-4",
		Input: []interface{}{
			map[string]interface{}{
				"type": "message",
				"role": "user",
				"content": []interface{}{
					map[string]interface{}{
						"type": "input_text",
						"text": "Hello from message type!",
					},
				},
			},
		},
	}

	result, err := converter.ToProviderRequest(sess, req)
	if err != nil {
		t.Fatalf("conversion failed: %v", err)
	}

	resultMap := result.(map[string]interface{})
	messages := resultMap["messages"].([]map[string]interface{})

	if len(messages) != 1 {
		t.Fatalf("expected 1 message, got %d", len(messages))
	}

	if messages[0]["role"] != "user" {
		t.Errorf("role should be user")
	}
	if messages[0]["content"] != "Hello from message type!" {
		t.Errorf("content mismatch, got '%v'", messages[0]["content"])
	}
}

func TestClaudeConverter_WithInstructions(t *testing.T) {
	converter := &ClaudeConverter{}
	sess := &session.Session{
		ID:       "sess_test",
		Messages: []types.ResponsesItem{},
	}

	req := &types.ResponsesRequest{
		Model:        "claude-3-opus",
		Instructions: "You are Claude.",
		Input:        "Hello!",
		MaxTokens:    1000,
	}

	result, err := converter.ToProviderRequest(sess, req)
	if err != nil {
		t.Fatalf("conversion failed: %v", err)
	}

	resultMap := result.(map[string]interface{})

	if resultMap["system"] != "You are Claude." {
		t.Errorf("system parameter mismatch")
	}

	messages, ok := resultMap["messages"].([]types.ClaudeMessage)
	if !ok {
		t.Fatal("messages is not the correct type")
	}

	if len(messages) != 1 {
		t.Fatalf("expected 1 message, got %d", len(messages))
	}

	if messages[0].Role != "user" {
		t.Errorf("role should be user")
	}
}

func TestConverterFactory(t *testing.T) {
	tests := []struct {
		serviceType  string
		expectedType string
	}{
		{"openai", "*converters.OpenAIChatConverter"},
		{"openaiold", "*converters.OpenAICompletionsConverter"},
		{"claude", "*converters.ClaudeConverter"},
		{"responses", "*converters.ResponsesPassthroughConverter"},
		{"unknown", "*converters.OpenAIChatConverter"},
	}

	for _, tt := range tests {
		t.Run(tt.serviceType, func(t *testing.T) {
			converter := NewConverter(tt.serviceType)
			if converter == nil {
				t.Errorf("text nil")
			}
			if converter.GetProviderName() == "" {
				t.Errorf("GetProviderName returned empty string")
			}
		})
	}
}

func TestOpenAIChatConverter_WithSessionHistory(t *testing.T) {
	converter := &OpenAIChatConverter{}
	sess := &session.Session{
		ID: "sess_test",
		Messages: []types.ResponsesItem{
			{
				Type:    "message",
				Role:    "user",
				Content: "Previous user message",
			},
			{
				Type:    "message",
				Role:    "assistant",
				Content: "Previous assistant message",
			},
		},
	}

	req := &types.ResponsesRequest{
		Model: "gpt-4",
		Input: "New user message",
	}

	result, err := converter.ToProviderRequest(sess, req)
	if err != nil {
		t.Fatalf("conversion failed: %v", err)
	}

	resultMap := result.(map[string]interface{})
	messages := resultMap["messages"].([]map[string]interface{})

	if len(messages) != 3 {
		t.Fatalf("expected 3 messages, got %d", len(messages))
	}

	if messages[0]["content"] != "Previous user message" {
		t.Errorf("firstitemsmessagescontent mismatch")
	}
	if messages[1]["content"] != "Previous assistant message" {
		t.Errorf("seconditemsmessagescontent mismatch")
	}
	if messages[2]["content"] != "New user message" {
		t.Errorf("third message content mismatch")
	}
}

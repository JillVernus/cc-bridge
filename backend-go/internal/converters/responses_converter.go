package converters

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/JillVernus/cc-bridge/internal/types"
)

// ============== Responses → Claude Messages ==============

func ResponsesToClaudeMessages(sess *session.Session, newInput interface{}, instructions string) ([]types.ClaudeMessage, string, error) {
	messages := []types.ClaudeMessage{}

	for _, item := range sess.Messages {
		msg, err := responsesItemToClaudeMessage(item)
		if err != nil {
			return nil, "", fmt.Errorf("failed to convert history message: %w", err)
		}
		if msg != nil {
			messages = append(messages, *msg)
		}
	}

	newItems, err := parseResponsesInput(newInput)
	if err != nil {
		return nil, "", err
	}

	for _, item := range newItems {
		msg, err := responsesItemToClaudeMessage(item)
		if err != nil {
			return nil, "", fmt.Errorf("failed to convert new message: %w", err)
		}
		if msg != nil {
			messages = append(messages, *msg)
		}
	}

	return messages, instructions, nil
}

func responsesItemToClaudeMessage(item types.ResponsesItem) (*types.ClaudeMessage, error) {
	switch item.Type {
	case "message":
		role := item.Role
		if role == "" {
			role = "user"
		}

		contentText := extractTextFromContent(item.Content)
		if contentText == "" {
			return nil, nil
		}

		return &types.ClaudeMessage{
			Role: role,
			Content: []types.ClaudeContent{
				{
					Type: "text",
					Text: contentText,
				},
			},
		}, nil

	case "text":
		contentStr := extractTextFromContent(item.Content)
		if contentStr == "" {
			return nil, fmt.Errorf("content for type \"text\" cannot be empty")
		}

		role := "user"
		if item.Role != "" {
			role = item.Role
		}

		return &types.ClaudeMessage{
			Role: role,
			Content: []types.ClaudeContent{
				{
					Type: "text",
					Text: contentStr,
				},
			},
		}, nil

	case "tool_call":
		return nil, nil

	case "tool_result":
		return nil, nil

	default:
		return nil, fmt.Errorf("unknown item type: %s", item.Type)
	}
}

// ============== Claude Response → Responses ==============

func ClaudeResponseToResponses(claudeResp map[string]interface{}, sessionID string) (*types.ResponsesResponse, error) {
	model, _ := claudeResp["model"].(string)
	content, _ := claudeResp["content"].([]interface{})

	output := []types.ResponsesItem{}
	for _, c := range content {
		contentBlock, ok := c.(map[string]interface{})
		if !ok {
			continue
		}

		blockType, _ := contentBlock["type"].(string)
		if blockType == "text" {
			text, _ := contentBlock["text"].(string)
			output = append(output, types.ResponsesItem{
				Type:    "text",
				Content: text,
			})
		}
	}

	usageMap, _ := claudeResp["usage"].(map[string]interface{})
	usage := types.ResponsesUsage{}
	if usageMap != nil {
		// encoding/json decodes every number into a float64.
		input, _ := usageMap["input_tokens"].(float64)
		output, _ := usageMap["output_tokens"].(float64)
		usage.PromptTokens, usage.CompletionTokens = int(input), int(output)
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	}

	responseID := generateResponseID()

	return &types.ResponsesResponse{
		ID:         responseID,
		Model:      model,
		Output:     output,
		Status:     "completed",
		PreviousID: "",
		Usage:      usage,
	}, nil
}

// ============== Responses → OpenAI Chat ==============

func ResponsesToOpenAIChatMessages(sess *session.Session, newInput interface{}, instructions string) ([]map[string]interface{}, error) {
	messages := []map[string]interface{}{}

	if instructions != "" {
		messages = append(messages, map[string]interface{}{
			"role":    "system",
			"content": instructions,
		})
	}

	for _, item := range sess.Messages {
		msg := responsesItemToOpenAIMessage(item)
		if msg != nil {
			messages = append(messages, msg)
		}
	}

	newItems, err := parseResponsesInput(newInput)
	if err != nil {
		return nil, err
	}

	for _, item := range newItems {
		msg := responsesItemToOpenAIMessage(item)
		if msg != nil {
			messages = append(messages, msg)
		}
	}

	return messages, nil
}

func responsesItemToOpenAIMessage(item types.ResponsesItem) map[string]interface{} {
	switch item.Type {
	case "message":
		role := item.Role
		if role == "" {
			role = "user"
		}

		contentText := extractTextFromContent(item.Content)
		if contentText == "" {
			return nil
		}

		return map[string]interface{}{
			"role":    role,
			"content": contentText,
		}

	case "text":
		contentStr := extractTextFromContent(item.Content)
		if contentStr == "" {
			return nil
		}

		role := "user"
		if item.Role != "" {
			role = item.Role
		}

		return map[string]interface{}{
			"role":    role,
			"content": contentStr,
		}
	}

	return nil
}

// ============== OpenAI Chat Response → Responses ==============

func OpenAIChatResponseToResponses(openaiResp map[string]interface{}, sessionID string) (*types.ResponsesResponse, error) {
	model, _ := openaiResp["model"].(string)
	choices, _ := openaiResp["choices"].([]interface{})

	output := []types.ResponsesItem{}
	if len(choices) > 0 {
		choice, ok := choices[0].(map[string]interface{})
		if ok {
			message, _ := choice["message"].(map[string]interface{})
			content, _ := message["content"].(string)
			output = append(output, types.ResponsesItem{
				Type:    "text",
				Content: content,
			})
		}
	}

	usageMap, _ := openaiResp["usage"].(map[string]interface{})
	usage := types.ResponsesUsage{}
	if usageMap != nil {
		promptTokens, _ := usageMap["prompt_tokens"].(float64)
		completionTokens, _ := usageMap["completion_tokens"].(float64)
		totalTokens, _ := usageMap["total_tokens"].(float64)

		usage.PromptTokens = int(promptTokens)
		usage.CompletionTokens = int(completionTokens)
		usage.TotalTokens = int(totalTokens)
	}

	responseID := generateResponseID()

	return &types.ResponsesResponse{
		ID:         responseID,
		Model:      model,
		Output:     output,
		Status:     "completed",
		PreviousID: "",
		Usage:      usage,
	}, nil
}

func extractTextFromContent(content interface{}) string {
	if str, ok := content.(string); ok {
		return str
	}

	if blocks, ok := content.([]types.ContentBlock); ok {
		texts := []string{}
		for _, block := range blocks {
			if block.Type == "input_text" || block.Type == "output_text" {
				texts = append(texts, block.Text)
			}
		}
		return strings.Join(texts, "\n")
	}

	if arr, ok := content.([]interface{}); ok {
		texts := []string{}
		for _, c := range arr {
			if block, ok := c.(map[string]interface{}); ok {
				blockType, _ := block["type"].(string)
				if blockType == "input_text" || blockType == "output_text" {
					if text, ok := block["text"].(string); ok {
						texts = append(texts, text)
					}
				}
			}
		}
		return strings.Join(texts, "\n")
	}

	return ""
}

func parseResponsesInput(input interface{}) ([]types.ResponsesItem, error) {
	switch v := input.(type) {
	case string:
		return []types.ResponsesItem{
			{
				Type:    "text",
				Content: v,
			},
		}, nil

	case []interface{}:
		items := []types.ResponsesItem{}
		for _, item := range v {
			itemMap, ok := item.(map[string]interface{})
			if !ok {
				continue
			}

			itemType, _ := itemMap["type"].(string)
			content := itemMap["content"]

			items = append(items, types.ResponsesItem{
				Type:    itemType,
				Content: content,
			})
		}
		return items, nil

	case []types.ResponsesItem:
		return v, nil

	default:
		return nil, fmt.Errorf("unsupported input type: %T", input)
	}
}

// generateResponseID returns a unique response id.
//
// It must not be derived from the clock alone: the id doubles as the session key
// for previous_response_id, so a repeated id makes a later request resolve to
// whichever session wrote that id last and pull another client's history upstream.
func generateResponseID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("resp_%d", time.Now().UnixNano())
	}
	return "resp_" + hex.EncodeToString(buf)
}

func ExtractTextFromResponses(sess *session.Session, newInput interface{}) (string, error) {
	texts := []string{}

	for _, item := range sess.Messages {
		if item.Type == "text" {
			if text, ok := item.Content.(string); ok {
				texts = append(texts, text)
			}
		}
	}

	newItems, err := parseResponsesInput(newInput)
	if err != nil {
		return "", err
	}

	for _, item := range newItems {
		if item.Type == "text" {
			if text, ok := item.Content.(string); ok {
				texts = append(texts, text)
			}
		}
	}

	return strings.Join(texts, "\n"), nil
}

func OpenAICompletionsResponseToResponses(completionsResp map[string]interface{}, sessionID string) (*types.ResponsesResponse, error) {
	model, _ := completionsResp["model"].(string)
	choices, _ := completionsResp["choices"].([]interface{})

	output := []types.ResponsesItem{}
	if len(choices) > 0 {
		choice, ok := choices[0].(map[string]interface{})
		if ok {
			text, _ := choice["text"].(string)
			output = append(output, types.ResponsesItem{
				Type:    "text",
				Content: text,
			})
		}
	}

	usage := types.ResponsesUsage{}
	usageMap, _ := completionsResp["usage"].(map[string]interface{})
	if usageMap != nil {
		promptTokens, _ := usageMap["prompt_tokens"].(float64)
		completionTokens, _ := usageMap["completion_tokens"].(float64)
		totalTokens, _ := usageMap["total_tokens"].(float64)

		usage.PromptTokens = int(promptTokens)
		usage.CompletionTokens = int(completionTokens)
		usage.TotalTokens = int(totalTokens)
	}

	responseID := generateResponseID()

	return &types.ResponsesResponse{
		ID:         responseID,
		Model:      model,
		Output:     output,
		Status:     "completed",
		PreviousID: "",
		Usage:      usage,
	}, nil
}

func JSONToMap(data []byte) (map[string]interface{}, error) {
	var result map[string]interface{}
	err := json.Unmarshal(data, &result)
	return result, err
}

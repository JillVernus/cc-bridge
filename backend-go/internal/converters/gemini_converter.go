package converters

import (
	"fmt"
	"strings"

	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/JillVernus/cc-bridge/internal/types"
)

type GeminiConverter struct{}

func (c *GeminiConverter) ToProviderRequest(sess *session.Session, req *types.ResponsesRequest) (interface{}, error) {
	contents, systemInstruction, err := ResponsesToGeminiContents(sess, req.Input, req.Instructions)
	if err != nil {
		return nil, err
	}

	geminiReq := map[string]interface{}{
		"contents": contents,
	}

	if systemInstruction != "" {
		geminiReq["systemInstruction"] = map[string]interface{}{
			"parts": []map[string]string{
				{"text": systemInstruction},
			},
		}
	}

	genConfig := map[string]interface{}{}

	if req.MaxTokens > 0 {
		genConfig["maxOutputTokens"] = req.MaxTokens
	}
	if req.Temperature > 0 {
		genConfig["temperature"] = req.Temperature
	}
	if req.TopP > 0 {
		genConfig["topP"] = req.TopP
	}
	if req.Stop != nil {
		genConfig["stopSequences"] = req.Stop
	}

	if len(genConfig) > 0 {
		geminiReq["generationConfig"] = genConfig
	}

	return geminiReq, nil
}

func (c *GeminiConverter) FromProviderResponse(resp map[string]interface{}, sessionID string) (*types.ResponsesResponse, error) {
	return GeminiResponseToResponses(resp, sessionID)
}

func (c *GeminiConverter) GetProviderName() string {
	return "Gemini API"
}

// ============== Responses → Gemini Contents ==============

func ResponsesToGeminiContents(sess *session.Session, newInput interface{}, instructions string) ([]map[string]interface{}, string, error) {
	contents := []map[string]interface{}{}

	for _, item := range sess.Messages {
		content := responsesItemToGeminiContent(item)
		if content != nil {
			contents = append(contents, content)
		}
	}

	newItems, err := parseResponsesInput(newInput)
	if err != nil {
		return nil, "", err
	}

	for _, item := range newItems {
		content := responsesItemToGeminiContent(item)
		if content != nil {
			contents = append(contents, content)
		}
	}

	return contents, instructions, nil
}

func responsesItemToGeminiContent(item types.ResponsesItem) map[string]interface{} {
	switch item.Type {
	case "message":
		role := item.Role
		if role == "" {
			role = "user"
		}
		// Gemini uses "model" instead of "assistant"
		if role == "assistant" {
			role = "model"
		}

		contentText := extractTextFromContent(item.Content)
		if contentText == "" {
			return nil
		}

		return map[string]interface{}{
			"role": role,
			"parts": []map[string]string{
				{"text": contentText},
			},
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
		if role == "assistant" {
			role = "model"
		}

		return map[string]interface{}{
			"role": role,
			"parts": []map[string]string{
				{"text": contentStr},
			},
		}
	}

	return nil
}

// ============== Gemini Response → Responses ==============

func GeminiResponseToResponses(geminiResp map[string]interface{}, sessionID string) (*types.ResponsesResponse, error) {
	model, _ := geminiResp["model"].(string)

	candidates, _ := geminiResp["candidates"].([]interface{})

	output := []types.ResponsesItem{}
	if len(candidates) > 0 {
		candidate, ok := candidates[0].(map[string]interface{})
		if ok {
			content, _ := candidate["content"].(map[string]interface{})
			parts, _ := content["parts"].([]interface{})

			for _, p := range parts {
				part, ok := p.(map[string]interface{})
				if !ok {
					continue
				}

				if text, ok := part["text"].(string); ok {
					output = append(output, types.ResponsesItem{
						Type:    "text",
						Content: text,
					})
				}

				if fc, ok := part["functionCall"].(map[string]interface{}); ok {
					name, _ := fc["name"].(string)
					args := fc["args"]

					output = append(output, types.ResponsesItem{
						Type: "function_call",
						Content: map[string]interface{}{
							"name":      name,
							"arguments": args,
						},
					})
				}
			}
		}
	}

	usage := types.ResponsesUsage{}
	if usageMetadata, ok := geminiResp["usageMetadata"].(map[string]interface{}); ok {
		if promptTokens, ok := usageMetadata["promptTokenCount"].(float64); ok {
			usage.PromptTokens = int(promptTokens)
		}
		if candidatesTokens, ok := usageMetadata["candidatesTokenCount"].(float64); ok {
			usage.CompletionTokens = int(candidatesTokens)
		}
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	}

	status := "completed"
	if len(candidates) > 0 {
		candidate, _ := candidates[0].(map[string]interface{})
		finishReason, _ := candidate["finishReason"].(string)
		if strings.Contains(strings.ToLower(finishReason), "error") {
			status = "failed"
		}
	}

	responseID := fmt.Sprintf("resp_%d", getCurrentTimestamp())

	return &types.ResponsesResponse{
		ID:         responseID,
		Model:      model,
		Output:     output,
		Status:     status,
		PreviousID: "",
		Usage:      usage,
	}, nil
}

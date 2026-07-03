package converters

import (
	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/JillVernus/cc-bridge/internal/types"
)

type ResponsesPassthroughConverter struct{}

func (c *ResponsesPassthroughConverter) ToProviderRequest(sess *session.Session, req *types.ResponsesRequest) (interface{}, error) {
	return map[string]interface{}{
		"model":                req.Model,
		"instructions":         req.Instructions,
		"input":                req.Input,
		"previous_response_id": req.PreviousResponseID,
		"store":                req.Store,
		"max_tokens":           req.MaxTokens,
		"temperature":          req.Temperature,
		"top_p":                req.TopP,
		"frequency_penalty":    req.FrequencyPenalty,
		"presence_penalty":     req.PresencePenalty,
		"stream":               req.Stream,
		"stop":                 req.Stop,
		"user":                 req.User,
		"stream_options":       req.StreamOptions,
	}, nil
}

func (c *ResponsesPassthroughConverter) FromProviderResponse(resp map[string]interface{}, sessionID string) (*types.ResponsesResponse, error) {
	id, _ := resp["id"].(string)
	model, _ := resp["model"].(string)
	status, _ := resp["status"].(string)
	previousID, _ := resp["previous_id"].(string)

	output := []types.ResponsesItem{}
	if outputArr, ok := resp["output"].([]interface{}); ok {
		for _, item := range outputArr {
			if itemMap, ok := item.(map[string]interface{}); ok {
				itemType, _ := itemMap["type"].(string)
				role, _ := itemMap["role"].(string)
				content := itemMap["content"]

				output = append(output, types.ResponsesItem{
					Type:    itemType,
					Role:    role,
					Content: content,
				})
			}
		}
	}

	usage := types.ResponsesUsage{}
	if usageMap, ok := resp["usage"].(map[string]interface{}); ok {
		if promptTokens, ok := usageMap["prompt_tokens"].(float64); ok {
			usage.PromptTokens = int(promptTokens)
		}
		if completionTokens, ok := usageMap["completion_tokens"].(float64); ok {
			usage.CompletionTokens = int(completionTokens)
		}
		if totalTokens, ok := usageMap["total_tokens"].(float64); ok {
			usage.TotalTokens = int(totalTokens)
		}
	}

	return &types.ResponsesResponse{
		ID:         id,
		Model:      model,
		Output:     output,
		Status:     status,
		PreviousID: previousID,
		Usage:      usage,
	}, nil
}

func (c *ResponsesPassthroughConverter) GetProviderName() string {
	return "Responses API (Passthrough)"
}

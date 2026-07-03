package converters

import (
	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/JillVernus/cc-bridge/internal/types"
)

type ClaudeConverter struct{}

func (c *ClaudeConverter) ToProviderRequest(sess *session.Session, req *types.ResponsesRequest) (interface{}, error) {
	messages, system, err := ResponsesToClaudeMessages(sess, req.Input, req.Instructions)
	if err != nil {
		return nil, err
	}

	claudeReq := map[string]interface{}{
		"model":    req.Model,
		"messages": messages,
		"stream":   req.Stream,
	}

	if system != "" {
		claudeReq["system"] = system
	}

	if req.MaxTokens > 0 {
		claudeReq["max_tokens"] = req.MaxTokens
	}
	if req.Temperature > 0 {
		claudeReq["temperature"] = req.Temperature
	}
	if req.TopP > 0 {
		claudeReq["top_p"] = req.TopP
	}
	if req.Stop != nil {
		claudeReq["stop_sequences"] = req.Stop
	}

	return claudeReq, nil
}

func (c *ClaudeConverter) FromProviderResponse(resp map[string]interface{}, sessionID string) (*types.ResponsesResponse, error) {
	return ClaudeResponseToResponses(resp, sessionID)
}

func (c *ClaudeConverter) GetProviderName() string {
	return "Claude Messages API"
}

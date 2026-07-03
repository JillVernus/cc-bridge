package providers

import (
	"io"
	"net/http"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/types"
	"github.com/gin-gonic/gin"
)

type Provider interface {
	ConvertToProviderRequest(c *gin.Context, upstream *config.UpstreamConfig, apiKey string) (*http.Request, []byte, error)

	ConvertToClaudeResponse(providerResp *types.ProviderResponse) (*types.ClaudeResponse, error)

	HandleStreamResponse(body io.ReadCloser) (<-chan string, <-chan error, error)
}

func GetProvider(serviceType string) Provider {
	switch serviceType {
	case "openai":
		return &OpenAIProvider{}
	case "openai_chat":
		return &OpenAIChatProvider{}
	case "openaiold":
		return &OpenAIOldProvider{}
	case "gemini":
		return &GeminiProvider{}
	case "claude":
		return &ClaudeProvider{}
	case "responses":
		return &ResponsesUpstreamProvider{}
	default:
		return nil
	}
}

package providers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/converters"
	"github.com/JillVernus/cc-bridge/internal/degradecheck"
	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/JillVernus/cc-bridge/internal/types"
	"github.com/JillVernus/cc-bridge/internal/utils"
	"github.com/gin-gonic/gin"
)

type ResponsesProvider struct {
	SessionManager *session.SessionManager
	// UpstreamSession, when set, is sent in place of the client's session.
	UpstreamSession degradecheck.Session
}

func (p *ResponsesProvider) ConvertToProviderRequest(
	c *gin.Context,
	upstream *config.UpstreamConfig,
	apiKey string,
) (*http.Request, []byte, error) {
	bodyBytes, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read request body: %w", err)
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(bodyBytes))

	var providerReq interface{}
	var model string
	var stream bool

	converter := converters.NewConverter(upstream.ServiceType)

	if _, ok := converter.(*converters.ResponsesPassthroughConverter); ok {
		var reqMap map[string]interface{}
		if err := json.Unmarshal(bodyBytes, &reqMap); err != nil {
			return nil, bodyBytes, fmt.Errorf("failed to parse passthrough request: %w", err)
		}

		if m, ok := reqMap["model"].(string); ok {
			model = config.RedirectModel(m, upstream)
			reqMap["model"] = model
		}
		if s, ok := reqMap["stream"].(bool); ok {
			stream = s
		}
		if config.ShouldIncludeResponsesEncryptedReasoning("responses", upstream.ServiceType, upstream.ResponsesEncryptedReasoningMode) {
			utils.EnsureResponsesEncryptedReasoningInclude(reqMap)
		}

		if p.UpstreamSession != (degradecheck.Session{}) {
			reqMap["prompt_cache_key"] = p.UpstreamSession.CacheKey
		}

		providerReq = reqMap
	} else {
		var responsesReq types.ResponsesRequest
		if err := json.Unmarshal(bodyBytes, &responsesReq); err != nil {
			return nil, bodyBytes, fmt.Errorf("failed to parse Responses request: %w", err)
		}

		sess, err := p.SessionManager.GetOrCreateSession(responsesReq.PreviousResponseID)
		if err != nil {
			return nil, bodyBytes, fmt.Errorf("failed to get session: %w", err)
		}

		responsesReq.Model = config.RedirectModel(responsesReq.Model, upstream)
		model = responsesReq.Model
		stream = responsesReq.Stream

		convertedReq, err := converter.ToProviderRequest(sess, &responsesReq)
		if err != nil {
			return nil, bodyBytes, fmt.Errorf("failed to convert request: %w", err)
		}
		if openaiReq, ok := convertedReq.(map[string]interface{}); ok && stream && upstream.ServiceType == "openai" {
			// The usage chunk is what bills the stream, so it does not depend on the client.
			delete(openaiReq, "stream_options")
			if !upstream.StreamUsageUnsupported {
				openaiReq["stream_options"] = types.StreamOptions{IncludeUsage: true}
			}
		}
		providerReq = convertedReq
	}

	reqBody, err := json.Marshal(providerReq)
	if err != nil {
		return nil, bodyBytes, fmt.Errorf("failed to marshal request body: %w", err)
	}

	targetURL := p.buildTargetURL(upstream, model, stream)
	req, err := http.NewRequest("POST", targetURL, bytes.NewReader(reqBody))
	if err != nil {
		return nil, bodyBytes, err
	}

	req.Header = utils.PrepareUpstreamHeaders(c, req.URL.Host)
	if p.UpstreamSession != (degradecheck.Session{}) {
		req.Header.Set("session-id", p.UpstreamSession.ID)
	}

	req.Header.Del("authorization")
	req.Header.Del("x-api-key")
	req.Header.Del("x-goog-api-key")

	switch upstream.ServiceType {
	case "gemini":
		utils.SetGeminiAuthenticationHeader(req.Header, apiKey)
	default:
		utils.SetAuthenticationHeader(req.Header, apiKey)
	}

	req.Header.Set("Content-Type", "application/json")

	return req, bodyBytes, nil
}

// BuildTargetURL is the exported accessor for buildTargetURL, used by the
// continue-thinking continuation-round opener to rebuild a Responses request
// with the exact same URL logic as round 1.
func (p *ResponsesProvider) BuildTargetURL(upstream *config.UpstreamConfig, model string, stream bool) string {
	return p.buildTargetURL(upstream, model, stream)
}

func (p *ResponsesProvider) buildTargetURL(upstream *config.UpstreamConfig, model string, stream bool) string {
	baseURL := strings.TrimSuffix(upstream.BaseURL, "/")

	if upstream.ServiceType == "gemini" {
		action := "generateContent"
		if stream {
			action = "streamGenerateContent?alt=sse"
		}
		return fmt.Sprintf("%s/models/%s:%s", baseURL, model, action)
	}

	versionPattern := regexp.MustCompile(`/v\d+[a-z]*$`)
	hasVersionSuffix := versionPattern.MatchString(baseURL)

	var endpoint string
	switch upstream.ServiceType {
	case "responses":
		endpoint = "/responses"
	case "claude":
		endpoint = "/messages"
	default:
		endpoint = "/chat/completions"
	}

	if hasVersionSuffix {
		return baseURL + endpoint
	}
	return baseURL + "/v1" + endpoint
}

func (p *ResponsesProvider) ConvertToClaudeResponse(providerResp *types.ProviderResponse) (*types.ClaudeResponse, error) {
	return nil, fmt.Errorf("ResponsesProvider does not support ConvertToClaudeResponse")
}

func (p *ResponsesProvider) ConvertToResponsesResponse(
	providerResp *types.ProviderResponse,
	upstreamType string,
	sessionID string,
) (*types.ResponsesResponse, error) {
	respMap, err := converters.JSONToMap(providerResp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	converter := converters.NewConverter(upstreamType)
	return converter.FromProviderResponse(respMap, sessionID)
}

func (p *ResponsesProvider) HandleStreamResponse(body io.ReadCloser) (<-chan string, <-chan error, error) {
	return nil, nil, fmt.Errorf("Responses provider does not support streaming responses")
}

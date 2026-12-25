package providers

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/types"
	"github.com/JillVernus/cc-bridge/internal/utils"
	"github.com/gin-gonic/gin"
)

type ClaudeProvider struct{}

func truncateForLog(s string, maxChars int) string {
	runes := []rune(s)
	if len(runes) <= maxChars {
		return s
	}
	if maxChars <= 3 {
		return string(runes[:maxChars])
	}
	return string(runes[:maxChars-3]) + "..."
}

func remapClaudeRequestModel(bodyBytes []byte, upstream *config.UpstreamConfig) ([]byte, error) {
	if len(bodyBytes) == 0 || upstream == nil || len(upstream.ModelMapping) == 0 {
		return bodyBytes, nil
	}

	var payload map[string]json.RawMessage
	if err := json.Unmarshal(bodyBytes, &payload); err != nil {
		// Keep passthrough behavior for non-JSON bodies.
		return bodyBytes, nil
	}

	rawModel, ok := payload["model"]
	if !ok {
		return bodyBytes, nil
	}

	var model string
	if err := json.Unmarshal(rawModel, &model); err != nil {
		return bodyBytes, nil
	}

	redirectedModel := config.RedirectModel(model, upstream)
	if redirectedModel == model {
		return bodyBytes, nil
	}
	log.Printf("🔀 [Model Mapping] channel=%q %q → %q",
		upstream.Name, truncateForLog(model, 50), truncateForLog(redirectedModel, 50))

	encodedModel, err := json.Marshal(redirectedModel)
	if err != nil {
		return nil, err
	}
	payload["model"] = encodedModel

	remappedBody, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}

	return remappedBody, nil
}

func (p *ClaudeProvider) ConvertToProviderRequest(c *gin.Context, upstream *config.UpstreamConfig, apiKey string) (*http.Request, []byte, error) {
	var bodyBytes []byte
	var err error

	bodyBytes, err = io.ReadAll(c.Request.Body)
	if err != nil {
		return nil, nil, err
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(bodyBytes))

	bodyBytes, err = remapClaudeRequestModel(bodyBytes, upstream)
	if err != nil {
		return nil, nil, err
	}

	endpoint := strings.TrimPrefix(c.Request.URL.Path, "/v1")
	baseURL := strings.TrimSuffix(upstream.BaseURL, "/")

	versionPattern := regexp.MustCompile(`/v\d+[a-z]*$`)

	var targetURL string
	if versionPattern.MatchString(baseURL) {
		targetURL = baseURL + endpoint
	} else {
		targetURL = baseURL + "/v1" + endpoint
	}

	// Without the parameters getAPIKey accepts a CC-Bridge key in.
	if query := sanitizeQueryString(c.Request.URL.RawQuery); query != "" {
		targetURL += "?" + query
	}

	var req *http.Request
	if len(bodyBytes) > 0 {
		req, err = http.NewRequest(c.Request.Method, targetURL, bytes.NewReader(bodyBytes))
	} else {
		req, err = http.NewRequest(c.Request.Method, targetURL, nil)
	}
	if err != nil {
		return nil, nil, err
	}

	req.Header = utils.PrepareUpstreamHeaders(c, req.URL.Host)
	utils.SetAuthenticationHeader(req.Header, apiKey)
	utils.EnsureCompatibleUserAgent(req.Header, "claude")

	return req, bodyBytes, nil
}

func (p *ClaudeProvider) ConvertToClaudeResponse(providerResp *types.ProviderResponse) (*types.ClaudeResponse, error) {
	var claudeResp types.ClaudeResponse
	if err := json.Unmarshal(providerResp.Body, &claudeResp); err != nil {
		return nil, err
	}
	sanitizeClaudeTextContent(&claudeResp)
	return &claudeResp, nil
}

func sanitizeClaudeTextContent(resp *types.ClaudeResponse) {
	if resp == nil {
		return
	}
	for i := range resp.Content {
		if resp.Content[i].Type == "text" && strings.Contains(resp.Content[i].Text, "<") {
			resp.Content[i].Text = stripRawThinkingTagsFromText(resp.Content[i].Text)
		}
	}
}

func stripRawThinkingTagsFromText(text string) string {
	parser := newOpenAIChatToolifyParser("<<cc-bridge-never-match-thinking-strip>>", true)
	parser.FeedString(text)
	parser.Finish()

	var b strings.Builder
	foundThinking := false
	for _, ev := range parser.ConsumeEvents() {
		switch ev.Type {
		case "text":
			b.WriteString(ev.Content)
		case "thinking":
			foundThinking = true
		}
	}
	if !foundThinking {
		return text
	}
	return strings.TrimSpace(b.String())
}

func (p *ClaudeProvider) HandleStreamResponse(body io.ReadCloser) (<-chan string, <-chan error, error) {
	eventChan := make(chan string, 100)
	errChan := make(chan error, 1)

	go func() {
		defer close(eventChan)
		defer close(errChan)
		defer body.Close()

		// Use Reader.ReadString('\n') instead of Scanner to avoid hard token limits.
		// Some upstream SSE lines (e.g., large signatures / tool args) can exceed scanner caps.
		reader := bufio.NewReaderSize(body, 64*1024)
		toolUseStopEmitted := false
		blockLines := make([]string, 0, 4)

		flushBlock := func() {
			if len(blockLines) == 0 {
				return
			}
			eventChan <- strings.Join(blockLines, "\n") + "\n\n"
			blockLines = blockLines[:0]
		}

		for {
			line, err := reader.ReadString('\n')
			if len(line) == 0 && err == io.EOF {
				break
			}

			trimmed := strings.TrimSpace(strings.TrimRight(line, "\r\n"))
			outLine := ""

			switch {
			case strings.HasPrefix(trimmed, "event:") || strings.HasPrefix(trimmed, "data:"):
				// Standard SSE lines (allow either "data:..." or "data: ...").
				outLine = trimmed
			case trimmed == "":
				// SSE event delimiter.
				flushBlock()
			case json.Valid([]byte(trimmed)):
				// Some upstreams occasionally emit bare JSON lines in stream mode
				// (missing "data:" prefix). Normalize to valid SSE data line.
				outLine = "data: " + trimmed
			default:
				// Ignore non-SSE/non-JSON noise lines to preserve passthrough safety.
				outLine = ""
			}

			if outLine != "" {
				blockLines = append(blockLines, outLine)
				if strings.Contains(outLine, `"stop_reason":"tool_use"`) ||
					strings.Contains(outLine, `"stop_reason": "tool_use"`) {
					toolUseStopEmitted = true
				}
			}

			if err != nil {
				errMsg := err.Error()
				if toolUseStopEmitted && (strings.Contains(errMsg, "broken pipe") ||
					strings.Contains(errMsg, "connection reset") ||
					strings.Contains(errMsg, "EOF")) {
					return
				}
				flushBlock()
				if err != io.EOF {
					errChan <- err
				}
				return
			}
		}

		flushBlock()
	}()

	return eventChan, errChan, nil
}

type OpenAIOldProvider struct {
	OpenAIProvider
}

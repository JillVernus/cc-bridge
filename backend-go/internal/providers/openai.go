package providers

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/types"
	"github.com/JillVernus/cc-bridge/internal/utils"
	"github.com/gin-gonic/gin"
)

type OpenAIProvider struct{}

func (p *OpenAIProvider) ConvertToProviderRequest(c *gin.Context, upstream *config.UpstreamConfig, apiKey string) (*http.Request, []byte, error) {
	originalBodyBytes, err := io.ReadAll(c.Request.Body)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read request body: %w", err)
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(originalBodyBytes))

	var claudeReq types.ClaudeRequest
	if err := json.Unmarshal(originalBodyBytes, &claudeReq); err != nil {
		return nil, originalBodyBytes, fmt.Errorf("failed to parse Claude request body: %w", err)
	}

	openaiReq := &types.OpenAIRequest{
		Model:       config.RedirectModel(claudeReq.Model, upstream),
		Messages:    p.convertMessages(&claudeReq),
		Stream:      claudeReq.Stream,
		Temperature: claudeReq.Temperature,
	}

	if claudeReq.Stream && !upstream.StreamUsageUnsupported {
		// Without it an OpenAI upstream reports no usage for a stream, and there is nothing to bill.
		openaiReq.StreamOptions = &types.StreamOptions{IncludeUsage: true}
	}

	if claudeReq.MaxTokens > 0 {
		openaiReq.MaxCompletionTokens = claudeReq.MaxTokens
	} else {
		openaiReq.MaxCompletionTokens = 65535
	}

	if len(claudeReq.Tools) > 0 {
		openaiReq.Tools = p.convertTools(claudeReq.Tools)
		openaiReq.ToolChoice = "auto"
	}

	reqBodyBytes, err := json.Marshal(openaiReq)
	if err != nil {
		return nil, originalBodyBytes, fmt.Errorf("failed to marshal OpenAI request body: %w", err)
	}

	baseURL := strings.TrimSuffix(upstream.BaseURL, "/")

	versionPattern := regexp.MustCompile(`/v\d+[a-z]*$`)
	hasVersionSuffix := versionPattern.MatchString(baseURL)

	endpoint := "/chat/completions"
	if !hasVersionSuffix {
		endpoint = "/v1" + endpoint
	}
	url := baseURL + endpoint

	req, err := http.NewRequest("POST", url, bytes.NewReader(reqBodyBytes))
	if err != nil {
		return nil, originalBodyBytes, fmt.Errorf("failed to create OpenAI request: %w", err)
	}

	req.Header = utils.PrepareUpstreamHeaders(c, req.URL.Host)
	utils.SetAuthenticationHeader(req.Header, apiKey)

	return req, originalBodyBytes, nil
}

func (p *OpenAIProvider) convertMessages(claudeReq *types.ClaudeRequest) []types.OpenAIMessage {
	messages := []types.OpenAIMessage{}

	if claudeReq.System != nil {
		systemText := extractSystemText(claudeReq.System)
		if systemText != "" {
			messages = append(messages, types.OpenAIMessage{
				Role:    "system",
				Content: systemText,
			})
		}
	}

	for _, msg := range claudeReq.Messages {
		openaiMsg := p.convertMessage(msg)
		messages = append(messages, openaiMsg...)
	}

	return messages
}

func (p *OpenAIProvider) convertMessage(msg types.ClaudeMessage) []types.OpenAIMessage {
	messages := []types.OpenAIMessage{}

	if str, ok := msg.Content.(string); ok {
		if msg.Role != "tool" {
			messages = append(messages, types.OpenAIMessage{
				Role:    normalizeRole(msg.Role),
				Content: str,
			})
		}
		return messages
	}

	contents, ok := msg.Content.([]interface{})
	if !ok {
		return messages
	}

	textContents := []string{}
	toolCalls := []types.OpenAIToolCall{}
	toolResults := []types.OpenAIMessage{}

	for _, c := range contents {
		content, ok := c.(map[string]interface{})
		if !ok {
			continue
		}

		contentType, _ := content["type"].(string)

		switch contentType {
		case "text":
			if text, ok := content["text"].(string); ok {
				textContents = append(textContents, text)
			}

		case "tool_use":
			id, _ := content["id"].(string)
			name, _ := content["name"].(string)
			input := content["input"]

			inputJSON, _ := json.Marshal(input)
			toolCalls = append(toolCalls, types.OpenAIToolCall{
				ID:   id,
				Type: "function",
				Function: types.OpenAIToolCallFunction{
					Name:      name,
					Arguments: string(inputJSON),
				},
			})

		case "tool_result":
			toolUseID, _ := content["tool_use_id"].(string)
			resultContent := content["content"]

			var contentStr string
			if str, ok := resultContent.(string); ok {
				contentStr = str
			} else {
				contentJSON, _ := json.Marshal(resultContent)
				contentStr = string(contentJSON)
			}

			toolResults = append(toolResults, types.OpenAIMessage{
				Role:       "tool",
				ToolCallID: toolUseID,
				Content:    contentStr,
			})
		}
	}

	messages = append(messages, toolResults...)

	if len(textContents) > 0 || len(toolCalls) > 0 {
		role := normalizeRole(msg.Role)
		if role != "tool" {
			openaiMsg := types.OpenAIMessage{
				Role: role,
			}

			if len(textContents) > 0 {
				openaiMsg.Content = strings.Join(textContents, "\n")
			} else {
				openaiMsg.Content = nil
			}

			if len(toolCalls) > 0 {
				openaiMsg.ToolCalls = toolCalls
			}

			messages = append(messages, openaiMsg)
		}
	}

	return messages
}

func (p *OpenAIProvider) convertTools(claudeTools []types.ClaudeTool) []types.OpenAITool {
	tools := []types.OpenAITool{}

	for _, tool := range claudeTools {
		tools = append(tools, types.OpenAITool{
			Type: "function",
			Function: types.OpenAIToolFunction{
				Name:        tool.Name,
				Description: tool.Description,
				Parameters:  cleanJsonSchema(tool.InputSchema),
			},
		})
	}

	return tools
}

func cleanJsonSchema(schema interface{}) interface{} {
	if schema == nil {
		return schema
	}

	if schemaMap, ok := schema.(map[string]interface{}); ok {
		cleaned := make(map[string]interface{})

		for key, value := range schemaMap {
			if key == "$schema" || key == "title" || key == "examples" || key == "additionalProperties" {
				continue
			}
			if key == "format" {
				if schemaType, hasType := schemaMap["type"]; hasType && schemaType == "string" {
					continue
				}
			}
			if key == "properties" || key == "items" {
				cleaned[key] = cleanJsonSchema(value)
			} else if valueMap, isMap := value.(map[string]interface{}); isMap {
				cleaned[key] = cleanJsonSchema(valueMap)
			} else if valueSlice, isSlice := value.([]interface{}); isSlice {
				cleanedSlice := make([]interface{}, len(valueSlice))
				for i, item := range valueSlice {
					cleanedSlice[i] = cleanJsonSchema(item)
				}
				cleaned[key] = cleanedSlice
			} else {
				cleaned[key] = value
			}
		}

		return cleaned
	}

	if schemaSlice, ok := schema.([]interface{}); ok {
		cleaned := make([]interface{}, len(schemaSlice))
		for i, item := range schemaSlice {
			cleaned[i] = cleanJsonSchema(item)
		}
		return cleaned
	}

	return schema
}

func (p *OpenAIProvider) ConvertToClaudeResponse(providerResp *types.ProviderResponse) (*types.ClaudeResponse, error) {
	var openaiResp types.OpenAIResponse
	if err := json.Unmarshal(providerResp.Body, &openaiResp); err != nil {
		return nil, err
	}

	claudeResp := &types.ClaudeResponse{
		ID:      generateID(),
		Type:    "message",
		Role:    "assistant",
		Content: []types.ClaudeContent{},
	}

	if len(openaiResp.Choices) > 0 {
		choice := openaiResp.Choices[0]
		msg := choice.Message

		if str, ok := msg.Content.(string); ok && str != "" {
			claudeResp.Content = append(claudeResp.Content, types.ClaudeContent{
				Type: "text",
				Text: str,
			})
		}

		for _, toolCall := range msg.ToolCalls {
			var input interface{}
			json.Unmarshal([]byte(toolCall.Function.Arguments), &input)

			claudeResp.Content = append(claudeResp.Content, types.ClaudeContent{
				Type:  "tool_use",
				ID:    toolCall.ID,
				Name:  toolCall.Function.Name,
				Input: input,
			})
		}

		if len(msg.ToolCalls) > 0 {
			claudeResp.StopReason = "tool_use"
		} else if choice.FinishReason == "length" {
			claudeResp.StopReason = "max_tokens"
		} else {
			claudeResp.StopReason = "end_turn"
		}
	}

	if openaiResp.Usage != nil {
		claudeResp.Usage = &types.Usage{
			InputTokens:  openaiResp.Usage.PromptTokens,
			OutputTokens: openaiResp.Usage.CompletionTokens,
		}
	}

	return claudeResp, nil
}

// openAIStreamToolBlock tracks one upstream tool call during streaming conversion.
// Block start is deferred until both id and name are known; argument deltas that
// arrive earlier are buffered in pendingArgs.
type openAIStreamToolBlock struct {
	anthropicIndex int
	indexAssigned  bool
	id             string
	name           string
	started        bool
	pendingArgs    strings.Builder
}

// openAIStreamConverter converts upstream OpenAI Chat Completions SSE chunks into
// Anthropic Messages SSE events with a complete lifecycle:
// message_start → content_block_* → message_delta → message_stop.
//
// The message_delta is deferred until stream end ([DONE] or EOF) so that usage
// chunks arriving after finish_reason are included, and duplicate finish_reason
// chunks (sent by some providers) only produce one message_delta.
type openAIStreamConverter struct {
	eventChan chan string

	messageID string
	model     string

	nextContentIndex int
	hasSentStart     bool

	nonToolOpen  bool
	nonToolType  string // "text" | "thinking"
	nonToolIndex int

	toolBlocks     map[int]*openAIStreamToolBlock
	openToolBlocks []int

	hasFinish   bool
	stopReason  string
	latestUsage map[string]interface{}
}

func newOpenAIStreamConverter(eventChan chan string) *openAIStreamConverter {
	return &openAIStreamConverter{
		eventChan:  eventChan,
		toolBlocks: make(map[int]*openAIStreamToolBlock),
	}
}

func (c *openAIStreamConverter) send(event string, payload interface{}) {
	b, _ := json.Marshal(payload)
	c.eventChan <- fmt.Sprintf("event: %s\ndata: %s\n\n", event, b)
}

// EmitError emits an Anthropic-style terminal error event. Success terminal
// events (message_delta/message_stop) must not follow it. The handler's SSE
// error recognition (claudeSSEErrorMessage) treats this as terminal: it
// forwards the event to the client and tears down, so no separate errChan
// signal is needed on these paths.
func (c *openAIStreamConverter) EmitError(message string) {
	c.send("error", map[string]interface{}{
		"type": "error",
		"error": map[string]string{
			"type":    "api_error",
			"message": message,
		},
	})
}

func (c *openAIStreamConverter) observeUsage(usage map[string]interface{}) {
	if usage != nil {
		c.latestUsage = usage
	}
}

func (c *openAIStreamConverter) ensureMessageStart() {
	if c.hasSentStart {
		return
	}
	c.hasSentStart = true

	usage := map[string]int{"input_tokens": 0, "output_tokens": 0}
	if c.latestUsage != nil {
		if v, ok := c.latestUsage["input_tokens"].(int); ok {
			usage["input_tokens"] = v
		}
	}
	message := map[string]interface{}{
		"id":      c.messageID,
		"type":    "message",
		"role":    "assistant",
		"model":   c.model,
		"content": []interface{}{},
		"usage":   usage,
	}
	c.send("message_start", map[string]interface{}{"type": "message_start", "message": message})
}

func (c *openAIStreamConverter) closeNonToolBlock() {
	if !c.nonToolOpen {
		return
	}
	c.send("content_block_stop", map[string]interface{}{"type": "content_block_stop", "index": c.nonToolIndex})
	c.nonToolOpen = false
}

func (c *openAIStreamConverter) ensureNonToolBlock(blockType string) {
	if c.nonToolOpen && c.nonToolType == blockType {
		return
	}
	c.closeNonToolBlock()

	c.nonToolIndex = c.nextContentIndex
	c.nextContentIndex++
	block := map[string]interface{}{"type": blockType}
	if blockType == "text" {
		block["text"] = ""
	} else {
		block["thinking"] = ""
	}
	c.send("content_block_start", map[string]interface{}{
		"type":          "content_block_start",
		"index":         c.nonToolIndex,
		"content_block": block,
	})
	c.nonToolOpen = true
	c.nonToolType = blockType
}

func (c *openAIStreamConverter) emitThinking(text string) {
	if text == "" {
		return
	}
	c.ensureNonToolBlock("thinking")
	c.send("content_block_delta", map[string]interface{}{
		"type":  "content_block_delta",
		"index": c.nonToolIndex,
		"delta": map[string]string{"type": "thinking_delta", "thinking": text},
	})
}

func (c *openAIStreamConverter) emitText(text string) {
	if text == "" {
		return
	}
	c.ensureNonToolBlock("text")
	c.send("content_block_delta", map[string]interface{}{
		"type":  "content_block_delta",
		"index": c.nonToolIndex,
		"delta": map[string]string{"type": "text_delta", "text": text},
	})
}

func (c *openAIStreamConverter) toolBlock(index int) *openAIStreamToolBlock {
	if state, ok := c.toolBlocks[index]; ok {
		return state
	}
	c.toolBlocks[index] = &openAIStreamToolBlock{}
	return c.toolBlocks[index]
}

func (c *openAIStreamConverter) startToolBlock(state *openAIStreamToolBlock) {
	// Assign the Anthropic index at emission time so content_block_start
	// events are strictly ascending regardless of upstream arrival order.
	if !state.indexAssigned {
		state.anthropicIndex = c.nextContentIndex
		c.nextContentIndex++
		state.indexAssigned = true
	}
	state.started = true
	c.send("content_block_start", map[string]interface{}{
		"type":  "content_block_start",
		"index": state.anthropicIndex,
		"content_block": map[string]interface{}{
			"type": "tool_use",
			"id":   state.id,
			"name": state.name,
		},
	})
	c.openToolBlocks = append(c.openToolBlocks, state.anthropicIndex)
}

func (c *openAIStreamConverter) emitInputJSONDelta(index int, partialJSON string) {
	c.send("content_block_delta", map[string]interface{}{
		"type":  "content_block_delta",
		"index": index,
		"delta": map[string]string{"type": "input_json_delta", "partial_json": partialJSON},
	})
}

func (c *openAIStreamConverter) handleDelta(delta map[string]interface{}) {
	// Reasoning models expose thinking as delta.reasoning (OpenRouter/o-series
	// compatible) or delta.reasoning_content (DeepSeek style).
	for _, key := range []string{"reasoning", "reasoning_content"} {
		if s, ok := delta[key].(string); ok {
			c.emitThinking(s)
		}
	}

	if content, ok := delta["content"].(string); ok {
		c.emitText(content)
	} else if parts, ok := delta["content"].([]interface{}); ok {
		for _, part := range parts {
			if m, ok := part.(map[string]interface{}); ok {
				if t, ok := m["text"].(string); ok {
					c.emitText(t)
				}
			}
		}
	}

	toolCalls, ok := delta["tool_calls"].([]interface{})
	if !ok || len(toolCalls) == 0 {
		return
	}
	c.closeNonToolBlock()

	for _, tc := range toolCalls {
		call, ok := tc.(map[string]interface{})
		if !ok {
			continue
		}
		index := 0
		if f, ok := call["index"].(float64); ok {
			index = int(f)
		}
		state := c.toolBlock(index)

		if id, ok := call["id"].(string); ok && id != "" {
			state.id = id
		}
		function, _ := call["function"].(map[string]interface{})
		if function != nil {
			if name, ok := function["name"].(string); ok && name != "" {
				state.name = name
			}
			if args, ok := function["arguments"].(string); ok && args != "" {
				if !state.started && state.id != "" && state.name != "" {
					c.startToolBlock(state)
				}
				if state.started {
					if state.pendingArgs.Len() > 0 {
						args = state.pendingArgs.String() + args
						state.pendingArgs.Reset()
					}
					c.emitInputJSONDelta(state.anthropicIndex, args)
				} else {
					state.pendingArgs.WriteString(args)
				}
			}
		}
	}
}

func mapOpenAIFinishReason(finishReason string) string {
	switch finishReason {
	case "tool_calls", "function_call":
		return "tool_use"
	case "length":
		return "max_tokens"
	default:
		// "stop", "content_filter", and unknown reasons all map to end_turn.
		return "end_turn"
	}
}

func (c *openAIStreamConverter) handleFinishReason(finishReason string) {
	if c.hasFinish {
		// Some providers send multiple finish_reason chunks; only the first counts.
		return
	}
	c.hasFinish = true
	c.stopReason = mapOpenAIFinishReason(finishReason)

	c.closeNonToolBlock()

	// Late-start tool blocks that accumulated arguments before id/name arrived.
	// Collect them in upstream tool-index order, then start each one —
	// startToolBlock assigns Anthropic indexes lazily, so emission order is
	// strictly ascending regardless of upstream arrival order.
	toolIndexes := make([]int, 0, len(c.toolBlocks))
	for index := range c.toolBlocks {
		toolIndexes = append(toolIndexes, index)
	}
	sort.Ints(toolIndexes)
	for _, index := range toolIndexes {
		state := c.toolBlocks[index]
		if state.started {
			continue
		}
		if state.pendingArgs.Len() == 0 && state.id == "" && state.name == "" {
			continue
		}
		if state.id == "" {
			state.id = fmt.Sprintf("tool_call_%d", index)
		}
		if state.name == "" {
			state.name = "unknown_tool"
		}
		c.startToolBlock(state)
		if state.pendingArgs.Len() > 0 {
			c.emitInputJSONDelta(state.anthropicIndex, state.pendingArgs.String())
			state.pendingArgs.Reset()
		}
	}

	if len(c.openToolBlocks) > 0 {
		sort.Ints(c.openToolBlocks)
		for _, index := range c.openToolBlocks {
			c.send("content_block_stop", map[string]interface{}{"type": "content_block_stop", "index": index})
		}
		c.openToolBlocks = nil
	}
}

// Finish flushes the deferred message_delta (with the latest usage) and
// message_stop. If no finish_reason was ever seen, the stream is left
// unterminated rather than fabricated as a successful completion.
func (c *openAIStreamConverter) Finish() {
	if !c.hasFinish {
		return
	}

	usage := c.latestUsage
	if usage == nil {
		usage = map[string]interface{}{"input_tokens": 0, "output_tokens": 0}
	}
	c.send("message_delta", map[string]interface{}{
		"type":  "message_delta",
		"delta": map[string]interface{}{"stop_reason": c.stopReason, "stop_sequence": nil},
		"usage": usage,
	})
	c.send("message_stop", map[string]interface{}{"type": "message_stop"})
}

// buildAnthropicUsageJSON maps an OpenAI usage object to Anthropic token buckets.
// OpenAI prompt_tokens includes cached tokens; Anthropic input_tokens excludes
// them, so cache_read/cache_creation are subtracted from the fresh-input count.
func buildAnthropicUsageJSON(usageMap map[string]interface{}) map[string]interface{} {
	if usageMap == nil {
		return nil
	}
	promptTokens := getIntFromAny(usageMap["prompt_tokens"])
	completionTokens := getIntFromAny(usageMap["completion_tokens"])

	cached := getIntFromAny(usageMap["cache_read_input_tokens"])
	cacheCreation := getIntFromAny(usageMap["cache_creation_input_tokens"])
	if details, ok := usageMap["prompt_tokens_details"].(map[string]interface{}); ok {
		if cached == 0 {
			cached = getIntFromAny(details["cached_tokens"])
		}
		if cacheCreation == 0 {
			cacheCreation = getIntFromAny(details["cache_write_tokens"])
		}
	}

	inputTokens := promptTokens - cached - cacheCreation
	if inputTokens < 0 {
		inputTokens = 0
	}

	usage := map[string]interface{}{
		"input_tokens":  inputTokens,
		"output_tokens": completionTokens,
	}
	if cached > 0 {
		usage["cache_read_input_tokens"] = cached
	}
	if cacheCreation > 0 {
		usage["cache_creation_input_tokens"] = cacheCreation
	}
	return usage
}

// formatUpstreamError extracts a human-readable message from an OpenAI-style
// error payload: {"error": {"message": "...", "type": "..."}} or a plain string.
func formatUpstreamError(errObj interface{}) string {
	switch v := errObj.(type) {
	case map[string]interface{}:
		if msg, ok := v["message"].(string); ok && msg != "" {
			return msg
		}
		if typ, ok := v["type"].(string); ok && typ != "" {
			return typ
		}
	case string:
		if v != "" {
			return v
		}
	}
	return fmt.Sprintf("upstream error: %v", errObj)
}

func (p *OpenAIProvider) HandleStreamResponse(body io.ReadCloser) (<-chan string, <-chan error, error) {
	eventChan := make(chan string, 100)
	errChan := make(chan error, 1)

	go func() {
		defer close(eventChan)
		defer close(errChan)
		defer body.Close()

		converter := newOpenAIStreamConverter(eventChan)

		scanner := bufio.NewScanner(body)
		// Increase max line size to avoid breaking on large SSE chunks (default is ~64KB).
		const maxCapacity = 4 * 1024 * 1024 // 4MB
		buf := make([]byte, 0, 64*1024)     // initial 64KB
		scanner.Buffer(buf, maxCapacity)

		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" || !strings.HasPrefix(line, "data:") {
				continue
			}
			payload := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
			if payload == "[DONE]" {
				break
			}

			var chunk map[string]interface{}
			if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
				continue
			}

			if errObjAny, ok := chunk["error"]; ok {
				// Emit only the in-band Anthropic error event; the handler
				// recognizes it, forwards it to the client, and tears down.
				converter.EmitError(formatUpstreamError(errObjAny))
				return
			}

			if id, ok := chunk["id"].(string); ok && id != "" && converter.messageID == "" {
				converter.messageID = id
			}
			if model, ok := chunk["model"].(string); ok && model != "" && converter.model == "" {
				converter.model = model
			}
			if usageMap, ok := chunk["usage"].(map[string]interface{}); ok {
				converter.observeUsage(buildAnthropicUsageJSON(usageMap))
			}

			choices, ok := chunk["choices"].([]interface{})
			if !ok || len(choices) == 0 {
				continue
			}
			choice, ok := choices[0].(map[string]interface{})
			if !ok {
				continue
			}

			converter.ensureMessageStart()

			if delta, ok := choice["delta"].(map[string]interface{}); ok {
				converter.handleDelta(delta)
			}

			if finishReason, ok := choice["finish_reason"].(string); ok && finishReason != "" {
				converter.handleFinishReason(finishReason)
			}
		}

		if err := scanner.Err(); err != nil {
			// In-band error event drives teardown, matching the upstream-error
			// and truncated-EOF paths; no separate errChan signal.
			converter.EmitError(fmt.Sprintf("stream error: %v", err))
			return
		}

		// EOF without finish_reason: the upstream stream was truncated. Do not
		// fabricate success terminals; surface the incompleteness in-band.
		if !converter.hasFinish {
			converter.EmitError("upstream stream ended without finish_reason")
			return
		}

		converter.Finish()
	}()

	return eventChan, errChan, nil
}

func processToolUsePart(id, name string, input interface{}, index int) []string {
	events := []string{}

	// content_block_start
	startEvent := map[string]interface{}{
		"type":  "content_block_start",
		"index": index,
		"content_block": map[string]interface{}{
			"type": "tool_use",
			"id":   id,
			"name": name,
		},
	}
	startJSON, _ := json.Marshal(startEvent)
	events = append(events, fmt.Sprintf("event: content_block_start\ndata: %s\n\n", startJSON))

	// content_block_delta
	inputJSON, _ := json.Marshal(input)
	deltaEvent := map[string]interface{}{
		"type":  "content_block_delta",
		"index": index,
		"delta": map[string]string{
			"type":         "input_json_delta",
			"partial_json": string(inputJSON),
		},
	}
	deltaJSON, _ := json.Marshal(deltaEvent)
	events = append(events, fmt.Sprintf("event: content_block_delta\ndata: %s\n\n", deltaJSON))

	// content_block_stop
	stopEvent := map[string]interface{}{
		"type":  "content_block_stop",
		"index": index,
	}
	stopJSON, _ := json.Marshal(stopEvent)
	events = append(events, fmt.Sprintf("event: content_block_stop\ndata: %s\n\n", stopJSON))

	return events
}

func extractSystemText(system interface{}) string {
	if str, ok := system.(string); ok {
		return str
	}

	arr, ok := system.([]interface{})
	if !ok {
		return ""
	}

	parts := []string{}
	for _, item := range arr {
		obj, ok := item.(map[string]interface{})
		if !ok {
			continue
		}

		if obj["type"] == "text" {
			if text, ok := obj["text"].(string); ok {
				parts = append(parts, text)
			}
		}
	}

	return strings.Join(parts, "\n")
}

func normalizeRole(role string) string {
	role = strings.ToLower(role)
	switch role {
	case "user", "assistant", "system", "tool":
		return role
	default:
		return "user"
	}
}

func generateID() string {
	return fmt.Sprintf("msg_%d", time.Now().UnixNano())
}

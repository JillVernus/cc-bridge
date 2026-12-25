package utils

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"
)

type StreamSynthesizer struct {
	serviceType         string
	requestModel        string
	synthesizedContent  strings.Builder
	toolCallAccumulator map[int]*ToolCall
	parseFailed         bool

	responsesText map[int]*strings.Builder

	// Usage tracking for request logging
	inputTokens              int
	outputTokens             int
	cacheCreationInputTokens int
	cacheReadInputTokens     int
	totalTokens              int
	model                    string
}

type ToolCall struct {
	ID        string
	Name      string
	Arguments string
}

// StreamUsage represents usage data extracted from streaming response
type StreamUsage struct {
	InputTokens              int    `json:"inputTokens"`
	OutputTokens             int    `json:"outputTokens"`
	CacheCreationInputTokens int    `json:"cacheCreationInputTokens"`
	CacheReadInputTokens     int    `json:"cacheReadInputTokens"`
	TotalTokens              int    `json:"totalTokens"`
	Model                    string `json:"model"`
}

func NewStreamSynthesizer(serviceType string) *StreamSynthesizer {
	return &StreamSynthesizer{
		serviceType:         serviceType,
		toolCallAccumulator: make(map[int]*ToolCall),
		responsesText:       make(map[int]*strings.Builder),
	}
}

func NewStreamSynthesizerForModel(serviceType, requestModel string) *StreamSynthesizer {
	s := NewStreamSynthesizer(serviceType)
	s.requestModel = strings.TrimSpace(requestModel)
	return s
}

func (s *StreamSynthesizer) ProcessLine(line string) {
	trimmedLine := strings.TrimSpace(line)
	if trimmedLine == "" {
		return
	}

	dataRegex := regexp.MustCompile(`^data:\s*(.*)$`)
	matches := dataRegex.FindStringSubmatch(trimmedLine)
	if len(matches) < 2 {
		return
	}

	jsonStr := strings.TrimSpace(matches[1])
	if jsonStr == "[DONE]" || jsonStr == "" {
		return
	}

	var data map[string]interface{}
	if err := json.Unmarshal([]byte(jsonStr), &data); err != nil {
		if !s.parseFailed {
			s.parseFailed = true
			s.synthesizedContent.WriteString("\n[Warning: partial JSON was repaired]")
		}
		return
	}

	if s.parseFailed {
		s.parseFailed = false
	}

	switch s.serviceType {
	case "gemini":
		s.processGemini(data)
	case "openai", "openaiold":
		s.processOpenAI(data)
	case "claude", "openai_chat":
		s.processClaude(data)
	case "responses", "openai-oauth":
		typeStr, _ := data["type"].(string)
		if strings.HasPrefix(typeStr, "response.") {
			s.processResponses(data)
		} else {
			// Messages endpoint converts Responses streams into Claude SSE events.
			// Fallback to Claude parser so request logs still capture usage/model.
			s.processClaude(data)
		}
	case "auto":
		s.processAuto(data)
	}
}

func (s *StreamSynthesizer) processAuto(data map[string]interface{}) {
	typeStr, _ := data["type"].(string)

	switch {
	case strings.HasPrefix(typeStr, "response."):
		s.processResponses(data)
	case typeStr == "message_start" || typeStr == "message_delta" || typeStr == "content_block_start" || typeStr == "content_block_delta":
		s.processClaude(data)
	case data["choices"] != nil:
		s.processOpenAI(data)
	case data["candidates"] != nil || data["usageMetadata"] != nil || data["cpaUsageMetadata"] != nil || data["modelVersion"] != nil:
		s.processGemini(data)
	default:
		// Best effort fallback for Claude-style converted events on unknown paths.
		s.processClaude(data)
	}
}

func (s *StreamSynthesizer) processResponses(data map[string]interface{}) {
	typeStr, _ := data["type"].(string)

	if model, ok := data["model"].(string); ok && model != "" {
		s.model = model
	}
	if usage, ok := data["usage"].(map[string]interface{}); ok {
		s.extractResponsesUsage(usage)
	}
	if respObj, ok := data["response"].(map[string]interface{}); ok {
		if model, ok := respObj["model"].(string); ok && model != "" {
			s.model = model
		}
		if usage, ok := respObj["usage"].(map[string]interface{}); ok {
			s.extractResponsesUsage(usage)
		}
	}

	getBuilder := func(index int) *strings.Builder {
		if s.responsesText[index] == nil {
			s.responsesText[index] = &strings.Builder{}
		}
		return s.responsesText[index]
	}

	getIndex := func() int {
		if idx, ok := data["output_index"].(float64); ok {
			return int(idx)
		}
		return 0
	}

	switch typeStr {
	case "response.output_text.delta":
		if delta, ok := data["delta"].(string); ok {
			builder := getBuilder(getIndex())
			builder.WriteString(delta)
		}
	case "response.output_text.done":
		builder := getBuilder(getIndex())
		if text, ok := data["text"].(string); ok && text != "" {
			builder.Reset()
			builder.WriteString(text)
		}
	case "response.completed", "response.done", "response.incomplete":
		if respObj, ok := data["response"].(map[string]interface{}); ok {
			if outputArr, ok := respObj["output"].([]interface{}); ok {
				for i, item := range outputArr {
					itemMap, ok := item.(map[string]interface{})
					if !ok {
						continue
					}
					if itemMap["type"] != "message" {
						continue
					}
					contentArr, ok := itemMap["content"].([]interface{})
					if !ok {
						continue
					}
					for _, c := range contentArr {
						cm, ok := c.(map[string]interface{})
						if !ok {
							continue
						}
						if cm["type"] != "output_text" {
							continue
						}
						if text, ok := cm["text"].(string); ok && text != "" {
							builder := getBuilder(i)
							builder.Reset()
							builder.WriteString(text)
							break
						}
					}
				}
			}
		}
	case "response.output_item.added":
		if item, ok := data["item"].(map[string]interface{}); ok {
			if itemType, _ := item["type"].(string); itemType == "function_call" {
				index := getIndex()
				if s.toolCallAccumulator[index] == nil {
					s.toolCallAccumulator[index] = &ToolCall{}
				}
				acc := s.toolCallAccumulator[index]
				if id, ok := item["id"].(string); ok && id != "" {
					acc.ID = id
				}
				if name, ok := item["name"].(string); ok && name != "" {
					acc.Name = name
				}
			}
		}
	case "response.function_call_arguments.delta":
		index := getIndex()
		if s.toolCallAccumulator[index] == nil {
			s.toolCallAccumulator[index] = &ToolCall{}
		}
		acc := s.toolCallAccumulator[index]
		if id, ok := data["item_id"].(string); ok && id != "" {
			acc.ID = id
		}
		if delta, ok := data["delta"].(string); ok {
			acc.Arguments += delta
		}
	case "response.function_call_arguments.done":
		index := getIndex()
		if s.toolCallAccumulator[index] == nil {
			s.toolCallAccumulator[index] = &ToolCall{}
		}
		acc := s.toolCallAccumulator[index]
		if id, ok := data["item_id"].(string); ok && id != "" {
			acc.ID = id
		}
		if args, ok := data["arguments"].(string); ok && args != "" {
			acc.Arguments = args
		}
		if item, ok := data["item"].(map[string]interface{}); ok {
			if name, ok := item["name"].(string); ok && name != "" {
				acc.Name = name
			}
		}
	}
}

func (s *StreamSynthesizer) processGemini(data map[string]interface{}) {
	// Antigravity wraps each Gemini event in a response envelope.
	if response, ok := data["response"].(map[string]interface{}); ok {
		data = response
	}
	if model, ok := data["modelVersion"].(string); ok && model != "" {
		s.model = model
	}
	usage, ok := data["usageMetadata"].(map[string]interface{})
	if !ok {
		usage, _ = data["cpaUsageMetadata"].(map[string]interface{})
	}
	if usage != nil {
		prompt, _ := parseIntFromAny(usage["promptTokenCount"])
		cached, _ := parseIntFromAny(usage["cachedContentTokenCount"])
		toolPrompt, _ := parseIntFromAny(usage["toolUsePromptTokenCount"])
		candidates, _ := parseIntFromAny(usage["candidatesTokenCount"])
		thoughts, _ := parseIntFromAny(usage["thoughtsTokenCount"])
		// Usage snapshots are cumulative; cache reads are included in the prompt count.
		s.inputTokens = prompt - cached + toolPrompt
		s.cacheReadInputTokens = cached
		s.outputTokens = candidates + thoughts
		s.totalTokens, _ = parseIntFromAny(usage["totalTokenCount"])
	}

	candidates, ok := data["candidates"].([]interface{})
	if !ok || len(candidates) == 0 {
		return
	}

	candidate, ok := candidates[0].(map[string]interface{})
	if !ok {
		return
	}

	content, ok := candidate["content"].(map[string]interface{})
	if !ok {
		return
	}

	parts, ok := content["parts"].([]interface{})
	if !ok {
		return
	}

	for _, part := range parts {
		partMap, ok := part.(map[string]interface{})
		if !ok {
			continue
		}

		if text, ok := partMap["text"].(string); ok {
			s.synthesizedContent.WriteString(text)
		}

		if functionCall, ok := partMap["functionCall"].(map[string]interface{}); ok {
			name, _ := functionCall["name"].(string)
			args, _ := functionCall["args"]
			argsJSON, _ := json.Marshal(args)
			s.synthesizedContent.WriteString("\nTool Call: ")
			s.synthesizedContent.WriteString(name)
			s.synthesizedContent.WriteString("(")
			s.synthesizedContent.Write(argsJSON)
			s.synthesizedContent.WriteString(")")
		}
	}
}

func (s *StreamSynthesizer) processOpenAI(data map[string]interface{}) {
	if model, ok := data["model"].(string); ok && model != "" {
		s.model = model
	}
	if usage, ok := data["usage"].(map[string]interface{}); ok {
		s.extractResponsesUsage(usage)
	}

	choices, ok := data["choices"].([]interface{})
	if !ok || len(choices) == 0 {
		return
	}

	choice, ok := choices[0].(map[string]interface{})
	if !ok {
		return
	}

	delta, ok := choice["delta"].(map[string]interface{})
	if !ok {
		return
	}

	if content, ok := delta["content"].(string); ok {
		s.synthesizedContent.WriteString(content)
	}

	if toolCalls, ok := delta["tool_calls"].([]interface{}); ok {
		for _, tc := range toolCalls {
			toolCallMap, ok := tc.(map[string]interface{})
			if !ok {
				continue
			}

			index := 0
			if idx, ok := toolCallMap["index"].(float64); ok {
				index = int(idx)
			}

			if s.toolCallAccumulator[index] == nil {
				s.toolCallAccumulator[index] = &ToolCall{}
			}

			accumulated := s.toolCallAccumulator[index]

			if id, ok := toolCallMap["id"].(string); ok {
				accumulated.ID = id
			}

			if function, ok := toolCallMap["function"].(map[string]interface{}); ok {
				if name, ok := function["name"].(string); ok {
					accumulated.Name = name
				}
				if args, ok := function["arguments"].(string); ok {
					accumulated.Arguments += args
				}
			}
		}
	}
}

func (s *StreamSynthesizer) processClaude(data map[string]interface{}) {
	eventType, _ := data["type"].(string)

	switch eventType {
	case "message_start":
		// Extract initial usage and model from message_start event
		if message, ok := data["message"].(map[string]interface{}); ok {
			// Extract model
			if model, ok := message["model"].(string); ok {
				s.model = model
			}
			// Extract usage
			if usage, ok := message["usage"].(map[string]interface{}); ok {
				s.extractClaudeUsage(usage)
			}
		}

	case "message_delta":
		// Extract final usage from message_delta event (contains final output_tokens)
		if usage, ok := data["usage"].(map[string]interface{}); ok {
			s.extractClaudeUsage(usage)
		}

	case "content_block_delta":
		delta, ok := data["delta"].(map[string]interface{})
		if !ok {
			return
		}

		deltaType, _ := delta["type"].(string)

		if deltaType == "text_delta" {
			if text, ok := delta["text"].(string); ok {
				s.synthesizedContent.WriteString(text)
			}
		} else if deltaType == "input_json_delta" {
			if partialJSON, ok := delta["partial_json"].(string); ok {
				blockIndex := 0
				if idx, ok := data["index"].(float64); ok {
					blockIndex = int(idx)
				}

				if s.toolCallAccumulator[blockIndex] == nil {
					s.toolCallAccumulator[blockIndex] = &ToolCall{}
				}

				accumulated := s.toolCallAccumulator[blockIndex]
				accumulated.Arguments += partialJSON
			}
		}

	case "content_block_start":
		contentBlock, ok := data["content_block"].(map[string]interface{})
		if !ok {
			return
		}

		if contentBlock["type"] == "tool_use" {
			blockIndex := 0
			if idx, ok := data["index"].(float64); ok {
				blockIndex = int(idx)
			}

			if s.toolCallAccumulator[blockIndex] == nil {
				s.toolCallAccumulator[blockIndex] = &ToolCall{}
			}

			accumulated := s.toolCallAccumulator[blockIndex]

			if id, ok := contentBlock["id"].(string); ok {
				accumulated.ID = id
			}
			if name, ok := contentBlock["name"].(string); ok {
				accumulated.Name = name
			}
		}
	}
}

// extractClaudeUsage extracts usage data from Claude API response
func (s *StreamSynthesizer) extractClaudeUsage(usage map[string]interface{}) {
	// Only update inputTokens if the new value is > 0 (some providers send 0 in message_delta)
	if inputTokens, ok := usage["input_tokens"].(float64); ok && int(inputTokens) > 0 {
		s.inputTokens = int(inputTokens)
	}
	if outputTokens, ok := usage["output_tokens"].(float64); ok {
		s.outputTokens = int(outputTokens)
	}
	// Only update cache tokens if the new value is > 0
	if cacheCreation, ok := usage["cache_creation_input_tokens"].(float64); ok && int(cacheCreation) > 0 {
		s.cacheCreationInputTokens = int(cacheCreation)
	}
	if cacheRead, ok := usage["cache_read_input_tokens"].(float64); ok && int(cacheRead) > 0 {
		s.cacheReadInputTokens = int(cacheRead)
	}
	// Extract total_tokens if provided (some providers include this directly)
	if totalTokens, ok := usage["total_tokens"].(float64); ok && int(totalTokens) > 0 {
		s.totalTokens = int(totalTokens)
	}
}

func parseIntFromAny(v interface{}) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case float32:
		return int(n), true
	case int:
		return n, true
	case int32:
		return int(n), true
	case int64:
		return int(n), true
	case uint:
		return int(n), true
	case uint32:
		return int(n), true
	case uint64:
		return int(n), true
	default:
		return 0, false
	}
}

// extractResponsesUsage extracts usage from Responses/OpenAI-OAuth stream payloads.
// input_tokens in Responses includes cache reads and GPT-5.6 cache writes.
func (s *StreamSynthesizer) extractResponsesUsage(usage map[string]interface{}) {
	rawInputTokens, hasInput := parseIntFromAny(usage["input_tokens"])
	if !hasInput {
		rawInputTokens, hasInput = parseIntFromAny(usage["prompt_tokens"])
	}

	outputTokens, hasOutput := parseIntFromAny(usage["output_tokens"])
	if !hasOutput {
		outputTokens, hasOutput = parseIntFromAny(usage["completion_tokens"])
	}

	cacheReadTokens, hasCacheRead := parseIntFromAny(usage["cache_read_input_tokens"])
	cacheWriteTokens := 0
	hasCacheWrite := false
	if details, ok := usage["input_tokens_details"].(map[string]interface{}); ok {
		if cachedTokens, ok := parseIntFromAny(details["cached_tokens"]); ok {
			cacheReadTokens = cachedTokens
			hasCacheRead = true
		}
		if writtenTokens, ok := parseIntFromAny(details["cache_write_tokens"]); ok {
			cacheWriteTokens = writtenTokens
			hasCacheWrite = true
		}
	}
	if details, ok := usage["prompt_tokens_details"].(map[string]interface{}); ok {
		if cachedTokens, ok := parseIntFromAny(details["cached_tokens"]); ok {
			cacheReadTokens = cachedTokens
			hasCacheRead = true
		}
		if writtenTokens, ok := parseIntFromAny(details["cache_write_tokens"]); ok {
			cacheWriteTokens = writtenTokens
			hasCacheWrite = true
		}
	}

	cacheCreationTokens, hasCacheCreation := parseIntFromAny(usage["cache_creation_input_tokens"])
	tokens := NormalizeOpenAIInputTokens(rawInputTokens, cacheReadTokens, cacheWriteTokens, s.model, s.requestModel)

	if hasInput {
		s.inputTokens = tokens.InputTokens
	}

	if hasOutput {
		s.outputTokens = outputTokens
	}
	if hasCacheCreation && cacheCreationTokens > 0 {
		s.cacheCreationInputTokens = cacheCreationTokens
	}
	if hasCacheWrite {
		s.cacheCreationInputTokens = tokens.CacheCreationInputTokens
	}
	if hasCacheRead && tokens.CacheReadInputTokens > 0 {
		s.cacheReadInputTokens = tokens.CacheReadInputTokens
	}

	if totalTokens, ok := parseIntFromAny(usage["total_tokens"]); ok {
		s.totalTokens = totalTokens
	} else if hasInput || hasOutput || hasCacheCreation || hasCacheRead {
		s.totalTokens = s.inputTokens + s.outputTokens + s.cacheCreationInputTokens + s.cacheReadInputTokens
	}
}

func (s *StreamSynthesizer) GetSynthesizedContent() string {
	var result string

	if (s.serviceType == "responses" || s.serviceType == "openai-oauth") && len(s.responsesText) > 0 {
		var builder strings.Builder
		keys := make([]int, 0, len(s.responsesText))
		for k := range s.responsesText {
			keys = append(keys, k)
		}
		sort.Ints(keys)

		for i, k := range keys {
			text := s.responsesText[k].String()
			if text == "" {
				continue
			}
			if i > 0 && builder.Len() > 0 {
				builder.WriteString("\n")
			}
			builder.WriteString(text)
		}
		result = builder.String()
	} else {
		result = s.synthesizedContent.String()
	}

	if len(s.toolCallAccumulator) > 0 {
		var toolCallsBuilder strings.Builder
		for index, tool := range s.toolCallAccumulator {
			args := tool.Arguments
			if args == "" {
				args = "{}"
			}

			name := tool.Name
			if name == "" {
				name = "unknown_function"
			}

			id := tool.ID
			if id == "" {
				id = "tool_" + string(rune(index))
			}

			toolCallsBuilder.WriteString("\nTool Call: ")
			toolCallsBuilder.WriteString(name)
			toolCallsBuilder.WriteString("(")

			var parsedArgs interface{}
			if err := json.Unmarshal([]byte(args), &parsedArgs); err == nil {
				prettyArgs, _ := json.Marshal(parsedArgs)
				toolCallsBuilder.Write(prettyArgs)
			} else {
				toolCallsBuilder.WriteString(args)
			}

			toolCallsBuilder.WriteString(") [ID: ")
			toolCallsBuilder.WriteString(id)
			toolCallsBuilder.WriteString("]")
		}

		result += toolCallsBuilder.String()
	}

	return result
}

func (s *StreamSynthesizer) IsParseFailed() bool {
	return s.parseFailed
}

func (s *StreamSynthesizer) HasToolCalls() bool {
	return len(s.toolCallAccumulator) > 0
}

// GetUsage returns the usage data extracted from the stream
func (s *StreamSynthesizer) GetUsage() *StreamUsage {
	return &StreamUsage{
		InputTokens:              s.inputTokens,
		OutputTokens:             s.outputTokens,
		CacheCreationInputTokens: s.cacheCreationInputTokens,
		CacheReadInputTokens:     s.cacheReadInputTokens,
		TotalTokens:              s.totalTokens,
		Model:                    s.model,
	}
}

// GetModel returns the model name extracted from the stream
func (s *StreamSynthesizer) GetModel() string {
	return s.model
}

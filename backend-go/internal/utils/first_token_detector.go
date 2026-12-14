package utils

import (
	"encoding/json"
	"regexp"
	"strings"
)

// FirstTokenProtocol identifies the stream protocol/parser strategy.
type FirstTokenProtocol string

const (
	FirstTokenProtocolClaudeSSE     FirstTokenProtocol = "claude_sse"
	FirstTokenProtocolOpenAIChatSSE FirstTokenProtocol = "openai_chat_sse"
	FirstTokenProtocolResponsesSSE  FirstTokenProtocol = "responses_sse"
	FirstTokenProtocolGeminiRaw     FirstTokenProtocol = "gemini_raw"
)

var (
	geminiTextRegex                = regexp.MustCompile(`"text"\s*:\s*"((?:[^"\\]|\\.)+)(?:"|$)`)
	geminiFunctionCallNameRegex    = regexp.MustCompile(`"(?:functionCall|function_call)"\s*:\s*\{[^{}]*"name"\s*:\s*"((?:[^"\\]|\\.)+)(?:"|$)`)
	geminiFunctionCallArgsRegex    = regexp.MustCompile(`"(?:functionCall|function_call)"\s*:\s*\{[^{}]*"args"\s*:\s*\{\s*"`)
	geminiFunctionCallPartialRegex = regexp.MustCompile(`"(?:functionCall|function_call)"\s*:\s*\{[^{}]*"(?:partialArgs|partial_args)"\s*:\s*\[\s*\{`)
	geminiExecutableCodeRegex      = regexp.MustCompile(`"(?:executableCode|executable_code)"\s*:\s*\{[^{}]*"code"\s*:\s*"((?:[^"\\]|\\.)+)(?:"|$)`)
	geminiCodeExecResultRegex      = regexp.MustCompile(`"(?:codeExecutionResult|code_execution_result)"\s*:\s*\{[^{}]*"(?:output|outcome)"\s*:\s*"((?:[^"\\]|\\.)+)(?:"|$)`)
	geminiInlineDataRegex          = regexp.MustCompile(`"(?:inlineData|inline_data)"\s*:\s*\{[^{}]*"data"\s*:\s*"((?:[^"\\]|\\.)+)(?:"|$)`)
	geminiFileDataRegex            = regexp.MustCompile(`"(?:fileData|file_data)"\s*:\s*\{[^{}]*"(?:fileUri|file_uri)"\s*:\s*"((?:[^"\\]|\\.)+)(?:"|$)`)
)

// FirstTokenDetector detects whether a stream has produced its first token.
//
// Memory safety:
// - Uses a bounded sliding buffer for ObserveBytes.
// - Stops parsing as soon as the first token is detected.
type FirstTokenDetector struct {
	protocol     FirstTokenProtocol
	lastEvent    string
	detected     bool
	pending      string
	rawPending   string
	maxBufferLen int
}

func NewFirstTokenDetector(protocol FirstTokenProtocol) *FirstTokenDetector {
	return &FirstTokenDetector{
		protocol:     protocol,
		maxBufferLen: 4096,
	}
}

func (d *FirstTokenDetector) Done() bool {
	return d.detected
}

// ObserveLine inspects one logical stream line.
func (d *FirstTokenDetector) ObserveLine(line string) bool {
	if d.detected {
		return false
	}

	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return false
	}

	if strings.HasPrefix(trimmed, "event:") {
		d.lastEvent = strings.TrimSpace(strings.TrimPrefix(trimmed, "event:"))
		return false
	}

	if strings.HasPrefix(trimmed, "data:") {
		payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
		if payload == "" || payload == "[DONE]" {
			return false
		}
		return d.observePayload(payload)
	}

	if d.protocol == FirstTokenProtocolGeminiRaw {
		if d.detectGeminiOutput(trimmed) {
			d.detected = true
			return true
		}
		return false
	}

	return false
}

// ObserveChunk inspects a chunk that may contain multiple lines/events.
func (d *FirstTokenDetector) ObserveChunk(chunk string) bool {
	if d.detected {
		return false
	}
	if chunk == "" {
		return false
	}

	hasSSELine := false
	for _, line := range strings.Split(chunk, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "data:") || strings.HasPrefix(trimmed, "event:") {
			hasSSELine = true
		}
		if d.ObserveLine(line) {
			return true
		}
	}

	if d.protocol == FirstTokenProtocolGeminiRaw && !hasSSELine {
		if d.detectGeminiOutput(chunk) {
			d.detected = true
			return true
		}
	}

	return false
}

// ObserveBytes inspects raw stream bytes with a bounded sliding window.
func (d *FirstTokenDetector) ObserveBytes(data []byte) bool {
	if d.detected {
		return false
	}
	if len(data) == 0 {
		return false
	}

	d.pending += string(data)

	for {
		idx := strings.IndexByte(d.pending, '\n')
		if idx < 0 {
			break
		}
		line := strings.TrimRight(d.pending[:idx], "\r")
		d.pending = d.pending[idx+1:]
		if d.ObserveLine(line) {
			d.pending = ""
			d.rawPending = ""
			return true
		}
		if d.protocol == FirstTokenProtocolGeminiRaw {
			trimmed := strings.TrimSpace(line)
			if trimmed != "" && !strings.HasPrefix(trimmed, "data:") && !strings.HasPrefix(trimmed, "event:") {
				d.rawPending += line + "\n"
				if d.detectGeminiOutput(d.rawPending) {
					d.detected = true
					d.pending = ""
					d.rawPending = ""
					return true
				}
				if len(d.rawPending) > d.maxBufferLen {
					d.rawPending = d.rawPending[len(d.rawPending)-d.maxBufferLen:]
				}
			}
		}
	}

	if d.protocol == FirstTokenProtocolGeminiRaw && d.pending != "" {
		trimmed := strings.TrimSpace(d.pending)
		if strings.HasPrefix(trimmed, "data:") {
			// Inspect an oversized incomplete SSE data line before truncating its head so
			// large inlineData/functionCall chunks split across reads are not lost.
			if len(d.pending) > d.maxBufferLen {
				payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
				if payload != "" && payload != "[DONE]" && d.detectGeminiOutput(payload) {
					d.detected = true
					d.pending = ""
					d.rawPending = ""
					return true
				}
			}
		} else if !strings.HasPrefix(trimmed, "event:") {
			if d.detectGeminiOutput(d.rawPending + d.pending) {
				d.detected = true
				d.pending = ""
				d.rawPending = ""
				return true
			}
		}
	}

	if len(d.pending) > d.maxBufferLen {
		d.pending = d.pending[len(d.pending)-d.maxBufferLen:]
	}
	return false
}

func (d *FirstTokenDetector) observePayload(payload string) bool {
	switch d.protocol {
	case FirstTokenProtocolClaudeSSE:
		if d.detectClaudeStreamOutput(payload) {
			d.detected = true
			return true
		}
		return false
	case FirstTokenProtocolOpenAIChatSSE:
		if d.detectOpenAIChatContent(payload) {
			d.detected = true
			return true
		}
		return false
	case FirstTokenProtocolResponsesSSE:
		if d.detectResponsesText(payload) {
			d.detected = true
			return true
		}
		return false
	case FirstTokenProtocolGeminiRaw:
		if d.detectGeminiOutput(payload) {
			d.detected = true
			return true
		}
		return false
	default:
		return false
	}
}

func (d *FirstTokenDetector) detectClaudeStreamOutput(payload string) bool {
	var msg map[string]interface{}
	if err := json.Unmarshal([]byte(payload), &msg); err != nil {
		return d.lastEvent == "content_block_delta"
	}

	eventType := ""
	if typeVal, ok := msg["type"].(string); ok {
		eventType = strings.TrimSpace(typeVal)
	}
	if eventType == "" {
		eventType = d.lastEvent
	}

	return eventType == "content_block_delta"
}

func (d *FirstTokenDetector) detectOpenAIChatContent(payload string) bool {
	var msg map[string]interface{}
	if err := json.Unmarshal([]byte(payload), &msg); err != nil {
		return false
	}

	choices, ok := msg["choices"].([]interface{})
	if !ok {
		return false
	}

	for _, choice := range choices {
		choiceMap, ok := choice.(map[string]interface{})
		if !ok {
			continue
		}
		delta, ok := choiceMap["delta"].(map[string]interface{})
		if !ok {
			continue
		}
		content, ok := delta["content"].(string)
		if ok && strings.TrimSpace(content) != "" {
			return true
		}
		if toolCalls, ok := delta["tool_calls"].([]interface{}); ok && len(toolCalls) > 0 {
			return true
		}
	}

	return false
}

func (d *FirstTokenDetector) detectResponsesText(payload string) bool {
	var msg map[string]interface{}
	if err := json.Unmarshal([]byte(payload), &msg); err != nil {
		return false
	}

	// Prefer payload-declared type when present. Some upstreams omit/alter event lines,
	// and stale lastEvent should not block valid output_text detection.
	eventType := ""
	if typeVal, ok := msg["type"].(string); ok {
		eventType = strings.TrimSpace(typeVal)
	}
	if eventType == "" {
		eventType = d.lastEvent
	}

	switch eventType {
	case "response.output_text.delta":
		delta, _ := msg["delta"].(string)
		return strings.TrimSpace(delta) != ""
	case "response.content_part.added":
		part, _ := msg["part"].(map[string]interface{})
		partType, _ := part["type"].(string)
		if partType != "output_text" {
			return false
		}
		text, _ := part["text"].(string)
		return strings.TrimSpace(text) != ""
	case "response.output_item.added":
		item, _ := msg["item"].(map[string]interface{})
		return hasResponseItemOutputText(item)
	default:
		if strings.HasPrefix(eventType, "response.") && strings.HasSuffix(eventType, ".delta") {
			delta, _ := msg["delta"].(string)
			return strings.TrimSpace(delta) != ""
		}
		return false
	}
}

func hasResponseItemOutputText(item map[string]interface{}) bool {
	if len(item) == 0 {
		return false
	}
	itemType, _ := item["type"].(string)
	if itemType != "message" {
		return false
	}
	content, _ := item["content"].([]interface{})
	for _, blockAny := range content {
		block, ok := blockAny.(map[string]interface{})
		if !ok {
			continue
		}
		blockType, _ := block["type"].(string)
		if blockType != "output_text" {
			continue
		}
		text, _ := block["text"].(string)
		if strings.TrimSpace(text) != "" {
			return true
		}
	}
	return false
}

func (d *FirstTokenDetector) detectGeminiOutput(payload string) bool {
	if payload == "" {
		return false
	}

	var msg interface{}
	if err := json.Unmarshal([]byte(payload), &msg); err == nil {
		return hasGeminiOutputField(msg)
	}

	if geminiFunctionCallArgsRegex.MatchString(payload) || geminiFunctionCallPartialRegex.MatchString(payload) {
		return true
	}

	for _, re := range []*regexp.Regexp{
		geminiTextRegex,
		geminiFunctionCallNameRegex,
		geminiExecutableCodeRegex,
		geminiCodeExecResultRegex,
		geminiInlineDataRegex,
		geminiFileDataRegex,
	} {
		if hasNonEmptyRegexStringMatch(re, payload) {
			return true
		}
	}

	return false
}

func hasNonEmptyRegexStringMatch(re *regexp.Regexp, payload string) bool {
	matches := re.FindAllStringSubmatch(payload, -1)
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		var decoded string
		if err := json.Unmarshal([]byte(`"`+m[1]+`"`), &decoded); err == nil {
			if strings.TrimSpace(decoded) != "" {
				return true
			}
			continue
		}
		if strings.TrimSpace(m[1]) != "" {
			return true
		}
	}
	return false
}

func hasGeminiOutputField(v interface{}) bool {
	switch val := v.(type) {
	case map[string]interface{}:
		for k, child := range val {
			switch k {
			case "text":
				if s, ok := child.(string); ok && strings.TrimSpace(s) != "" {
					return true
				}
				continue
			case "functionCall", "function_call":
				if hasNonEmptyGeminiFunctionCall(child) {
					return true
				}
				continue
			case "executableCode", "executable_code":
				if hasNonEmptyStringField(child, "code") {
					return true
				}
				continue
			case "codeExecutionResult", "code_execution_result":
				if hasNonEmptyStringField(child, "output", "outcome") {
					return true
				}
				continue
			case "inlineData", "inline_data":
				if hasNonEmptyStringField(child, "data") {
					return true
				}
				continue
			case "fileData", "file_data":
				if hasNonEmptyStringField(child, "fileUri", "file_uri") {
					return true
				}
				continue
			}
			if hasGeminiOutputField(child) {
				return true
			}
		}
	case []interface{}:
		for _, child := range val {
			if hasGeminiOutputField(child) {
				return true
			}
		}
	}
	return false
}

func hasNonEmptyGeminiFunctionCall(v interface{}) bool {
	fc, ok := v.(map[string]interface{})
	if !ok || len(fc) == 0 {
		return false
	}
	if hasNonEmptyStringField(fc, "name") {
		return true
	}
	if args, ok := fc["args"].(map[string]interface{}); ok && len(args) > 0 {
		return true
	}
	for _, key := range []string{"partialArgs", "partial_args"} {
		if partial, ok := fc[key].([]interface{}); ok && len(partial) > 0 {
			return true
		}
	}
	return false
}

func hasNonEmptyStringField(v interface{}, keys ...string) bool {
	m, ok := v.(map[string]interface{})
	if !ok {
		return false
	}
	for _, key := range keys {
		if s, ok := m[key].(string); ok && strings.TrimSpace(s) != "" {
			return true
		}
	}
	return false
}

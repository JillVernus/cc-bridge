package converters

import (
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"

	"github.com/JillVernus/cc-bridge/internal/utils"
)

// 2. instructions → system message
func ConvertResponsesToOpenAIChatRequest(modelName string, inputRawJSON []byte, stream bool) []byte {
	out := `{"model":"","messages":[],"stream":false}`

	root := gjson.ParseBytes(inputRawJSON)

	out, _ = sjson.Set(out, "model", modelName)

	out, _ = sjson.Set(out, "stream", stream)

	if stream {
		out, _ = sjson.Set(out, "stream_options.include_usage", true)
	}

	if maxTokens := root.Get("max_output_tokens"); maxTokens.Exists() {
		out, _ = sjson.Set(out, "max_tokens", maxTokens.Int())
	}

	if parallelToolCalls := root.Get("parallel_tool_calls"); parallelToolCalls.Exists() {
		out, _ = sjson.Set(out, "parallel_tool_calls", parallelToolCalls.Bool())
	}

	if temperature := root.Get("temperature"); temperature.Exists() {
		out, _ = sjson.Set(out, "temperature", temperature.Float())
	}

	if topP := root.Get("top_p"); topP.Exists() {
		out, _ = sjson.Set(out, "top_p", topP.Float())
	}

	if user := root.Get("user"); user.Exists() {
		out, _ = sjson.Set(out, "user", user.String())
	}

	if instructions := root.Get("instructions"); instructions.Exists() && instructions.String() != "" {
		systemMessage := `{"role":"system","content":""}`
		systemMessage, _ = sjson.Set(systemMessage, "content", instructions.String())
		out, _ = sjson.SetRaw(out, "messages.-1", systemMessage)
	}

	if input := root.Get("input"); input.Exists() {
		if input.IsArray() {
			out = convertInputArrayToMessages(input, out)
		} else if input.Type == gjson.String {
			msg := `{"role":"user","content":""}`
			msg, _ = sjson.Set(msg, "content", input.String())
			out, _ = sjson.SetRaw(out, "messages.-1", msg)
		}
	}

	if tools := root.Get("tools"); tools.Exists() && tools.IsArray() {
		out = convertToolsToOpenAIFormat(tools, out)
	}

	effectiveEffort := utils.ExtractResponsesReasoningEffort(inputRawJSON, "")
	if reasoningEffort := root.Get("reasoning.effort"); reasoningEffort.Exists() || effectiveEffort != "" {
		effort := effectiveEffort
		if effort == "" {
			effort = reasoningEffort.String()
		}
		switch effort {
		case "none":
			out, _ = sjson.Set(out, "reasoning_effort", "none")
		case "auto":
			out, _ = sjson.Set(out, "reasoning_effort", "auto")
		case "minimal":
			out, _ = sjson.Set(out, "reasoning_effort", "low")
		case "low":
			out, _ = sjson.Set(out, "reasoning_effort", "low")
		case "medium":
			out, _ = sjson.Set(out, "reasoning_effort", "medium")
		case "high":
			out, _ = sjson.Set(out, "reasoning_effort", "high")
		case "xhigh", "max", "ultra", "persistent":
			out, _ = sjson.Set(out, "reasoning_effort", effort)
		default:
			out, _ = sjson.Set(out, "reasoning_effort", "auto")
		}
	}

	if toolChoice := root.Get("tool_choice"); toolChoice.Exists() {
		out, _ = sjson.Set(out, "tool_choice", toolChoice.String())
	}

	return []byte(out)
}

func convertInputArrayToMessages(input gjson.Result, out string) string {
	input.ForEach(func(_, item gjson.Result) bool {
		itemType := item.Get("type").String()

		if itemType == "" && item.Get("role").String() != "" {
			itemType = "message"
		}

		switch itemType {
		case "message":
			out = convertMessageItem(item, out)

		case "function_call":
			out = convertFunctionCallItem(item, out)

		case "function_call_output":
			out = convertFunctionCallOutputItem(item, out)
		}

		return true
	})

	return out
}

func convertMessageItem(item gjson.Result, out string) string {
	role := item.Get("role").String()
	if role == "" {
		role = "user"
	}

	message := `{"role":"","content":""}`
	message, _ = sjson.Set(message, "role", role)

	content := item.Get("content")
	if content.Exists() {
		if content.IsArray() {
			var messageContent string
			var toolCalls []interface{}

			content.ForEach(func(_, contentItem gjson.Result) bool {
				contentType := contentItem.Get("type").String()
				if contentType == "" {
					contentType = "input_text"
				}

				switch contentType {
				case "input_text", "output_text", "text":
					text := contentItem.Get("text").String()
					if messageContent != "" {
						messageContent += "\n" + text
					} else {
						messageContent = text
					}
				}
				return true
			})

			if messageContent != "" {
				message, _ = sjson.Set(message, "content", messageContent)
			}

			if len(toolCalls) > 0 {
				message, _ = sjson.Set(message, "tool_calls", toolCalls)
			}
		} else if content.Type == gjson.String {
			message, _ = sjson.Set(message, "content", content.String())
		}
	}

	out, _ = sjson.SetRaw(out, "messages.-1", message)
	return out
}

func convertFunctionCallItem(item gjson.Result, out string) string {
	// function_call → assistant message with tool_calls
	assistantMessage := `{"role":"assistant","tool_calls":[]}`

	toolCall := `{"id":"","type":"function","function":{"name":"","arguments":""}}`

	if callID := item.Get("call_id"); callID.Exists() {
		toolCall, _ = sjson.Set(toolCall, "id", callID.String())
	}

	if name := item.Get("name"); name.Exists() {
		toolCall, _ = sjson.Set(toolCall, "function.name", name.String())
	}

	if arguments := item.Get("arguments"); arguments.Exists() {
		toolCall, _ = sjson.Set(toolCall, "function.arguments", arguments.String())
	}

	assistantMessage, _ = sjson.SetRaw(assistantMessage, "tool_calls.0", toolCall)
	out, _ = sjson.SetRaw(out, "messages.-1", assistantMessage)

	return out
}

func convertFunctionCallOutputItem(item gjson.Result, out string) string {
	// function_call_output → tool message
	toolMessage := `{"role":"tool","tool_call_id":"","content":""}`

	if callID := item.Get("call_id"); callID.Exists() {
		toolMessage, _ = sjson.Set(toolMessage, "tool_call_id", callID.String())
	}

	if output := item.Get("output"); output.Exists() {
		toolMessage, _ = sjson.Set(toolMessage, "content", output.String())
	}

	out, _ = sjson.SetRaw(out, "messages.-1", toolMessage)
	return out
}

func convertToolsToOpenAIFormat(tools gjson.Result, out string) string {
	var chatCompletionsTools []interface{}

	tools.ForEach(func(_, tool gjson.Result) bool {
		chatTool := `{"type":"function","function":{}}`

		function := `{"name":"","description":"","parameters":{}}`

		if name := tool.Get("name"); name.Exists() {
			function, _ = sjson.Set(function, "name", name.String())
		}

		if description := tool.Get("description"); description.Exists() {
			function, _ = sjson.Set(function, "description", description.String())
		}

		if parameters := tool.Get("parameters"); parameters.Exists() {
			function, _ = sjson.SetRaw(function, "parameters", parameters.Raw)
		}

		chatTool, _ = sjson.SetRaw(chatTool, "function", function)
		chatCompletionsTools = append(chatCompletionsTools, gjson.Parse(chatTool).Value())

		return true
	})

	if len(chatCompletionsTools) > 0 {
		out, _ = sjson.Set(out, "tools", chatCompletionsTools)
	}

	return out
}

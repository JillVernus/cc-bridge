package utils

import (
	"encoding/json"
	"strings"
)

func TruncateJSONIntelligently(data interface{}, maxTextLength int) interface{} {
	if data == nil {
		return nil
	}

	switch v := data.(type) {
	case string:
		if len(v) > maxTextLength {
			return v[:maxTextLength] + "..."
		}
		return v

	case float64, int, int64, bool:
		return v

	case []interface{}:
		result := make([]interface{}, len(v))
		for i, item := range v {
			result[i] = TruncateJSONIntelligently(item, maxTextLength)
		}
		return result

	case map[string]interface{}:
		result := make(map[string]interface{}, len(v))
		for key, value := range v {
			result[key] = TruncateJSONIntelligently(value, maxTextLength)
		}
		return result

	default:
		return v
	}
}

func SimplifyToolsArray(data interface{}) interface{} {
	if data == nil {
		return nil
	}

	switch v := data.(type) {
	case []interface{}:
		result := make([]interface{}, len(v))
		for i, item := range v {
			result[i] = SimplifyToolsArray(item)
		}
		return result

	case map[string]interface{}:
		result := make(map[string]interface{}, len(v))
		for key, value := range v {
			if key == "tools" {
				if toolsArray, ok := value.([]interface{}); ok {
					simplifiedTools := make([]interface{}, len(toolsArray))
					for i, tool := range toolsArray {
						simplifiedTools[i] = extractToolName(tool)
					}
					result[key] = simplifiedTools
					continue
				}
			}
			if key == "content" {
				if contentArray, ok := value.([]interface{}); ok {
					result[key] = compactContentArray(contentArray)
					continue
				}
			}
			result[key] = SimplifyToolsArray(value)
		}
		return result

	default:
		return v
	}
}

func compactContentArray(contents []interface{}) []interface{} {
	result := make([]interface{}, len(contents))
	for i, item := range contents {
		if contentMap, ok := item.(map[string]interface{}); ok {
			compact := make(map[string]interface{})

			if contentType, ok := contentMap["type"].(string); ok {
				compact["type"] = contentType

				switch contentType {
				case "text":
					if text, ok := contentMap["text"].(string); ok {
						if len(text) > 200 {
							compact["text"] = text[:200] + "..."
						} else {
							compact["text"] = text
						}
					}
				case "input_text", "output_text":
					if text, ok := contentMap["text"].(string); ok {
						if len(text) > 200 {
							compact["text"] = text[:200] + "..."
						} else {
							compact["text"] = text
						}
					}
				case "tool_use":
					if id, ok := contentMap["id"].(string); ok {
						compact["id"] = id
					}
					if name, ok := contentMap["name"].(string); ok {
						compact["name"] = name
					}
					if input, ok := contentMap["input"]; ok {
						compactInput := truncateInputValues(input, 200)
						compact["input"] = compactInput
					}
				case "tool_result":
					if toolUseID, ok := contentMap["tool_use_id"].(string); ok {
						compact["tool_use_id"] = toolUseID
					}
					if content, ok := contentMap["content"].(string); ok {
						if len(content) > 200 {
							compact["content"] = content[:200] + "..."
						} else {
							compact["content"] = content
						}
					}
					if isError, ok := contentMap["is_error"].(bool); ok {
						compact["is_error"] = isError
					}
				case "image":
					if source, ok := contentMap["source"].(map[string]interface{}); ok {
						compact["source"] = map[string]interface{}{
							"type": source["type"],
						}
					}
				case "reasoning":
					if summary, ok := contentMap["summary"]; ok {
						compact["summary"] = summary
					}
					if encryptedContent, ok := contentMap["encrypted_content"].(string); ok {
						if len(encryptedContent) > 100 {
							compact["encrypted_content"] = encryptedContent[:100] + "..."
						} else {
							compact["encrypted_content"] = encryptedContent
						}
					}
					if content, ok := contentMap["content"]; ok {
						compact["content"] = content
					}
				case "function_call":
					if callID, ok := contentMap["call_id"].(string); ok {
						compact["call_id"] = callID
					}
					if name, ok := contentMap["name"].(string); ok {
						compact["name"] = name
					}
					if args, ok := contentMap["arguments"].(string); ok {
						if len(args) > 200 {
							compact["arguments"] = args[:200] + "..."
						} else {
							compact["arguments"] = args
						}
					}
				case "function_call_output":
					if callID, ok := contentMap["call_id"].(string); ok {
						compact["call_id"] = callID
					}
					if output, ok := contentMap["output"].(string); ok {
						if len(output) > 200 {
							compact["output"] = output[:200] + "..."
						} else {
							compact["output"] = output
						}
					}
				}
			}
			result[i] = compact
		} else {
			result[i] = item
		}
	}
	return result
}

func truncateInputValues(data interface{}, maxLength int) interface{} {
	switch v := data.(type) {
	case string:
		if len(v) > maxLength {
			return v[:maxLength] + "..."
		}
		return v

	case map[string]interface{}:
		result := make(map[string]interface{}, len(v))
		for key, value := range v {
			result[key] = truncateInputValues(value, maxLength)
		}
		return result

	case []interface{}:
		result := make([]interface{}, len(v))
		for i, item := range v {
			result[i] = truncateInputValues(item, maxLength)
		}
		return result

	default:
		return v
	}
}

func extractToolName(tool interface{}) interface{} {
	toolMap, ok := tool.(map[string]interface{})
	if !ok {
		return tool
	}

	if name, ok := toolMap["name"].(string); ok {
		return name
	}

	if function, ok := toolMap["function"].(map[string]interface{}); ok {
		if name, ok := function["name"].(string); ok {
			return name
		}
	}

	return tool
}

func SimplifyToolsInJSON(jsonData []byte) []byte {
	var data interface{}
	if err := json.Unmarshal(jsonData, &data); err != nil {
		return jsonData
	}

	simplifiedData := SimplifyToolsArray(data)

	simplifiedBytes, err := json.Marshal(simplifiedData)
	if err != nil {
		return jsonData
	}

	return simplifiedBytes
}

func FormatJSONForLog(data interface{}, maxTextLength int) string {
	simplified := SimplifyToolsArray(data)
	truncated := TruncateJSONIntelligently(simplified, maxTextLength)

	result := formatJSONWithCompactArrays(truncated, "", 0)

	return result
}

func formatMapAsOneLine(m map[string]interface{}) string {
	if len(m) == 0 {
		return "{}"
	}

	var pairs []string
	if typeVal, ok := m["type"]; ok {
		typeJSON, _ := json.Marshal(typeVal)
		pairs = append(pairs, `"type": `+string(typeJSON))
	}

	for k, v := range m {
		if k == "type" {
			continue
		}
		keyJSON, _ := json.Marshal(k)

		if k == "input" {
			if inputMap, ok := v.(map[string]interface{}); ok {
				valueStr := formatInputMapCompact(inputMap)
				pairs = append(pairs, string(keyJSON)+": "+valueStr)
				continue
			}
		}

		if k == "encrypted_content" || k == "arguments" || k == "output" || k == "text" {
			if strVal, ok := v.(string); ok {
				maxLen := 100
				if k == "arguments" || k == "output" || k == "text" {
					maxLen = 200
				}
				if len(strVal) > maxLen {
					truncated := strVal[:maxLen] + "..."
					valueJSON, _ := json.Marshal(truncated)
					pairs = append(pairs, string(keyJSON)+": "+string(valueJSON))
					continue
				}
			}
		}

		valueJSON, _ := json.Marshal(v)
		pairs = append(pairs, string(keyJSON)+": "+string(valueJSON))
	}

	return "{" + strings.Join(pairs, ", ") + "}"
}

func formatInputMapCompact(m map[string]interface{}) string {
	if len(m) == 0 {
		return "{}"
	}

	var pairs []string
	for k, v := range m {
		keyJSON, _ := json.Marshal(k)
		valueJSON, _ := json.Marshal(v)
		pairs = append(pairs, string(keyJSON)+": "+string(valueJSON))
	}

	return "{" + strings.Join(pairs, ", ") + "}"
}

func formatMessageAsOneLine(m map[string]interface{}) string {
	var parts []string

	if role, ok := m["role"]; ok {
		roleJSON, _ := json.Marshal(role)
		parts = append(parts, `"role": `+string(roleJSON))
	}

	if content, ok := m["content"]; ok {
		if contentStr, isString := content.(string); isString {
			contentJSON, _ := json.Marshal(contentStr)
			parts = append(parts, `"content": `+string(contentJSON))
		} else if contentArray, isArray := content.([]interface{}); isArray {
			contentItems := make([]string, len(contentArray))
			for i, item := range contentArray {
				if itemMap, ok := item.(map[string]interface{}); ok {
					contentItems[i] = formatMapAsOneLine(itemMap)
				} else {
					itemJSON, _ := json.Marshal(item)
					contentItems[i] = string(itemJSON)
				}
			}
			parts = append(parts, `"content": [`+strings.Join(contentItems, ", ")+`]`)
		}
	}

	return "{" + strings.Join(parts, ", ") + "}"
}

func formatJSONWithCompactArrays(data interface{}, indent string, depth int) string {
	switch v := data.(type) {
	case nil:
		return "null"

	case bool:
		if v {
			return "true"
		}
		return "false"

	case float64:
		bytes, _ := json.Marshal(v)
		return string(bytes)

	case string:
		bytes, _ := json.Marshal(v)
		return string(bytes)

	case []interface{}:
		if len(v) == 0 {
			return "[]"
		}

		isCompactContent := false
		isInputArray := false
		isToolsArray := false

		if len(v) > 0 {
			if firstItem, ok := v[0].(map[string]interface{}); ok {
				if typeVal, ok := firstItem["type"].(string); ok {
					if typeVal == "text" || typeVal == "tool_use" || typeVal == "tool_result" || typeVal == "image" ||
						typeVal == "input_text" || typeVal == "output_text" {
						isCompactContent = true
					}
					if typeVal == "reasoning" || typeVal == "function_call" || typeVal == "function_call_output" {
						isCompactContent = true
					}
				}
				if _, hasRole := firstItem["role"]; hasRole {
					isInputArray = true
				} else if typeVal, ok := firstItem["type"].(string); ok {
					if typeVal == "reasoning" || typeVal == "function_call" || typeVal == "function_call_output" {
						isInputArray = true
					}
				}
			} else if _, ok := v[0].(string); ok {
				isToolsArray = true
				for _, item := range v {
					if _, ok := item.(string); !ok {
						isToolsArray = false
						break
					}
				}
			}
		}

		if isCompactContent {
			items := make([]string, len(v))
			for i, item := range v {
				if itemMap, ok := item.(map[string]interface{}); ok {
					compactItem := formatMapAsOneLine(itemMap)
					items[i] = compactItem
				} else {
					items[i] = formatJSONWithCompactArrays(item, "", depth+1)
				}
			}
			return "[\n" + indent + "  " + strings.Join(items, ",\n"+indent+"  ") + "\n" + indent + "]"
		}

		if isInputArray {
			items := make([]string, len(v))
			for i, item := range v {
				if itemMap, ok := item.(map[string]interface{}); ok {
					if _, hasRole := itemMap["role"]; hasRole {
						items[i] = formatMessageAsOneLine(itemMap)
					} else if typeVal, hasType := itemMap["type"].(string); hasType {
						if typeVal == "reasoning" || typeVal == "function_call" || typeVal == "function_call_output" {
							items[i] = formatMapAsOneLine(itemMap)
						} else {
							items[i] = formatJSONWithCompactArrays(item, "", depth+1)
						}
					} else {
						items[i] = formatJSONWithCompactArrays(item, "", depth+1)
					}
				} else {
					items[i] = formatJSONWithCompactArrays(item, "", depth+1)
				}
			}
			return "[\n" + indent + "  " + strings.Join(items, ",\n"+indent+"  ") + "\n" + indent + "]"
		}

		if isToolsArray {
			items := make([]string, len(v))
			for i, item := range v {
				itemJSON, _ := json.Marshal(item)
				items[i] = string(itemJSON)
			}
			return "[" + strings.Join(items, ", ") + "]"
		}

		items := make([]string, len(v))
		for i, item := range v {
			items[i] = indent + "  " + formatJSONWithCompactArrays(item, indent+"  ", depth+1)
		}
		return "[\n" + strings.Join(items, ",\n") + "\n" + indent + "]"

	case map[string]interface{}:
		if len(v) == 0 {
			return "{}"
		}

		if _, hasRole := v["role"]; hasRole {
			if _, hasContent := v["content"]; hasContent {
				return formatMessageAsOneLine(v)
			}
		}

		if typeVal, hasType := v["type"].(string); hasType {
			if typeVal == "reasoning" || typeVal == "function_call" || typeVal == "function_call_output" ||
				typeVal == "text" || typeVal == "tool_use" || typeVal == "tool_result" || typeVal == "image" ||
				typeVal == "input_text" || typeVal == "output_text" {
				return formatMapAsOneLine(v)
			}
		}

		var keys []string
		for k := range v {
			keys = append(keys, k)
		}

		items := make([]string, len(keys))
		for i, k := range keys {
			value := formatJSONWithCompactArrays(v[k], indent+"  ", depth+1)
			keyJSON, _ := json.Marshal(k)
			items[i] = indent + "  " + string(keyJSON) + ": " + value
		}
		return "{\n" + strings.Join(items, ",\n") + "\n" + indent + "}"

	default:
		bytes, _ := json.Marshal(v)
		return string(bytes)
	}
}

func FormatJSONBytesForLog(jsonData []byte, maxTextLength int) string {
	var data interface{}
	if err := json.Unmarshal(jsonData, &data); err != nil {
		str := string(jsonData)
		if len(str) > 500 {
			return str[:500] + "..."
		}
		return str
	}

	return FormatJSONForLog(data, maxTextLength)
}

func MaskSensitiveHeaders(headers map[string]string) map[string]string {
	sensitiveKeys := map[string]bool{
		"authorization":  true,
		"x-api-key":      true,
		"x-goog-api-key": true,
	}

	masked := make(map[string]string, len(headers))
	for key, value := range headers {
		lowerKey := strings.ToLower(key)
		if sensitiveKeys[lowerKey] {
			if lowerKey == "authorization" && strings.HasPrefix(value, "Bearer ") {
				token := value[7:]
				masked[key] = "Bearer " + MaskAPIKey(token)
			} else {
				masked[key] = MaskAPIKey(value)
			}
		} else {
			masked[key] = value
		}
	}
	return masked
}

func MaskAPIKey(key string) string {
	if key == "" {
		return ""
	}

	length := len(key)
	if length <= 10 {
		if length <= 5 {
			return "***"
		}
		return key[:3] + "***" + key[length-2:]
	}

	return key[:8] + "***" + key[length-5:]
}

package requestlog

import (
	"encoding/json"
	"strings"
)

// Hide only protocol metadata; model fields in tool inputs and user content are data.
func HideDebugModelMapping(body, requestModel string) string {
	encoded, _ := json.Marshal(requestModel) // A string always marshals successfully.
	if strings.HasPrefix(strings.TrimSpace(body), "{") || strings.HasPrefix(strings.TrimSpace(body), "[") {
		return hideDebugJSONModels(body, string(encoded))
	}
	var out strings.Builder
	for line := range strings.SplitAfterSeq(body, "\n") {
		if strings.HasPrefix(line, "data:") {
			line = "data:" + hideDebugJSONModels(line[len("data:"):], string(encoded))
		}
		out.WriteString(line)
	}
	return out.String()
}

// Decoder offsets preserve formatting and let us redact a model cut off by the debug size limit.
func hideDebugJSONModels(body, encoded string) string {
	decoder := json.NewDecoder(strings.NewReader(body))
	decoder.UseNumber()
	var out strings.Builder
	copied := 0
	var visit func(path []string) error
	visit = func(path []string) error {
		start := int(decoder.InputOffset())
		token, err := decoder.Token()
		metadata := (len(path) == 1 && (path[0] == "model" || path[0] == "modelVersion")) ||
			(len(path) == 2 && (path[0] == "message" || path[0] == "response") && path[1] == "model")
		if metadata {
			start += len(body[start:]) - len(strings.TrimLeft(body[start:], " \t\r\n:,"))
			if start < len(body) && body[start] == '"' {
				end := int(decoder.InputOffset())
				if err != nil {
					end = len(body)
					if marker := strings.Index(body[start:], "\n... [truncated]"); marker >= 0 {
						end = start + marker
					}
				}
				out.WriteString(body[copied:start])
				out.WriteString(encoded)
				copied = end
			}
		}
		if err != nil {
			return err
		}
		switch token {
		case json.Delim('{'):
			for decoder.More() {
				key, err := decoder.Token()
				if err != nil {
					return err
				}
				if err := visit(append(path, key.(string))); err != nil {
					return err
				}
			}
			_, err = decoder.Token()
		case json.Delim('['):
			child := path
			if len(child) != 0 {
				child = append(child, "[]")
			}
			for decoder.More() {
				if err := visit(child); err != nil {
					return err
				}
			}
			_, err = decoder.Token()
		}
		return err
	}
	// WebSocket debug bodies contain successive JSON values. Stop at EOF or truncation.
	for {
		if err := visit(nil); err != nil {
			break
		}
	}
	out.WriteString(body[copied:])
	return out.String()
}

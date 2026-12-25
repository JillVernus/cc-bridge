package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const upstreamErrorUserMessage = "Please try again later or contact support if the problem keeps persisting."

func writeUpstreamErrorResponse(c *gin.Context, statusCode int, upstreamBody []byte) {
	status, body := upstreamErrorResponseBody(c, statusCode, upstreamBody)
	c.Data(status, "application/json; charset=utf-8", body)
}

func WriteUpstreamErrorWithOptionalDebugLog(
	c *gin.Context,
	cfgManager *config.ConfigManager,
	reqLogManager *requestlog.Manager,
	requestLogID string,
	statusCode int,
	upstreamBody []byte,
) {
	status := normalizeUpstreamErrorStatus(statusCode)
	body := upstreamBody
	if shouldSanitizeUpstreamError(c) {
		_, body = upstreamErrorResponseBody(c, status, upstreamBody)
	} else if !json.Valid(body) {
		body, _ = json.Marshal(gin.H{"error": string(upstreamBody)})
	}
	SaveErrorDebugLog(c, cfgManager, reqLogManager, requestLogID, status, body)
	c.Data(status, "application/json; charset=utf-8", body)
}

func upstreamErrorResponseBody(c *gin.Context, statusCode int, upstreamBody []byte) (int, []byte) {
	statusCode = normalizeUpstreamErrorStatus(statusCode)
	if !shouldSanitizeUpstreamError(c) {
		return statusCode, upstreamBody
	}

	body, _ := json.Marshal(gin.H{
		"error": gin.H{
			"message": upstreamErrorUserMessage,
			"code":    upstreamErrorCode(statusCode),
		},
	})
	return statusCode, body
}

func upstreamErrorWebSocketMessage(c *gin.Context, statusCode int, fallbackMessage string) []byte {
	statusCode = normalizeUpstreamErrorStatus(statusCode)
	if !shouldSanitizeUpstreamError(c) {
		body, _ := json.Marshal(gin.H{
			"type":   "error",
			"status": statusCode,
			"error": gin.H{
				"message": fallbackMessage,
			},
		})
		return body
	}

	body, _ := json.Marshal(gin.H{
		"type":   "error",
		"status": statusCode,
		"error": gin.H{
			"message": upstreamErrorUserMessage,
			"code":    upstreamErrorCode(statusCode),
		},
	})
	return body
}

func shouldSanitizeUpstreamError(c *gin.Context) bool {
	return c.GetString(middleware.ContextKeyAPIKeyOwnerRole) == webauth.RoleUser
}

func normalizeUpstreamErrorStatus(statusCode int) int {
	if statusCode <= 0 {
		return http.StatusBadGateway
	}
	return statusCode
}

func upstreamErrorCode(statusCode int) string {
	return fmt.Sprintf("upstream_%d", normalizeUpstreamErrorStatus(statusCode))
}

func channelNotAllowedClientDetail(c *gin.Context, detail string) string {
	if shouldSanitizeUpstreamError(c) {
		return "channel not allowed for this API key"
	}
	return detail
}

func channelsUnavailableClientDetail(c *gin.Context, detail string) string {
	if shouldSanitizeUpstreamError(c) {
		return "upstream unavailable"
	}
	return detail
}

// sanitizeStreamErrorPayload hides the upstream's wording in a JSON error event relayed inside a
// stream or WebSocket, where no HTTP status can carry the failure. The event type and the
// machine-readable codes stay, because clients act on them. Other payloads are returned as is.
func sanitizeStreamErrorPayload(sanitize bool, payload []byte) []byte {
	if !sanitize || !bytes.Contains(payload, []byte(`error`)) {
		return payload
	}
	switch gjson.GetBytes(payload, "type").String() {
	case "error", "response.failed":
	case "": // OpenAI Chat puts the error object in an otherwise untyped event
		if upstream := gjson.GetBytes(payload, "error"); !upstream.Exists() || upstream.Type == gjson.Null {
			return payload
		}
	default:
		return payload
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()
	var event map[string]any
	if err := decoder.Decode(&event); err != nil {
		return payload
	}
	if _, ok := event["message"]; ok {
		event["message"] = upstreamErrorUserMessage
	}
	sanitizeErrorField(event)
	if response, ok := event["response"].(map[string]any); ok {
		sanitizeErrorField(response)
	}
	body, err := json.Marshal(event)
	if err != nil {
		return payload
	}
	return body
}

func sanitizeErrorField(owner map[string]any) {
	switch upstream := owner["error"].(type) {
	case nil:
	case map[string]any:
		// Rebuilt from the known fields: relays put routing details in fields of their own.
		clean := map[string]any{"message": upstreamErrorUserMessage}
		for _, key := range []string{"type", "code", "status"} {
			if value, ok := upstream[key]; ok {
				clean[key] = value
			}
		}
		owner["error"] = clean
	default:
		owner["error"] = upstreamErrorUserMessage
	}
}

// sanitizeSSEErrors applies sanitizeStreamErrorPayload to every data line of an SSE chunk.
func sanitizeSSEErrors(sanitize bool, chunk string) string {
	if !sanitize || !strings.Contains(chunk, "error") {
		return chunk
	}
	lines := strings.Split(chunk, "\n")
	for i, line := range lines {
		if data, ok := strings.CutPrefix(line, "data:"); ok {
			trimmed := strings.TrimSpace(data)
			if clean := string(sanitizeStreamErrorPayload(true, []byte(trimmed))); clean != trimmed {
				lines[i] = "data: " + clean
			}
		}
	}
	return strings.Join(lines, "\n")
}

package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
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

package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
)

const upstreamErrorUserMessage = "Please try again later or contact support if the problem keeps persisting."

func writeUpstreamErrorResponse(c *gin.Context, statusCode int, upstreamBody []byte) {
	if !shouldSanitizeUpstreamError(c) {
		c.Data(normalizeUpstreamErrorStatus(statusCode), "application/json", upstreamBody)
		return
	}

	c.JSON(normalizeUpstreamErrorStatus(statusCode), gin.H{
		"error": gin.H{
			"message": upstreamErrorUserMessage,
			"code":    upstreamErrorCode(statusCode),
		},
	})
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

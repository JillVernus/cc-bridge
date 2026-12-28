package handlers

import (
	"net/http"
	"strconv"

	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/gin-gonic/gin"
)

// GetChannelSuspensions lists the channels that a failover rule paused for a while. Their status stays "active", so
// without this nothing tells an admin why such a channel gets no requests.
func GetChannelSuspensions(logs *requestlog.Manager) gin.HandlerFunc {
	return func(c *gin.Context) {
		suspensions, err := logs.GetAllSuspensions()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if suspensions == nil {
			suspensions = []*requestlog.ChannelSuspension{}
		}
		c.JSON(http.StatusOK, gin.H{"suspensions": suspensions})
	}
}

// ClearChannelSuspension ends such a pause early.
func ClearChannelSuspension(logs *requestlog.Manager) gin.HandlerFunc {
	return func(c *gin.Context) {
		pool := c.Query("type")
		switch pool {
		case "messages", "responses", "gemini", "chat":
		default:
			c.JSON(http.StatusBadRequest, gin.H{"error": "type must be messages, responses, gemini or chat"})
			return
		}
		index, err := strconv.Atoi(c.Query("index"))
		if err != nil || index < 0 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid channel index"})
			return
		}
		cleared, err := logs.ClearChannelSuspension(index, pool)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"cleared": cleared})
	}
}

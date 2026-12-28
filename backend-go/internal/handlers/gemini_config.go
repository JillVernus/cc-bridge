package handlers

import (
	"strconv"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/scheduler"
	"github.com/gin-gonic/gin"
)

func GetGeminiUpstreams(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		refreshConfigIfNewer(cfgManager)
		cfg, revision := cfgManager.GetConfigWithRevision()
		writeConfigRevisionETag(c, revision)

		upstreams := make([]gin.H, len(cfg.GeminiUpstream))
		for i, up := range cfg.GeminiUpstream {
			status := config.GetChannelStatus(&up)
			priority := config.GetChannelPriority(&up, i)

			upstreams[i] = gin.H{
				"index":                   i,
				"id":                      up.ID,
				"name":                    up.Name,
				"serviceType":             up.ServiceType,
				"baseUrl":                 up.BaseURL,
				"apiKeyCount":             len(up.APIKeys),
				"maskedKeys":              buildMaskedKeys(up.APIKeys),
				"description":             up.Description,
				"website":                 up.Website,
				"insecureSkipVerify":      up.InsecureSkipVerify,
				"responseHeaderTimeout":   up.ResponseHeaderTimeoutSecs,
				"modelMapping":            up.ModelMapping,
				"priceMultipliers":        up.PriceMultipliers,
				"streamUsageUnsupported":  up.StreamUsageUnsupported,
				"latency":                 nil,
				"status":                  status,
				"priority":                priority,
				"quotaType":               up.QuotaType,
				"quotaLimit":              up.QuotaLimit,
				"quotaResetAt":            up.QuotaResetAt,
				"quotaResetInterval":      up.QuotaResetInterval,
				"quotaResetUnit":          up.QuotaResetUnit,
				"quotaModels":             up.QuotaModels,
				"quotaResetMode":          up.QuotaResetMode,
				"rateLimitRpm":            up.RateLimitRpm,
				"queueEnabled":            up.QueueEnabled,
				"queueTimeout":            up.QueueTimeout,
				"maxConcurrent":           up.MaxConcurrent,
				"concurrencyQueueEnabled": up.ConcurrencyQueueEnabled,
				"concurrencyQueueTimeout": up.ConcurrencyQueueTimeout,
				"keyLoadBalance":          up.KeyLoadBalance,
			}
		}

		c.JSON(200, gin.H{
			"channels":    upstreams,
			"current":     -1, // Gemini doesn't use current channel concept
			"loadBalance": cfg.GeminiLoadBalance,
		})
	}
}

func AddGeminiUpstream(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			ID                        string                                  `json:"id"`
			Name                      string                                  `json:"name"`
			BaseURL                   string                                  `json:"baseUrl"`
			ServiceType               string                                  `json:"serviceType"`
			APIKeys                   []string                                `json:"apiKeys"`
			Description               string                                  `json:"description"`
			Website                   string                                  `json:"website"`
			InsecureSkipVerify        bool                                    `json:"insecureSkipVerify"`
			ResponseHeaderTimeoutSecs int                                     `json:"responseHeaderTimeout"`
			ModelMapping              map[string]string                       `json:"modelMapping"`
			PriceMultipliers          map[string]config.TokenPriceMultipliers `json:"priceMultipliers"`
			StreamUsageUnsupported    bool                                    `json:"streamUsageUnsupported"`
			Priority                  int                                     `json:"priority"`
			RateLimitRpm              int                                     `json:"rateLimitRpm"`
			QueueEnabled              bool                                    `json:"queueEnabled"`
			QueueTimeout              int                                     `json:"queueTimeout"`
			MaxConcurrent             int                                     `json:"maxConcurrent"`
			ConcurrencyQueueEnabled   bool                                    `json:"concurrencyQueueEnabled"`
			ConcurrencyQueueTimeout   int                                     `json:"concurrencyQueueTimeout"`
			// Usage quota settings
			QuotaType          string     `json:"quotaType"`
			QuotaLimit         float64    `json:"quotaLimit"`
			QuotaResetAt       *time.Time `json:"quotaResetAt"`
			QuotaResetInterval int        `json:"quotaResetInterval"`
			QuotaResetUnit     string     `json:"quotaResetUnit"`
			QuotaModels        []string   `json:"quotaModels"`
			QuotaResetMode     string     `json:"quotaResetMode"`
			// Per-channel API key load balancing
			KeyLoadBalance string `json:"keyLoadBalance"`
		}

		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body: " + err.Error()})
			return
		}
		expectedRevision, ok := parseIfMatchExpectedRevision(c)
		if !ok {
			return
		}

		// Validate required fields
		if req.Name == "" {
			c.JSON(400, gin.H{"error": "Channel name is required"})
			return
		}
		if req.BaseURL == "" {
			c.JSON(400, gin.H{"error": "Base URL is required"})
			return
		}

		// Default service type to "gemini" for Gemini channels
		if req.ServiceType == "" {
			req.ServiceType = "gemini"
		}

		upstream := config.UpstreamConfig{
			ID:                        req.ID,
			Name:                      req.Name,
			BaseURL:                   req.BaseURL,
			ServiceType:               req.ServiceType,
			APIKeys:                   req.APIKeys,
			Description:               req.Description,
			Website:                   req.Website,
			InsecureSkipVerify:        req.InsecureSkipVerify,
			ResponseHeaderTimeoutSecs: req.ResponseHeaderTimeoutSecs,
			ModelMapping:              req.ModelMapping,
			PriceMultipliers:          req.PriceMultipliers,
			StreamUsageUnsupported:    req.StreamUsageUnsupported,
			Priority:                  req.Priority,
			QuotaType:                 req.QuotaType,
			QuotaLimit:                req.QuotaLimit,
			QuotaResetAt:              req.QuotaResetAt,
			QuotaResetInterval:        req.QuotaResetInterval,
			QuotaResetUnit:            req.QuotaResetUnit,
			QuotaModels:               req.QuotaModels,
			QuotaResetMode:            req.QuotaResetMode,
			RateLimitRpm:              req.RateLimitRpm,
			QueueEnabled:              req.QueueEnabled,
			QueueTimeout:              req.QueueTimeout,
			MaxConcurrent:             req.MaxConcurrent,
			ConcurrencyQueueEnabled:   req.ConcurrencyQueueEnabled,
			ConcurrencyQueueTimeout:   req.ConcurrencyQueueTimeout,
			KeyLoadBalance:            req.KeyLoadBalance,
		}

		var err error
		if expectedRevision != nil {
			err = cfgManager.AddGeminiUpstreamWithExpectedRevision(upstream, *expectedRevision)
		} else {
			err = cfgManager.AddGeminiUpstream(upstream)
		}
		if err != nil {
			if writeStaleConfigConflict(c, err) {
				return
			}
			if isChannelIdentityBadRequest(err) {
				c.JSON(400, gin.H{"error": err.Error()})
				return
			}
			c.JSON(500, gin.H{"error": err.Error()})
			return
		}

		cfg, revision := cfgManager.GetConfigWithRevision()
		writeConfigRevisionETag(c, revision)
		identity := findChannelIdentityByIDOrName(cfg.GeminiUpstream, upstream.ID, upstream.Name)

		c.JSON(200, gin.H{
			"success": true,
			"message": "Gemini channel added successfully",
			"id":      identity["id"],
			"index":   identity["index"],
		})
	}
}

func UpdateGeminiUpstream(cfgManager *config.ConfigManager, channelScheduler *scheduler.ChannelScheduler) gin.HandlerFunc {
	return func(c *gin.Context) {
		expectedRevision, ok := parseIfMatchExpectedRevision(c)
		if !ok {
			return
		}
		index, ok := resolveChannelIndexWithExpectedRevision(c, cfgManager, channelPoolGemini, expectedRevision)
		if !ok {
			return
		}

		var updates config.UpstreamUpdate
		if err := c.ShouldBindJSON(&updates); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body: " + err.Error()})
			return
		}

		var shouldResetMetrics bool
		var err error
		if expectedRevision != nil {
			shouldResetMetrics, err = cfgManager.UpdateGeminiUpstreamWithExpectedRevision(index, updates, *expectedRevision)
		} else {
			shouldResetMetrics, err = cfgManager.UpdateGeminiUpstream(index, updates)
		}
		if err != nil {
			if writeStaleConfigConflict(c, err) {
				return
			}
			c.JSON(500, gin.H{"error": err.Error()})
			return
		}

		// Reset metrics if needed
		if shouldResetMetrics && channelScheduler != nil {
			channelScheduler.ResetGeminiChannelMetrics(index)
		}

		cfg, revision := cfgManager.GetConfigWithRevision()
		writeConfigRevisionETag(c, revision)
		identity := channelIdentity(cfg.GeminiUpstream, index)

		c.JSON(200, gin.H{
			"success": true,
			"message": "Gemini channel updated successfully",
			"id":      identity["id"],
			"index":   identity["index"],
		})
	}
}

func DeleteGeminiUpstream(cfgManager *config.ConfigManager, channelRateLimiter *middleware.ChannelRateLimiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		expectedRevision, ok := parseIfMatchExpectedRevision(c)
		if !ok {
			return
		}
		index, ok := resolveChannelIndexWithExpectedRevision(c, cfgManager, channelPoolGemini, expectedRevision)
		if !ok {
			return
		}

		var removed *config.UpstreamConfig
		var err error
		if expectedRevision != nil {
			removed, err = cfgManager.RemoveGeminiUpstreamWithExpectedRevision(index, *expectedRevision)
		} else {
			removed, err = cfgManager.RemoveGeminiUpstream(index)
		}
		if err != nil {
			if writeStaleConfigConflict(c, err) {
				return
			}
			c.JSON(500, gin.H{"error": err.Error()})
			return
		}

		// Cleanup rate limiter for removed channel
		if channelRateLimiter != nil && removed != nil {
			channelRateLimiter.ClearChannel(removed.Index)
		}

		_, revision := cfgManager.GetConfigWithRevision()
		writeConfigRevisionETag(c, revision)
		c.JSON(200, gin.H{
			"success": true,
			"message": "Gemini channel deleted successfully",
			"id":      removed.ID,
			"index":   index,
		})
	}
}

func AddGeminiApiKey(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		indexStr := c.Param("id")
		index, err := strconv.Atoi(indexStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel index"})
			return
		}

		var req struct {
			APIKey string `json:"apiKey"`
		}

		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body"})
			return
		}

		if req.APIKey == "" {
			c.JSON(400, gin.H{"error": "API key is required"})
			return
		}

		if err := cfgManager.AddGeminiAPIKey(index, req.APIKey); err != nil {
			if writeStaleConfigConflict(c, err) {
				return
			}
			c.JSON(500, gin.H{"error": err.Error()})
			return
		}

		c.JSON(200, gin.H{"message": "API key added successfully"})
	}
}

func DeleteGeminiApiKeyByIndex(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		indexStr := c.Param("id")
		index, err := strconv.Atoi(indexStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel index"})
			return
		}

		keyIndexStr := c.Param("keyIndex")
		keyIndex, err := strconv.Atoi(keyIndexStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid key index"})
			return
		}

		// Get the API key by index
		upstreams := cfgManager.GetGeminiUpstreams()
		if index < 0 || index >= len(upstreams) {
			c.JSON(400, gin.H{"error": "Invalid channel index"})
			return
		}

		if keyIndex < 0 || keyIndex >= len(upstreams[index].APIKeys) {
			c.JSON(400, gin.H{"error": "Invalid key index"})
			return
		}

		apiKey := upstreams[index].APIKeys[keyIndex]

		if err := cfgManager.RemoveGeminiAPIKey(index, apiKey); err != nil {
			if writeStaleConfigConflict(c, err) {
				return
			}
			c.JSON(500, gin.H{"error": err.Error()})
			return
		}

		c.JSON(200, gin.H{"message": "API key deleted successfully"})
	}
}

func SetGeminiChannelStatus(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		indexStr := c.Param("id")
		index, err := strconv.Atoi(indexStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel index"})
			return
		}

		var req struct {
			Status string `json:"status"`
		}

		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body"})
			return
		}

		if req.Status == "" {
			c.JSON(400, gin.H{"error": "Status is required"})
			return
		}

		if err := cfgManager.SetGeminiChannelStatus(index, req.Status); err != nil {
			if writeStaleConfigConflict(c, err) {
				return
			}
			c.JSON(500, gin.H{"error": err.Error()})
			return
		}

		c.JSON(200, gin.H{"message": "Channel status updated successfully"})
	}
}

func ReorderGeminiChannels(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Order []int `json:"order"`
		}

		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body"})
			return
		}

		if err := cfgManager.ReorderGeminiUpstreams(req.Order); err != nil {
			if writeStaleConfigConflict(c, err) {
				return
			}
			c.JSON(500, gin.H{"error": err.Error()})
			return
		}

		c.JSON(200, gin.H{"message": "Channels reordered successfully"})
	}
}

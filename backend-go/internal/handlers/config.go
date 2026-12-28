package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/JillVernus/cc-bridge/internal/auth/codex"
	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/httpclient"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/quota"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/scheduler"
	"github.com/gin-gonic/gin"
)

func maskAPIKeys(keys []string) []string {
	masked := make([]string, len(keys))
	for i, key := range keys {
		masked[i] = maskAPIKey(key)
	}
	return masked
}

// MaskedKey represents a masked API key with its index
type MaskedKey struct {
	Index  int    `json:"index"`
	Masked string `json:"masked"`
}

// buildMaskedKeys creates a list of masked keys with their indices
func buildMaskedKeys(keys []string) []MaskedKey {
	maskedKeys := make([]MaskedKey, len(keys))
	for i, key := range keys {
		maskedKeys[i] = MaskedKey{
			Index:  i,
			Masked: maskAPIKey(key),
		}
	}
	return maskedKeys
}

func writeStaleConfigConflict(c *gin.Context, err error) bool {
	if !config.IsStaleConfigWrite(err) {
		return false
	}

	c.JSON(http.StatusConflict, gin.H{"error": "Configuration changed; reload and retry"})
	return true
}

func isChannelIdentityBadRequest(err error) bool {
	if err == nil {
		return false
	}
	errText := strings.ToLower(err.Error())
	return strings.Contains(errText, "duplicate channel id") ||
		strings.Contains(errText, "channel id cannot start with reserved prefix")
}

func configRevisionETag(revision int64) string {
	return strconv.Quote(strconv.FormatInt(revision, 10))
}

func writeConfigRevisionETag(c *gin.Context, revision int64) {
	c.Header("ETag", configRevisionETag(revision))
}

func ifMatchRevisionMatches(ifMatch string, revision int64) bool {
	expected := configRevisionETag(revision)
	for _, candidate := range strings.Split(ifMatch, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" || candidate == expected {
			return true
		}
		if strings.HasPrefix(candidate, "W/") {
			candidate = strings.TrimSpace(strings.TrimPrefix(candidate, "W/"))
		}
		if candidate == expected || strings.Trim(candidate, `"`) == strconv.FormatInt(revision, 10) {
			return true
		}
	}
	return false
}

func parseIfMatchExpectedRevision(c *gin.Context) (*int64, bool) {
	ifMatch := strings.TrimSpace(c.GetHeader("If-Match"))
	if ifMatch == "" {
		return nil, true
	}

	for _, candidate := range strings.Split(ifMatch, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" {
			return nil, true
		}
		if strings.HasPrefix(candidate, "W/") {
			candidate = strings.TrimSpace(strings.TrimPrefix(candidate, "W/"))
		}
		revision, err := strconv.ParseInt(strings.Trim(candidate, `"`), 10, 64)
		if err == nil {
			return &revision, true
		}
	}

	c.JSON(http.StatusConflict, gin.H{"error": "Configuration changed; reload and retry"})
	return nil, false
}

type channelPool string

const (
	channelPoolMessages  channelPool = "messages"
	channelPoolResponses channelPool = "responses"
	channelPoolGemini    channelPool = "gemini"
	channelPoolChat      channelPool = "chat"
)

func upstreamsForPool(cfg config.Config, pool channelPool) []config.UpstreamConfig {
	switch pool {
	case channelPoolResponses:
		return cfg.ResponsesUpstream
	case channelPoolGemini:
		return cfg.GeminiUpstream
	case channelPoolChat:
		return cfg.ChatUpstream
	default:
		return cfg.Upstream
	}
}

func findChannelIndexByStableID(upstreams []config.UpstreamConfig, channelID string) (int, bool) {
	channelID = strings.TrimSpace(channelID)
	if channelID == "" {
		return -1, false
	}

	for i := range upstreams {
		if upstreams[i].ID == channelID {
			return i, true
		}
	}
	return -1, false
}

func explicitStableChannelID(c *gin.Context) string {
	if channelID := strings.TrimSpace(c.Query("channelId")); channelID != "" {
		return channelID
	}
	return strings.TrimSpace(c.Param("channelID"))
}

func resolveChannelIndexFromConfig(c *gin.Context, cfg config.Config, pool channelPool) (int, bool) {
	upstreams := upstreamsForPool(cfg, pool)
	if channelID := explicitStableChannelID(c); channelID != "" {
		index, ok := findChannelIndexByStableID(upstreams, channelID)
		if !ok {
			c.JSON(http.StatusNotFound, gin.H{"error": "Channel not found"})
			return -1, false
		}
		return index, true
	}

	idStr := strings.TrimSpace(c.Param("id"))
	index, err := strconv.Atoi(idStr)
	if err != nil {
		if resolved, ok := findChannelIndexByStableID(upstreams, idStr); ok {
			return resolved, true
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid channel ID"})
		return -1, false
	}

	if index < 0 || index >= len(upstreams) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Channel not found"})
		return -1, false
	}
	return index, true
}

func resolveChannelIndexInConfig(cfg config.Config, pool channelPool, channelID string) (int, bool) {
	return findChannelIndexByStableID(upstreamsForPool(cfg, pool), channelID)
}

func maybeRefreshForExpectedRevision(cfgManager *config.ConfigManager, expectedRevision *int64) {
	if expectedRevision == nil {
		return
	}
	if _, err := cfgManager.RefreshFromDBIfRevisionAhead(*expectedRevision); err != nil {
		fmt.Printf("⚠️ Failed to refresh config for If-Match revision %d: %v\n", *expectedRevision, err)
	}
}

func refreshConfigIfNewer(cfgManager *config.ConfigManager) {
	if _, err := cfgManager.RefreshFromDBIfNewer(); err != nil {
		fmt.Printf("⚠️ Failed to refresh config from database: %v\n", err)
	}
}

func resolveChannelIndexFromManagerConfig(c *gin.Context, cfgManager *config.ConfigManager, pool channelPool) (config.Config, int, bool) {
	channelID := explicitStableChannelID(c)
	if channelID == "" {
		cfg := cfgManager.GetConfig()
		index, ok := resolveChannelIndexFromConfig(c, cfg, pool)
		return cfg, index, ok
	}

	if _, err := cfgManager.RefreshFromDBIfNewer(); err != nil {
		fmt.Printf("⚠️ Failed to refresh config for stable channel lookup: %v\n", err)
		c.JSON(http.StatusNotFound, gin.H{"error": "Channel not found"})
		cfg := cfgManager.GetConfig()
		return cfg, -1, false
	}

	cfg := cfgManager.GetConfig()
	if index, ok := resolveChannelIndexInConfig(cfg, pool, channelID); ok {
		return cfg, index, true
	}
	c.JSON(http.StatusNotFound, gin.H{"error": "Channel not found"})
	return cfg, -1, false
}

func resolveChannelIndexWithExpectedRevision(c *gin.Context, cfgManager *config.ConfigManager, pool channelPool, expectedRevision *int64) (int, bool) {
	maybeRefreshForExpectedRevision(cfgManager, expectedRevision)
	return resolveChannelIndex(c, cfgManager, pool)
}

func resolveChannelIndexFromManagerConfigWithExpectedRevision(c *gin.Context, cfgManager *config.ConfigManager, pool channelPool, expectedRevision *int64) (config.Config, int, bool) {
	maybeRefreshForExpectedRevision(cfgManager, expectedRevision)
	return resolveChannelIndexFromManagerConfig(c, cfgManager, pool)
}

func resolveChannelIndex(c *gin.Context, cfgManager *config.ConfigManager, pool channelPool) (int, bool) {
	_, index, ok := resolveChannelIndexFromManagerConfig(c, cfgManager, pool)
	return index, ok
}

func channelIdentity(upstreams []config.UpstreamConfig, index int) gin.H {
	if index < 0 || index >= len(upstreams) {
		return gin.H{"index": index}
	}
	return gin.H{
		"id":    upstreams[index].ID,
		"index": index,
	}
}

func findChannelIdentityByIDOrName(upstreams []config.UpstreamConfig, stableID string, name string) gin.H {
	if index, ok := findChannelIndexByStableID(upstreams, stableID); ok {
		return channelIdentity(upstreams, index)
	}

	name = strings.TrimSpace(name)
	for i := range upstreams {
		if strings.TrimSpace(upstreams[i].Name) == name {
			return channelIdentity(upstreams, i)
		}
	}
	return gin.H{"index": -1}
}

type addUpstreamRequest struct {
	config.UpstreamConfig
	ImportFromResponsesChannelID string `json:"importFromResponsesChannelId"`
}

type updateUpstreamRequest struct {
	config.UpstreamUpdate
	ImportFromResponsesChannelID *string `json:"importFromResponsesChannelId"`
}

func findResponsesUpstreamByID(cfgManager *config.ConfigManager, channelID string) (*config.UpstreamConfig, bool) {
	found, _, ok := findResponsesUpstreamByIDWithIndex(cfgManager, channelID)
	return found, ok
}

func findResponsesUpstreamByIDWithIndex(cfgManager *config.ConfigManager, channelID string) (*config.UpstreamConfig, int, bool) {
	targetID := strings.TrimSpace(channelID)
	if targetID == "" {
		return nil, -1, false
	}

	cfg := cfgManager.GetConfig()
	for i := range cfg.ResponsesUpstream {
		if cfg.ResponsesUpstream[i].ID != targetID {
			continue
		}

		found := cfg.ResponsesUpstream[i]
		return &found, i, true
	}

	return nil, -1, false
}

func applyResponsesImportToMessagesCreate(
	cfgManager *config.ConfigManager,
	upstream *config.UpstreamConfig,
	importFromResponsesChannelID string,
) error {
	sourceID := strings.TrimSpace(importFromResponsesChannelID)
	if sourceID == "" {
		return nil
	}

	if strings.TrimSpace(upstream.ServiceType) != "responses" {
		return fmt.Errorf("importFromResponsesChannelId requires serviceType to be 'responses'")
	}

	source, ok := findResponsesUpstreamByID(cfgManager, sourceID)
	if !ok {
		return fmt.Errorf("responses channel not found: %s", sourceID)
	}

	if len(source.APIKeys) == 0 {
		return fmt.Errorf("selected responses channel has no API keys to import")
	}

	upstream.BaseURL = source.BaseURL
	upstream.APIKeys = append([]string(nil), source.APIKeys...)
	return nil
}

func resolveMessagesServiceTypeForUpdate(cfgManager *config.ConfigManager, index int, updates config.UpstreamUpdate) string {
	if updates.ServiceType != nil {
		return strings.TrimSpace(*updates.ServiceType)
	}

	cfg := cfgManager.GetConfig()
	if index < 0 || index >= len(cfg.Upstream) {
		return ""
	}
	return strings.TrimSpace(cfg.Upstream[index].ServiceType)
}

func applyResponsesImportToMessagesUpdate(
	cfgManager *config.ConfigManager,
	index int,
	updates *config.UpstreamUpdate,
	importFromResponsesChannelID *string,
) error {
	if importFromResponsesChannelID == nil {
		return nil
	}

	sourceID := strings.TrimSpace(*importFromResponsesChannelID)
	if sourceID == "" {
		return nil
	}

	// Preserve existing UpdateUpstream behavior: invalid index should be handled
	// by cfgManager.UpdateUpstream as 404 in the handler path.
	cfg := cfgManager.GetConfig()
	if index < 0 || index >= len(cfg.Upstream) {
		return nil
	}

	serviceType := resolveMessagesServiceTypeForUpdate(cfgManager, index, *updates)
	if serviceType != "responses" {
		return fmt.Errorf("importFromResponsesChannelId requires serviceType to be 'responses'")
	}

	source, ok := findResponsesUpstreamByID(cfgManager, sourceID)
	if !ok {
		return fmt.Errorf("responses channel not found: %s", sourceID)
	}

	if len(source.APIKeys) == 0 {
		return fmt.Errorf("selected responses channel has no API keys to import")
	}

	baseURL := source.BaseURL
	updates.BaseURL = &baseURL
	updates.APIKeys = append([]string(nil), source.APIKeys...)
	return nil
}

func GetUpstreams(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		refreshConfigIfNewer(cfgManager)
		cfg, revision := cfgManager.GetConfigWithRevision()
		writeConfigRevisionETag(c, revision)

		upstreams := make([]gin.H, len(cfg.Upstream))
		for i, up := range cfg.Upstream {
			status := config.GetChannelStatus(&up)
			priority := config.GetChannelPriority(&up, i)

			upstreams[i] = gin.H{
				"index":                        i,
				"id":                           up.ID, // Unique stable ID for composite channel references
				"name":                         up.Name,
				"serviceType":                  up.ServiceType,
				"baseUrl":                      up.BaseURL,
				"apiKeyCount":                  len(up.APIKeys),
				"maskedKeys":                   buildMaskedKeys(up.APIKeys),
				"description":                  up.Description,
				"website":                      up.Website,
				"insecureSkipVerify":           up.InsecureSkipVerify,
				"streamUsageUnsupported":       up.StreamUsageUnsupported,
				"responseHeaderTimeout":        up.ResponseHeaderTimeoutSecs,
				"modelMapping":                 up.ModelMapping,
				"priceMultipliers":             up.PriceMultipliers,
				"codexServiceTierOverride":     config.NormalizeCodexServiceTierOverride("messages", up.ServiceType, up.CodexServiceTierOverride),
				"codexPriorityStandardBilling": up.CodexPriorityStandardBilling,
				"latency":                      nil,
				"status":                       status,
				"priority":                     priority,
				"promotionUntil":               up.PromotionUntil,
				"quotaType":                    up.QuotaType,
				"quotaLimit":                   up.QuotaLimit,
				"quotaResetAt":                 up.QuotaResetAt,
				"quotaResetInterval":           up.QuotaResetInterval,
				"quotaResetUnit":               up.QuotaResetUnit,
				"quotaModels":                  up.QuotaModels,
				"quotaResetMode":               up.QuotaResetMode,
				// Per-channel rate limiting
				"rateLimitRpm": up.RateLimitRpm,
				"queueEnabled": up.QueueEnabled,
				"queueTimeout": up.QueueTimeout,
				// Per-channel concurrency limit
				"maxConcurrent":           up.MaxConcurrent,
				"concurrencyQueueEnabled": up.ConcurrencyQueueEnabled,
				"concurrencyQueueTimeout": up.ConcurrencyQueueTimeout,
				// Per-channel API key load balancing
				"keyLoadBalance": up.KeyLoadBalance,
				// Composite channel mappings
				"compositeMappings": up.CompositeMappings,
				// Content filter
				"contentFilter": up.ContentFilter,
			}
		}

		c.JSON(200, gin.H{
			"channels":    upstreams,
			"loadBalance": cfg.LoadBalance,
		})
	}
}

func AddUpstream(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req addUpstreamRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body"})
			return
		}
		expectedRevision, ok := parseIfMatchExpectedRevision(c)
		if !ok {
			return
		}

		upstream := req.UpstreamConfig
		if err := applyResponsesImportToMessagesCreate(cfgManager, &upstream, req.ImportFromResponsesChannelID); err != nil {
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}

		var err error
		if expectedRevision != nil {
			err = cfgManager.AddUpstreamWithExpectedRevision(upstream, *expectedRevision)
		} else {
			err = cfgManager.AddUpstream(upstream)
		}
		if err != nil {
			if writeStaleConfigConflict(c, err) {
				return
			}
			if isChannelIdentityBadRequest(err) {
				c.JSON(400, gin.H{"error": err.Error()})
				return
			}
			c.JSON(500, gin.H{"error": "Failed to save config"})
			return
		}

		cfg, revision := cfgManager.GetConfigWithRevision()
		writeConfigRevisionETag(c, revision)
		identity := findChannelIdentityByIDOrName(cfg.Upstream, upstream.ID, upstream.Name)

		c.JSON(200, gin.H{
			"success": true,
			"message": "Upstream added",
			"id":      identity["id"],
			"index":   identity["index"],
		})
	}
}

func UpdateUpstream(cfgManager *config.ConfigManager, sch *scheduler.ChannelScheduler) gin.HandlerFunc {
	return func(c *gin.Context) {
		expectedRevision, ok := parseIfMatchExpectedRevision(c)
		if !ok {
			return
		}
		id, ok := resolveChannelIndexWithExpectedRevision(c, cfgManager, channelPoolMessages, expectedRevision)
		if !ok {
			return
		}

		var req updateUpstreamRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body"})
			return
		}

		updates := req.UpstreamUpdate
		if err := applyResponsesImportToMessagesUpdate(cfgManager, id, &updates, req.ImportFromResponsesChannelID); err != nil {
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}

		var shouldResetMetrics bool
		var err error
		if expectedRevision != nil {
			shouldResetMetrics, err = cfgManager.UpdateUpstreamWithExpectedRevision(id, updates, *expectedRevision)
		} else {
			shouldResetMetrics, err = cfgManager.UpdateUpstream(id, updates)
		}
		if err != nil {
			if strings.Contains(err.Error(), "invalid upstream index") {
				c.JSON(404, gin.H{"error": "Upstream not found"})
			} else if writeStaleConfigConflict(c, err) {
				return
			} else {
				c.JSON(500, gin.H{"error": "Failed to save config"})
			}
			return
		}

		if shouldResetMetrics && sch != nil {
			sch.ResetChannelMetrics(id, false)
		}
		if updates.Status != nil {
			clearTraceAffinityForTakenDownChannel(sch, id, *updates.Status)
		}

		cfg, revision := cfgManager.GetConfigWithRevision()
		writeConfigRevisionETag(c, revision)
		identity := channelIdentity(cfg.Upstream, id)

		c.JSON(200, gin.H{
			"success": true,
			"message": "Upstream updated",
			"id":      identity["id"],
			"index":   identity["index"],
		})
	}
}

func DeleteUpstream(cfgManager *config.ConfigManager, channelRateLimiter *middleware.ChannelRateLimiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		expectedRevision, ok := parseIfMatchExpectedRevision(c)
		if !ok {
			return
		}
		id, ok := resolveChannelIndexWithExpectedRevision(c, cfgManager, channelPoolMessages, expectedRevision)
		if !ok {
			return
		}

		var removed *config.UpstreamConfig
		var err error
		if expectedRevision != nil {
			removed, err = cfgManager.RemoveUpstreamWithExpectedRevision(id, *expectedRevision)
		} else {
			removed, err = cfgManager.RemoveUpstream(id)
		}
		if err != nil {
			if strings.Contains(err.Error(), "invalid upstream index") {
				c.JSON(404, gin.H{"error": "Upstream not found"})
			} else if writeStaleConfigConflict(c, err) {
				return
			} else {
				c.JSON(500, gin.H{"error": "Failed to save config"})
			}
			return
		}

		// Clear rate limit state for deleted channel to prevent state leakage
		if channelRateLimiter != nil {
			channelRateLimiter.ClearChannel(id)
		}

		_, revision := cfgManager.GetConfigWithRevision()
		writeConfigRevisionETag(c, revision)
		c.JSON(200, gin.H{
			"success": true,
			"message": "Upstream deleted",
			"id":      removed.ID,
			"index":   id,
		})
	}
}

func AddApiKey(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid upstream ID"})
			return
		}

		var req struct {
			APIKey string `json:"apiKey"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body"})
			return
		}

		if err := cfgManager.AddAPIKey(id, req.APIKey); err != nil {
			if strings.Contains(err.Error(), "invalid upstream index") {
				c.JSON(404, gin.H{"error": "Upstream not found"})
			} else if strings.Contains(err.Error(), "API key already exists") {
				c.JSON(400, gin.H{"error": "API key already exists"})
			} else if writeStaleConfigConflict(c, err) {
				return
			} else {
				c.JSON(500, gin.H{"error": "Failed to save config"})
			}
			return
		}

		c.JSON(200, gin.H{
			"message": "API key added",
			"success": true,
		})
	}
}

// Deprecated: Use DeleteApiKeyByIndex instead to avoid exposing keys in URLs
func DeleteApiKey(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid upstream ID"})
			return
		}

		apiKey := c.Param("apiKey")
		if apiKey == "" {
			c.JSON(400, gin.H{"error": "API key is required"})
			return
		}

		if err := cfgManager.RemoveAPIKey(id, apiKey); err != nil {
			if strings.Contains(err.Error(), "invalid upstream index") {
				c.JSON(404, gin.H{"error": "Upstream not found"})
			} else if strings.Contains(err.Error(), "API key not found") {
				c.JSON(404, gin.H{"error": "API key not found"})
			} else if writeStaleConfigConflict(c, err) {
				return
			} else {
				c.JSON(500, gin.H{"error": "Failed to save config"})
			}
			return
		}

		c.JSON(200, gin.H{
			"message": "API key deleted",
		})
	}
}

func DeleteApiKeyByIndex(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		channelID, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel ID"})
			return
		}

		keyIndex, err := strconv.Atoi(c.Param("keyIndex"))
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid key index"})
			return
		}

		if err := cfgManager.RemoveAPIKeyByIndex(channelID, keyIndex); err != nil {
			if strings.Contains(err.Error(), "invalid upstream index") {
				c.JSON(404, gin.H{"error": "Channel not found"})
			} else if strings.Contains(err.Error(), "invalid key index") {
				c.JSON(404, gin.H{"error": "Key index not found"})
			} else if writeStaleConfigConflict(c, err) {
				return
			} else {
				c.JSON(500, gin.H{"error": "Failed to save config"})
			}
			return
		}

		c.JSON(200, gin.H{"message": "API key deleted", "success": true})
	}
}

func MoveApiKeyToTopByIndex(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		channelID, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel ID"})
			return
		}

		keyIndex, err := strconv.Atoi(c.Param("keyIndex"))
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid key index"})
			return
		}

		if err := cfgManager.MoveAPIKeyToTopByIndex(channelID, keyIndex); err != nil {
			if strings.Contains(err.Error(), "invalid upstream index") {
				c.JSON(404, gin.H{"error": "Channel not found"})
			} else if strings.Contains(err.Error(), "invalid key index") {
				c.JSON(404, gin.H{"error": "Key index not found"})
			} else if writeStaleConfigConflict(c, err) {
				return
			} else {
				c.JSON(500, gin.H{"error": "Failed to save config"})
			}
			return
		}

		c.JSON(200, gin.H{"message": "API key moved to top", "success": true})
	}
}

func MoveApiKeyToBottomByIndex(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		channelID, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel ID"})
			return
		}

		keyIndex, err := strconv.Atoi(c.Param("keyIndex"))
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid key index"})
			return
		}

		if err := cfgManager.MoveAPIKeyToBottomByIndex(channelID, keyIndex); err != nil {
			if strings.Contains(err.Error(), "invalid upstream index") {
				c.JSON(404, gin.H{"error": "Channel not found"})
			} else if strings.Contains(err.Error(), "invalid key index") {
				c.JSON(404, gin.H{"error": "Key index not found"})
			} else if writeStaleConfigConflict(c, err) {
				return
			} else {
				c.JSON(500, gin.H{"error": "Failed to save config"})
			}
			return
		}

		c.JSON(200, gin.H{"message": "API key moved to bottom", "success": true})
	}
}

func DeleteResponsesApiKeyByIndex(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		channelID, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel ID"})
			return
		}

		keyIndex, err := strconv.Atoi(c.Param("keyIndex"))
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid key index"})
			return
		}

		if err := cfgManager.RemoveResponsesAPIKeyByIndex(channelID, keyIndex); err != nil {
			if strings.Contains(err.Error(), "invalid upstream index") {
				c.JSON(404, gin.H{"error": "Channel not found"})
			} else if strings.Contains(err.Error(), "invalid key index") {
				c.JSON(404, gin.H{"error": "Key index not found"})
			} else if writeStaleConfigConflict(c, err) {
				return
			} else {
				c.JSON(500, gin.H{"error": "Failed to save config"})
			}
			return
		}

		c.JSON(200, gin.H{"message": "API key deleted", "success": true})
	}
}

func MoveResponsesApiKeyToTopByIndex(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		channelID, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel ID"})
			return
		}

		keyIndex, err := strconv.Atoi(c.Param("keyIndex"))
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid key index"})
			return
		}

		if err := cfgManager.MoveResponsesAPIKeyToTopByIndex(channelID, keyIndex); err != nil {
			if strings.Contains(err.Error(), "invalid upstream index") {
				c.JSON(404, gin.H{"error": "Channel not found"})
			} else if strings.Contains(err.Error(), "invalid key index") {
				c.JSON(404, gin.H{"error": "Key index not found"})
			} else if writeStaleConfigConflict(c, err) {
				return
			} else {
				c.JSON(500, gin.H{"error": "Failed to save config"})
			}
			return
		}

		c.JSON(200, gin.H{"message": "API key moved to top", "success": true})
	}
}

func MoveResponsesApiKeyToBottomByIndex(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		channelID, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel ID"})
			return
		}

		keyIndex, err := strconv.Atoi(c.Param("keyIndex"))
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid key index"})
			return
		}

		if err := cfgManager.MoveResponsesAPIKeyToBottomByIndex(channelID, keyIndex); err != nil {
			if strings.Contains(err.Error(), "invalid upstream index") {
				c.JSON(404, gin.H{"error": "Channel not found"})
			} else if strings.Contains(err.Error(), "invalid key index") {
				c.JSON(404, gin.H{"error": "Key index not found"})
			} else if writeStaleConfigConflict(c, err) {
				return
			} else {
				c.JSON(500, gin.H{"error": "Failed to save config"})
			}
			return
		}

		c.JSON(200, gin.H{"message": "API key moved to bottom", "success": true})
	}
}

func UpdateLoadBalance(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Strategy string `json:"strategy"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body"})
			return
		}

		if err := cfgManager.SetLoadBalance(req.Strategy); err != nil {
			if strings.Contains(err.Error(), "invalid load balancing strategy") {
				c.JSON(400, gin.H{"error": err.Error()})
			} else {
				c.JSON(500, gin.H{"error": "Failed to save config"})
			}
			return
		}

		c.JSON(200, gin.H{
			"message":  "Load balancing strategy updated",
			"strategy": req.Strategy,
		})
	}
}

func UpdateResponsesLoadBalance(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Strategy string `json:"strategy"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body"})
			return
		}

		if err := cfgManager.SetResponsesLoadBalance(req.Strategy); err != nil {
			if strings.Contains(err.Error(), "invalid load balancing strategy") {
				c.JSON(400, gin.H{"error": err.Error()})
			} else {
				c.JSON(500, gin.H{"error": "Failed to save config"})
			}
			return
		}

		c.JSON(200, gin.H{
			"message":  "Responses Load balancing strategy updated",
			"strategy": req.Strategy,
		})
	}
}

func UpdateGeminiLoadBalance(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Strategy string `json:"strategy"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body"})
			return
		}

		if err := cfgManager.SetGeminiLoadBalance(req.Strategy); err != nil {
			if strings.Contains(err.Error(), "invalid load balancing strategy") {
				c.JSON(400, gin.H{"error": err.Error()})
			} else {
				c.JSON(500, gin.H{"error": "Failed to save config"})
			}
			return
		}

		c.JSON(200, gin.H{
			"message":  "Gemini Load balancing strategy updated",
			"strategy": req.Strategy,
		})
	}
}

func PingChannel(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid channel ID"})
			return
		}

		config := cfgManager.GetConfig()
		if id < 0 || id >= len(config.Upstream) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Channel not found"})
			return
		}

		channel := config.Upstream[id]
		startTime := time.Now()

		testURL := strings.TrimSuffix(channel.BaseURL, "/")

		client := httpclient.GetManager().GetStandardClient(5*time.Second, channel.InsecureSkipVerify, 0)
		req, err := http.NewRequest("HEAD", testURL, nil)
		if err != nil {
			c.JSON(http.StatusOK, gin.H{"success": false, "status": "error", "error": "Failed to create request"})
			return
		}

		resp, err := client.Do(req)
		latency := time.Since(startTime).Milliseconds()

		if err != nil {
			c.JSON(http.StatusOK, gin.H{
				"success": false,
				"latency": latency,
				"status":  "error",
				"error":   err.Error(),
			})
			return
		}
		defer resp.Body.Close()

		c.JSON(http.StatusOK, gin.H{
			"success": true,
			"latency": latency,
			"status":  "healthy",
		})
	}
}

func PingAllChannels(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		cfg := cfgManager.GetConfig()
		results := make(chan gin.H)
		var wg sync.WaitGroup

		for i, channel := range cfg.Upstream {
			wg.Add(1)
			go func(id int, ch config.UpstreamConfig) {
				defer wg.Done()

				startTime := time.Now()
				testURL := strings.TrimSuffix(ch.BaseURL, "/")

				client := httpclient.GetManager().GetStandardClient(5*time.Second, ch.InsecureSkipVerify, 0)
				req, err := http.NewRequest("HEAD", testURL, nil)
				if err != nil {
					results <- gin.H{"id": id, "name": ch.Name, "latency": 0, "status": "error", "error": "req_creation_failed"}
					return
				}

				resp, err := client.Do(req)
				latency := time.Since(startTime).Milliseconds()

				if err != nil {
					results <- gin.H{"id": id, "name": ch.Name, "latency": latency, "status": "error", "error": err.Error()}
					return
				}
				defer resp.Body.Close()

				results <- gin.H{"id": id, "name": ch.Name, "latency": latency, "status": "healthy"}
			}(i, channel)
		}

		go func() {
			wg.Wait()
			close(results)
		}()

		var finalResults []gin.H
		for res := range results {
			finalResults = append(finalResults, res)
		}

		c.JSON(http.StatusOK, finalResults)
	}
}

// TestCompositeMapping tests which channel would be selected for a given model
// GET /api/channels/:id/test-mapping?model=xxx
func TestCompositeMapping(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid channel ID"})
			return
		}

		model := strings.TrimSpace(c.Query("model"))
		if model == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "model query parameter is required"})
			return
		}

		cfg := cfgManager.GetConfig()
		if id < 0 || id >= len(cfg.Upstream) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Channel not found"})
			return
		}

		upstream := &cfg.Upstream[id]
		if !config.IsCompositeChannel(upstream) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Channel is not a composite channel"})
			return
		}

		// Find the matching mapping (pool-aware)
		resolved, found := config.ResolveCompositeMappingWithPools(upstream, model, cfg.Upstream, cfg.ResponsesUpstream)
		if !found {
			c.JSON(http.StatusOK, gin.H{
				"matched":       false,
				"model":         model,
				"message":       "No mapping found for this model",
				"targetChannel": nil,
			})
			return
		}

		var targetChannels []config.UpstreamConfig
		switch resolved.TargetPool {
		case config.CompositeTargetPoolResponses:
			targetChannels = cfg.ResponsesUpstream
		default:
			targetChannels = cfg.Upstream
		}

		// Get target channel info
		if resolved.TargetIndex < 0 || resolved.TargetIndex >= len(targetChannels) {
			c.JSON(http.StatusOK, gin.H{
				"matched":            false,
				"model":              model,
				"message":            "Target channel not found for this mapping",
				"targetPool":         resolved.TargetPool,
				"targetChannelId":    resolved.TargetChannelID,
				"targetChannelIndex": resolved.TargetIndex,
				"targetChannel":      nil,
			})
			return
		}

		targetChannel := &targetChannels[resolved.TargetIndex]
		// Use channel's own ID if targetChannelID is empty (legacy index-based mappings)
		resolvedTargetChannelID := resolved.TargetChannelID
		if resolvedTargetChannelID == "" {
			resolvedTargetChannelID = targetChannel.ID
		}

		c.JSON(http.StatusOK, gin.H{
			"matched":    true,
			"model":      model,
			"targetPool": resolved.TargetPool,
			"targetChannel": gin.H{
				"index":  resolved.TargetIndex,
				"id":     resolvedTargetChannelID,
				"name":   targetChannel.Name,
				"status": config.GetChannelStatus(targetChannel),
			},
			"resolvedModel": resolved.TargetModel,
		})
	}
}

// TestResponsesCompositeMapping previews which rule and channel a model would use on a
// Responses composite channel.
// GET /api/responses/channels/:id/test-mapping?model=xxx
//
// Admin-only: registered on the admin API group, since the response exposes internal
// routing configuration and target channel identities.
func TestResponsesCompositeMapping(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid channel ID"})
			return
		}

		model := strings.TrimSpace(c.Query("model"))
		if model == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "model query parameter is required"})
			return
		}

		cfg := cfgManager.GetConfig()
		if id < 0 || id >= len(cfg.ResponsesUpstream) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Channel not found"})
			return
		}

		upstream := &cfg.ResponsesUpstream[id]
		if !config.IsCompositeChannel(upstream) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Channel is not a composite channel"})
			return
		}

		// Uses the same legacy-aware matcher as the scheduler and the WebSocket guard, so
		// the preview cannot claim a route the request would not actually take.
		mapping, matched, explicit := config.MatchCompositeMappingForModel(upstream, model)
		if !matched {
			message := "No rule matches this model; the request would be rejected"
			if !explicit {
				message = "No rule matches this model; this channel still uses legacy rules, so the request would fall through to another channel"
			}
			c.JSON(http.StatusOK, gin.H{
				"matched":  false,
				"model":    model,
				"message":  message,
				"rule":     nil,
				"target":   nil,
				"rejected": explicit,
			})
			return
		}

		// The preview answers "where does this model go", so it describes the primary — the
		// channel a request is actually sent to first. A rule's backups are deliberately
		// not listed here: they are where the request lands only if the primary fails, and
		// the rule editor already shows them in order.
		var target gin.H
		targets := config.CompositeMappingChain(upstream, mapping)
		if len(targets) > 0 {
			ref := targets[0]
			targetPool := config.NormalizeCompositeTargetPool(ref.Pool)
			target = gin.H{
				"channelId": ref.ChannelID,
				"pool":      targetPool,
				"found":     false,
			}
			pool := cfg.ResponsesUpstream
			if targetPool != config.CompositeTargetPoolResponses {
				pool = cfg.Upstream
			}
			for i := range pool {
				candidate := &pool[i]
				if strings.TrimSpace(candidate.ID) != ref.ChannelID {
					continue
				}
				target["found"] = true
				target["index"] = i
				target["name"] = candidate.Name
				target["serviceType"] = candidate.ServiceType
				target["status"] = config.GetChannelStatus(candidate)
				break
			}
		}

		c.JSON(http.StatusOK, gin.H{
			"matched": true,
			"model":   model,
			"rule": gin.H{
				// Empty for legacy records, which behave as "contains" regardless of what
				// the stored field says.
				"matchType": config.EffectiveCompositeMatchType(upstream, mapping),
				"pattern":   mapping.Pattern,
			},
			"resolvedModel": config.ResolveResponsesCompositeModel(mapping, model),
			"target":        target,
		})
	}
}

func GetResponsesUpstreams(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		refreshConfigIfNewer(cfgManager)
		cfg, revision := cfgManager.GetConfigWithRevision()
		writeConfigRevisionETag(c, revision)

		upstreams := make([]gin.H, len(cfg.ResponsesUpstream))
		for i, up := range cfg.ResponsesUpstream {
			status := config.GetChannelStatus(&up)
			priority := config.GetChannelPriority(&up, i)

			upstreams[i] = gin.H{
				"index":                           i,
				"id":                              up.ID, // Unique stable ID for channel references
				"name":                            up.Name,
				"serviceType":                     up.ServiceType,
				"baseUrl":                         up.BaseURL,
				"apiKeyCount":                     len(up.APIKeys),
				"maskedKeys":                      buildMaskedKeys(up.APIKeys),
				"description":                     up.Description,
				"website":                         up.Website,
				"insecureSkipVerify":              up.InsecureSkipVerify,
				"streamUsageUnsupported":          up.StreamUsageUnsupported,
				"responseHeaderTimeout":           up.ResponseHeaderTimeoutSecs,
				"modelMapping":                    up.ModelMapping,
				"priceMultipliers":                up.PriceMultipliers,
				"codexServiceTierOverride":        config.NormalizeCodexServiceTierOverride("responses", up.ServiceType, up.CodexServiceTierOverride),
				"codexPriorityStandardBilling":    up.CodexPriorityStandardBilling,
				"responsesEncryptedReasoningMode": config.NormalizeResponsesEncryptedReasoningMode("responses", up.ServiceType, up.ResponsesEncryptedReasoningMode),
				"responsesWebSocketEnabled":       up.ResponsesWebSocketEnabled,
				"responsesWebSocketKeyRotation":   up.ResponsesWebSocketKeyRotation,
				"continueThinkingEnabled":         up.ContinueThinkingEnabled,
				"degradeCheck":                    up.DegradeCheck,
				"latency":                         nil,
				"status":                          status,
				"priority":                        priority,
				"promotionUntil":                  up.PromotionUntil,
				"quotaType":                       up.QuotaType,
				"quotaLimit":                      up.QuotaLimit,
				"quotaResetAt":                    up.QuotaResetAt,
				"quotaResetInterval":              up.QuotaResetInterval,
				"quotaResetUnit":                  up.QuotaResetUnit,
				"quotaModels":                     up.QuotaModels,
				"quotaResetMode":                  up.QuotaResetMode,
				// Per-channel rate limiting
				"rateLimitRpm": up.RateLimitRpm,
				"queueEnabled": up.QueueEnabled,
				"queueTimeout": up.QueueTimeout,
				// Per-channel concurrency limit
				"maxConcurrent":           up.MaxConcurrent,
				"concurrencyQueueEnabled": up.ConcurrencyQueueEnabled,
				"concurrencyQueueTimeout": up.ConcurrencyQueueTimeout,
				// Per-channel API key load balancing
				"keyLoadBalance": up.KeyLoadBalance,
				// Content filter
				"contentFilter": up.ContentFilter,
				// Composite channel routing rules
				"compositeMappings": up.CompositeMappings,
			}
		}

		c.JSON(200, gin.H{
			"channels":    upstreams,
			"loadBalance": cfg.ResponsesLoadBalance,
		})
	}
}

func AddResponsesUpstream(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		var upstream config.UpstreamConfig
		if err := c.ShouldBindJSON(&upstream); err != nil {
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}
		expectedRevision, ok := parseIfMatchExpectedRevision(c)
		if !ok {
			return
		}

		var err error
		if expectedRevision != nil {
			err = cfgManager.AddResponsesUpstreamWithExpectedRevision(upstream, *expectedRevision)
		} else {
			err = cfgManager.AddResponsesUpstream(upstream)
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
		identity := findChannelIdentityByIDOrName(cfg.ResponsesUpstream, upstream.ID, upstream.Name)

		c.JSON(200, gin.H{
			"success": true,
			"message": "Responses upstream added successfully",
			"id":      identity["id"],
			"index":   identity["index"],
		})
	}
}

func UpdateResponsesUpstream(cfgManager *config.ConfigManager, sch *scheduler.ChannelScheduler) gin.HandlerFunc {
	return func(c *gin.Context) {
		expectedRevision, ok := parseIfMatchExpectedRevision(c)
		if !ok {
			return
		}
		id, ok := resolveChannelIndexWithExpectedRevision(c, cfgManager, channelPoolResponses, expectedRevision)
		if !ok {
			return
		}

		var updates config.UpstreamUpdate
		if err := c.ShouldBindJSON(&updates); err != nil {
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}

		beforeCfg := cfgManager.GetConfig()
		previousStableID := ""
		previousEligible := false
		if id >= 0 && id < len(beforeCfg.ResponsesUpstream) {
			previous := beforeCfg.ResponsesUpstream[id]
			previousStableID = strings.TrimSpace(previous.ID)
			previousEligible = isResponsesWebSocketEligible(&previous)
		}

		var shouldResetMetrics bool
		var err error
		if expectedRevision != nil {
			shouldResetMetrics, err = cfgManager.UpdateResponsesUpstreamWithExpectedRevision(id, updates, *expectedRevision)
		} else {
			shouldResetMetrics, err = cfgManager.UpdateResponsesUpstream(id, updates)
		}
		if err != nil {
			if writeStaleConfigConflict(c, err) {
				return
			}
			c.JSON(500, gin.H{"error": err.Error()})
			return
		}

		if shouldResetMetrics && sch != nil {
			sch.ResetChannelMetrics(id, true)
		}
		if updates.Status != nil {
			clearTraceAffinityForTakenDownChannel(sch, id, *updates.Status)
		}

		cfg, revision := cfgManager.GetConfigWithRevision()
		clearModelCooldownForEditedChannel(sch, cfg.ResponsesUpstream, id, updates.CompositeMappings != nil)
		writeConfigRevisionETag(c, revision)
		identity := channelIdentity(cfg.ResponsesUpstream, id)

		currentEligible := false
		if id >= 0 && id < len(cfg.ResponsesUpstream) {
			current := cfg.ResponsesUpstream[id]
			currentEligible = isResponsesWebSocketEligible(&current)
		}
		if previousEligible && !currentEligible {
			closeResponsesWebSocketsForChannel(id, previousStableID, "Responses WebSocket channel disabled")
		}

		c.JSON(200, gin.H{
			"success": true,
			"message": "Responses upstream updated successfully",
			"id":      identity["id"],
			"index":   identity["index"],
		})
	}
}

func DeleteResponsesUpstream(cfgManager *config.ConfigManager, channelRateLimiter *middleware.ChannelRateLimiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		expectedRevision, ok := parseIfMatchExpectedRevision(c)
		if !ok {
			return
		}
		id, ok := resolveChannelIndexWithExpectedRevision(c, cfgManager, channelPoolResponses, expectedRevision)
		if !ok {
			return
		}

		var removed *config.UpstreamConfig
		var err error
		if expectedRevision != nil {
			removed, err = cfgManager.RemoveResponsesUpstreamWithExpectedRevision(id, *expectedRevision)
		} else {
			removed, err = cfgManager.RemoveResponsesUpstream(id)
		}
		if err != nil {
			if writeStaleConfigConflict(c, err) {
				return
			}
			c.JSON(500, gin.H{"error": err.Error()})
			return
		}

		// Clear rate limit state for deleted channel to prevent state leakage
		if channelRateLimiter != nil {
			channelRateLimiter.ClearChannel(id)
		}
		removedStableID := ""
		if removed != nil {
			removedStableID = strings.TrimSpace(removed.ID)
		}
		closeResponsesWebSocketsForChannel(id, removedStableID, "Responses WebSocket channel disabled")

		_, revision := cfgManager.GetConfigWithRevision()
		writeConfigRevisionETag(c, revision)
		c.JSON(200, gin.H{
			"success": true,
			"message": "Responses upstream deleted successfully",
			"id":      removed.ID,
			"index":   id,
		})
	}
}

func AddResponsesApiKey(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid upstream ID"})
			return
		}

		var req struct {
			APIKey string `json:"apiKey"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body"})
			return
		}

		if err := cfgManager.AddResponsesAPIKey(id, req.APIKey); err != nil {
			if strings.Contains(err.Error(), "invalid upstream index") {
				c.JSON(404, gin.H{"error": "Upstream not found"})
			} else if strings.Contains(err.Error(), "API key already exists") {
				c.JSON(400, gin.H{"error": "API key already exists"})
			} else if writeStaleConfigConflict(c, err) {
				return
			} else {
				c.JSON(500, gin.H{"error": "Failed to save config"})
			}
			return
		}

		c.JSON(200, gin.H{
			"message": "API key added",
			"success": true,
		})
	}
}

func DeleteResponsesApiKey(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid upstream ID"})
			return
		}

		apiKey := c.Param("apiKey")
		if apiKey == "" {
			c.JSON(400, gin.H{"error": "API key is required"})
			return
		}

		if err := cfgManager.RemoveResponsesAPIKey(id, apiKey); err != nil {
			if strings.Contains(err.Error(), "invalid upstream index") {
				c.JSON(404, gin.H{"error": "Upstream not found"})
			} else if strings.Contains(err.Error(), "API key not found") {
				c.JSON(404, gin.H{"error": "API key not found"})
			} else if writeStaleConfigConflict(c, err) {
				return
			} else {
				c.JSON(500, gin.H{"error": "Failed to save config"})
			}
			return
		}

		c.JSON(200, gin.H{
			"message": "API key deleted",
		})
	}
}

func MoveApiKeyToTop(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel ID"})
			return
		}
		apiKey := c.Param("apiKey")

		if err := cfgManager.MoveAPIKeyToTop(id, apiKey); err != nil {
			if writeStaleConfigConflict(c, err) {
				return
			}
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}
		c.JSON(200, gin.H{"message": "API key moved to top"})
	}
}

func MoveApiKeyToBottom(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel ID"})
			return
		}
		apiKey := c.Param("apiKey")

		if err := cfgManager.MoveAPIKeyToBottom(id, apiKey); err != nil {
			if writeStaleConfigConflict(c, err) {
				return
			}
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}
		c.JSON(200, gin.H{"message": "API key moved to bottom"})
	}
}

func MoveResponsesApiKeyToTop(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel ID"})
			return
		}
		apiKey := c.Param("apiKey")

		if err := cfgManager.MoveResponsesAPIKeyToTop(id, apiKey); err != nil {
			if writeStaleConfigConflict(c, err) {
				return
			}
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}
		c.JSON(200, gin.H{"message": "API key moved to top"})
	}
}

func MoveResponsesApiKeyToBottom(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel ID"})
			return
		}
		apiKey := c.Param("apiKey")

		if err := cfgManager.MoveResponsesAPIKeyToBottom(id, apiKey); err != nil {
			if writeStaleConfigConflict(c, err) {
				return
			}
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}
		c.JSON(200, gin.H{"message": "API key moved to bottom"})
	}
}

func ReorderChannels(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Order []int `json:"order"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body"})
			return
		}

		if err := cfgManager.ReorderUpstreams(req.Order); err != nil {
			if writeStaleConfigConflict(c, err) {
				return
			}
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}

		c.JSON(200, gin.H{
			"success": true,
			"message": "Channel priority updated",
		})
	}
}

func ReorderResponsesChannels(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Order []int `json:"order"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body"})
			return
		}

		if err := cfgManager.ReorderResponsesUpstreams(req.Order); err != nil {
			if writeStaleConfigConflict(c, err) {
				return
			}
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}

		c.JSON(200, gin.H{
			"success": true,
			"message": "Responses Channel priority updated",
		})
	}
}

func SetChannelStatus(cfgManager *config.ConfigManager, sch *scheduler.ChannelScheduler) gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel ID"})
			return
		}

		var req struct {
			Status string `json:"status"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body"})
			return
		}

		if err := cfgManager.SetChannelStatus(id, req.Status); err != nil {
			if strings.Contains(err.Error(), "invalid upstream index") {
				c.JSON(404, gin.H{"error": "Channel not found"})
			} else if writeStaleConfigConflict(c, err) {
				return
			} else {
				c.JSON(400, gin.H{"error": err.Error()})
			}
			return
		}
		clearTraceAffinityForTakenDownChannel(sch, id, req.Status)

		c.JSON(200, gin.H{
			"success": true,
			"message": "Channel status updated",
			"status":  req.Status,
		})
	}
}

func SetResponsesChannelStatus(cfgManager *config.ConfigManager, sch *scheduler.ChannelScheduler) gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel ID"})
			return
		}

		var req struct {
			Status string `json:"status"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body"})
			return
		}

		cfg := cfgManager.GetConfig()
		channelStableID := ""
		if id >= 0 && id < len(cfg.ResponsesUpstream) {
			channelStableID = strings.TrimSpace(cfg.ResponsesUpstream[id].ID)
		}

		if err := cfgManager.SetResponsesChannelStatus(id, req.Status); err != nil {
			if strings.Contains(err.Error(), "invalid upstream index") {
				c.JSON(404, gin.H{"error": "Channel not found"})
			} else if writeStaleConfigConflict(c, err) {
				return
			} else {
				c.JSON(400, gin.H{"error": err.Error()})
			}
			return
		}
		clearTraceAffinityForTakenDownChannel(sch, id, req.Status)
		closeResponsesWebSocketsForTakenDownChannel(id, channelStableID, req.Status)

		c.JSON(200, gin.H{
			"success": true,
			"message": "Responses Channel status updated",
			"status":  req.Status,
		})
	}
}

// clearModelCooldownForEditedChannel resumes channels held back by a substituted-model
// cooldown when an admin edits the configuration around them. Editing is usually the act of
// responding to the problem, and leaving stale state behind would only produce "I changed
// it, why is it still routing away".
//
// Editing a composite's rules clears every channel those rules name, since the rules are
// what decides which answer counts as a substitution. Editing any other channel clears its
// own.
func clearModelCooldownForEditedChannel(sch *scheduler.ChannelScheduler, upstreams []config.UpstreamConfig, channelIndex int, rulesChanged bool) {
	if sch == nil || channelIndex < 0 || channelIndex >= len(upstreams) {
		return
	}

	upstream := &upstreams[channelIndex]
	cooldown := sch.ModelCooldown()

	if rulesChanged && config.IsCompositeChannel(upstream) {
		for i := range upstream.CompositeMappings {
			for _, target := range config.CompositeMappingChain(upstream, &upstream.CompositeMappings[i]) {
				cooldown.Clear(target.ChannelID, "")
			}
		}
		return
	}

	cooldown.Clear(strings.TrimSpace(upstream.ID), "")
}

func clearTraceAffinityForTakenDownChannel(sch *scheduler.ChannelScheduler, channelIndex int, status string) {
	if sch == nil || channelIndex < 0 {
		return
	}
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "suspended", "disabled":
		sch.GetTraceAffinityManager().RemoveByChannel(channelIndex)
	}
}

func closeResponsesWebSocketsForTakenDownChannel(channelIndex int, channelStableID string, status string) {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "suspended", "disabled":
		closeResponsesWebSocketsForChannel(channelIndex, channelStableID, "Responses WebSocket channel disabled")
	}
}

func closeResponsesWebSocketsForChannel(channelIndex int, channelStableID string, reason string) {
	activeResponsesWebSockets.CloseByChannel(channelIndex, channelStableID, reason)
}

// GetResponsesChannelOAuthStatus returns the OAuth status for a Responses channel
// This endpoint extracts subscription/plan metadata from the id_token without exposing raw tokens
func GetResponsesChannelOAuthStatus(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid channel ID"})
			return
		}

		cfg := cfgManager.GetConfig()
		if id < 0 || id >= len(cfg.ResponsesUpstream) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Channel not found"})
			return
		}

		writeResponsesChannelOAuthStatus(c, id, &cfg.ResponsesUpstream[id])
	}
}

// GetResponsesChannelOAuthStatusByChannelID returns the OAuth status for a Responses channel using its stable channel ID.
func GetResponsesChannelOAuthStatusByChannelID(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		channelID := c.Param("channelID")
		upstream, index, ok := findResponsesUpstreamByIDWithIndex(cfgManager, channelID)
		if !ok {
			c.JSON(http.StatusNotFound, gin.H{"error": "Channel not found"})
			return
		}

		writeResponsesChannelOAuthStatus(c, index, upstream)
	}
}

func writeResponsesChannelOAuthStatus(c *gin.Context, channelIndex int, upstream *config.UpstreamConfig) {
	response, statusCode := buildResponsesChannelOAuthStatusPayload(channelIndex, upstream)
	c.JSON(statusCode, response)
}

func buildResponsesChannelOAuthStatusPayload(channelIndex int, upstream *config.UpstreamConfig) (gin.H, int) {
	if upstream == nil {
		return gin.H{"error": "Channel not found"}, http.StatusNotFound
	}

	// Only openai-oauth channels have OAuth tokens
	if upstream.ServiceType != "openai-oauth" {
		return gin.H{
			"error":       "Channel is not an OAuth channel",
			"serviceType": upstream.ServiceType,
		}, http.StatusBadRequest
	}

	// Check if OAuth tokens are configured
	if upstream.OAuthTokens == nil {
		return gin.H{
			"channelId":   channelIndex,
			"channelName": upstream.Name,
			"serviceType": upstream.ServiceType,
			"configured":  false,
			"message":     "OAuth tokens not configured",
		}, http.StatusOK
	}

	// Parse OAuth status from tokens
	status, err := codex.ParseOAuthStatus(
		upstream.OAuthTokens.IDToken,
		upstream.OAuthTokens.AccessToken,
		upstream.OAuthTokens.LastRefresh,
	)
	if err != nil {
		return gin.H{
			"error": "Failed to parse OAuth status",
		}, http.StatusInternalServerError
	}

	// Build response with channel info and OAuth status
	response := gin.H{
		"channelId":   channelIndex,
		"channelName": upstream.Name,
		"serviceType": upstream.ServiceType,
		"configured":  true,
		"status":      status,
	}

	// Add token health indicators
	if status.TokenExpiresAt != nil {
		now := time.Now()
		if status.TokenExpiresAt.Before(now) {
			response["tokenStatus"] = "expired"
		} else if status.TokenExpiresAt.Before(now.Add(5 * time.Minute)) {
			response["tokenStatus"] = "expiring_soon"
		} else {
			response["tokenStatus"] = "valid"
		}
		response["tokenExpiresIn"] = int(status.TokenExpiresAt.Sub(now).Seconds())
	}

	// Add quota/rate limit information.
	// Prefer stable channel IDs so stale quota rows do not follow mutable indices.
	if quotaStatus := quota.GetManager().GetStatusForChannel(channelIndex, upstream.ID, upstream.Name); quotaStatus != nil {
		quotaInfo := gin.H{}

		// Codex-specific quota (primary/secondary windows)
		if quotaStatus.CodexQuota != nil {
			cq := quotaStatus.CodexQuota
			codexQuotaInfo := gin.H{
				"plan_type":              cq.PlanType,
				"primary_used_percent":   cq.PrimaryUsedPercentValue(),
				"secondary_used_percent": cq.SecondaryUsedPercentValue(),
				"updated_at":             cq.UpdatedAt,
			}
			if cq.ActiveLimit != "" {
				codexQuotaInfo["active_limit"] = cq.ActiveLimit
			}
			if cq.PrimaryWindowMinutes > 0 {
				codexQuotaInfo["primary_window_minutes"] = cq.PrimaryWindowMinutes
			}
			if !cq.PrimaryResetAt.IsZero() {
				codexQuotaInfo["primary_reset_at"] = cq.PrimaryResetAt
			}
			if cq.SecondaryWindowMinutes > 0 {
				codexQuotaInfo["secondary_window_minutes"] = cq.SecondaryWindowMinutes
			}
			if !cq.SecondaryResetAt.IsZero() {
				codexQuotaInfo["secondary_reset_at"] = cq.SecondaryResetAt
			}
			if cq.PrimaryOverSecondaryLimitPercent > 0 {
				codexQuotaInfo["primary_over_secondary_limit_percent"] = cq.PrimaryOverSecondaryLimitPercent
			}
			codexQuotaInfo["credits_has_credits"] = cq.CreditsHasCredits
			codexQuotaInfo["credits_unlimited"] = cq.CreditsUnlimited
			if cq.CreditsBalance != "" {
				codexQuotaInfo["credits_balance"] = cq.CreditsBalance
			}
			if len(cq.DetailedLimits) > 0 {
				detailedLimits := make([]gin.H, 0, len(cq.DetailedLimits))
				for _, limit := range cq.DetailedLimits {
					limitInfo := gin.H{
						"limit_id":               limit.LimitID,
						"primary_used_percent":   limit.PrimaryUsedPercentValue(),
						"secondary_used_percent": limit.SecondaryUsedPercentValue(),
					}
					if limit.LimitName != "" {
						limitInfo["limit_name"] = limit.LimitName
					}
					if limit.PrimaryWindowMinutes > 0 {
						limitInfo["primary_window_minutes"] = limit.PrimaryWindowMinutes
					}
					if !limit.PrimaryResetAt.IsZero() {
						limitInfo["primary_reset_at"] = limit.PrimaryResetAt
					}
					if limit.PrimaryResetAfterSeconds > 0 {
						limitInfo["primary_reset_after_seconds"] = limit.PrimaryResetAfterSeconds
					}
					if limit.SecondaryWindowMinutes > 0 {
						limitInfo["secondary_window_minutes"] = limit.SecondaryWindowMinutes
					}
					if !limit.SecondaryResetAt.IsZero() {
						limitInfo["secondary_reset_at"] = limit.SecondaryResetAt
					}
					if limit.SecondaryResetAfterSeconds > 0 {
						limitInfo["secondary_reset_after_seconds"] = limit.SecondaryResetAfterSeconds
					}
					if limit.PrimaryOverSecondaryLimitPercent > 0 {
						limitInfo["primary_over_secondary_limit_percent"] = limit.PrimaryOverSecondaryLimitPercent
					}
					detailedLimits = append(detailedLimits, limitInfo)
				}
				codexQuotaInfo["detailed_limits"] = detailedLimits
			}
			if cq.RateLimitResetCredits != nil {
				resetCredits := gin.H{
					"available_count": cq.RateLimitResetCredits.AvailableCount,
				}
				if cq.RateLimitResetCredits.TotalEarnedCount > 0 {
					resetCredits["total_earned_count"] = cq.RateLimitResetCredits.TotalEarnedCount
				}
				if cq.RateLimitResetCredits.CreatedAt != nil {
					resetCredits["created_at"] = cq.RateLimitResetCredits.CreatedAt.Format(time.RFC3339)
					resetCredits["granted_at"] = cq.RateLimitResetCredits.CreatedAt.Format(time.RFC3339)
				}
				if cq.RateLimitResetCredits.ExpiresAt != nil {
					resetCredits["expires_at"] = cq.RateLimitResetCredits.ExpiresAt.Format(time.RFC3339)
				}
				if len(cq.RateLimitResetCredits.Credits) > 0 {
					credits := make([]gin.H, 0, len(cq.RateLimitResetCredits.Credits))
					for _, credit := range cq.RateLimitResetCredits.Credits {
						creditInfo := gin.H{}
						if credit.ID != "" {
							creditInfo["id"] = credit.ID
						}
						if credit.Title != "" {
							creditInfo["title"] = credit.Title
						}
						if credit.CreatedAt != nil {
							creditInfo["created_at"] = credit.CreatedAt.Format(time.RFC3339)
							creditInfo["granted_at"] = credit.CreatedAt.Format(time.RFC3339)
						}
						if credit.ExpiresAt != nil {
							creditInfo["expires_at"] = credit.ExpiresAt.Format(time.RFC3339)
						}
						credits = append(credits, creditInfo)
					}
					resetCredits["credits"] = credits
				}
				codexQuotaInfo["rate_limit_reset_credits"] = resetCredits
			}
			quotaInfo["codex_quota"] = codexQuotaInfo
		}

		// Standard OpenAI rate limits
		if quotaStatus.RateLimit != nil {
			rl := quotaStatus.RateLimit
			rateLimitInfo := gin.H{
				"updated_at": rl.UpdatedAt,
			}
			if rl.LimitRequests > 0 {
				rateLimitInfo["limit_requests"] = rl.LimitRequests
				rateLimitInfo["remaining_requests"] = rl.RemainingRequests
				if !rl.ResetRequests.IsZero() {
					rateLimitInfo["reset_requests"] = rl.ResetRequests
				}
			}
			if rl.LimitTokens > 0 {
				rateLimitInfo["limit_tokens"] = rl.LimitTokens
				rateLimitInfo["remaining_tokens"] = rl.RemainingTokens
				if !rl.ResetTokens.IsZero() {
					rateLimitInfo["reset_tokens"] = rl.ResetTokens
				}
			}
			quotaInfo["rate_limit"] = rateLimitInfo
		}

		if quotaStatus.IsExceeded {
			quotaInfo["is_exceeded"] = true
			quotaInfo["exceeded_at"] = quotaStatus.ExceededAt
			quotaInfo["recover_at"] = quotaStatus.RecoverAt
			if quotaStatus.ExceededReason != "" {
				quotaInfo["exceeded_reason"] = quotaStatus.ExceededReason
			}
		}

		if len(quotaInfo) > 0 {
			response["quota"] = quotaInfo
		}
	}

	return response, http.StatusOK
}

// DebugLogConfigDeps supplies optional read-only archive status and user existence validation.
type DebugLogConfigDeps struct {
	StatusProvider func(ctx context.Context) requestlog.ArchiveWorkerStatus
	UserExists     func(ctx context.Context, userID string) (bool, error)
}

func buildDebugLogConfigResponse(
	ctx context.Context,
	cfg config.DebugLogConfig,
	revision int64,
	deps DebugLogConfigDeps,
) gin.H {
	archiveUserIDs := cfg.ArchiveUserIDs
	if archiveUserIDs == nil {
		archiveUserIDs = []string{}
	}
	archiveAPIKeyIDs := cfg.ArchiveAPIKeyIDs
	if archiveAPIKeyIDs == nil {
		archiveAPIKeyIDs = []int64{}
	}

	var status requestlog.ArchiveWorkerStatus
	if deps.StatusProvider != nil {
		status = deps.StatusProvider(ctx)
	}

	return gin.H{
		"showResponseModelToUsers": cfg.ShowResponseModelToUsers,
		"enabled":                  cfg.Enabled,
		"retentionHours":           cfg.GetRetentionHours(), // legacy, for backward compatibility
		"fullRetentionHours":       cfg.GetFullRetentionHours(),
		"headerRetentionHours":     cfg.GetHeaderRetentionHours(),
		"headerRetentionForever":   cfg.HeaderRetentionForever,
		"maxBodySize":              cfg.GetMaxBodySize(),
		"revision":                 revision,
		"archiveUserIds":           archiveUserIDs,
		"archiveApiKeyIds":         archiveAPIKeyIDs,
		"archiveConfigured":        status.ArchiveConfigured,
		"archiveConnected":         status.ArchiveConnected,
		"archiveSchemaReady":       status.ArchiveSchemaReady,
		"archiveLastSuccessAt":     status.ArchiveLastSuccessAt,
		"archiveLastErrorCategory": status.ArchiveLastErrorCategory,
		"archivePendingCount":      status.ArchivePendingCount,
		"archiveOldestPendingAt":   status.ArchiveOldestPendingAt,
		"archiveInventoryError":    status.ArchiveInventoryError,
	}
}

func GetDebugLogConfig(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return GetDebugLogConfigWithDeps(cfgManager, DebugLogConfigDeps{})
}

func GetDebugLogConfigWithDeps(cfgManager *config.ConfigManager, deps DebugLogConfigDeps) gin.HandlerFunc {
	return func(c *gin.Context) {
		cfg, revision := cfgManager.GetDebugLogConfigWithRevision()
		writeConfigRevisionETag(c, revision)
		c.JSON(http.StatusOK, buildDebugLogConfigResponse(c.Request.Context(), cfg, revision, deps))
	}
}

func UpdateDebugLogConfig(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return UpdateDebugLogConfigWithDeps(cfgManager, DebugLogConfigDeps{})
}

func UpdateDebugLogConfigWithDeps(cfgManager *config.ConfigManager, deps DebugLogConfigDeps) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			ShowResponseModelToUsers *bool     `json:"showResponseModelToUsers"`
			Enabled                  *bool     `json:"enabled"`
			RetentionHours           *int      `json:"retentionHours"` // legacy, for backward compatibility
			FullRetentionHours       *int      `json:"fullRetentionHours"`
			HeaderRetentionHours     *int      `json:"headerRetentionHours"`
			HeaderRetentionForever   *bool     `json:"headerRetentionForever"`
			MaxBodySize              *int      `json:"maxBodySize"`
			ArchiveUserIDs           *[]string `json:"archiveUserIds"`
			ArchiveAPIKeyIDs         *[]int64  `json:"archiveApiKeyIds"`
			ExpectedRevision         *int64    `json:"expectedRevision"`
		}

		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		headerRevision, ok := parseIfMatchExpectedRevision(c)
		if !ok {
			return
		}
		expectedRevision := req.ExpectedRevision
		if expectedRevision != nil && headerRevision != nil && *expectedRevision != *headerRevision {
			c.JSON(http.StatusConflict, gin.H{"error": "Configuration changed; reload and retry"})
			return
		}
		if expectedRevision == nil {
			expectedRevision = headerRevision
		}

		if req.ArchiveUserIDs != nil {
			seen := make(map[string]struct{}, len(*req.ArchiveUserIDs))
			for _, raw := range *req.ArchiveUserIDs {
				uid := strings.TrimSpace(raw)
				if uid == "" {
					c.JSON(http.StatusBadRequest, gin.H{"error": "archiveUserIds cannot contain empty user IDs"})
					return
				}
				if _, exists := seen[uid]; exists {
					continue
				}
				seen[uid] = struct{}{}
				if deps.UserExists != nil {
					exists, err := deps.UserExists(c.Request.Context(), uid)
					if err != nil {
						c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to verify archive user"})
						return
					}
					if !exists {
						c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("Unknown archive user ID: %s", uid)})
						return
					}
				}
			}
		}

		patch := config.DebugLogConfigPatch{
			ShowResponseModelToUsers: req.ShowResponseModelToUsers,
			Enabled:                  req.Enabled,
			RetentionHours:           req.RetentionHours,
			FullRetentionHours:       req.FullRetentionHours,
			HeaderRetentionHours:     req.HeaderRetentionHours,
			HeaderRetentionForever:   req.HeaderRetentionForever,
			MaxBodySize:              req.MaxBodySize,
			ArchiveUserIDs:           req.ArchiveUserIDs,
			ArchiveAPIKeyIDs:         req.ArchiveAPIKeyIDs,
		}

		cfg, revision, err := cfgManager.UpdateDebugLogConfigPatch(patch, expectedRevision)
		if err != nil {
			if writeStaleConfigConflict(c, err) {
				return
			}
			if errors.Is(err, config.ErrInvalidDebugLogConfig) {
				c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		writeConfigRevisionETag(c, revision)
		c.JSON(http.StatusOK, buildDebugLogConfigResponse(c.Request.Context(), cfg, revision, deps))
	}
}

func GetUserAgentConfig(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.JSON(http.StatusOK, cfgManager.GetUserAgentConfig())
	}
}

func UpdateUserAgentConfig(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Messages *struct {
				Latest *string `json:"latest"`
			} `json:"messages"`
			Responses *struct {
				Latest *string `json:"latest"`
			} `json:"responses"`
		}

		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		cfg := cfgManager.GetUserAgentConfig()
		if req.Messages != nil && req.Messages.Latest != nil {
			cfg.Messages.Latest = strings.TrimSpace(*req.Messages.Latest)
		}
		if req.Responses != nil && req.Responses.Latest != nil {
			cfg.Responses.Latest = strings.TrimSpace(*req.Responses.Latest)
		}

		if err := cfgManager.UpdateUserAgentConfig(cfg); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		c.JSON(http.StatusOK, cfgManager.GetUserAgentConfig())
	}
}

func GetOutboundHeaderPolicy(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		cfg := cfgManager.GetOutboundHeaderPolicy()
		c.JSON(http.StatusOK, gin.H{
			"enabled":    cfg.Enabled,
			"stripRules": cfg.StripRules,
		})
	}
}

func UpdateOutboundHeaderPolicy(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Enabled    *bool    `json:"enabled"`
			StripRules []string `json:"stripRules"`
		}

		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		cfg := cfgManager.GetOutboundHeaderPolicy()
		if req.Enabled != nil {
			cfg.Enabled = *req.Enabled
		}
		if req.StripRules != nil {
			cfg.StripRules = req.StripRules
		}

		if err := cfgManager.UpdateOutboundHeaderPolicy(cfg); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		savedCfg := cfgManager.GetOutboundHeaderPolicy()
		c.JSON(http.StatusOK, gin.H{
			"enabled":    savedCfg.Enabled,
			"stripRules": savedCfg.StripRules,
		})
	}
}

func GetResponsesWebSocketConfig(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		cfg := cfgManager.GetResponsesWebSocketConfig()
		c.JSON(http.StatusOK, gin.H{
			"enabled": cfg.Enabled,
		})
	}
}

func UpdateResponsesWebSocketConfig(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Enabled *bool `json:"enabled"`
		}

		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		cfg := cfgManager.GetResponsesWebSocketConfig()
		if req.Enabled != nil {
			cfg.Enabled = *req.Enabled
		}

		if err := cfgManager.UpdateResponsesWebSocketConfig(cfg); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}

		savedCfg := cfgManager.GetResponsesWebSocketConfig()
		c.JSON(http.StatusOK, gin.H{
			"enabled": savedCfg.Enabled,
		})
	}
}

func GetFailoverConfig(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		cfg := cfgManager.GetFailoverConfig()
		c.JSON(http.StatusOK, gin.H{
			"enabled": cfg.Enabled,
			"rules":   cfg.Rules,
			// Returned so the editor round-trips it. Without this the dialog would open
			// showing no cooldown and save that back, silently resetting it.
			"modelMismatchCooldownSeconds": cfg.ModelMismatchCooldownSeconds,
		})
	}
}

func UpdateFailoverConfig(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Enabled                      *bool                 `json:"enabled"`
			Rules                        []config.FailoverRule `json:"rules"`
			ModelMismatchCooldownSeconds *int                  `json:"modelMismatchCooldownSeconds"`
		}

		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}

		cfg := cfgManager.GetFailoverConfig()

		if req.Enabled != nil {
			cfg.Enabled = *req.Enabled
		}
		if req.ModelMismatchCooldownSeconds != nil {
			if *req.ModelMismatchCooldownSeconds < 0 {
				c.JSON(http.StatusBadRequest, gin.H{"error": "modelMismatchCooldownSeconds cannot be negative"})
				return
			}
			cfg.ModelMismatchCooldownSeconds = *req.ModelMismatchCooldownSeconds
		}
		if req.Rules != nil {
			// Validate rules
			for i, rule := range req.Rules {
				if rule.ErrorCodes == "" {
					c.JSON(http.StatusBadRequest, gin.H{"error": "Rule " + strconv.Itoa(i+1) + " is missing error codes"})
					return
				}

				// Validate ActionChain if present
				if rule.ActionChain != nil {
					// Reject empty actionChain - use {Action: "none"} instead
					if len(rule.ActionChain) == 0 {
						c.JSON(http.StatusBadRequest, gin.H{
							"error": "Rule " + strconv.Itoa(i+1) + " actionChain cannot be empty; use {\"action\":\"none\"} to return an error",
						})
						return
					}
					for j, step := range rule.ActionChain {
						switch step.Action {
						case config.ActionRetry, config.ActionFailover, config.ActionSuspend, config.ActionReturnError:
						// Valid action
						default:
							c.JSON(http.StatusBadRequest, gin.H{
								"error": "Rule " + strconv.Itoa(i+1) + " step " + strconv.Itoa(j+1) + " has invalid action: " + step.Action,
							})
							return
						}
					}

				} else if rule.Action == "" {
					// Reject rules with neither actionChain nor legacy action
					c.JSON(http.StatusBadRequest, gin.H{
						"error": "Rule " + strconv.Itoa(i+1) + " must specify either actionChain or action",
					})
					return
				}
			}
			cfg.Rules = req.Rules
		}

		if err := cfgManager.UpdateFailoverConfig(cfg); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		savedCfg := cfgManager.GetFailoverConfig()

		c.JSON(http.StatusOK, gin.H{
			"enabled":                      savedCfg.Enabled,
			"rules":                        savedCfg.Rules,
			"modelMismatchCooldownSeconds": savedCfg.ModelMismatchCooldownSeconds,
		})
	}
}

func ResetFailoverConfig(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		cfg := config.FailoverConfig{
			Enabled: false,
			Rules:   config.GetDefaultFailoverRules(),
		}

		if err := cfgManager.UpdateFailoverConfig(cfg); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		savedCfg := cfgManager.GetFailoverConfig()

		c.JSON(http.StatusOK, gin.H{
			"enabled":                      savedCfg.Enabled,
			"rules":                        savedCfg.Rules,
			"modelMismatchCooldownSeconds": savedCfg.ModelMismatchCooldownSeconds,
		})
	}
}

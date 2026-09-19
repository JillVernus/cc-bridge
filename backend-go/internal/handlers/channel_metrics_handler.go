package handlers

import (
	"strconv"
	"strings"
	"time"

	configpkg "github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/metrics"
	"github.com/JillVernus/cc-bridge/internal/scheduler"
	"github.com/gin-gonic/gin"
)

type metricsChannelType string

const (
	metricsChannelTypeMessages  metricsChannelType = "messages"
	metricsChannelTypeResponses metricsChannelType = "responses"
	metricsChannelTypeGemini    metricsChannelType = "gemini"
	metricsChannelTypeChat      metricsChannelType = "chat"
)

func GetChannelMetrics(metricsManager *metrics.MetricsManager, cfgManager *configpkg.ConfigManager) gin.HandlerFunc {
	return getChannelMetricsByType(metricsManager, cfgManager, metricsChannelTypeMessages)
}

func GetResponsesChannelMetrics(metricsManager *metrics.MetricsManager, cfgManager *configpkg.ConfigManager) gin.HandlerFunc {
	return getChannelMetricsByType(metricsManager, cfgManager, metricsChannelTypeResponses)
}

func GetGeminiChannelMetrics(metricsManager *metrics.MetricsManager, cfgManager *configpkg.ConfigManager) gin.HandlerFunc {
	return getChannelMetricsByType(metricsManager, cfgManager, metricsChannelTypeGemini)
}

func getChannelMetricsByType(metricsManager *metrics.MetricsManager, cfgManager *configpkg.ConfigManager, channelType metricsChannelType) gin.HandlerFunc {
	return func(c *gin.Context) {
		reconcileMetricsWithConfig(metricsManager, cfgManager, channelType)
		allMetrics := metricsManager.GetAllMetrics()

		result := make([]gin.H, 0, len(allMetrics))
		for _, m := range allMetrics {
			if m == nil {
				continue
			}
			failureRate := metricsManager.CalculateFailureRate(m.ChannelIndex)
			successRate := (1 - failureRate) * 100

			timeWindowStats := metricsManager.GetAllTimeWindowStats(m.ChannelIndex)

			item := gin.H{
				"channelIndex":        m.ChannelIndex,
				"channelId":           strings.TrimSpace(m.ChannelID),
				"requestCount":        m.RequestCount,
				"successCount":        m.SuccessCount,
				"failureCount":        m.FailureCount,
				"successRate":         successRate,
				"errorRate":           failureRate * 100,
				"consecutiveFailures": m.ConsecutiveFailures,
				"latency":             0,
				"timeWindows":         timeWindowStats,
				"recentCalls":         m.RecentCalls,
			}

			if m.LastSuccessAt != nil {
				item["lastSuccessAt"] = m.LastSuccessAt.Format("2006-01-02T15:04:05Z07:00")
			}
			if m.LastFailureAt != nil {
				item["lastFailureAt"] = m.LastFailureAt.Format("2006-01-02T15:04:05Z07:00")
			}
			if m.CircuitBrokenAt != nil {
				item["circuitBrokenAt"] = m.CircuitBrokenAt.Format("2006-01-02T15:04:05Z07:00")
			}

			result = append(result, item)
		}

		c.JSON(200, result)
	}
}

func reconcileMetricsWithConfig(metricsManager *metrics.MetricsManager, cfgManager *configpkg.ConfigManager, channelType metricsChannelType) {
	if metricsManager == nil || cfgManager == nil {
		return
	}

	cfg := cfgManager.GetConfig()
	var upstreams []configpkg.UpstreamConfig
	switch channelType {
	case metricsChannelTypeResponses:
		upstreams = cfg.ResponsesUpstream
	case metricsChannelTypeGemini:
		upstreams = cfg.GeminiUpstream
	case metricsChannelTypeChat:
		upstreams = cfg.ChatUpstream
	default:
		upstreams = cfg.Upstream
	}

	expectations := make([]metrics.ChannelIdentityExpectation, 0, len(upstreams))
	for i := range upstreams {
		expectations = append(expectations, metrics.ChannelIdentityExpectation{
			ChannelIndex: i,
			ChannelID:    strings.TrimSpace(upstreams[i].ID),
			ChannelName:  strings.TrimSpace(upstreams[i].Name),
		})
	}
	metricsManager.ReconcileChannelIdentities(expectations)
}

func ResumeChannel(sch *scheduler.ChannelScheduler, isResponses bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel ID"})
			return
		}

		sch.ResetChannelMetrics(id, isResponses)

		c.JSON(200, gin.H{
			"success": true,
			"message": "Channel restored and error count reset",
		})
	}
}

func GetSchedulerStats(sch *scheduler.ChannelScheduler) gin.HandlerFunc {
	return func(c *gin.Context) {
		channelType := strings.ToLower(c.Query("type"))

		var metricsManager *metrics.MetricsManager
		var isMultiChannel bool
		var activeCount int

		switch channelType {
		case "responses":
			metricsManager = sch.GetResponsesMetricsManager()
			isMultiChannel = sch.IsMultiChannelMode(true)
			activeCount = sch.GetActiveChannelCount(true)
		case "gemini":
			metricsManager = sch.GetGeminiMetricsManager()
			isMultiChannel = sch.IsGeminiMultiChannelMode()
			activeCount = sch.GetActiveGeminiChannelCount()
		case "chat":
			metricsManager = sch.GetChatMetricsManager()
			isMultiChannel = sch.IsChatMultiChannelMode()
			activeCount = sch.GetActiveChatChannelCount()
		default:
			metricsManager = sch.GetMessagesMetricsManager()
			isMultiChannel = sch.IsMultiChannelMode(false)
			activeCount = sch.GetActiveChannelCount(false)
		}

		stats := gin.H{
			"multiChannelMode":    isMultiChannel,
			"activeChannelCount":  activeCount,
			"traceAffinityCount":  sch.GetTraceAffinityManager().Size(),
			"traceAffinityTTL":    sch.GetTraceAffinityManager().GetTTL().String(),
			"failureThreshold":    metricsManager.GetFailureThreshold() * 100,
			"windowSize":          metricsManager.GetWindowSize(),
			"circuitRecoveryTime": metricsManager.GetCircuitRecoveryTime().String(),
		}

		// Channels being routed around after a substituted model. This is the endpoint the
		// debugging guide already points at for "why was this channel not picked", so the
		// answer belongs here rather than behind a concept of its own. Never nil, so the
		// client can render an empty list without a special case.
		cooling := sch.ModelCooldown().Active()
		if cooling == nil {
			cooling = []scheduler.ModelCooldownEntry{}
		}
		stats["modelCooldowns"] = cooling
		stats["modelMismatchCooldownSeconds"] = int(sch.ModelMismatchCooldown() / time.Second)

		c.JSON(200, stats)
	}
}

// ClearModelCooldown resumes channels held back after a substituted model, at three
// granularities: one channel and model, every model on a channel, or everything. Admins
// reach for it when they know an upstream recovered before its cooldown lapses — until now
// the only way to do that was to restart the service.
func ClearModelCooldown(sch *scheduler.ChannelScheduler) gin.HandlerFunc {
	return func(c *gin.Context) {
		channelID := strings.TrimSpace(c.Query("channelId"))
		model := strings.TrimSpace(c.Query("model"))

		// A model without a channel would clear that model across every channel, which no
		// admin workflow asks for and which silently does more than it looks like it does.
		if channelID == "" && model != "" {
			c.JSON(400, gin.H{"error": "model requires channelId"})
			return
		}

		c.JSON(200, gin.H{"cleared": sch.ModelCooldown().Clear(channelID, model)})
	}
}

func SetChannelPromotion(cfgManager ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel ID"})
			return
		}

		var req struct {
			Duration int `json:"duration"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request parameters"})
			return
		}

		duration := time.Duration(req.Duration) * time.Second
		if err := cfgManager.SetChannelPromotion(id, duration); err != nil {
			if writeStaleConfigConflict(c, err) {
				return
			}
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}

		if req.Duration <= 0 {
			c.JSON(200, gin.H{
				"success": true,
				"message": "Channel promotion cleared",
			})
		} else {
			c.JSON(200, gin.H{
				"success":  true,
				"message":  "Channel promotion set",
				"duration": req.Duration,
			})
		}
	}
}

func SetResponsesChannelPromotion(cfgManager ResponsesConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		idStr := c.Param("id")
		id, err := strconv.Atoi(idStr)
		if err != nil {
			c.JSON(400, gin.H{"error": "Invalid channel ID"})
			return
		}

		var req struct {
			Duration int `json:"duration"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request parameters"})
			return
		}

		duration := time.Duration(req.Duration) * time.Second
		if err := cfgManager.SetResponsesChannelPromotion(id, duration); err != nil {
			if writeStaleConfigConflict(c, err) {
				return
			}
			c.JSON(400, gin.H{"error": err.Error()})
			return
		}

		if req.Duration <= 0 {
			c.JSON(200, gin.H{
				"success": true,
				"message": "Responses Channel promotion cleared",
			})
		} else {
			c.JSON(200, gin.H{
				"success":  true,
				"message":  "Responses Channel promotion set",
				"duration": req.Duration,
			})
		}
	}
}

type ConfigManager interface {
	SetChannelPromotion(index int, duration time.Duration) error
}

type ResponsesConfigManager interface {
	SetResponsesChannelPromotion(index int, duration time.Duration) error
}

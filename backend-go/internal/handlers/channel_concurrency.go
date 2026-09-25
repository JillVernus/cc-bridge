package handlers

import (
	"log"
	"net/http"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/gin-gonic/gin"
)

const slotWaitDisconnectedError = "client disconnected while waiting for a channel slot"

// acquireChannelConcurrency takes an in-flight slot on the channel about to be called.
// A full channel is busy, not broken: callers fail over or answer 429 but never record
// the rejection as a channel failure, so a saturated channel cannot trip the breaker.
// The returned Release must run once the upstream call is over; callers both defer it
// and call it right after the attempt, and it is safe to call twice.
func acquireChannelConcurrency(c *gin.Context, limiter *middleware.ChannelRateLimiter, upstream *config.UpstreamConfig, pool string) middleware.ChannelConcurrencyResult {
	result := limiter.AcquireConcurrency(c.Request.Context(), upstream, pool)
	if !result.Allowed {
		log.Printf("🚦 [Channel Concurrency] Channel %d (%s): %v", upstream.Index, upstream.Name, result.Error)
	} else if result.Queued {
		log.Printf("✅ [Channel Concurrency] Channel %d (%s): slot granted after %v queue wait",
			upstream.Index, upstream.Name, result.WaitDuration)
	}
	return result
}

// finalizeSlotWaitDisconnect records a client that gave up while queued for a slot, in the
// same 499 shape as a disconnect during the upstream call. Left pending, the entry would
// sit until the stale-pending sweeper relabels it a timeout.
func finalizeSlotWaitDisconnect(reqLogManager *requestlog.Manager, requestLogID string, startTime time.Time, model, endpoint string, upstream *config.UpstreamConfig, channelIndex int, channelName string) {
	if reqLogManager == nil || requestLogID == "" {
		return
	}
	completeTime := time.Now()
	_ = reqLogManager.Update(requestLogID, &requestlog.RequestLog{
		Status:       requestlog.StatusError,
		CompleteTime: completeTime,
		DurationMs:   completeTime.Sub(startTime).Milliseconds(),
		Model:        model,
		Type:         upstream.ServiceType,
		ProviderName: upstream.Name,
		HTTPStatus:   499,
		ChannelID:    channelIndex,
		ChannelName:  channelName,
		Endpoint:     endpoint,
		Error:        slotWaitDisconnectedError,
	})
}

// targetLimiterPool names the limiter pool of the channel a selection resolved to.
// Composite channels can route across the Messages and Responses pools, and a channel's
// slots must be counted in its own pool whichever endpoint the request came in on.
func targetLimiterPool(targetPool string) string {
	if config.NormalizeCompositeTargetPool(targetPool) == config.CompositeTargetPoolResponses {
		return "responses"
	}
	return "messages"
}

// channelConcurrencyEntry is one concurrency-limited channel's live slot usage
type channelConcurrencyEntry struct {
	Pool         string `json:"pool"`
	ChannelID    string `json:"channelId"`
	Name         string `json:"name"`
	Limit        int    `json:"limit"`
	InFlight     int    `json:"inFlight"`
	Queued       int    `json:"queued"`
	QueueEnabled bool   `json:"queueEnabled"`
}

// GetChannelConcurrency lists every channel with a concurrency limit, across all four
// pools, with its in-flight and waiting request counts. Admin-only: it names channels.
func GetChannelConcurrency(cfgManager *config.ConfigManager, limiter *middleware.ChannelRateLimiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		cfg := cfgManager.GetConfig()
		pools := []struct {
			name     string
			channels []config.UpstreamConfig
		}{
			{"messages", cfg.Upstream},
			{"responses", cfg.ResponsesUpstream},
			{"gemini", cfg.GeminiUpstream},
			{"chat", cfg.ChatUpstream},
		}

		entries := make([]channelConcurrencyEntry, 0)
		for _, pool := range pools {
			for i := range pool.channels {
				upstream := &pool.channels[i]
				if upstream.MaxConcurrent <= 0 {
					continue
				}
				status := limiter.GetConcurrencyStatus(upstream, pool.name)
				entries = append(entries, channelConcurrencyEntry{
					Pool:         pool.name,
					ChannelID:    upstream.ID,
					Name:         upstream.Name,
					Limit:        upstream.MaxConcurrent,
					InFlight:     status.InFlight,
					Queued:       status.Queued,
					QueueEnabled: upstream.ConcurrencyQueueEnabled,
				})
			}
		}

		c.JSON(http.StatusOK, gin.H{"channels": entries})
	}
}

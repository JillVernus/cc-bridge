package handlers

import (
	"log"
	"net/http"
	"time"

	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/scheduler"
	"github.com/gin-gonic/gin"
)

func applyAPIKeyModelAssignment(c *gin.Context, pool, model string) bool {
	if value, exists := c.Get(middleware.ContextKeyValidatedKey); exists {
		if key, ok := value.(*apikey.ValidatedKey); ok {
			if id := key.AssignedChannel(pool, model); id != "" {
				c.Request = c.Request.WithContext(scheduler.WithModelAssignment(c.Request.Context(), pool, id))
				return true
			}
		}
	}
	return false
}

// Capacity is not an upstream failure: keep assigned requests local even on queue timeout.
func stopAssignedCapacityFailure(c *gin.Context, logs *requestlog.Manager, logID string, start time.Time, model string, upstream *config.UpstreamConfig, pool string, err error) bool {
	if upstream.ID == "" || upstream.ID != scheduler.AssignedChannel(c.Request.Context(), pool) {
		return false
	}
	if logs != nil && logID != "" {
		if updateErr := logs.Update(logID, &requestlog.RequestLog{Status: requestlog.StatusError, CompleteTime: time.Now(), DurationMs: time.Since(start).Milliseconds(), Model: model, Type: upstream.ServiceType, ProviderName: upstream.Name, ChannelID: upstream.Index, ChannelName: upstream.Name, HTTPStatus: http.StatusTooManyRequests, Error: err.Error()}); updateErr != nil {
			log.Printf("failed to finalize assigned capacity rejection: %v", updateErr)
		}
	}
	c.JSON(http.StatusTooManyRequests, gin.H{"error": "assigned upstream capacity unavailable", "code": "UPSTREAM_CAPACITY_UNAVAILABLE"})
	return true
}

// Match the existing handlers' key failure and quota-suspension effects.
func applyAssignedFailoverState(cfg *config.ConfigManager, logs *requestlog.Manager, upstream *config.UpstreamConfig, pool, credential string, status int, decision config.FailoverDecision) {
	if decision.MarkKeyFailed {
		cfg.MarkKeyAsFailed(credential)
	}
	if decision.DeprioritizeKey && status == http.StatusTooManyRequests && pool == "responses" {
		if err := cfg.DeprioritizeAPIKey(credential); err != nil {
			log.Printf("failed to deprioritize assigned upstream credential: %v", err)
		}
	}
	if decision.SuspendChannel && logs != nil {
		until := time.Now().Add(5 * time.Minute)
		if upstream.QuotaResetAt != nil && upstream.QuotaResetAt.After(time.Now()) {
			until = *upstream.QuotaResetAt
		}
		if err := logs.SuspendChannel(upstream.Index, pool, until, decision.Reason); err != nil {
			log.Printf("failed to suspend assigned upstream: %v", err)
		}
	}
}

package handlers

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/auth/codex"
	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/continuethinking"
	"github.com/JillVernus/cc-bridge/internal/converters"
	"github.com/JillVernus/cc-bridge/internal/httpclient"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/pricing"
	"github.com/JillVernus/cc-bridge/internal/providers"
	"github.com/JillVernus/cc-bridge/internal/quota"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/scheduler"
	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/JillVernus/cc-bridge/internal/types"
	"github.com/JillVernus/cc-bridge/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// codexTokenManager is a shared token manager for OAuth token refresh
var codexTokenManager = codex.NewTokenManager()

// codexOAuthResponsesEndpoint is overridable for tests; production uses ChatGPT Codex endpoint.
var codexOAuthResponsesEndpoint = "https://chatgpt.com/backend-api/codex/responses"

// trackResponsesUsage tracks usage for Responses API channels based on quota type
func trackResponsesUsage(usageManager *quota.UsageManager, upstream *config.UpstreamConfig, model string, cost float64) {
	if usageManager == nil || upstream.QuotaType == "" {
		return
	}

	// Check if this model should be counted for quota
	if !upstream.ShouldCountQuota(model) {
		return
	}

	var amount float64
	switch upstream.QuotaType {
	case "requests":
		amount = 1
	case "credit":
		amount = cost
	default:
		return
	}

	if err := usageManager.IncrementResponsesUsage(upstream.Index, amount); err != nil {
		log.Printf("⚠️ quota usage tracking failed (Responses, channelIndex=%d): %v", upstream.Index, err)
	}
}

func resolveResponsesRequestLogChannelContext(selection *scheduler.SelectionResult, fallback *config.UpstreamConfig) (int, string) {
	if selection != nil {
		if selection.CompositeUpstream != nil && selection.CompositeChannelIndex >= 0 {
			return selection.CompositeChannelIndex, strings.TrimSpace(selection.CompositeUpstream.Name)
		}
		if selection.Upstream != nil {
			return selection.ChannelIndex, strings.TrimSpace(selection.Upstream.Name)
		}
	}
	if fallback != nil {
		return fallback.Index, strings.TrimSpace(fallback.Name)
	}
	return -1, ""
}

func responsesTransport(stream bool) string {
	if stream {
		return "sse"
	}
	return "http"
}

func ResponsesHandler(
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	sessionManager *session.SessionManager,
	channelScheduler *scheduler.ChannelScheduler,
	reqLogManager *requestlog.Manager,
) gin.HandlerFunc {
	return ResponsesHandlerWithAPIKey(envCfg, cfgManager, sessionManager, channelScheduler, reqLogManager, nil, nil, nil, nil)
}

func ResponsesHandlerWithAPIKey(
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	sessionManager *session.SessionManager,
	channelScheduler *scheduler.ChannelScheduler,
	reqLogManager *requestlog.Manager,
	apiKeyManager *apikey.Manager,
	usageManager *quota.UsageManager,
	failoverTracker *config.FailoverTracker,
	channelRateLimiter *middleware.ChannelRateLimiter,
) gin.HandlerFunc {
	sessionSearch := newSessionSearch()
	return gin.HandlerFunc(func(c *gin.Context) {
		c.Set(contextKeySessionSearch, sessionSearch)
		if _, exists := c.Get(middleware.ContextKeyAPIKeyID); !exists {
			middleware.ProxyAuthMiddlewareWithAPIKey(envCfg, apiKeyManager)(c)
			if c.IsAborted() {
				return
			}
		}

		// Check endpoint permission
		if vk, exists := c.Get(middleware.ContextKeyValidatedKey); exists {
			if validatedKey, ok := vk.(*apikey.ValidatedKey); ok && validatedKey != nil {
				if !validatedKey.CheckEndpointPermission("responses") {
					c.JSON(403, gin.H{
						"error": "Endpoint /v1/responses not allowed for this API key",
						"code":  "ENDPOINT_NOT_ALLOWED",
					})
					return
				}
			}
		}

		startTime := time.Now()

		maxBodyMB := envCfg.MaxRequestBodyMB
		if maxBodyMB <= 0 {
			maxBodyMB = 20
		}
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, int64(maxBodyMB)*1024*1024)

		bodyBytes, err := io.ReadAll(c.Request.Body)
		if err != nil {
			var maxBytesErr *http.MaxBytesError
			if errors.As(err, &maxBytesErr) {
				c.JSON(http.StatusRequestEntityTooLarge, gin.H{
					"error":   "Request body too large",
					"message": fmt.Sprintf("Maximum allowed request size is %d MB", maxBodyMB),
				})
				return
			}
			c.JSON(400, gin.H{"error": "Failed to read request body"})
			return
		}
		c.Request.Body = io.NopCloser(bytes.NewReader(bodyBytes))

		// Store request data for debug logging
		StoreDebugRequestData(c, bodyBytes)

		if rejectAmbiguousRequest(c, bodyBytes) {
			return
		}

		var responsesReq types.ResponsesRequest
		if len(bodyBytes) > 0 {
			_ = json.Unmarshal(bodyBytes, &responsesReq)
		}

		// Check model permission
		if vk, exists := c.Get(middleware.ContextKeyValidatedKey); exists {
			if validatedKey, ok := vk.(*apikey.ValidatedKey); ok && validatedKey != nil {
				if !validatedKey.CheckModelPermission(responsesReq.Model) {
					c.JSON(403, gin.H{
						"error": fmt.Sprintf("Model %s not allowed for this API key", responsesReq.Model),
						"code":  "MODEL_NOT_ALLOWED",
					})
					return
				}
			}
		}

		promptCacheKey := strings.TrimSpace(gjson.GetBytes(bodyBytes, "prompt_cache_key").String())
		compoundUserID := ""
		userID := ""
		sessionID := ""
		if promptCacheKey != "" {
			userID = "codex"
			sessionID = promptCacheKey
			compoundUserID = promptCacheKey
		} else {
			compoundUserID = extractConversationID(c, bodyBytes)
			userID, sessionID = parseClaudeCodeUserID(compoundUserID)
		}

		reasoningEffort := utils.ExtractResponsesReasoningEffort(bodyBytes, c.GetHeader("X-Codex-Turn-Metadata"))

		serviceTier := normalizeResponsesServiceTier(gjson.GetBytes(bodyBytes, "service_tier").String())
		if serviceTier == "" {
			// Messages→Responses bridge: check speed field
			speed := gjson.GetBytes(bodyBytes, "speed").String()
			if strings.EqualFold(speed, "fast") {
				serviceTier = "priority"
			}
		}
		isFastMode := normalizeResponsesServiceTier(serviceTier) == "priority"

		var apiKeyID *int64
		if id, exists := c.Get(middleware.ContextKeyAPIKeyID); exists {
			if idVal, ok := id.(int64); ok {
				apiKeyID = &idVal
			}
		}

		var requestLogID string
		if reqLogManager != nil {
			pendingLog := &requestlog.RequestLog{
				Status:          requestlog.StatusPending,
				InitialTime:     startTime,
				Model:           responsesReq.Model,
				ReasoningEffort: reasoningEffort,
				ServiceTier:     serviceTier,
				Stream:          responsesReq.Stream,
				Transport:       responsesTransport(responsesReq.Stream),
				Endpoint:        "/v1/responses",
				ClientID:        userID,
				SessionID:       sessionID,
				APIKeyID:        apiKeyID,
			}
			if err := reqLogManager.Add(pendingLog); err != nil {
				log.Printf("⚠️ failed to create pending request log: %v", err)
			} else {
				requestLogID = pendingLog.ID
			}
		}

		isMultiChannel := applyAPIKeyModelAssignment(c, "responses", responsesReq.Model) || channelScheduler.IsMultiChannelMode(true) // true = isResponses

		// Get allowed channels from API key permissions. Composite targets are checked
		// against the pool they live in, so both allow-lists are needed.
		allowedChannelsMsg, allowedChannels := responsesAllowedChannels(c)

		if isMultiChannel {
			// Multi-channel mode: use scheduler with failover
			handleMultiChannelResponses(c, envCfg, cfgManager, channelScheduler, sessionManager, bodyBytes, responsesReq, userID, sessionID, apiKeyID, reasoningEffort, serviceTier, isFastMode, startTime, reqLogManager, requestLogID, usageManager, allowedChannels, allowedChannelsMsg, failoverTracker, channelRateLimiter)
		} else {
			handleSingleChannelResponses(c, envCfg, cfgManager, channelScheduler, sessionManager, bodyBytes, responsesReq, startTime, reqLogManager, requestLogID, usageManager, allowedChannels, allowedChannelsMsg, failoverTracker, userID, sessionID, apiKeyID, channelRateLimiter, serviceTier, isFastMode)
		}
	})
}

// applyCompositeTargetModel rewrites the outgoing model when a composite routing rule
// overrides it. It returns a copy; the caller's original body is left untouched so a
// later attempt on another channel still sends the client's model.
func applyCompositeTargetModel(bodyBytes []byte, requestedModel string, resolvedModel string) ([]byte, bool) {
	resolved := strings.TrimSpace(resolvedModel)
	if resolved == "" || resolved == strings.TrimSpace(requestedModel) {
		return bodyBytes, false
	}
	rewritten, err := sjson.SetBytes(bodyBytes, "model", resolved)
	if err != nil {
		log.Printf("⚠️ [Composite/Responses] failed to apply target model '%s': %v", resolved, err)
		return bodyBytes, false
	}
	return rewritten, true
}

// responsesCompositeACLFilter enforces the API key's per-pool channel permissions on a
// composite's routing target. Being allowed to use a composite is not permission to reach
// the channel it routes to, and a legacy composite may bridge into the Messages pool, so a
// target is checked against the allow-list of its own pool.
func responsesCompositeACLFilter(allowedMessages []string, allowedResponses []string) scheduler.CompositeTargetFilter {
	if len(allowedMessages) == 0 && len(allowedResponses) == 0 {
		return nil
	}
	return func(target *config.UpstreamConfig, targetPool string) bool {
		if target == nil {
			return false
		}
		return isResolvedTargetAllowedForPool(strings.TrimSpace(target.ID), targetPool, allowedMessages, allowedResponses)
	}
}

// responsesAllowedChannels reads the validated API key's per-pool channel permissions.
// Both pools are needed because a legacy Responses composite may target Messages
// channels; a nil slice means "no restriction" for that pool.
func responsesAllowedChannels(c *gin.Context) (allowedMessages []string, allowedResponses []string) {
	if vk, exists := c.Get(middleware.ContextKeyValidatedKey); exists {
		if validatedKey, ok := vk.(*apikey.ValidatedKey); ok && validatedKey != nil {
			return validatedKey.GetAllowedChannelsByType("messages"), validatedKey.GetAllowedChannelsByType("responses")
		}
	}
	return nil, nil
}

// writeCompositeNoRouteError rejects a request whose model matches no rule on the
// selected Responses composite channel. The client-facing detail is sanitized for
// portal users so composite internals stay private.
func writeCompositeNoRouteError(
	c *gin.Context,
	cfgManager *config.ConfigManager,
	reqLogManager *requestlog.Manager,
	requestLogID string,
	detail string,
) {
	clientErrMsg := channelsUnavailableClientDetail(c, detail)
	body := gin.H{
		"error":   "no composite route for model",
		"details": clientErrMsg,
		"code":    "NO_COMPOSITE_MAPPING",
	}
	WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, http.StatusBadRequest, body)
}

// handleMultiChannelResponses handles multi-channel Responses API requests with failover support.
// When a channel fails and there are more channels to try, it logs the failed attempt
// with StatusFailover and creates a new pending log for the next attempt.
func handleMultiChannelResponses(
	c *gin.Context,
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	channelScheduler *scheduler.ChannelScheduler,
	sessionManager *session.SessionManager,
	bodyBytes []byte,
	responsesReq types.ResponsesRequest,
	clientID string,
	sessionID string,
	apiKeyID *int64,
	reasoningEffort string,
	serviceTier string,
	isFastMode bool,
	startTime time.Time,
	reqLogManager *requestlog.Manager,
	requestLogID string,
	usageManager *quota.UsageManager,
	allowedChannels []string,
	allowedChannelsMsg []string,
	failoverTracker *config.FailoverTracker,
	channelRateLimiter *middleware.ChannelRateLimiter,
) {
	failedChannels := make(map[int]bool)
	var lastError error
	var lastFailoverError *struct {
		Status       int
		Body         []byte
		FailoverInfo string
	}
	var lastFailedUpstream *config.UpstreamConfig
	var lastResolvedTargetPermissionErr error
	lastFailedLogChannelIndex := -1
	lastFailedLogChannelName := ""

	maxChannelAttempts := channelScheduler.GetActiveChannelCount(true)
	if scheduler.AssignedChannel(c.Request.Context(), "responses") != "" {
		maxChannelAttempts++
	} // true = isResponses
	shouldLogInfo := envCfg.ShouldLog("info")

	// Track current selection for composite failover chain
	var currentSelection *scheduler.SelectionResult

	// channelAttempt counts top-level channel selections.
	// Composite chain hops do not consume this budget.
	channelAttempt := 0
	for {
		var selection *scheduler.SelectionResult
		var err error

		// Check if we're continuing a composite failover chain.
		// Always delegate to GetNextCompositeFailover for sticky composite behavior;
		// it returns an error when the chain is exhausted.
		if currentSelection != nil && currentSelection.CompositeUpstream != nil {
			// Try next in composite failover chain
			selection, err = channelScheduler.GetNextCompositeFailover(currentSelection, true, failedChannels, nil, false)
			if err != nil {
				// Composite failover chain exhausted - do NOT try other channels
				// Return error to client immediately (sticky composite behavior)
				log.Printf("💥 [Composite/Responses] Failover chain exhausted for '%s': %v", currentSelection.CompositeUpstream.Name, err)

				// Update request log with final error status
				if reqLogManager != nil && requestLogID != "" {
					httpStatus := 503
					errMsg := fmt.Sprintf("composite channel '%s' failover chain exhausted", currentSelection.CompositeUpstream.Name)
					upstreamErr := ""
					failoverInfo := ""
					if lastFailoverError != nil && lastFailoverError.Status != 0 {
						httpStatus = lastFailoverError.Status
						upstreamErr = string(lastFailoverError.Body)
						failoverInfo = lastFailoverError.FailoverInfo
					}
					record := &requestlog.RequestLog{
						Status:          requestlog.StatusError,
						CompleteTime:    time.Now(),
						DurationMs:      time.Since(startTime).Milliseconds(),
						Model:           responsesReq.Model,
						ReasoningEffort: reasoningEffort,
						HTTPStatus:      httpStatus,
						Error:           errMsg,
						UpstreamError:   upstreamErr,
						FailoverInfo:    failoverInfo,
					}
					if lastFailedUpstream != nil {
						record.Type = lastFailedUpstream.ServiceType
						record.ProviderName = lastFailedUpstream.Name
					} else if currentSelection != nil && currentSelection.Upstream != nil {
						record.Type = currentSelection.Upstream.ServiceType
						record.ProviderName = currentSelection.Upstream.Name
					}
					logChannelIndex, logChannelName := resolveResponsesRequestLogChannelContext(currentSelection, lastFailedUpstream)
					if logChannelIndex >= 0 {
						record.ChannelID = logChannelIndex
					}
					if logChannelName != "" {
						record.ChannelName = logChannelName
					}
					_ = reqLogManager.Update(requestLogID, record)
				}

				// Return error response to client
				if lastFailoverError != nil {
					status := lastFailoverError.Status
					if status == 0 {
						status = 503
					}
					WriteUpstreamErrorWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, status, lastFailoverError.Body)
				} else {
					errMsg := fmt.Sprintf("composite channel '%s' failover chain exhausted", currentSelection.CompositeUpstream.Name)
					clientErrMsg := channelsUnavailableClientDetail(c, errMsg)
					WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, 503, gin.H{"type": "error", "error": gin.H{"type": "overloaded_error", "message": clientErrMsg}})
				}
				return
			}
		} else {
			// Normal channel selection
			if channelAttempt >= maxChannelAttempts {
				break
			}
			selection, err = channelScheduler.SelectChannel(c.Request.Context(), clientID, failedChannels, true, allowedChannels, responsesReq.Model)
			if err != nil {
				if lastResolvedTargetPermissionErr != nil && !errors.Is(err, scheduler.ErrNoAllowedChannels) {
					lastError = fmt.Errorf("%w: %s", scheduler.ErrNoAllowedChannels, lastResolvedTargetPermissionErr.Error())
				} else {
					lastError = err
				}
				break
			}
			channelAttempt++
		}

		currentSelection = selection

		upstream := selection.Upstream
		// Being allowed to use a composite is not permission to reach the channel it routes
		// to. Re-check the resolved target against the allow-list of its own pool before
		// forwarding. A denied target is recorded as failed; for an explicit Responses rule
		// there is nothing else to try, so the request ends in a sanitized permission error
		// rather than reaching a channel this key cannot use.
		if !isResolvedTargetAllowedForPool(strings.TrimSpace(upstream.ID), selection.TargetPool, allowedChannelsMsg, allowedChannels) {
			failedKey := selection.ChannelIndex
			if selection.FailedChannelKey >= 0 {
				failedKey = selection.FailedChannelKey
			}
			failedChannels[failedKey] = true
			lastResolvedTargetPermissionErr = fmt.Errorf("resolved channel %s not allowed for this API key", strings.TrimSpace(upstream.Name))
			lastError = fmt.Errorf("%w: %s", scheduler.ErrNoAllowedChannels, lastResolvedTargetPermissionErr.Error())
			lastFailedUpstream = upstream
			continue
		}
		channelIndex := selection.ChannelIndex
		metricsModel := responsesReq.Model
		if selection.ResolvedModel != "" {
			metricsModel = selection.ResolvedModel
		}

		// Apply the composite rule's target model override for this attempt only, so a
		// later attempt on a different channel still starts from the client's model.
		// Keep responsesReq.Model unchanged for billing and log attribution.
		attemptBodyBytes := bodyBytes
		if selection.CompositeUpstream != nil {
			if rewritten, applied := applyCompositeTargetModel(bodyBytes, responsesReq.Model, selection.ResolvedModel); applied {
				attemptBodyBytes = rewritten
			}
		}
		metricsChannelIndex := channelIndex
		metricsChannelName := upstream.Name
		metricsRoutedChannelName := ""
		if selection.CompositeUpstream != nil && selection.CompositeChannelIndex >= 0 {
			metricsChannelIndex = selection.CompositeChannelIndex
			metricsChannelName = selection.CompositeUpstream.Name
			metricsRoutedChannelName = upstream.Name
		}
		logChannelIndex := metricsChannelIndex
		logChannelName := metricsChannelName

		if shouldLogInfo {
			attemptNum := channelAttempt
			if attemptNum <= 0 {
				attemptNum = 1
			}
			if selection.CompositeUpstream != nil {
				// Routed through a composite channel
				log.Printf("🎯 [Multi-Channel/Responses] [Composite: %d] %s → [Channel: %d] %s (reason: %s, model: %s, attempt %d/%d)",
					selection.CompositeChannelIndex, selection.CompositeUpstream.Name, channelIndex, upstream.Name, selection.Reason, selection.ResolvedModel, attemptNum, maxChannelAttempts)
			} else {
				log.Printf("🎯 [Multi-Channel/Responses] Selected channel: [%d] %s (reason: %s, attempt %d/%d)",
					channelIndex, upstream.Name, selection.Reason, attemptNum, maxChannelAttempts)
			}
		}

		// Check per-channel concurrency limit before RPM, so RPM counts requests as they are sent
		concurrency := acquireChannelConcurrency(c, channelRateLimiter, upstream, targetLimiterPool(selection.TargetPool))
		if !concurrency.Allowed {
			if c.Request.Context().Err() != nil {
				finalizeSlotWaitDisconnect(reqLogManager, requestLogID, startTime, responsesReq.Model, "/v1/responses", upstream, logChannelIndex, logChannelName)
				return
			}
			if stopAssignedCapacityFailure(c, reqLogManager, requestLogID, startTime, responsesReq.Model, upstream, targetLimiterPool(selection.TargetPool), concurrency.Error) {
				return
			}

			failedKey := channelIndex
			if selection.FailedChannelKey >= 0 {
				failedKey = selection.FailedChannelKey
			}
			failedChannels[failedKey] = true
			lastError = concurrency.Error
			lastFailedUpstream = upstream
			lastFailedLogChannelIndex = logChannelIndex
			lastFailedLogChannelName = logChannelName
			continue
		}
		defer concurrency.Release()

		// Check per-channel rate limit (if configured)
		if channelRateLimiter != nil && upstream.RateLimitRpm > 0 {
			result := channelRateLimiter.Acquire(c.Request.Context(), upstream, "responses")
			if !result.Allowed {
				if stopAssignedCapacityFailure(c, reqLogManager, requestLogID, startTime, responsesReq.Model, upstream, targetLimiterPool(selection.TargetPool), result.Error) {
					concurrency.Release()
					return
				}
				if result.Queued {
					// Request was queued but timed out or client disconnected
					log.Printf("⏰ [Channel Rate Limit/Responses] Channel %d (%s): request failed after queue - %v",
						channelIndex, upstream.Name, result.Error)
				} else {
					// Rate limit exceeded, queue full or disabled
					log.Printf("🚫 [Channel Rate Limit/Responses] Channel %d (%s): %v",
						channelIndex, upstream.Name, result.Error)
				}
				channelScheduler.RecordFailureWithStatusDetail(metricsChannelIndex, true, 429, metricsModel, metricsChannelName, metricsRoutedChannelName)
				// Use scheduler-provided failure key to keep mixed-pool composite bookkeeping safe.
				failedKey := channelIndex
				if selection.FailedChannelKey >= 0 {
					failedKey = selection.FailedChannelKey
				}
				failedChannels[failedKey] = true
				lastError = result.Error
				lastFailedUpstream = upstream
				lastFailedLogChannelIndex = logChannelIndex
				lastFailedLogChannelName = logChannelName
				concurrency.Release()
				continue
			}
			if result.Queued {
				log.Printf("✅ [Channel Rate Limit/Responses] Channel %d (%s): request released after %v queue wait",
					channelIndex, upstream.Name, result.WaitDuration)
			}
		}

		success, failoverErr, updatedLogID := tryResponsesChannelWithAllKeys(c, envCfg, cfgManager, sessionManager, upstream, attemptBodyBytes, responsesReq, &startTime, reqLogManager, requestLogID, usageManager, failoverTracker, clientID, sessionID, apiKeyID, logChannelIndex, logChannelName, isFastMode, responsesModelCheckFor(selection, channelScheduler))
		concurrency.Release()
		requestLogID = updatedLogID // Update requestLogID in case it was changed during retry_wait

		if c.Request.Context().Err() != nil {
			return
		}

		if success {
			// ActionNone/no-failover branches return handled=true with an error payload.
			// Classify by actual HTTP status as a guard against false-green metrics.
			handledStatus := c.Writer.Status()
			if handledStatus <= 0 {
				handledStatus = http.StatusOK
			}
			if failoverErr != nil || handledStatus >= http.StatusBadRequest {
				failureStatus := handledStatus
				if failoverErr != nil && failoverErr.Status > 0 {
					failureStatus = failoverErr.Status
				}
				if failureStatus < http.StatusBadRequest {
					failureStatus = http.StatusInternalServerError
				}
				channelScheduler.RecordFailureWithStatusDetail(metricsChannelIndex, true, failureStatus, metricsModel, metricsChannelName, metricsRoutedChannelName)
			} else {
				channelScheduler.RecordSuccessWithStatusDetail(metricsChannelIndex, true, handledStatus, metricsModel, metricsChannelName, metricsRoutedChannelName)
				// For composite channels, set affinity to the composite channel (not the resolved target)
				// This ensures subsequent requests still go through composite routing logic
				affinityIndex := channelIndex
				if selection.CompositeChannelIndex >= 0 {
					affinityIndex = selection.CompositeChannelIndex
				}
				channelScheduler.SetTraceAffinity(clientID, affinityIndex)
			}
			return
		}

		// Channel failed: record failure metrics
		failureStatus := 0
		if failoverErr != nil {
			failureStatus = failoverErr.Status
		}
		channelScheduler.RecordFailureWithStatusDetail(metricsChannelIndex, true, failureStatus, metricsModel, metricsChannelName, metricsRoutedChannelName)
		failedKey := channelIndex
		if selection.FailedChannelKey >= 0 {
			failedKey = selection.FailedChannelKey
		}
		failedChannels[failedKey] = true

		// For composite channels, check if there are more in the failover chain
		// If so, continue the loop (the composite failover will be handled at the top)
		if selection.CompositeUpstream != nil && len(selection.FailoverChain) > 0 {
			// Log the failover attempt for composite chain
			if reqLogManager != nil && requestLogID != "" {
				effectiveServiceTier, _, serviceTierOverridden := resolveResponsesServiceTierLogMetadata(bodyBytes, upstream, isFastMode)
				completeTime := time.Now()
				httpStatus := 0
				upstreamErr := ""
				failoverInfoStr := ""
				if failoverErr != nil {
					httpStatus = failoverErr.Status
					upstreamErr = string(failoverErr.Body)
					failoverInfoStr = failoverErr.FailoverInfo
				}

				errorMsg := fmt.Sprintf("composite failover to next in chain (%d remaining)", len(selection.FailoverChain))
				if httpStatus > 0 {
					errorMsg = fmt.Sprintf("%d: %s", httpStatus, errorMsg)
				}

				failoverRecord := &requestlog.RequestLog{
					Status:          requestlog.StatusFailover,
					CompleteTime:    completeTime,
					DurationMs:      durationMsFromStart(startTime, completeTime),
					Type:            upstream.ServiceType,
					ProviderName:    upstream.Name,
					Model:           responsesReq.Model,
					ReasoningEffort: reasoningEffort,
					ChannelID:       logChannelIndex,
					ChannelName:     logChannelName,
					HTTPStatus:      httpStatus,
					Error:           errorMsg,
					UpstreamError:   upstreamErr,
					FailoverInfo:    failoverInfoStr,
				}
				applyResponsesServiceTierMetadata(failoverRecord, effectiveServiceTier, serviceTierOverridden)
				if err := reqLogManager.Update(requestLogID, failoverRecord); err != nil {
					log.Printf("⚠️ Failed to update failover log: %v", err)
				}

				// Create new pending log for next channel attempt
				newPendingLog := &requestlog.RequestLog{
					Status:          requestlog.StatusPending,
					InitialTime:     time.Now(),
					Model:           responsesReq.Model,
					ReasoningEffort: reasoningEffort,
					Stream:          responsesReq.Stream,
					Transport:       responsesTransport(responsesReq.Stream),
					Endpoint:        "/v1/responses",
					ChannelID:       logChannelIndex,
					ChannelName:     logChannelName,
					ClientID:        clientID,
					SessionID:       sessionID,
					APIKeyID:        apiKeyID,
				}
				applyResponsesServiceTierMetadata(newPendingLog, effectiveServiceTier, serviceTierOverridden)
				if err := reqLogManager.Add(newPendingLog); err != nil {
					log.Printf("⚠️ Failed to create failover pending log: %v", err)
				} else {
					requestLogID = newPendingLog.ID
					startTime = newPendingLog.InitialTime
				}
			}

			log.Printf("⚠️ [Composite/Responses] Channel [%d] %s failed, trying next in failover chain (%d remaining)",
				channelIndex, upstream.Name, len(selection.FailoverChain))

			if failoverErr != nil {
				lastFailoverError = failoverErr
			}
			lastError = fmt.Errorf("channel [%d] %s failed", channelIndex, upstream.Name)
			lastFailedUpstream = upstream
			lastFailedLogChannelIndex = logChannelIndex
			lastFailedLogChannelName = logChannelName
			continue // Continue loop - composite failover will be handled at top
		}

		// For composite channels with no more failover chain, the error handling
		// will be triggered at the top of the next iteration

		// Check if there are more channels to try (non-composite case)
		hasMoreChannels := channelAttempt < maxChannelAttempts

		if hasMoreChannels {
			// Failover case: log this failed attempt and create new pending log for next attempt
			if reqLogManager != nil && requestLogID != "" {
				effectiveServiceTier, _, serviceTierOverridden := resolveResponsesServiceTierLogMetadata(bodyBytes, upstream, isFastMode)
				completeTime := time.Now()
				httpStatus := 0
				upstreamErr := ""
				failoverInfo := ""
				if failoverErr != nil {
					httpStatus = failoverErr.Status
					upstreamErr = string(failoverErr.Body)
					failoverInfo = failoverErr.FailoverInfo
				}

				// Update current log as failover (keeping original error info)
				// Build error message with HTTP status for better visibility
				errorMsg := fmt.Sprintf("failover to next channel (%d/%d)", channelAttempt, maxChannelAttempts)
				if httpStatus > 0 {
					errorMsg = fmt.Sprintf("%d: %s", httpStatus, errorMsg)
				}

				failoverRecord := &requestlog.RequestLog{
					Status:          requestlog.StatusFailover,
					CompleteTime:    completeTime,
					DurationMs:      completeTime.Sub(startTime).Milliseconds(),
					Type:            upstream.ServiceType,
					ProviderName:    upstream.Name,
					Model:           responsesReq.Model,
					ReasoningEffort: reasoningEffort,
					ChannelID:       logChannelIndex,
					ChannelName:     logChannelName,
					HTTPStatus:      httpStatus,
					Error:           errorMsg,
					UpstreamError:   upstreamErr,
					FailoverInfo:    failoverInfo,
				}
				applyResponsesServiceTierMetadata(failoverRecord, effectiveServiceTier, serviceTierOverridden)
				if err := reqLogManager.Update(requestLogID, failoverRecord); err != nil {
					log.Printf("⚠️ Failed to update failover log: %v", err)
				}

				// Create new pending log for next channel attempt
				newPendingLog := &requestlog.RequestLog{
					Status:          requestlog.StatusPending,
					InitialTime:     time.Now(),
					Model:           responsesReq.Model,
					ReasoningEffort: reasoningEffort,
					Stream:          responsesReq.Stream,
					Transport:       responsesTransport(responsesReq.Stream),
					Endpoint:        "/v1/responses",
					ChannelID:       logChannelIndex,
					ChannelName:     logChannelName,
					ClientID:        clientID,
					SessionID:       sessionID,
					APIKeyID:        apiKeyID,
				}
				applyResponsesServiceTierMetadata(newPendingLog, effectiveServiceTier, serviceTierOverridden)
				if err := reqLogManager.Add(newPendingLog); err != nil {
					log.Printf("⚠️ Failed to create failover pending log: %v", err)
				} else {
					requestLogID = newPendingLog.ID
					startTime = newPendingLog.InitialTime
				}
			}

			log.Printf("⚠️ [Multi-Channel/Responses] Channel [%d] %s all keys failed, trying next channel", channelIndex, upstream.Name)
		}

		if failoverErr != nil {
			lastFailoverError = failoverErr
		}
		lastError = fmt.Errorf("channel [%d] %s failed", channelIndex, upstream.Name)
		lastFailedUpstream = upstream
		lastFailedLogChannelIndex = logChannelIndex
		lastFailedLogChannelName = logChannelName
	}

	// All channels failed
	log.Printf("💥 [Multi-Channel/Responses] All channels failed")

	// Update request log with final error status
	if reqLogManager != nil && requestLogID != "" {
		httpStatus := 503
		errMsg := "all channels unavailable"
		upstreamErr := ""
		failoverInfo := ""
		serviceTierForLog := serviceTier
		serviceTierOverriddenForLog := false
		if lastFailoverError != nil && lastFailoverError.Status != 0 {
			httpStatus = lastFailoverError.Status
			upstreamErr = string(lastFailoverError.Body)
			failoverInfo = lastFailoverError.FailoverInfo
		}
		if lastError != nil {
			errMsg = lastError.Error()
		}
		if lastError != nil && errors.Is(lastError, scheduler.ErrNoAllowedChannels) {
			httpStatus = 403
		}
		if lastError != nil && errors.Is(lastError, scheduler.ErrCompositeNoRouteForModel) {
			httpStatus = http.StatusBadRequest
		}
		if lastError != nil && errors.Is(lastError, scheduler.ErrCompositeTargetUnavailable) {
			httpStatus = http.StatusServiceUnavailable
		}
		completeTime := time.Now()
		record := &requestlog.RequestLog{
			Status:          requestlog.StatusError,
			CompleteTime:    completeTime,
			DurationMs:      durationMsFromStart(startTime, completeTime),
			Model:           responsesReq.Model,
			ReasoningEffort: reasoningEffort,
			HTTPStatus:      httpStatus,
			Error:           errMsg,
			UpstreamError:   upstreamErr,
			FailoverInfo:    failoverInfo,
		}
		if lastFailedUpstream != nil {
			record.Type = lastFailedUpstream.ServiceType
			record.ProviderName = lastFailedUpstream.Name
			serviceTierForLog, _, serviceTierOverriddenForLog = resolveResponsesServiceTierLogMetadata(bodyBytes, lastFailedUpstream, isFastMode)
		}
		if lastFailedLogChannelIndex >= 0 {
			record.ChannelID = lastFailedLogChannelIndex
		}
		if lastFailedLogChannelName != "" {
			record.ChannelName = lastFailedLogChannelName
		}
		applyResponsesServiceTierMetadata(record, serviceTierForLog, serviceTierOverriddenForLog)
		_ = reqLogManager.Update(requestLogID, record)
	}

	// Return error response to client
	if lastError != nil && errors.Is(lastError, scheduler.ErrCompositeNoRouteForModel) {
		writeCompositeNoRouteError(c, cfgManager, reqLogManager, requestLogID, lastError.Error())
	} else if lastError != nil && errors.Is(lastError, scheduler.ErrCompositeTargetUnavailable) {
		// The matched rule's one channel is unusable and nothing may be substituted for it.
		WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, http.StatusServiceUnavailable, gin.H{
			"error":   "assigned channel unavailable",
			"details": channelsUnavailableClientDetail(c, lastError.Error()),
			"code":    "COMPOSITE_TARGET_UNAVAILABLE",
		})
	} else if lastFailoverError != nil {
		status := lastFailoverError.Status
		if status == 0 {
			status = 503
		}
		WriteUpstreamErrorWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, status, lastFailoverError.Body)
	} else {
		// Check if this is a permission error (no allowed channels)
		if lastError != nil && errors.Is(lastError, scheduler.ErrNoAllowedChannels) {
			errMsg := lastError.Error()
			clientErrMsg := channelNotAllowedClientDetail(c, errMsg)
			errJSON := fmt.Sprintf(`{"error":"channel not allowed","details":"%s","code":"CHANNEL_NOT_ALLOWED"}`, clientErrMsg)
			SaveErrorDebugLog(c, cfgManager, reqLogManager, requestLogID, 403, []byte(errJSON))
			c.JSON(403, gin.H{
				"error":   "channel not allowed",
				"details": clientErrMsg,
				"code":    "CHANNEL_NOT_ALLOWED",
			})
		} else {
			errMsg := "all channels unavailable"
			if lastError != nil {
				errMsg = lastError.Error()
			}
			clientErrMsg := channelsUnavailableClientDetail(c, errMsg)
			errJSON := fmt.Sprintf(`{"error":"all Responses channels unavailable","details":"%s"}`, clientErrMsg)
			SaveErrorDebugLog(c, cfgManager, reqLogManager, requestLogID, 503, []byte(errJSON))
			c.JSON(503, gin.H{
				"error":   "all Responses channels unavailable",
				"details": clientErrMsg,
			})
		}
	}
}

func tryResponsesChannelWithAllKeys(
	c *gin.Context,
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	sessionManager *session.SessionManager,
	upstream *config.UpstreamConfig,
	bodyBytes []byte,
	responsesReq types.ResponsesRequest,
	startTime *time.Time,
	reqLogManager *requestlog.Manager,
	requestLogID string,
	usageManager *quota.UsageManager,
	failoverTracker *config.FailoverTracker,
	clientID string,
	sessionID string,
	apiKeyID *int64,
	logChannelIndex int,
	logChannelName string,
	isFastMode bool,
	modelCheck *responsesModelCheck,
) (bool, *struct {
	Status       int
	Body         []byte
	FailoverInfo string
}, string) {
	if strings.TrimSpace(logChannelName) == "" {
		logChannelName = strings.TrimSpace(upstream.Name)
	}
	if logChannelIndex < 0 {
		logChannelIndex = upstream.Index
	}

	if upstream.ServiceType == "openai-oauth" {
		success, failoverErr := tryResponsesChannelWithOAuth(c, envCfg, cfgManager, sessionManager, upstream, bodyBytes, responsesReq, startTime, reqLogManager, requestLogID, usageManager, logChannelIndex, logChannelName, isFastMode, modelCheck)
		return success, failoverErr, requestLogID
	}

	if len(upstream.APIKeys) == 0 {
		return false, nil, requestLogID
	}

	provider := &providers.ResponsesProvider{SessionManager: sessionManager}

	maxRetries := len(upstream.APIKeys)
	failedKeys := make(map[string]bool)
	var lastFailoverError *struct {
		Status       int
		Body         []byte
		FailoverInfo string
	}
	deprioritizeCandidates := make(map[string]bool)
	var pinnedKey string      // For retry-same-key scenarios
	var retryWaitPending bool // Allows loop to continue for one retry after wait
	currentStartTime := *startTime
	defer func() {
		*startTime = currentStartTime
	}()
	currentRequestLogID := requestLogID

	for attempt := 0; attempt < maxRetries || retryWaitPending; {
		retryWaitPending = false // Clear at start of each iteration

		effectiveBodyBytes := bodyBytes
		effectiveServiceTier := serviceTierForFastMode(isFastMode)
		effectiveIsFastMode := isFastMode
		serviceTierOverridden := false
		if resolvedBodyBytes, resolvedServiceTier, resolvedFastMode, overridden, err := resolveEffectiveResponsesServiceTier(bodyBytes, upstream); err == nil {
			effectiveBodyBytes = resolvedBodyBytes
			effectiveServiceTier = resolvedServiceTier
			effectiveIsFastMode = resolvedFastMode
			serviceTierOverridden = overridden
		} else {
			log.Printf("⚠️ [Responses] failed to resolve effective service tier: %v", err)
		}

		// Continue-thinking fold requires round 1 to carry encrypted reasoning
		// so the truncation round is replayable. Force the include here (mirrors
		// CodexCont's build_round_payload on round 1), independent of the channel's
		// responsesEncryptedReasoningMode.
		if upstream.ContinueThinkingEnabled && continueThinkingApplies(upstream) {
			effectiveBodyBytes = ensureContinueThinkingInclude(effectiveBodyBytes)
		}

		degradeCheck, questionedBodyBytes := newResponsesDegradeCheck(responsesDegradeCheck{
			c: c, envCfg: envCfg, cfgManager: cfgManager, reqLogManager: reqLogManager, usageManager: usageManager,
			provider: provider, responsesReq: responsesReq, channelIndex: logChannelIndex, channelName: logChannelName,
		}, upstream, effectiveBodyBytes)
		effectiveBodyBytes = questionedBodyBytes

		c.Request.Body = io.NopCloser(bytes.NewReader(effectiveBodyBytes))

		var apiKey string
		var err error

		// If we have a pinned key from a previous retry-same-key decision, use it
		if pinnedKey != "" {
			apiKey = pinnedKey
			pinnedKey = "" // Clear after use
			// Don't increment attempt for retry-same-key
		} else {
			apiKey, err = cfgManager.GetNextResponsesAPIKey(upstream, failedKeys)
			if err != nil {
				break
			}
			attempt++ // Only increment when trying a new key
		}

		if envCfg.ShouldLog("info") {
			log.Printf("🔑 [Responses] using API key: %s (text %d/%d)", maskAPIKey(apiKey), attempt, maxRetries)
		}

		providerReq, _, err := provider.ConvertToProviderRequest(c, upstream, apiKey)
		if err != nil {
			failedKeys[apiKey] = true
			continue
		}
		applyResponsesUserAgentPolicy(c, cfgManager, upstream, providerReq)
		ApplyOutboundHeaderPolicy(c, cfgManager, providerReq)

		sentAt := time.Now()
		currentStartTime = sentAt
		resp, err := sendResponsesRequest(providerReq, upstream, envCfg, responsesReq.Stream)
		if resp != nil {
			currentStartTime = upstreamRequestSentAtFromResponse(resp, sentAt)
		}
		if err != nil {
			if c.Request.Context().Err() != nil {
				if reqLogManager != nil && currentRequestLogID != "" {
					completeTime := time.Now()
					record := &requestlog.RequestLog{
						Status:       requestlog.StatusError,
						CompleteTime: completeTime,
						DurationMs:   durationMsFromStart(currentStartTime, completeTime),
						Type:         upstream.ServiceType,
						ProviderName: upstream.Name,
						HTTPStatus:   499,
						ChannelID:    logChannelIndex,
						ChannelName:  logChannelName,
						Error:        "client disconnected during upstream request",
					}
					applyResponsesServiceTierMetadata(record, effectiveServiceTier, serviceTierOverridden)
					_ = reqLogManager.Update(currentRequestLogID, record)
				}
				return false, nil, currentRequestLogID
			}
			failedKeys[apiKey] = true
			cfgManager.MarkKeyAsFailed(apiKey)
			log.Printf("⚠️ [Responses] API key failed: %v", err)
			continue
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			respBodyBytes, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			respBodyBytes = utils.DecompressGzipIfNeeded(resp, respBodyBytes)

			if upstream.ServiceType == "responses" && shouldRetryResponsesCompatibility(resp.StatusCode, respBodyBytes) {
				if sanitizedBodyBytes, changed, sanitizeErr := sanitizeCodexResponsesCompatibilityRequest(effectiveBodyBytes); sanitizeErr != nil {
					log.Printf("⚠️ [Responses] compatibility sanitize failed: %v", sanitizeErr)
				} else if changed {
					log.Printf("🔁 [Responses] upstream rejected Codex-specific payload shape; retrying with compatibility request")
					c.Request.Body = io.NopCloser(bytes.NewReader(sanitizedBodyBytes))
					compatUpstream := *upstream
					compatUpstream.ResponsesEncryptedReasoningMode = config.ResponsesEncryptedReasoningModeOff
					compatProviderReq, _, compatErr := provider.ConvertToProviderRequest(c, &compatUpstream, apiKey)
					if compatErr != nil {
						log.Printf("⚠️ [Responses] compatibility request conversion failed: %v", compatErr)
					} else {
						applyResponsesUserAgentPolicy(c, cfgManager, upstream, compatProviderReq)
						ApplyOutboundHeaderPolicy(c, cfgManager, compatProviderReq)
						compatSentAt := time.Now()
						currentStartTime = compatSentAt
						compatResp, compatErr := sendResponsesRequest(compatProviderReq, upstream, envCfg, responsesReq.Stream)
						if compatResp != nil {
							currentStartTime = upstreamRequestSentAtFromResponse(compatResp, compatSentAt)
						}
						if compatErr != nil {
							log.Printf("⚠️ [Responses] compatibility retry failed: %v", compatErr)
						} else if compatResp.StatusCode >= 200 && compatResp.StatusCode < 300 {
							if served, ok := responsesModelAccepted(modelCheck, compatResp, responsesReq.Stream); !ok {
								compatResp.Body.Close()
								log.Printf("🔀 [Model Check/Responses] channel '%s' answered with %q, not %q — failing over",
									upstream.Name, served, modelCheck.SentModel)
								return false, responsesModelMismatchFailover(compatResp.StatusCode, served), currentRequestLogID
							}
							if degradeCheck != nil {
								if compatResp = degradeCheck.verify(compatResp, &compatUpstream, apiKey, sanitizedBodyBytes, &currentRequestLogID, &currentStartTime); compatResp == nil {
									return true, &struct {
										Status       int
										Body         []byte
										FailoverInfo string
									}{Status: degradeCheckFailureStatus}, currentRequestLogID
								}
							}
							if failoverTracker != nil {
								failoverTracker.ResetOnSuccess(upstream.Index, apiKey)
							}
							handleResponsesSuccess(c, compatResp, provider, upstream, envCfg, cfgManager, sessionManager, currentStartTime, &responsesReq, sanitizedBodyBytes, reqLogManager, currentRequestLogID, usageManager, logChannelIndex, logChannelName, effectiveIsFastMode, serviceTierOverridden, maybeContinueThinkingOpener(upstream, &ctRequestContext{c: c, cfgManager: cfgManager, upstream: upstream, envCfg: envCfg, responsesReq: responsesReq}))
							return true, nil, currentRequestLogID
						} else {
							respBodyBytes, _ = io.ReadAll(compatResp.Body)
							compatResp.Body.Close()
							respBodyBytes = utils.DecompressGzipIfNeeded(compatResp, respBodyBytes)
							resp = compatResp
						}
					}
				}
			}

			// Handle 429 errors with smart subtype detection
			if resp.StatusCode == 429 && failoverTracker != nil {
				// Unified failover logic: always use admin failover settings
				failoverConfig := cfgManager.GetFailoverConfig()
				decision := failoverTracker.DecideAction(upstream.Index, apiKey, resp.StatusCode, respBodyBytes, &failoverConfig)

				switch decision.Action {
				case config.ActionRetrySameKey:
					// Wait and retry with same key (tracker handles attempt counting)
					log.Printf("⏳ [Responses] 429 %s: waiting %v then retrying the same key (max: %d)", decision.Reason, decision.Wait, decision.MaxAttempts)

					failoverInfo := requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionRetryWait, fmt.Sprintf("%.0fs", decision.Wait.Seconds()))

					// AUDIT: Log this retry_wait attempt before waiting
					if reqLogManager != nil && currentRequestLogID != "" {
						completeTime := time.Now()
						retryWaitRecord := &requestlog.RequestLog{
							Status:        requestlog.StatusRetryWait,
							CompleteTime:  completeTime,
							DurationMs:    durationMsFromStart(currentStartTime, completeTime),
							Type:          upstream.ServiceType,
							ProviderName:  upstream.Name,
							HTTPStatus:    resp.StatusCode,
							ChannelID:     logChannelIndex,
							ChannelName:   logChannelName,
							Error:         fmt.Sprintf("429 %s - retrying after %v", decision.Reason, decision.Wait),
							UpstreamError: string(respBodyBytes),
							FailoverInfo:  failoverInfo,
						}
						applyResponsesServiceTierMetadata(retryWaitRecord, effectiveServiceTier, serviceTierOverridden)
						if err := reqLogManager.Update(currentRequestLogID, retryWaitRecord); err != nil {
							log.Printf("⚠️ Failed to update retry_wait log: %v", err)
						}

						// Save debug log for this 429 error response
						SaveDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, resp.StatusCode, resp.Header, respBodyBytes)

						// Create new pending log for the retry attempt
						newPendingLog := &requestlog.RequestLog{
							Status:      requestlog.StatusPending,
							InitialTime: time.Now(),
							Model:       responsesReq.Model,
							Stream:      responsesReq.Stream,
							Transport:   responsesTransport(responsesReq.Stream),
							Endpoint:    "/v1/responses",
							ChannelID:   logChannelIndex,
							ChannelName: logChannelName,
							ClientID:    clientID,
							SessionID:   sessionID,
							APIKeyID:    apiKeyID,
						}
						applyResponsesServiceTierMetadata(newPendingLog, effectiveServiceTier, serviceTierOverridden)
						if err := reqLogManager.Add(newPendingLog); err != nil {
							log.Printf("⚠️ Failed to create retry pending log: %v", err)
						} else {
							currentRequestLogID = newPendingLog.ID
							currentStartTime = newPendingLog.InitialTime
						}
					}

					// Capture for last-resort error reporting
					lastFailoverError = &struct {
						Status       int
						Body         []byte
						FailoverInfo string
					}{
						Status:       resp.StatusCode,
						Body:         respBodyBytes,
						FailoverInfo: failoverInfo,
					}

					select {
					case <-time.After(decision.Wait):
						currentStartTime = time.Now() // exclude on-hold wait from duration metrics
						pinnedKey = apiKey            // Pin for next attempt
						retryWaitPending = true       // Allow loop to continue
						continue
					case <-c.Request.Context().Done():
						// Client disconnected
						if reqLogManager != nil && currentRequestLogID != "" {
							completeTime := time.Now()
							record := &requestlog.RequestLog{
								Status:       requestlog.StatusError,
								CompleteTime: completeTime,
								DurationMs:   durationMsFromStart(currentStartTime, completeTime),
								Type:         upstream.ServiceType,
								ProviderName: upstream.Name,
								HTTPStatus:   499,
								ChannelID:    logChannelIndex,
								ChannelName:  logChannelName,
								Error:        "client disconnected during retry wait",
							}
							applyResponsesServiceTierMetadata(record, effectiveServiceTier, serviceTierOverridden)
							_ = reqLogManager.Update(currentRequestLogID, record)
						}
						return false, nil, currentRequestLogID
					}

				case config.ActionFailoverKey:
					// Immediate failover to next key
					failedKeys[apiKey] = true
					if decision.MarkKeyFailed {
						cfgManager.MarkKeyAsFailed(apiKey)
					}
					log.Printf("⚠️ [Responses] 429 %s: switching to the next key immediately", decision.Reason)

					lastFailoverError = &struct {
						Status       int
						Body         []byte
						FailoverInfo string
					}{
						Status:       resp.StatusCode,
						Body:         respBodyBytes,
						FailoverInfo: requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionFailover, "next key"),
					}

					if decision.DeprioritizeKey {
						deprioritizeCandidates[apiKey] = true
					}
					continue

				case config.ActionSuspendChan:
					// Suspend channel until quota resets
					if reqLogManager != nil && decision.SuspendChannel {
						suspendedUntil := time.Now().Add(5 * time.Minute)
						if upstream.QuotaResetAt != nil && upstream.QuotaResetAt.After(time.Now()) {
							suspendedUntil = *upstream.QuotaResetAt
							log.Printf("⏸️ [Responses] Channel [%d] %s: using QuotaResetAt %s for suspension",
								upstream.Index, upstream.Name, suspendedUntil.Format(time.RFC3339))
						} else {
							log.Printf("⏸️ [Responses] Channel [%d] %s: using default 5min suspension (QuotaResetAt: %v)",
								upstream.Index, upstream.Name, upstream.QuotaResetAt)
						}
						if err := reqLogManager.SuspendChannel(upstream.Index, "responses", suspendedUntil, decision.Reason); err != nil {
							log.Printf("⚠️ Failed to suspend channel [%d] (responses): %v", upstream.Index, err)
						}
					}
					log.Printf("⏸️ [Responses] 429 %s: channel suspended, trying next channel", decision.Reason)

					// Return false to trigger channel failover
					return false, &struct {
						Status       int
						Body         []byte
						FailoverInfo string
					}{
						Status:       resp.StatusCode,
						Body:         respBodyBytes,
						FailoverInfo: requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionSuspended, "next channel"),
					}, currentRequestLogID

				default:
					// ActionNone - return error to client
					if reqLogManager != nil && currentRequestLogID != "" {
						completeTime := time.Now()
						record := &requestlog.RequestLog{
							Status:        requestlog.StatusError,
							CompleteTime:  completeTime,
							DurationMs:    durationMsFromStart(currentStartTime, completeTime),
							Type:          upstream.ServiceType,
							ProviderName:  upstream.Name,
							HTTPStatus:    resp.StatusCode,
							ChannelID:     logChannelIndex,
							ChannelName:   logChannelName,
							Error:         fmt.Sprintf("429 %s (returning error)", decision.Reason),
							UpstreamError: string(respBodyBytes),
							FailoverInfo:  requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionReturnErr, decision.Reason),
						}
						applyResponsesServiceTierMetadata(record, effectiveServiceTier, serviceTierOverridden)
						_ = reqLogManager.Update(currentRequestLogID, record)
					}
					SaveDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, resp.StatusCode, resp.Header, respBodyBytes)
					writeUpstreamErrorResponse(c, resp.StatusCode, respBodyBytes)
					return true, &struct {
						Status       int
						Body         []byte
						FailoverInfo string
					}{
						Status:       resp.StatusCode,
						Body:         respBodyBytes,
						FailoverInfo: requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionReturnErr, decision.Reason),
					}, currentRequestLogID
				}
			}

			// Non-429 errors: use unified failover logic with full decision switch
			if failoverTracker != nil {
				failoverConfig := cfgManager.GetFailoverConfig()
				decision := failoverTracker.DecideAction(upstream.Index, apiKey, resp.StatusCode, respBodyBytes, &failoverConfig)

				switch decision.Action {
				case config.ActionRetrySameKey:
					// Wait and retry with same key
					log.Printf("⏳ [Responses] %d %s: waiting %v then retrying the same key (max: %d)", resp.StatusCode, decision.Reason, decision.Wait, decision.MaxAttempts)

					failoverInfo := requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionRetryWait, fmt.Sprintf("%.0fs", decision.Wait.Seconds()))

					// AUDIT: Log this retry_wait attempt before waiting
					if reqLogManager != nil && currentRequestLogID != "" {
						completeTime := time.Now()
						retryWaitRecord := &requestlog.RequestLog{
							Status:        requestlog.StatusRetryWait,
							CompleteTime:  completeTime,
							DurationMs:    durationMsFromStart(currentStartTime, completeTime),
							Type:          upstream.ServiceType,
							ProviderName:  upstream.Name,
							HTTPStatus:    resp.StatusCode,
							ChannelID:     logChannelIndex,
							ChannelName:   logChannelName,
							Error:         fmt.Sprintf("%d %s - retrying after %v", resp.StatusCode, decision.Reason, decision.Wait),
							UpstreamError: string(respBodyBytes),
							FailoverInfo:  failoverInfo,
						}
						applyResponsesServiceTierMetadata(retryWaitRecord, effectiveServiceTier, serviceTierOverridden)
						if err := reqLogManager.Update(currentRequestLogID, retryWaitRecord); err != nil {
							log.Printf("⚠️ [Responses] Failed to update retry_wait log: %v", err)
						}

						// Save debug log for this error response
						SaveDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, resp.StatusCode, resp.Header, respBodyBytes)

						// Create new pending log for the retry attempt
						newPendingLog := &requestlog.RequestLog{
							Status:      requestlog.StatusPending,
							InitialTime: time.Now(),
							Model:       responsesReq.Model,
							Stream:      responsesReq.Stream,
							Transport:   responsesTransport(responsesReq.Stream),
							Endpoint:    "/v1/responses",
							ChannelID:   logChannelIndex,
							ChannelName: logChannelName,
							ClientID:    clientID,
							SessionID:   sessionID,
							APIKeyID:    apiKeyID,
						}
						applyResponsesServiceTierMetadata(newPendingLog, effectiveServiceTier, serviceTierOverridden)
						if err := reqLogManager.Add(newPendingLog); err != nil {
							log.Printf("⚠️ [Responses] Failed to create retry pending log: %v", err)
						} else {
							currentRequestLogID = newPendingLog.ID
							currentStartTime = newPendingLog.InitialTime
						}
					}

					// Capture for last-resort error reporting
					lastFailoverError = &struct {
						Status       int
						Body         []byte
						FailoverInfo string
					}{
						Status:       resp.StatusCode,
						Body:         respBodyBytes,
						FailoverInfo: failoverInfo,
					}

					select {
					case <-time.After(decision.Wait):
						currentStartTime = time.Now() // exclude on-hold wait from duration metrics
						pinnedKey = apiKey            // Pin for next attempt
						retryWaitPending = true       // Allow loop to continue
						continue
					case <-c.Request.Context().Done():
						// Client disconnected
						if reqLogManager != nil && currentRequestLogID != "" {
							completeTime := time.Now()
							record := &requestlog.RequestLog{
								Status:       requestlog.StatusError,
								CompleteTime: completeTime,
								DurationMs:   durationMsFromStart(currentStartTime, completeTime),
								Type:         upstream.ServiceType,
								ProviderName: upstream.Name,
								HTTPStatus:   499,
								ChannelID:    logChannelIndex,
								ChannelName:  logChannelName,
								Error:        "client disconnected during retry wait",
							}
							applyResponsesServiceTierMetadata(record, effectiveServiceTier, serviceTierOverridden)
							_ = reqLogManager.Update(currentRequestLogID, record)
						}
						return false, nil, currentRequestLogID
					}

				case config.ActionFailoverKey:
					// Failover to next key
					failedKeys[apiKey] = true
					if decision.MarkKeyFailed {
						cfgManager.MarkKeyAsFailed(apiKey)
					}
					log.Printf("⚠️ [Responses] %d %s: switching to the next key", resp.StatusCode, decision.Reason)

					// Determine the reason for failover
					failoverReason := requestlog.FailoverActionFailover
					if resp.StatusCode == 401 || resp.StatusCode == 403 {
						failoverReason = requestlog.FailoverActionAuthFailed
					}
					lastFailoverError = &struct {
						Status       int
						Body         []byte
						FailoverInfo string
					}{
						Status:       resp.StatusCode,
						Body:         respBodyBytes,
						FailoverInfo: requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, failoverReason, "next key"),
					}

					// Only deprioritize for 429 errors (quota-related), not transient 5xx
					if decision.DeprioritizeKey && resp.StatusCode == 429 {
						deprioritizeCandidates[apiKey] = true
					}
					continue

				case config.ActionSuspendChan:
					// Suspend channel
					if reqLogManager != nil && decision.SuspendChannel {
						suspendedUntil := time.Now().Add(5 * time.Minute)
						if upstream.QuotaResetAt != nil && upstream.QuotaResetAt.After(time.Now()) {
							suspendedUntil = *upstream.QuotaResetAt
							log.Printf("⏸️ [Responses] Channel [%d] %s: using QuotaResetAt %s for suspension",
								upstream.Index, upstream.Name, suspendedUntil.Format(time.RFC3339))
						} else {
							log.Printf("⏸️ [Responses] Channel [%d] %s: using default 5min suspension (QuotaResetAt: %v)",
								upstream.Index, upstream.Name, upstream.QuotaResetAt)
						}
						channelType := "responses"
						if err := reqLogManager.SuspendChannel(upstream.Index, channelType, suspendedUntil, decision.Reason); err != nil {
							log.Printf("⚠️ [Responses] Failed to suspend channel [%d] (%s): %v", upstream.Index, channelType, err)
						}
					}
					log.Printf("⏸️ [Responses] %d %s: channel suspended, trying next channel", resp.StatusCode, decision.Reason)

					// Return false to trigger channel failover (outer loop will try next channel)
					return false, &struct {
						Status       int
						Body         []byte
						FailoverInfo string
					}{
						Status:       resp.StatusCode,
						Body:         respBodyBytes,
						FailoverInfo: requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionSuspended, "next channel"),
					}, currentRequestLogID

				default:
					// ActionNone - return error to client
					if reqLogManager != nil && currentRequestLogID != "" {
						completeTime := time.Now()
						record := &requestlog.RequestLog{
							Status:        requestlog.StatusError,
							CompleteTime:  completeTime,
							DurationMs:    durationMsFromStart(currentStartTime, completeTime),
							Type:          upstream.ServiceType,
							ProviderName:  upstream.Name,
							HTTPStatus:    resp.StatusCode,
							ChannelID:     logChannelIndex,
							ChannelName:   logChannelName,
							Error:         fmt.Sprintf("upstream returned status %d", resp.StatusCode),
							UpstreamError: string(respBodyBytes),
							FailoverInfo:  requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionReturnErr, ""),
						}
						applyResponsesServiceTierMetadata(record, effectiveServiceTier, serviceTierOverridden)
						_ = reqLogManager.Update(currentRequestLogID, record)
					}
					SaveDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, resp.StatusCode, resp.Header, respBodyBytes)
					writeUpstreamErrorResponse(c, resp.StatusCode, respBodyBytes)
					return true, &struct {
						Status       int
						Body         []byte
						FailoverInfo string
					}{
						Status:       resp.StatusCode,
						Body:         respBodyBytes,
						FailoverInfo: requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionReturnErr, ""),
					}, currentRequestLogID
				}
			} else {
				// No failover tracker - return error to client
				if reqLogManager != nil && currentRequestLogID != "" {
					completeTime := time.Now()
					record := &requestlog.RequestLog{
						Status:        requestlog.StatusError,
						CompleteTime:  completeTime,
						DurationMs:    durationMsFromStart(currentStartTime, completeTime),
						Type:          upstream.ServiceType,
						ProviderName:  upstream.Name,
						HTTPStatus:    resp.StatusCode,
						ChannelID:     logChannelIndex,
						ChannelName:   logChannelName,
						Error:         fmt.Sprintf("upstream returned status %d", resp.StatusCode),
						UpstreamError: string(respBodyBytes),
						FailoverInfo:  requestlog.FormatFailoverInfo(resp.StatusCode, "", requestlog.FailoverActionReturnErr, ""),
					}
					applyResponsesServiceTierMetadata(record, effectiveServiceTier, serviceTierOverridden)
					_ = reqLogManager.Update(currentRequestLogID, record)
				}
				SaveDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, resp.StatusCode, resp.Header, respBodyBytes)
				writeUpstreamErrorResponse(c, resp.StatusCode, respBodyBytes)
				return true, &struct {
					Status       int
					Body         []byte
					FailoverInfo string
				}{
					Status:       resp.StatusCode,
					Body:         respBodyBytes,
					FailoverInfo: requestlog.FormatFailoverInfo(resp.StatusCode, "", requestlog.FailoverActionReturnErr, ""),
				}, currentRequestLogID
			}
		}

		if len(deprioritizeCandidates) > 0 {
			for key := range deprioritizeCandidates {
				_ = cfgManager.DeprioritizeAPIKey(key)
			}
		}

		// Reset error counters on success
		if failoverTracker != nil {
			failoverTracker.ResetOnSuccess(upstream.Index, apiKey)
		}

		ctOpener := maybeContinueThinkingOpener(upstream, &ctRequestContext{
			c:            c,
			cfgManager:   cfgManager,
			upstream:     upstream,
			envCfg:       envCfg,
			responsesReq: responsesReq,
			provider:     provider,
			apiKey:       apiKey,
		})

		// Checked before the success handler writes anything, so a substituted model can
		// still be failed over without the client having seen a byte. Leaving the key loop
		// here is deliberate: the substitution is a property of the channel, not the key,
		// so rotating keys would spend a billed request per key to learn the same thing.
		if served, ok := responsesModelAccepted(modelCheck, resp, responsesReq.Stream); !ok {
			resp.Body.Close()
			log.Printf("🔀 [Model Check/Responses] channel '%s' answered with %q, not %q — failing over",
				upstream.Name, served, modelCheck.SentModel)
			return false, responsesModelMismatchFailover(resp.StatusCode, served), currentRequestLogID
		}

		if degradeCheck != nil {
			if resp = degradeCheck.verify(resp, upstream, apiKey, effectiveBodyBytes, &currentRequestLogID, &currentStartTime); resp == nil {
				return true, &struct {
					Status       int
					Body         []byte
					FailoverInfo string
				}{Status: degradeCheckFailureStatus}, currentRequestLogID
			}
		}

		handleResponsesSuccess(c, resp, provider, upstream, envCfg, cfgManager, sessionManager, currentStartTime, &responsesReq, effectiveBodyBytes, reqLogManager, currentRequestLogID, usageManager, logChannelIndex, logChannelName, effectiveIsFastMode, serviceTierOverridden, ctOpener)
		return true, nil, currentRequestLogID
	}

	return false, lastFailoverError, currentRequestLogID
}

func tryResponsesChannelWithOAuth(
	c *gin.Context,
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	sessionManager *session.SessionManager,
	upstream *config.UpstreamConfig,
	bodyBytes []byte,
	responsesReq types.ResponsesRequest,
	startTime *time.Time,
	reqLogManager *requestlog.Manager,
	requestLogID string,
	usageManager *quota.UsageManager,
	logChannelIndex int,
	logChannelName string,
	isFastMode bool,
	modelCheck *responsesModelCheck,
) (bool, *struct {
	Status       int
	Body         []byte
	FailoverInfo string
}) {
	if strings.TrimSpace(logChannelName) == "" {
		logChannelName = strings.TrimSpace(upstream.Name)
	}
	if logChannelIndex < 0 {
		logChannelIndex = upstream.Index
	}

	effectiveBodyBytes := bodyBytes
	effectiveServiceTier := serviceTierForFastMode(isFastMode)
	effectiveIsFastMode := isFastMode
	serviceTierOverridden := false
	if resolvedBodyBytes, resolvedServiceTier, resolvedFastMode, overridden, err := resolveEffectiveResponsesServiceTier(bodyBytes, upstream); err == nil {
		effectiveBodyBytes = resolvedBodyBytes
		effectiveServiceTier = resolvedServiceTier
		effectiveIsFastMode = resolvedFastMode
		serviceTierOverridden = overridden
	} else {
		log.Printf("⚠️ [OAuth] failed to resolve effective service tier: %v", err)
	}

	durationBase := time.Time{}
	if startTime != nil {
		durationBase = *startTime
	}

	updateErrorLog := func(httpStatus int, errMsg string) {
		if reqLogManager != nil && requestLogID != "" {
			completeTime := time.Now()
			record := &requestlog.RequestLog{
				Status:        requestlog.StatusError,
				CompleteTime:  completeTime,
				DurationMs:    durationMsFromStart(durationBase, completeTime),
				Type:          "openai-oauth",
				ProviderName:  upstream.Name,
				HTTPStatus:    httpStatus,
				ChannelID:     logChannelIndex,
				ChannelName:   logChannelName,
				UpstreamError: errMsg,
			}
			applyResponsesServiceTierMetadata(record, effectiveServiceTier, serviceTierOverridden)
			if err := reqLogManager.Update(requestLogID, record); err != nil {
				log.Printf("⚠️ failed to update request log: %v", err)
			}
		}
	}

	if upstream.OAuthTokens == nil {
		errMsg := "OAuth tokens not configured for this channel"
		log.Printf("⚠️ [OAuth] channel %s has no OAuth tokens configured", upstream.Name)
		updateErrorLog(503, errMsg)
		return false, &struct {
			Status       int
			Body         []byte
			FailoverInfo string
		}{
			Status: 503,
			Body:   []byte(fmt.Sprintf(`{"error":"%s"}`, errMsg)),
		}
	}

	accessToken, accountID, updatedTokens, err := codexTokenManager.GetValidToken(upstream.OAuthTokens)
	if err != nil {
		errMsg := fmt.Sprintf("Failed to get valid OAuth token: %s", err.Error())
		log.Printf("⚠️ [OAuth] failed to get valid token: %v", err)
		updateErrorLog(401, errMsg)
		return false, &struct {
			Status       int
			Body         []byte
			FailoverInfo string
		}{
			Status: 401,
			Body:   []byte(fmt.Sprintf(`{"error":"%s"}`, errMsg)),
		}
	}

	if updatedTokens != nil {
		if err := cfgManager.UpdateResponsesOAuthTokensByName(upstream.Name, updatedTokens); err != nil {
			log.Printf("⚠️ [OAuth] failed to save refreshed token: %v", err)
		} else {
			log.Printf("✅ [OAuth] token refreshed and saved")
		}
	}

	c.Request.Body = io.NopCloser(bytes.NewReader(effectiveBodyBytes))

	if envCfg.ShouldLog("info") {
		accountPreview := accountID
		if len(accountPreview) > 12 {
			accountPreview = accountPreview[:12]
		}
		if accountPreview == "" {
			accountPreview = "unknown"
		}
		log.Printf("🔐 [OAuth] using Codex OAuth authentication (Account: %s...)", accountPreview)
	}

	providerReq, requestServiceTierOverridden, err := buildCodexOAuthRequest(c, cfgManager, upstream, effectiveBodyBytes, responsesReq, accessToken, accountID, true, false)
	if err != nil {
		errMsg := fmt.Sprintf("Failed to build OAuth request: %s", err.Error())
		log.Printf("⚠️ [OAuth] failed to build request: %v", err)
		updateErrorLog(500, errMsg)
		return false, &struct {
			Status       int
			Body         []byte
			FailoverInfo string
		}{
			Status: 500,
			Body:   []byte(fmt.Sprintf(`{"error":"%s"}`, errMsg)),
		}
	}
	serviceTierOverridden = serviceTierOverridden || requestServiceTierOverridden
	ApplyOutboundHeaderPolicy(c, cfgManager, providerReq)

	sentAt := time.Now()
	durationBase = sentAt
	if startTime != nil {
		*startTime = sentAt
	}
	resp, err := sendResponsesRequest(providerReq, upstream, envCfg, responsesReq.Stream)
	if resp != nil {
		durationBase = upstreamRequestSentAtFromResponse(resp, sentAt)
		if startTime != nil {
			*startTime = durationBase
		}
	}
	if err != nil {
		errMsg := fmt.Sprintf("Request failed: %s", err.Error())
		log.Printf("⚠️ [OAuth] request failed: %v", err)
		updateErrorLog(502, errMsg)
		return false, &struct {
			Status       int
			Body         []byte
			FailoverInfo string
		}{
			Status: 502,
			Body:   []byte(fmt.Sprintf(`{"error":"%s"}`, errMsg)),
		}
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		respBodyBytes, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		respBodyBytes = utils.DecompressGzipIfNeeded(resp, respBodyBytes)

		if envCfg.IsDevelopment() {
			log.Printf("⚠️ [OAuth] Codex API returned error: %d - %s", resp.StatusCode, utils.FormatJSONBytesForLog(respBodyBytes, 300))
		} else {
			log.Printf("⚠️ [OAuth] Codex API returned error: %d (response body length: %d)", resp.StatusCode, len(respBodyBytes))
		}

		updateErrorLog(resp.StatusCode, string(respBodyBytes))

		if resp.StatusCode == 429 {
			retryAfter := quota.ParseRetryAfter(resp.Header.Get("Retry-After"))
			quotaChannelIndex, quotaStableID, quotaChannelName := resolveOAuthQuotaUpdateContext(upstream, logChannelIndex, logChannelName)
			quota.GetManager().SetExceededForChannel(quotaChannelIndex, quotaStableID, quotaChannelName, "rate_limit_exceeded", retryAfter)
		}

		if resp.StatusCode == 401 {
			log.Printf("🔄 [OAuth] 401 error; trying forced token refresh...")
			newTokens, refreshErr := codexTokenManager.RefreshTokensWithRetry(upstream.OAuthTokens.RefreshToken, 2)
			if refreshErr == nil {
				if saveErr := cfgManager.UpdateResponsesOAuthTokensByName(upstream.Name, newTokens); saveErr != nil {
					log.Printf("⚠️ [OAuth] failed to save refreshed token: %v", saveErr)
				}
			}
		}

		return false, &struct {
			Status       int
			Body         []byte
			FailoverInfo string
		}{
			Status: resp.StatusCode,
			Body:   respBodyBytes,
		}
	}

	quotaChannelIndex, quotaStableID, quotaChannelName := resolveOAuthQuotaUpdateContext(upstream, logChannelIndex, logChannelName)
	quota.GetManager().UpdateFromHeadersForChannel(quotaChannelIndex, quotaStableID, quotaChannelName, resp.Header)
	quotaRefreshCtx := codexOAuthQuotaRefreshContextFromUpstream(cfgManager, upstream, logChannelIndex, logChannelName, accessToken, accountID)

	if served, ok := responsesModelAccepted(modelCheck, resp, responsesReq.Stream); !ok {
		resp.Body.Close()
		log.Printf("🔀 [Model Check/Responses] channel '%s' answered with %q, not %q — failing over",
			upstream.Name, served, modelCheck.SentModel)
		return false, responsesModelMismatchFailover(resp.StatusCode, served)
	}

	provider := &providers.ResponsesProvider{SessionManager: sessionManager}
	ctOpener := maybeContinueThinkingOpener(upstream, &ctRequestContext{
		c: c, cfgManager: cfgManager, upstream: upstream, envCfg: envCfg, responsesReq: responsesReq,
	})
	handleResponsesSuccess(c, resp, provider, upstream, envCfg, cfgManager, sessionManager, durationBase, &responsesReq, effectiveBodyBytes, reqLogManager, requestLogID, usageManager, logChannelIndex, logChannelName, effectiveIsFastMode, serviceTierOverridden, ctOpener)
	if quotaRefreshCtx != nil {
		go refreshCodexOAuthQuotaAfterCompletion(quotaRefreshCtx)
	}
	return true, nil
}

func buildCodexOAuthRequest(
	c *gin.Context,
	cfgManager *config.ConfigManager,
	upstream *config.UpstreamConfig,
	bodyBytes []byte,
	responsesReq types.ResponsesRequest,
	accessToken string,
	accountID string,
	applyModelRedirect bool,
	preserveEncryptedReasoning bool, // true for continue-thinking continuation rounds: keep replayed encrypted reasoning (skip the OAuth sanitizer)
) (*http.Request, bool, error) {
	var reqMap map[string]interface{}
	if err := json.Unmarshal(bodyBytes, &reqMap); err != nil {
		return nil, false, fmt.Errorf("failed to parse request body: %w", err)
	}

	if applyModelRedirect {
		if model, ok := reqMap["model"].(string); ok {
			reqMap["model"] = config.RedirectModel(model, upstream)
		}
	}

	// ChatGPT Codex OAuth endpoint rejects token-limit parameters that are
	// accepted by normal Responses API upstreams. Successful live OAuth
	// requests on the same instance also omit these fields entirely, so strip
	// both names here for this OAuth-specific endpoint.
	delete(reqMap, "max_output_tokens")
	delete(reqMap, "max_tokens")
	if !preserveEncryptedReasoning {
		sanitizeCodexOAuthEncryptedReasoningState(reqMap)
	}

	// ChatGPT Codex OAuth endpoint requires explicit opt-out of server-side
	// storage. Preserve all other fields, but force `store: false` for both
	// direct `/v1/responses` OAuth requests and `/v1/messages` bridge requests.
	reqMap["store"] = false

	if config.ShouldIncludeResponsesEncryptedReasoning("responses", upstream.ServiceType, upstream.ResponsesEncryptedReasoningMode) || upstream.ContinueThinkingEnabled {
		utils.EnsureResponsesEncryptedReasoningInclude(reqMap)
	}

	reqBody, err := json.Marshal(reqMap)
	if err != nil {
		return nil, false, fmt.Errorf("failed to marshal request body: %w", err)
	}

	reqBody, _, _, serviceTierOverridden, err := resolveEffectiveResponsesServiceTier(reqBody, upstream)
	if err != nil {
		return nil, false, fmt.Errorf("failed to apply service tier override: %w", err)
	}

	req, err := http.NewRequest("POST", codexOAuthResponsesEndpoint, bytes.NewReader(reqBody))
	if err != nil {
		return nil, false, err
	}

	sessionID := utils.GetSessionIDHeader(c.Request.Header)
	if sessionID == "" {
		sessionID = strings.TrimSpace(responsesReq.PromptCacheKey)
	}
	if sessionID == "" {
		sessionID = strings.TrimSpace(c.GetHeader("Conversation_id"))
	}

	headerInput := utils.CodexOAuthHeadersInput{
		AccessToken:    accessToken,
		AccountID:      accountID,
		UserAgent:      resolveResponsesUserAgentForOAuth(c, cfgManager),
		ConversationID: c.GetHeader("Conversation_id"),
		SessionID:      sessionID,
		Originator:     c.GetHeader("Originator"),
	}

	if responsesReq.Stream {
		utils.SetCodexOAuthStreamHeaders(req.Header, headerInput)
	} else {
		utils.SetCodexOAuthNonStreamHeaders(req.Header, headerInput)
	}

	return req, serviceTierOverridden, nil
}

func sanitizeCodexOAuthEncryptedReasoningState(reqMap map[string]interface{}) {
	if reqMap == nil {
		return
	}

	sanitizeCodexOAuthEncryptedReasoningValue(reqMap)
}

func sanitizeCodexOAuthEncryptedReasoningValue(value interface{}) {
	switch v := value.(type) {
	case map[string]interface{}:
		if include, ok := v["include"].([]interface{}); ok {
			filtered := make([]interface{}, 0, len(include))
			for _, item := range include {
				if str, ok := item.(string); ok && str == utils.ResponsesEncryptedReasoningInclude {
					continue
				}
				filtered = append(filtered, item)
			}
			if len(filtered) == 0 {
				delete(v, "include")
			} else {
				v["include"] = filtered
			}
		}

		for _, key := range []string{"input", "content"} {
			items, ok := v[key].([]interface{})
			if !ok {
				continue
			}
			filtered := make([]interface{}, 0, len(items))
			for _, item := range items {
				itemMap, ok := item.(map[string]interface{})
				if !ok {
					filtered = append(filtered, item)
					continue
				}
				if hasEncryptedContent(itemMap) && (key == "content" || strings.EqualFold(strings.TrimSpace(getItemType(itemMap)), "reasoning")) {
					continue
				}
				delete(itemMap, "encrypted_content")
				sanitizeCodexOAuthEncryptedReasoningValue(itemMap)
				filtered = append(filtered, itemMap)
			}
			v[key] = filtered
		}

		for key, item := range v {
			sanitizeCodexOAuthEncryptedReasoningValueForKey(v, key, item)
		}
	case []interface{}:
		for i, item := range v {
			sanitizeCodexOAuthEncryptedReasoningStateItem(v, i, item)
		}
	}
}

func sanitizeCodexOAuthEncryptedReasoningValueForKey(parent map[string]interface{}, key string, item interface{}) {
	if parent == nil || item == nil {
		return
	}
	switch typed := item.(type) {
	case map[string]interface{}:
		if key == "include" {
			return
		}
		if key == "input" {
			return
		}
		sanitizeCodexOAuthEncryptedReasoningValue(typed)
	case []interface{}:
		if key == "include" || key == "input" || key == "content" {
			return
		}
		sanitizeCodexOAuthEncryptedReasoningValue(typed)
	}
}

func sanitizeCodexOAuthEncryptedReasoningStateItem(items []interface{}, index int, item interface{}) {
	if index < 0 || index >= len(items) || item == nil {
		return
	}
	switch typed := item.(type) {
	case map[string]interface{}:
		delete(typed, "encrypted_content")
		sanitizeCodexOAuthEncryptedReasoningValue(typed)
	case []interface{}:
		sanitizeCodexOAuthEncryptedReasoningValue(typed)
	}
}

func getItemType(item map[string]interface{}) string {
	if item == nil {
		return ""
	}
	if v, ok := item["type"].(string); ok {
		return v
	}
	return ""
}

func hasEncryptedContent(item map[string]interface{}) bool {
	if item == nil {
		return false
	}
	value, ok := item["encrypted_content"].(string)
	return ok && strings.TrimSpace(value) != ""
}

func handleSingleChannelResponses(
	c *gin.Context,
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	channelScheduler *scheduler.ChannelScheduler,
	sessionManager *session.SessionManager,
	bodyBytes []byte,
	responsesReq types.ResponsesRequest,
	startTime time.Time,
	reqLogManager *requestlog.Manager,
	requestLogID string,
	usageManager *quota.UsageManager,
	allowedChannels []string,
	allowedChannelsMsg []string,
	failoverTracker *config.FailoverTracker,
	clientID string,
	sessionID string,
	apiKeyID *int64,
	channelRateLimiter *middleware.ChannelRateLimiter,
	serviceTier string,
	isFastMode bool,
) {
	finalizePendingWithError := func(status int, errMsg string, channel *config.UpstreamConfig, channelIndex *int, channelName string) {
		if reqLogManager == nil || requestLogID == "" {
			return
		}
		completeTime := time.Now()
		record := &requestlog.RequestLog{
			Status:       requestlog.StatusError,
			CompleteTime: completeTime,
			DurationMs:   completeTime.Sub(startTime).Milliseconds(),
			Model:        responsesReq.Model,
			ServiceTier:  serviceTier,
			Endpoint:     "/v1/responses",
			HTTPStatus:   status,
			Error:        errMsg,
		}
		if channel != nil {
			record.Type = channel.ServiceType
			record.ProviderName = channel.Name
		}
		if channelIndex != nil {
			record.ChannelID = *channelIndex
		}
		if trimmed := strings.TrimSpace(channelName); trimmed != "" {
			record.ChannelName = trimmed
		} else if channel != nil {
			record.ChannelName = channel.Name
		}
		_ = reqLogManager.Update(requestLogID, record)
	}

	upstream, err := cfgManager.GetCurrentResponsesUpstream()
	if err != nil {
		finalizePendingWithError(503, "No Responses channels configured. Please add a channel in the admin UI.", nil, nil, "")
		WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, 503, gin.H{
			"error": "No Responses channels configured. Please add a channel in the admin UI.",
			"code":  "NO_RESPONSES_UPSTREAM",
		})
		return
	}

	// Check if this channel is allowed by API key permissions
	if len(allowedChannels) > 0 {
		allowed := false
		for _, id := range allowedChannels {
			if id == upstream.ID {
				allowed = true
				break
			}
		}
		if !allowed {
			channelIndex := upstream.Index
			finalizePendingWithError(403, fmt.Sprintf("Channel %s not allowed for this API key", upstream.Name), upstream, &channelIndex, upstream.Name)
			errMsg := channelNotAllowedClientDetail(c, fmt.Sprintf("Channel %s not allowed for this API key", upstream.Name))
			WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, 403, gin.H{
				"error": errMsg,
				"code":  "CHANNEL_NOT_ALLOWED",
			})
			return
		}
	}

	metricsModel := responsesReq.Model
	metricsChannelIndex := upstream.Index
	metricsChannelName := upstream.Name
	metricsRoutedChannelName := ""
	logChannelIndex := upstream.Index
	logChannelName := upstream.Name

	// acquireChannelRateLimit applies a channel's own RPM budget. It reports admission
	// only; the caller decides whether to answer 429 or move to a composite backup, and
	// it is applied to every target a composite resolves to, not just the channel the
	// client selected.
	acquireChannelRateLimit := func(target *config.UpstreamConfig) bool {
		if channelRateLimiter == nil || target == nil || target.RateLimitRpm <= 0 {
			return true
		}
		result := channelRateLimiter.Acquire(c.Request.Context(), target, "responses")
		if !result.Allowed {
			log.Printf("🚫 [Channel Rate Limit/Responses] Channel %d (%s): %v", target.Index, target.Name, result.Error)
			return false
		}
		if result.Queued {
			log.Printf("✅ [Channel Rate Limit/Responses] Channel %d (%s): request released after %v queue wait",
				target.Index, target.Name, result.WaitDuration)
		}
		return true
	}

	writeChannelRateLimited := func(target *config.UpstreamConfig) {
		channelScheduler.RecordFailureWithStatusDetail(metricsChannelIndex, true, 429, metricsModel, metricsChannelName, metricsRoutedChannelName)
		if reqLogManager != nil && requestLogID != "" {
			completeTime := time.Now()
			record := &requestlog.RequestLog{
				Status:       requestlog.StatusError,
				CompleteTime: completeTime,
				DurationMs:   completeTime.Sub(startTime).Milliseconds(),
				Model:        responsesReq.Model,
				Type:         target.ServiceType,
				ProviderName: target.Name,
				HTTPStatus:   429,
				ChannelID:    logChannelIndex,
				ChannelName:  logChannelName,
				Endpoint:     "/v1/responses",
				Error:        fmt.Sprintf("channel rate limit exceeded (%d RPM)", target.RateLimitRpm),
			}
			_ = reqLogManager.Update(requestLogID, record)
		}
		WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, 429, gin.H{
			"error":   "Too Many Requests",
			"message": fmt.Sprintf("Channel rate limit exceeded (%d RPM)", target.RateLimitRpm),
		})
	}

	// The selected channel's own budget is charged before routing, exactly as before. A
	// composite's resolved target is charged separately once routing has picked it.
	if !acquireChannelRateLimit(upstream) {
		writeChannelRateLimited(upstream)
		return
	}

	// Composite channels don't have API keys - they route to other channels.
	// openai-oauth channels use OAuth tokens instead of API keys.
	if len(upstream.APIKeys) == 0 && !config.IsCompositeChannel(upstream) && upstream.ServiceType != "openai-oauth" {
		channelIndex := upstream.Index
		errMsg := fmt.Sprintf("Current Responses channel \"%s\" has no API keys configured", upstream.Name)
		finalizePendingWithError(503, errMsg, upstream, &channelIndex, upstream.Name)
		clientErrMsg := channelsUnavailableClientDetail(c, errMsg)
		WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, 503, gin.H{
			"error": clientErrMsg,
			"code":  "NO_API_KEYS",
		})
		return
	}

	// Resolve the composite channel to the one channel its matching rule assigns.
	//
	// Routing goes through the scheduler so single-active-channel mode uses exactly the
	// same rule matching (explicit exact/prefix/fallback *and* legacy contains), pool
	// handling and availability checks as multi-channel mode. The API key's per-pool
	// permissions are applied to the target, because being allowed to use the composite is
	// not permission to reach what it routes to.

	limiterPool := "responses"
	if config.IsCompositeChannel(upstream) {
		compositeTargetFilter := responsesCompositeACLFilter(allowedChannelsMsg, allowedChannels)
		selection, err := channelScheduler.ResolveCompositeTarget(upstream, upstream.Index, responsesReq.Model, true, nil, compositeTargetFilter)
		if err != nil {
			channelIndex := upstream.Index
			if errors.Is(err, scheduler.ErrCompositeNoRouteForModel) {
				errMsg := fmt.Sprintf("Composite channel '%s' has no rule for model '%s'", upstream.Name, responsesReq.Model)
				finalizePendingWithError(400, errMsg, upstream, &channelIndex, upstream.Name)
				writeCompositeNoRouteError(c, cfgManager, reqLogManager, requestLogID, errMsg)
				return
			}
			// The rule's assigned channel is unusable. There is deliberately nothing to
			// fall back to.
			errMsg := fmt.Sprintf("Composite channel '%s' assigned channel is unavailable for model '%s'", upstream.Name, responsesReq.Model)
			finalizePendingWithError(503, errMsg, upstream, &channelIndex, upstream.Name)
			clientErrMsg := channelsUnavailableClientDetail(c, errMsg)
			WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, 503, gin.H{
				"error": clientErrMsg,
				"code":  "COMPOSITE_TARGET_UNAVAILABLE",
			})
			return
		}
		log.Printf("🔀 [Single-Channel Composite] '%s' → target [%d] '%s' for model '%s' (resolved: '%s')",
			upstream.Name, selection.ChannelIndex, selection.Upstream.Name, responsesReq.Model, selection.ResolvedModel)

		upstream = selection.Upstream
		limiterPool = targetLimiterPool(selection.TargetPool)
		metricsChannelIndex = selection.CompositeChannelIndex
		metricsChannelName = selection.CompositeUpstream.Name
		metricsRoutedChannelName = selection.Upstream.Name
		logChannelIndex = selection.CompositeChannelIndex
		logChannelName = selection.CompositeUpstream.Name
		if selection.ResolvedModel != "" {
			metricsModel = selection.ResolvedModel
		}
		if rewritten, applied := applyCompositeTargetModel(bodyBytes, responsesReq.Model, selection.ResolvedModel); applied {
			bodyBytes = rewritten
		}

		// The resolved target has its own RPM budget; the pre-routing acquisition only
		// charged the composite the client selected.
		if !acquireChannelRateLimit(upstream) {
			writeChannelRateLimited(upstream)
			return
		}
	}

	// Concurrency is charged to the channel actually called, i.e. after composite routing
	concurrency := acquireChannelConcurrency(c, channelRateLimiter, upstream, limiterPool)
	if !concurrency.Allowed {
		channelIndex := logChannelIndex
		if c.Request.Context().Err() != nil {
			finalizePendingWithError(499, slotWaitDisconnectedError, upstream, &channelIndex, logChannelName)
			return
		}
		finalizePendingWithError(429, concurrency.Error.Error(), upstream, &channelIndex, logChannelName)
		WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, 429, gin.H{
			"error":   "Too Many Requests",
			"message": "Channel concurrency limit reached",
		})
		return
	}
	defer concurrency.Release()

	recordSingleSuccess := func(statusCode int) {
		channelScheduler.RecordSuccessWithStatusDetail(metricsChannelIndex, true, statusCode, metricsModel, metricsChannelName, metricsRoutedChannelName)
	}
	recordSingleFailure := func(statusCode int) {
		channelScheduler.RecordFailureWithStatusDetail(metricsChannelIndex, true, statusCode, metricsModel, metricsChannelName, metricsRoutedChannelName)
	}

	provider := &providers.ResponsesProvider{SessionManager: sessionManager}

	currentStartTime := startTime
	currentRequestLogID := requestLogID

	// OAuth targets authenticate with tokens instead of API keys, so they must go through
	// the OAuth attempt path. Reached both for a directly selected openai-oauth channel and
	// for one a composite rule resolved to — hence after routing, not before it.
	if upstream.ServiceType == "openai-oauth" {
		// nil check: the single-channel path has no chain to fall over to, so rejecting a
		// substituted model here would only turn a weaker answer into no answer.
		success, failoverErr := tryResponsesChannelWithOAuth(c, envCfg, cfgManager, sessionManager, upstream, bodyBytes, responsesReq, &currentStartTime, reqLogManager, currentRequestLogID, usageManager, logChannelIndex, logChannelName, isFastMode, nil)
		if success {
			handledStatus := c.Writer.Status()
			if handledStatus <= 0 {
				handledStatus = http.StatusOK
			}
			if handledStatus >= http.StatusBadRequest {
				recordSingleFailure(handledStatus)
			} else {
				recordSingleSuccess(handledStatus)
			}
			return
		}

		status := 500
		if failoverErr != nil && failoverErr.Status != 0 {
			status = failoverErr.Status
		}
		recordSingleFailure(status)
		if failoverErr != nil {
			WriteUpstreamErrorWithOptionalDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, status, failoverErr.Body)
		} else {
			clientErrMsg := channelsUnavailableClientDetail(c, "OAuth channel request failed")
			WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, status, gin.H{
				"error":   "upstream request failed",
				"details": clientErrMsg,
			})
		}
		return
	}

	maxRetries := len(upstream.APIKeys)
	failedKeys := make(map[string]bool)
	var lastError error
	var lastOriginalBodyBytes []byte
	var lastFailoverError *struct {
		Status       int
		Body         []byte
		FailoverInfo string
	}
	deprioritizeCandidates := make(map[string]bool)
	var pinnedKey string      // For retry-same-key scenarios
	var retryWaitPending bool // Allows loop to continue for one retry after wait

	for attempt := 0; attempt < maxRetries || retryWaitPending; {
		retryWaitPending = false // Clear at start of each iteration

		effectiveBodyBytes := bodyBytes
		effectiveServiceTier := serviceTierForFastMode(isFastMode)
		effectiveIsFastMode := isFastMode
		serviceTierOverridden := false
		if resolvedBodyBytes, resolvedServiceTier, resolvedFastMode, overridden, err := resolveEffectiveResponsesServiceTier(bodyBytes, upstream); err == nil {
			effectiveBodyBytes = resolvedBodyBytes
			effectiveServiceTier = resolvedServiceTier
			effectiveIsFastMode = resolvedFastMode
			serviceTierOverridden = overridden
		} else {
			log.Printf("⚠️ [Responses] failed to resolve effective service tier: %v", err)
		}

		// Continue-thinking fold requires round 1 to carry encrypted reasoning
		// so the truncation round is replayable. Force the include here (mirrors
		// CodexCont's build_round_payload on round 1), independent of the channel's
		// responsesEncryptedReasoningMode.
		if upstream.ContinueThinkingEnabled && continueThinkingApplies(upstream) {
			effectiveBodyBytes = ensureContinueThinkingInclude(effectiveBodyBytes)
		}

		degradeCheck, questionedBodyBytes := newResponsesDegradeCheck(responsesDegradeCheck{
			c: c, envCfg: envCfg, cfgManager: cfgManager, reqLogManager: reqLogManager, usageManager: usageManager,
			provider: provider, responsesReq: responsesReq, channelIndex: logChannelIndex, channelName: logChannelName,
		}, upstream, effectiveBodyBytes)
		effectiveBodyBytes = questionedBodyBytes

		c.Request.Body = io.NopCloser(bytes.NewReader(effectiveBodyBytes))

		var apiKey string
		var err error

		// If we have a pinned key from a previous retry-same-key decision, use it
		if pinnedKey != "" {
			apiKey = pinnedKey
			pinnedKey = "" // Clear after use
			// Don't increment attempt for retry-same-key
		} else {
			apiKey, err = cfgManager.GetNextResponsesAPIKey(upstream, failedKeys)
			if err != nil {
				lastError = err
				break
			}
			attempt++ // Only increment when trying a new key
		}

		if envCfg.ShouldLog("info") {
			log.Printf("🎯 using Responses upstream: %s - %s (text %d/%d)", upstream.Name, upstream.BaseURL, attempt, maxRetries)
			log.Printf("🔑 using API key: %s", maskAPIKey(apiKey))
		}

		providerReq, originalBodyBytes, err := provider.ConvertToProviderRequest(c, upstream, apiKey)
		if err != nil {
			lastError = err
			failedKeys[apiKey] = true
			if originalBodyBytes != nil {
				lastOriginalBodyBytes = originalBodyBytes
			}
			continue
		}
		lastOriginalBodyBytes = originalBodyBytes
		applyResponsesUserAgentPolicy(c, cfgManager, upstream, providerReq)
		ApplyOutboundHeaderPolicy(c, cfgManager, providerReq)

		if envCfg.EnableRequestLogs {
			log.Printf("📥 received Responses request: %s %s", c.Request.Method, c.Request.URL.Path)
			if envCfg.IsDevelopment() {
				formattedBody := utils.FormatJSONBytesForLog(lastOriginalBodyBytes, 500)
				log.Printf("📄 raw request body:\n%s", formattedBody)

				sanitizedHeaders := make(map[string]string)
				for key, values := range c.Request.Header {
					if len(values) > 0 {
						sanitizedHeaders[key] = values[0]
					}
				}
				maskedHeaders := utils.MaskSensitiveHeaders(sanitizedHeaders)
				headersJSON, _ := json.MarshalIndent(maskedHeaders, "", "  ")
				log.Printf("📥 raw request headers:\n%s", string(headersJSON))
			}
		}

		sentAt := time.Now()
		currentStartTime = sentAt
		resp, err := sendResponsesRequest(providerReq, upstream, envCfg, responsesReq.Stream)
		if resp != nil {
			currentStartTime = upstreamRequestSentAtFromResponse(resp, sentAt)
		}
		if err != nil {
			if c.Request.Context().Err() != nil {
				if reqLogManager != nil && currentRequestLogID != "" {
					completeTime := time.Now()
					record := &requestlog.RequestLog{
						Status:       requestlog.StatusError,
						CompleteTime: completeTime,
						DurationMs:   durationMsFromStart(currentStartTime, completeTime),
						Type:         upstream.ServiceType,
						ProviderName: upstream.Name,
						HTTPStatus:   499,
						ChannelID:    logChannelIndex,
						ChannelName:  logChannelName,
						Error:        "client disconnected during upstream request",
					}
					applyResponsesServiceTierMetadata(record, effectiveServiceTier, serviceTierOverridden)
					_ = reqLogManager.Update(currentRequestLogID, record)
				}
				return
			}
			lastError = err
			failedKeys[apiKey] = true
			cfgManager.MarkKeyAsFailed(apiKey)
			log.Printf("⚠️ API key failed: %v", err)
			continue
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			respBodyBytes, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			respBodyBytes = utils.DecompressGzipIfNeeded(resp, respBodyBytes)

			if upstream.ServiceType == "responses" && shouldRetryResponsesCompatibility(resp.StatusCode, respBodyBytes) {
				if sanitizedBodyBytes, changed, sanitizeErr := sanitizeCodexResponsesCompatibilityRequest(effectiveBodyBytes); sanitizeErr != nil {
					log.Printf("⚠️ [Responses] compatibility sanitize failed: %v", sanitizeErr)
				} else if changed {
					log.Printf("🔁 [Responses] upstream rejected Codex-specific payload shape; retrying with compatibility request")
					c.Request.Body = io.NopCloser(bytes.NewReader(sanitizedBodyBytes))
					compatUpstream := *upstream
					compatUpstream.ResponsesEncryptedReasoningMode = config.ResponsesEncryptedReasoningModeOff
					compatProviderReq, _, compatErr := provider.ConvertToProviderRequest(c, &compatUpstream, apiKey)
					if compatErr != nil {
						log.Printf("⚠️ [Responses] compatibility request conversion failed: %v", compatErr)
					} else {
						applyResponsesUserAgentPolicy(c, cfgManager, upstream, compatProviderReq)
						ApplyOutboundHeaderPolicy(c, cfgManager, compatProviderReq)
						compatSentAt := time.Now()
						currentStartTime = compatSentAt
						compatResp, compatErr := sendResponsesRequest(compatProviderReq, upstream, envCfg, responsesReq.Stream)
						if compatResp != nil {
							currentStartTime = upstreamRequestSentAtFromResponse(compatResp, compatSentAt)
						}
						if compatErr != nil {
							log.Printf("⚠️ [Responses] compatibility retry failed: %v", compatErr)
						} else if compatResp.StatusCode >= 200 && compatResp.StatusCode < 300 {
							if failoverTracker != nil {
								failoverTracker.ResetOnSuccess(upstream.Index, apiKey)
							}
							if degradeCheck != nil {
								if compatResp = degradeCheck.verify(compatResp, &compatUpstream, apiKey, sanitizedBodyBytes, &currentRequestLogID, &currentStartTime); compatResp == nil {
									recordSingleFailure(degradeCheckFailureStatus)
									return
								}
							}
							recordSingleSuccess(compatResp.StatusCode)
							handleResponsesSuccess(c, compatResp, provider, upstream, envCfg, cfgManager, sessionManager, currentStartTime, &responsesReq, sanitizedBodyBytes, reqLogManager, currentRequestLogID, usageManager, logChannelIndex, logChannelName, effectiveIsFastMode, serviceTierOverridden, maybeContinueThinkingOpener(upstream, &ctRequestContext{c: c, cfgManager: cfgManager, upstream: upstream, envCfg: envCfg, responsesReq: responsesReq}))
							return
						} else {
							respBodyBytes, _ = io.ReadAll(compatResp.Body)
							compatResp.Body.Close()
							respBodyBytes = utils.DecompressGzipIfNeeded(compatResp, respBodyBytes)
							resp = compatResp
						}
					}
				}
			}

			// Handle 429 errors with smart subtype detection (single-channel mode)
			if resp.StatusCode == 429 && failoverTracker != nil {
				// Unified failover logic: always use admin failover settings
				failoverConfig := cfgManager.GetFailoverConfig()
				decision := failoverTracker.DecideAction(upstream.Index, apiKey, resp.StatusCode, respBodyBytes, &failoverConfig)

				switch decision.Action {
				case config.ActionRetrySameKey:
					// Wait and retry with same key (tracker handles attempt counting)
					log.Printf("⏳ [Responses] 429 %s: waiting %v then retrying the same key (max: %d)", decision.Reason, decision.Wait, decision.MaxAttempts)

					failoverInfo := requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionRetryWait, fmt.Sprintf("%.0fs", decision.Wait.Seconds()))

					// AUDIT: Log this retry_wait attempt before waiting
					if reqLogManager != nil && currentRequestLogID != "" {
						completeTime := time.Now()
						retryWaitRecord := &requestlog.RequestLog{
							Status:        requestlog.StatusRetryWait,
							CompleteTime:  completeTime,
							DurationMs:    durationMsFromStart(currentStartTime, completeTime),
							Type:          upstream.ServiceType,
							ProviderName:  upstream.Name,
							HTTPStatus:    resp.StatusCode,
							ChannelID:     logChannelIndex,
							ChannelName:   logChannelName,
							Error:         fmt.Sprintf("429 %s - retrying after %v", decision.Reason, decision.Wait),
							UpstreamError: string(respBodyBytes),
							FailoverInfo:  failoverInfo,
						}
						applyResponsesServiceTierMetadata(retryWaitRecord, effectiveServiceTier, serviceTierOverridden)
						if err := reqLogManager.Update(currentRequestLogID, retryWaitRecord); err != nil {
							log.Printf("⚠️ Failed to update retry_wait log: %v", err)
						}

						// Save debug log for this 429 error response
						SaveDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, resp.StatusCode, resp.Header, respBodyBytes)

						// Create new pending log for the retry attempt
						newPendingLog := &requestlog.RequestLog{
							Status:      requestlog.StatusPending,
							InitialTime: time.Now(),
							Model:       responsesReq.Model,
							Stream:      responsesReq.Stream,
							Transport:   responsesTransport(responsesReq.Stream),
							Endpoint:    "/v1/responses",
							ChannelID:   logChannelIndex,
							ChannelName: logChannelName,
							ClientID:    clientID,
							SessionID:   sessionID,
							APIKeyID:    apiKeyID,
						}
						applyResponsesServiceTierMetadata(newPendingLog, effectiveServiceTier, serviceTierOverridden)
						if err := reqLogManager.Add(newPendingLog); err != nil {
							log.Printf("⚠️ Failed to create retry pending log: %v", err)
						} else {
							currentRequestLogID = newPendingLog.ID
							currentStartTime = newPendingLog.InitialTime
						}
					}

					// Capture for last-resort error reporting
					lastFailoverError = &struct {
						Status       int
						Body         []byte
						FailoverInfo string
					}{
						Status:       resp.StatusCode,
						Body:         respBodyBytes,
						FailoverInfo: failoverInfo,
					}

					select {
					case <-time.After(decision.Wait):
						currentStartTime = time.Now() // exclude on-hold wait from duration metrics
						pinnedKey = apiKey            // Pin for next attempt
						retryWaitPending = true       // Allow loop to continue
						continue
					case <-c.Request.Context().Done():
						// Client disconnected
						if reqLogManager != nil && currentRequestLogID != "" {
							completeTime := time.Now()
							record := &requestlog.RequestLog{
								Status:       requestlog.StatusError,
								CompleteTime: completeTime,
								DurationMs:   durationMsFromStart(currentStartTime, completeTime),
								Type:         upstream.ServiceType,
								ProviderName: upstream.Name,
								HTTPStatus:   499,
								ChannelID:    logChannelIndex,
								ChannelName:  logChannelName,
								Error:        "client disconnected during retry wait",
							}
							applyResponsesServiceTierMetadata(record, effectiveServiceTier, serviceTierOverridden)
							_ = reqLogManager.Update(currentRequestLogID, record)
						}
						return
					}

				case config.ActionFailoverKey:
					// Immediate failover to next key
					lastError = fmt.Errorf("429 %s", decision.Reason)
					failedKeys[apiKey] = true
					if decision.MarkKeyFailed {
						cfgManager.MarkKeyAsFailed(apiKey)
					}
					log.Printf("⚠️ [Responses] 429 %s: switching to the next key immediately", decision.Reason)
					if envCfg.EnableResponseLogs && envCfg.IsDevelopment() {
						formattedBody := utils.FormatJSONBytesForLog(respBodyBytes, 500)
						log.Printf("📦 failure reason:\n%s", formattedBody)
					}

					lastFailoverError = &struct {
						Status       int
						Body         []byte
						FailoverInfo string
					}{
						Status:       resp.StatusCode,
						Body:         respBodyBytes,
						FailoverInfo: requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionFailover, "next key"),
					}

					if decision.DeprioritizeKey {
						deprioritizeCandidates[apiKey] = true
					}
					continue

				case config.ActionSuspendChan:
					// Suspend channel until quota resets (single-channel mode)
					// Record suspension for monitoring, but return error to client since no fallback
					if reqLogManager != nil && decision.SuspendChannel {
						suspendedUntil := time.Now().Add(5 * time.Minute)
						if upstream.QuotaResetAt != nil && upstream.QuotaResetAt.After(time.Now()) {
							suspendedUntil = *upstream.QuotaResetAt
						}
						if err := reqLogManager.SuspendChannel(upstream.Index, "responses", suspendedUntil, decision.Reason); err != nil {
							log.Printf("⚠️ Failed to suspend channel [%d] (responses): %v", upstream.Index, err)
						}
					}
					log.Printf("⏸️ [Responses] 429 %s: channel suspended in single-channel mode, returning error", decision.Reason)

					// Update request log and return error to client
					if reqLogManager != nil && currentRequestLogID != "" {
						completeTime := time.Now()
						record := &requestlog.RequestLog{
							Status:        requestlog.StatusError,
							CompleteTime:  completeTime,
							DurationMs:    durationMsFromStart(currentStartTime, completeTime),
							Type:          upstream.ServiceType,
							ProviderName:  upstream.Name,
							HTTPStatus:    resp.StatusCode,
							ChannelID:     logChannelIndex,
							ChannelName:   logChannelName,
							Error:         fmt.Sprintf("429 %s (channel suspended)", decision.Reason),
							UpstreamError: string(respBodyBytes),
							FailoverInfo:  requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionSuspended, "no fallback"),
						}
						_ = reqLogManager.Update(currentRequestLogID, record)
					}
					SaveDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, resp.StatusCode, resp.Header, respBodyBytes)
					recordSingleFailure(resp.StatusCode)
					writeUpstreamErrorResponse(c, resp.StatusCode, respBodyBytes)
					return

				default:
					// ActionNone - return error to client
					if envCfg.EnableResponseLogs {
						log.Printf("⚠️ [Responses] 429 %s (returning error)", decision.Reason)
					}
					if reqLogManager != nil && currentRequestLogID != "" {
						completeTime := time.Now()
						record := &requestlog.RequestLog{
							Status:        requestlog.StatusError,
							CompleteTime:  completeTime,
							DurationMs:    durationMsFromStart(currentStartTime, completeTime),
							Type:          upstream.ServiceType,
							ProviderName:  upstream.Name,
							HTTPStatus:    resp.StatusCode,
							ChannelID:     logChannelIndex,
							ChannelName:   logChannelName,
							Error:         fmt.Sprintf("429 %s (returning error)", decision.Reason),
							UpstreamError: string(respBodyBytes),
							FailoverInfo:  requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionReturnErr, decision.Reason),
						}
						applyResponsesServiceTierMetadata(record, effectiveServiceTier, serviceTierOverridden)
						_ = reqLogManager.Update(currentRequestLogID, record)
					}
					SaveDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, resp.StatusCode, resp.Header, respBodyBytes)
					recordSingleFailure(resp.StatusCode)
					writeUpstreamErrorResponse(c, resp.StatusCode, respBodyBytes)
					return
				}
			}

			// Non-429 errors: use unified failover logic with full decision switch
			if failoverTracker != nil {
				failoverConfig := cfgManager.GetFailoverConfig()
				decision := failoverTracker.DecideAction(upstream.Index, apiKey, resp.StatusCode, respBodyBytes, &failoverConfig)

				switch decision.Action {
				case config.ActionRetrySameKey:
					// Wait and retry with same key
					log.Printf("⏳ [Responses] %d %s: waiting %v then retrying the same key (max: %d)", resp.StatusCode, decision.Reason, decision.Wait, decision.MaxAttempts)

					failoverInfo := requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionRetryWait, fmt.Sprintf("%.0fs", decision.Wait.Seconds()))

					// AUDIT: Log this retry_wait attempt before waiting
					if reqLogManager != nil && currentRequestLogID != "" {
						completeTime := time.Now()
						retryWaitRecord := &requestlog.RequestLog{
							Status:        requestlog.StatusRetryWait,
							CompleteTime:  completeTime,
							DurationMs:    durationMsFromStart(currentStartTime, completeTime),
							Type:          upstream.ServiceType,
							ProviderName:  upstream.Name,
							HTTPStatus:    resp.StatusCode,
							ChannelID:     logChannelIndex,
							ChannelName:   logChannelName,
							Error:         fmt.Sprintf("%d %s - retrying after %v", resp.StatusCode, decision.Reason, decision.Wait),
							UpstreamError: string(respBodyBytes),
							FailoverInfo:  failoverInfo,
						}
						applyResponsesServiceTierMetadata(retryWaitRecord, effectiveServiceTier, serviceTierOverridden)
						if err := reqLogManager.Update(currentRequestLogID, retryWaitRecord); err != nil {
							log.Printf("⚠️ [Responses] Failed to update retry_wait log: %v", err)
						}

						// Save debug log for this error response
						SaveDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, resp.StatusCode, resp.Header, respBodyBytes)

						// Create new pending log for the retry attempt
						newPendingLog := &requestlog.RequestLog{
							Status:      requestlog.StatusPending,
							InitialTime: time.Now(),
							Model:       responsesReq.Model,
							Stream:      responsesReq.Stream,
							Transport:   responsesTransport(responsesReq.Stream),
							Endpoint:    "/v1/responses",
							ChannelID:   logChannelIndex,
							ChannelName: logChannelName,
							ClientID:    clientID,
							SessionID:   sessionID,
							APIKeyID:    apiKeyID,
						}
						applyResponsesServiceTierMetadata(newPendingLog, effectiveServiceTier, serviceTierOverridden)
						if err := reqLogManager.Add(newPendingLog); err != nil {
							log.Printf("⚠️ [Responses] Failed to create retry pending log: %v", err)
						} else {
							currentRequestLogID = newPendingLog.ID
							currentStartTime = newPendingLog.InitialTime
						}
					}

					// Capture for last-resort error reporting
					lastFailoverError = &struct {
						Status       int
						Body         []byte
						FailoverInfo string
					}{
						Status:       resp.StatusCode,
						Body:         respBodyBytes,
						FailoverInfo: failoverInfo,
					}

					select {
					case <-time.After(decision.Wait):
						currentStartTime = time.Now() // exclude on-hold wait from duration metrics
						pinnedKey = apiKey            // Pin for next attempt
						retryWaitPending = true       // Allow loop to continue
						continue
					case <-c.Request.Context().Done():
						// Client disconnected
						if reqLogManager != nil && currentRequestLogID != "" {
							completeTime := time.Now()
							record := &requestlog.RequestLog{
								Status:       requestlog.StatusError,
								CompleteTime: completeTime,
								DurationMs:   durationMsFromStart(currentStartTime, completeTime),
								Type:         upstream.ServiceType,
								ProviderName: upstream.Name,
								HTTPStatus:   499,
								ChannelID:    logChannelIndex,
								ChannelName:  logChannelName,
								Error:        "client disconnected during retry wait",
							}
							applyResponsesServiceTierMetadata(record, effectiveServiceTier, serviceTierOverridden)
							_ = reqLogManager.Update(currentRequestLogID, record)
						}
						return
					}

				case config.ActionFailoverKey:
					// Failover to next key
					lastError = fmt.Errorf("upstream error: %d", resp.StatusCode)
					failedKeys[apiKey] = true
					if decision.MarkKeyFailed {
						cfgManager.MarkKeyAsFailed(apiKey)
					}
					log.Printf("⚠️ [Responses] %d %s: switching to the next key", resp.StatusCode, decision.Reason)

					if envCfg.EnableResponseLogs && envCfg.IsDevelopment() {
						formattedBody := utils.FormatJSONBytesForLog(respBodyBytes, 500)
						log.Printf("📦 failure reason:\n%s", formattedBody)
					} else if envCfg.EnableResponseLogs {
						log.Printf("failure reason: %s", string(respBodyBytes))
					}

					lastFailoverError = &struct {
						Status       int
						Body         []byte
						FailoverInfo string
					}{
						Status:       resp.StatusCode,
						Body:         respBodyBytes,
						FailoverInfo: requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionFailover, "next key"),
					}

					// Only deprioritize for 429 errors (quota-related), not transient 5xx
					if decision.DeprioritizeKey && resp.StatusCode == 429 {
						deprioritizeCandidates[apiKey] = true
					}
					continue

				case config.ActionSuspendChan:
					// Suspend channel (single-channel mode)
					if reqLogManager != nil && decision.SuspendChannel {
						suspendedUntil := time.Now().Add(5 * time.Minute)
						if upstream.QuotaResetAt != nil && upstream.QuotaResetAt.After(time.Now()) {
							suspendedUntil = *upstream.QuotaResetAt
							log.Printf("⏸️ [Responses] Channel [%d] %s: using QuotaResetAt %s for suspension",
								upstream.Index, upstream.Name, suspendedUntil.Format(time.RFC3339))
						} else {
							log.Printf("⏸️ [Responses] Channel [%d] %s: using default 5min suspension (QuotaResetAt: %v)",
								upstream.Index, upstream.Name, upstream.QuotaResetAt)
						}
						if err := reqLogManager.SuspendChannel(upstream.Index, "responses", suspendedUntil, decision.Reason); err != nil {
							log.Printf("⚠️ [Responses] Failed to suspend channel [%d] (responses): %v", upstream.Index, err)
						}
					}
					log.Printf("⏸️ [Responses] %d %s: channel suspended in single-channel mode, returning error", resp.StatusCode, decision.Reason)

					// For single-channel, return error since there's no other channel to try
					if reqLogManager != nil && currentRequestLogID != "" {
						completeTime := time.Now()
						record := &requestlog.RequestLog{
							Status:        requestlog.StatusError,
							CompleteTime:  completeTime,
							DurationMs:    durationMsFromStart(currentStartTime, completeTime),
							Type:          upstream.ServiceType,
							ProviderName:  upstream.Name,
							HTTPStatus:    resp.StatusCode,
							ChannelID:     logChannelIndex,
							ChannelName:   logChannelName,
							Error:         fmt.Sprintf("%d %s - channel suspended", resp.StatusCode, decision.Reason),
							UpstreamError: string(respBodyBytes),
							FailoverInfo:  requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionSuspended, "no fallback"),
						}
						_ = reqLogManager.Update(currentRequestLogID, record)
					}
					SaveDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, resp.StatusCode, resp.Header, respBodyBytes)
					recordSingleFailure(resp.StatusCode)
					writeUpstreamErrorResponse(c, resp.StatusCode, respBodyBytes)
					return

				default:
					// ActionNone - return error to client
					if reqLogManager != nil && currentRequestLogID != "" {
						completeTime := time.Now()
						record := &requestlog.RequestLog{
							Status:        requestlog.StatusError,
							CompleteTime:  completeTime,
							DurationMs:    durationMsFromStart(currentStartTime, completeTime),
							Type:          upstream.ServiceType,
							ProviderName:  upstream.Name,
							HTTPStatus:    resp.StatusCode,
							ChannelID:     logChannelIndex,
							ChannelName:   logChannelName,
							Error:         fmt.Sprintf("upstream returned status %d", resp.StatusCode),
							UpstreamError: string(respBodyBytes),
							FailoverInfo:  requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionReturnErr, ""),
						}
						applyResponsesServiceTierMetadata(record, effectiveServiceTier, serviceTierOverridden)
						_ = reqLogManager.Update(currentRequestLogID, record)
					}

					if envCfg.EnableResponseLogs {
						log.Printf("⚠️ [Responses] upstream returned error: %d", resp.StatusCode)
						if envCfg.IsDevelopment() {
							formattedBody := utils.FormatJSONBytesForLog(respBodyBytes, 500)
							log.Printf("📦 Upstream response body:\n%s", formattedBody)

							respHeaders := make(map[string]string)
							for key, values := range resp.Header {
								if len(values) > 0 {
									respHeaders[key] = values[0]
								}
							}
							respHeadersJSON, _ := json.MarshalIndent(respHeaders, "", "  ")
							log.Printf("📋 Upstream response headers:\n%s", string(respHeadersJSON))
						}
					}
					SaveDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, resp.StatusCode, resp.Header, respBodyBytes)
					recordSingleFailure(resp.StatusCode)
					writeUpstreamErrorResponse(c, resp.StatusCode, respBodyBytes)
					return
				}
			} else {
				// No failover tracker - return error to client
				if reqLogManager != nil && currentRequestLogID != "" {
					completeTime := time.Now()
					record := &requestlog.RequestLog{
						Status:        requestlog.StatusError,
						CompleteTime:  completeTime,
						DurationMs:    durationMsFromStart(currentStartTime, completeTime),
						Type:          upstream.ServiceType,
						ProviderName:  upstream.Name,
						HTTPStatus:    resp.StatusCode,
						ChannelID:     logChannelIndex,
						ChannelName:   logChannelName,
						Error:         fmt.Sprintf("upstream returned status %d", resp.StatusCode),
						UpstreamError: string(respBodyBytes),
						FailoverInfo:  requestlog.FormatFailoverInfo(resp.StatusCode, "", requestlog.FailoverActionReturnErr, ""),
					}
					applyResponsesServiceTierMetadata(record, effectiveServiceTier, serviceTierOverridden)
					_ = reqLogManager.Update(currentRequestLogID, record)
				}

				if envCfg.EnableResponseLogs {
					log.Printf("⚠️ [Responses] upstream returned error: %d", resp.StatusCode)
					if envCfg.IsDevelopment() {
						formattedBody := utils.FormatJSONBytesForLog(respBodyBytes, 500)
						log.Printf("📦 Upstream response body:\n%s", formattedBody)
					}
				}
				SaveDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, resp.StatusCode, resp.Header, respBodyBytes)
				recordSingleFailure(resp.StatusCode)
				writeUpstreamErrorResponse(c, resp.StatusCode, respBodyBytes)
				return
			}
		}

		if len(deprioritizeCandidates) > 0 {
			for key := range deprioritizeCandidates {
				if err := cfgManager.DeprioritizeAPIKey(key); err != nil {
					log.Printf("⚠️ key downgrade failed: %v", err)
				}
			}
		}

		// Reset error counters on success
		if failoverTracker != nil {
			failoverTracker.ResetOnSuccess(upstream.Index, apiKey)
		}

		if degradeCheck != nil {
			if resp = degradeCheck.verify(resp, upstream, apiKey, effectiveBodyBytes, &currentRequestLogID, &currentStartTime); resp == nil {
				recordSingleFailure(degradeCheckFailureStatus)
				return
			}
		}

		recordSingleSuccess(resp.StatusCode)
		handleResponsesSuccess(c, resp, provider, upstream, envCfg, cfgManager, sessionManager, currentStartTime, &responsesReq, effectiveBodyBytes, reqLogManager, currentRequestLogID, usageManager, logChannelIndex, logChannelName, effectiveIsFastMode, serviceTierOverridden, maybeContinueThinkingOpener(upstream, &ctRequestContext{c: c, cfgManager: cfgManager, upstream: upstream, envCfg: envCfg, responsesReq: responsesReq, provider: provider, apiKey: apiKey}))
		return
	}

	log.Printf("💥 all Responses API keys failed")

	if reqLogManager != nil && currentRequestLogID != "" {
		httpStatus := 500
		errMsg := "all Responses API keys are unavailable"
		upstreamErr := ""
		failoverInfo := ""
		effectiveServiceTier, _, serviceTierOverridden := resolveResponsesServiceTierLogMetadata(bodyBytes, upstream, isFastMode)
		if lastFailoverError != nil {
			if lastFailoverError.Status > 0 {
				httpStatus = lastFailoverError.Status
			}
			upstreamErr = string(lastFailoverError.Body)
			failoverInfo = lastFailoverError.FailoverInfo
		}
		if lastError != nil {
			errMsg = lastError.Error()
		}
		completeTime := time.Now()
		record := &requestlog.RequestLog{
			Status:        requestlog.StatusError,
			CompleteTime:  completeTime,
			DurationMs:    durationMsFromStart(currentStartTime, completeTime),
			Model:         responsesReq.Model,
			Type:          upstream.ServiceType,
			ProviderName:  upstream.Name,
			HTTPStatus:    httpStatus,
			ChannelID:     logChannelIndex,
			ChannelName:   logChannelName,
			Endpoint:      "/v1/responses",
			Error:         errMsg,
			UpstreamError: upstreamErr,
			FailoverInfo:  failoverInfo,
		}
		applyResponsesServiceTierMetadata(record, effectiveServiceTier, serviceTierOverridden)
		_ = reqLogManager.Update(currentRequestLogID, record)
	}

	if lastFailoverError != nil {
		status := lastFailoverError.Status
		if status == 0 {
			status = 500
		}
		recordSingleFailure(status)
		WriteUpstreamErrorWithOptionalDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, status, lastFailoverError.Body)
	} else {
		recordSingleFailure(500)
		errMsg := "unknown error"
		if lastError != nil {
			errMsg = lastError.Error()
		}
		clientErrMsg := channelsUnavailableClientDetail(c, errMsg)
		errJSON := fmt.Sprintf(`{"error":"all upstream Responses API keys are unavailable","details":"%s"}`, clientErrMsg)
		SaveErrorDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, 500, []byte(errJSON))
		c.JSON(500, gin.H{
			"error":   "all upstream Responses API keys are unavailable",
			"details": clientErrMsg,
		})
	}
	return
}

func sendResponsesRequest(req *http.Request, upstream *config.UpstreamConfig, envCfg *config.EnvConfig, isStream bool) (*http.Response, error) {
	clientManager := httpclient.GetManager()

	var client *http.Client
	if isStream {
		client = clientManager.GetStreamClient(upstream.InsecureSkipVerify, upstream.GetResponseHeaderTimeout())
	} else {
		timeout := time.Duration(envCfg.RequestTimeout) * time.Millisecond
		client = clientManager.GetStandardClient(timeout, upstream.InsecureSkipVerify, upstream.GetResponseHeaderTimeout())
	}

	if upstream.InsecureSkipVerify && envCfg.EnableRequestLogs {
		log.Printf("⚠️ skipping TLS certificate verification for %s ", req.URL.String())
	}

	if envCfg.EnableRequestLogs {
		log.Printf("🌐 actual request URL: %s", req.URL.String())
		log.Printf("📤 request method: %s", req.Method)
		if envCfg.IsDevelopment() {
			reqHeaders := make(map[string]string)
			for key, values := range req.Header {
				if len(values) > 0 {
					reqHeaders[key] = values[0]
				}
			}
			maskedReqHeaders := utils.MaskSensitiveHeaders(reqHeaders)
			reqHeadersJSON, _ := json.MarshalIndent(maskedReqHeaders, "", "  ")
			log.Printf("📋 actual request headers:\n%s", string(reqHeadersJSON))

			if req.Body != nil {
				bodyBytes, err := io.ReadAll(req.Body)
				if err == nil {
					req.Body = io.NopCloser(bytes.NewReader(bodyBytes))

					formattedBody := utils.FormatJSONBytesForLog(bodyBytes, 500)
					log.Printf("📦 actual request body:\n%s", formattedBody)
				}
			}
		}
	}

	return client.Do(requestWithUpstreamRequestSentAt(req, time.Now()))
}

func handleResponsesSuccess(
	c *gin.Context,
	resp *http.Response,
	provider *providers.ResponsesProvider,
	upstream *config.UpstreamConfig,
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	sessionManager *session.SessionManager,
	startTime time.Time,
	originalReq *types.ResponsesRequest,
	originalRequestJSON []byte,
	reqLogManager *requestlog.Manager,
	requestLogID string,
	usageManager *quota.UsageManager,
	logChannelIndex int,
	logChannelName string,
	isFastMode bool,
	serviceTierOverridden bool,
	ctOpener continuethinking.RoundOpener, // nil = continue-thinking disabled / ineligible
) {
	if strings.TrimSpace(logChannelName) == "" {
		logChannelName = strings.TrimSpace(upstream.Name)
	}
	if logChannelIndex < 0 {
		logChannelIndex = upstream.Index
	}

	defer resp.Body.Close()

	upstreamType := upstream.ServiceType
	effectiveServiceTier := serviceTierForFastMode(isFastMode)
	if resolvedTier := normalizeResponsesServiceTier(gjson.GetBytes(originalRequestJSON, "service_tier").String()); resolvedTier != "" {
		effectiveServiceTier = resolvedTier
	}

	durationBase := upstreamRequestSentAtFromResponse(resp, startTime)
	isStream := originalReq != nil && originalReq.Stream

	if isStream {
		if envCfg.EnableResponseLogs {
			responseTime := durationMsFromStart(durationBase, time.Now())
			log.Printf("⏱️ Responses stream started: %dms, status: %d", responseTime, resp.StatusCode)
		}

		utils.ForwardResponseHeaders(resp.Header, c.Writer)

		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		c.Header("Connection", "keep-alive")
		c.Header("X-Accel-Buffering", "no")

		// Continue-thinking fold: when enabled for this channel, fold multiple
		// upstream rounds into one downstream SSE response. The fold consumes
		// resp.Body and finalizes per-round request logs itself.
		if ctOpener != nil && continueThinkingApplies(upstream) {
			runContinueThinkingFold(c, resp, envCfg, cfgManager, originalReq, originalRequestJSON, reqLogManager, requestLogID, usageManager, upstream, logChannelIndex, logChannelName, isFastMode, effectiveServiceTier, serviceTierOverridden, startTime, durationBase, ctOpener)
			return
		}

		var synthesizer *utils.StreamSynthesizer
		var logBuffer bytes.Buffer
		streamLoggingEnabled := envCfg.IsDevelopment() && envCfg.EnableResponseLogs

		// Check if debug logging is enabled (need to capture response body)
		debugLogEnabled := cfgManager.GetDebugLogConfig().Enabled

		needsSynthesizer := (upstreamType == "responses" || upstreamType == "openai-oauth") && reqLogManager != nil
		if streamLoggingEnabled || needsSynthesizer {
			synthesizer = utils.NewStreamSynthesizerForModel(upstreamType, originalReq.Model)
		}

		needConvert := upstreamType != "responses" && upstreamType != "openai-oauth"
		var converterState any
		sanitizeErrors := shouldSanitizeUpstreamError(c)

		// The final event carries the usage. When the client leaves early the bridge keeps
		// reading for it, so that closing the connection does not avoid the charge.
		var streamWriteErr error
		clientGone := false
		var drainLimit *time.Timer
		defer func() {
			if drainLimit != nil {
				drainLimit.Stop()
			}
		}()
		var delivered utils.OutputEstimator
		upstreamFailed := false
		clientWriteFailed := func(err error) {
			log.Printf("⚠️ stream response transfer error: %v", err)
			streamWriteErr = err
			clientGone = true
			drainLimit = time.AfterFunc(responsesDrainTimeout, func() { _ = resp.Body.Close() })
		}

		c.Status(resp.StatusCode)
		flusher, _ := c.Writer.(http.Flusher)

		reader := bufio.NewReaderSize(resp.Body, 64*1024)

		var codexUsage *CodexUsage
		var responseModel string
		firstTokenDetector := streamDetectorForServiceType(upstreamType)
		var firstTokenTime *time.Time
		var firstStreamPayloadTime *time.Time
		responsesTerminalState := responsesTerminalSSEState{}

		for {
			rawLine, readErr := reader.ReadString('\n')
			if len(rawLine) == 0 {
				if readErr != nil && readErr != io.EOF {
					log.Printf("⚠️ stream response read error: %v", readErr)
					if streamWriteErr == nil {
						streamWriteErr = readErr
					}
				}
				break
			}

			line := strings.TrimSuffix(rawLine, "\n")
			line = strings.TrimSuffix(line, "\r")
			isResponsesTerminalLine := responsesTerminalState.Observe(line)
			if !isResponsesTerminalLine && !isResponsesFinalizationSSELine(line, responsesTerminalState.lastEvent) {
				markFirstSSEPayloadIfPresent(line, &firstStreamPayloadTime)
			}
			if firstTokenDetector != nil && firstTokenTime == nil {
				markFirstTokenIfDetected(firstTokenDetector.ObserveLine(line), &firstTokenTime)
			}

			if synthesizer != nil {
				synthesizer.ProcessLine(line)
			}

			// Reads usage from what the client gets, which is the Responses format for every upstream.
			meter := func(event string) {
				if !clientGone {
					delivered.ObserveSSE(event)
				}
				for _, eventLine := range strings.Split(event, "\n") {
					if data, ok := responsesSSEData(eventLine); ok {
						switch gjson.Get(data, "type").String() {
						case "error", "response.failed":
							upstreamFailed = true
						}
					}
					if usage, model := extractCodexUsageFromSSE(eventLine); usage != nil {
						codexUsage = usage
						if model != "" {
							responseModel = model
						}
					}
				}
			}

			if needConvert {
				events := converters.ConvertOpenAIChatToResponses(
					c.Request.Context(),
					originalReq.Model,
					originalRequestJSON,
					nil,
					[]byte(line),
					&converterState,
				)
				for _, event := range events {
					meter(event)
					if clientGone {
						continue
					}
					if _, err := c.Writer.Write([]byte(sanitizeSSEErrors(sanitizeErrors, event))); err != nil {
						clientWriteFailed(err)
						continue
					}
					if streamLoggingEnabled || debugLogEnabled {
						logBuffer.WriteString(event)
					}
				}
			} else {
				meter(line)
				writtenLine := line + "\n"
				if !clientGone {
					if _, err := c.Writer.Write([]byte(sanitizeSSEErrors(sanitizeErrors, writtenLine))); err != nil {
						clientWriteFailed(err)
					} else if streamLoggingEnabled || debugLogEnabled {
						logBuffer.WriteString(writtenLine)
					}
				}
			}

			if flusher != nil && !clientGone {
				flusher.Flush()
			}

			if isResponsesTerminalLine {
				if clientGone {
					break
				}
				_, err := c.Writer.Write([]byte("\n"))
				if err != nil {
					log.Printf("⚠️ stream response transfer error: %v", err)
					streamWriteErr = err
				}
				if streamLoggingEnabled || debugLogEnabled {
					logBuffer.WriteString("\n")
				}
				if flusher != nil {
					flusher.Flush()
				}
				break
			}

			if readErr != nil {
				if readErr != io.EOF {
					log.Printf("⚠️ stream response read error: %v", readErr)
					if streamWriteErr == nil {
						streamWriteErr = readErr
					}
				}
				break
			}
		}

		completeTime := time.Now()
		durationMs := durationMsFromStart(durationBase, completeTime)

		if envCfg.EnableResponseLogs {
			log.Printf("✅ Responses stream completed: %dms", durationMs)

			if envCfg.IsDevelopment() {
				if synthesizer != nil {
					synthesizedContent := synthesizer.GetSynthesizedContent()
					parseFailed := synthesizer.IsParseFailed()
					if synthesizedContent != "" && !parseFailed {
						log.Printf("🛰️  upstream stream synthesized content:\n%s", strings.TrimSpace(synthesizedContent))
					} else if logBuffer.Len() > 0 {
						log.Printf("🛰️  upstream stream raw content:\n%s", logBuffer.String())
					}
				} else if logBuffer.Len() > 0 {
					log.Printf("🛰️  upstream stream raw content:\n%s", logBuffer.String())
				}
			}
		}

		if reqLogManager != nil && requestLogID != "" {
			// A failed or truncated upstream response is not charged; one the client received, or
			// walked away from, is.
			if codexUsage.empty() && !upstreamFailed && (clientGone || streamWriteErr == nil) && delivered.Tokens() > 0 {
				codexUsage = &CodexUsage{
					InputTokens:  utils.EstimateRequestTokens(originalRequestJSON),
					OutputTokens: delivered.Tokens(),
				}
			}

			pricingModel := pricing.GetManager().SelectModel(originalReq.Model, responseModel)

			// Native Responses streams may batch output deltas near completion while
			// still sending early lifecycle payloads. Use the first non-terminal SSE
			// payload for the logged responsiveness metric on those streams.
			if shouldUseFirstResponsesStreamPayload(upstreamType) && firstStreamPayloadTime != nil {
				firstTokenTime = firstStreamPayloadTime
			} else if firstTokenTime == nil && firstStreamPayloadTime != nil {
				firstTokenTime = firstStreamPayloadTime
			}

			recordStatus, recordHTTPStatus, recordError := classifyStreamingRequestLogOutcome(
				resp.StatusCode,
				c.Request.Context().Err(),
				streamWriteErr,
			)

			record := &requestlog.RequestLog{
				Status:               recordStatus,
				CompleteTime:         completeTime,
				DurationMs:           durationMs,
				FirstTokenTime:       firstTokenTime,
				FirstTokenDurationMs: firstTokenDurationFromStart(durationBase, firstTokenTime),
				Type:                 upstreamType,
				ProviderName:         upstream.Name,
				ResponseModel:        responseModel,
				HTTPStatus:           recordHTTPStatus,
				Transport:            responsesTransport(true),
				ChannelID:            logChannelIndex,
				ChannelName:          logChannelName,
				Error:                recordError,
			}
			applyResponsesServiceTierMetadata(record, effectiveServiceTier, serviceTierOverridden)

			if codexUsage != nil {
				tokens := utils.NormalizeOpenAIInputTokens(codexUsage.InputTokens, codexUsage.CachedTokens, codexUsage.CacheWriteTokens, responseModel, originalReq.Model)
				record.InputTokens = tokens.InputTokens
				record.OutputTokens = codexUsage.OutputTokens
				record.CacheCreationInputTokens = tokens.CacheCreationInputTokens
				record.CacheReadInputTokens = tokens.CacheReadInputTokens

				if pm := pricing.GetManager(); pm != nil {
					var multipliers *pricing.PriceMultipliers
					if channelMult := upstream.GetPriceMultipliers(pricingModel); channelMult != nil {
						multipliers = &pricing.PriceMultipliers{
							InputMultiplier:         channelMult.GetEffectiveMultiplier("input"),
							OutputMultiplier:        channelMult.GetEffectiveMultiplier("output"),
							CacheCreationMultiplier: channelMult.GetEffectiveMultiplier("cacheCreation"),
							CacheReadMultiplier:     channelMult.GetEffectiveMultiplier("cacheRead"),
						}
					}
					breakdown := pm.CalculateCostForServiceTier(
						pricingModel,
						tokens.InputTokens,
						codexUsage.OutputTokens,
						tokens.CacheCreationInputTokens,
						tokens.CacheReadInputTokens,
						multipliers, billingServiceTier(upstream, effectiveServiceTier))
					record.Price = breakdown.TotalCost
					record.InputCost = breakdown.InputCost
					record.OutputCost = breakdown.OutputCost
					record.CacheCreationCost = breakdown.CacheCreationCost
					record.CacheReadCost = breakdown.CacheReadCost
				}
			}
			record.PricedByTargetModel = pricingModel == responseModel && responseModel != "" && responseModel != originalReq.Model

			if err := reqLogManager.Update(requestLogID, record); err != nil {
				log.Printf("⚠️ failed to update request log: %v", err)
			}

			// Save debug log if enabled (use logBuffer for stream response body)
			SaveDebugLog(c, cfgManager, reqLogManager, requestLogID, resp.StatusCode, resp.Header, logBuffer.Bytes())

			// Track usage for quota (streaming response completed)
			if recordStatus == requestlog.StatusCompleted {
				trackResponsesUsage(usageManager, upstream, originalReq.Model, record.Price)
			}
		}
		return
	}

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		c.JSON(500, gin.H{"error": "Failed to read response"})
		return
	}

	completeTime := time.Now()
	durationMs := durationMsFromStart(durationBase, completeTime)

	if envCfg.EnableResponseLogs {
		log.Printf("⏱️ Responses response completed: %dms, status: %d", durationMs, resp.StatusCode)
		if envCfg.IsDevelopment() {
			respHeaders := make(map[string]string)
			for key, values := range resp.Header {
				if len(values) > 0 {
					respHeaders[key] = values[0]
				}
			}
			respHeadersJSON, _ := json.MarshalIndent(respHeaders, "", "  ")
			log.Printf("📋 response headers:\n%s", string(respHeadersJSON))

			formattedBody := utils.FormatJSONBytesForLog(bodyBytes, 500)
			log.Printf("📦 response body:\n%s", formattedBody)
		}
	}

	providerResp := &types.ProviderResponse{
		StatusCode: resp.StatusCode,
		Headers:    resp.Header,
		Body:       bodyBytes,
		Stream:     false,
	}

	responsesResp, err := provider.ConvertToResponsesResponse(providerResp, upstreamType, "")
	if err != nil {
		c.JSON(500, gin.H{"error": "Failed to convert response"})
		return
	}

	if reqLogManager != nil && requestLogID != "" {
		codexUsage, responseModel := extractCodexUsageFromJSON(bodyBytes)
		if upstreamType != "responses" && upstreamType != "openai-oauth" {
			// The upstream's own format was only understood by the converter.
			responseModel = responsesResp.Model
			codexUsage = &CodexUsage{
				InputTokens:  responsesResp.Usage.PromptTokens,
				OutputTokens: responsesResp.Usage.CompletionTokens,
				TotalTokens:  responsesResp.Usage.TotalTokens,
			}
		}

		pricingModel := pricing.GetManager().SelectModel(originalReq.Model, responseModel)

		record := &requestlog.RequestLog{
			Status:        requestlog.StatusCompleted,
			CompleteTime:  completeTime,
			DurationMs:    durationMs,
			Type:          upstreamType,
			ProviderName:  upstream.Name,
			ResponseModel: responseModel,
			HTTPStatus:    resp.StatusCode,
			Transport:     responsesTransport(false),
			ChannelID:     logChannelIndex,
			ChannelName:   logChannelName,
		}
		applyResponsesServiceTierMetadata(record, effectiveServiceTier, serviceTierOverridden)

		if codexUsage != nil {
			tokens := utils.NormalizeOpenAIInputTokens(codexUsage.InputTokens, codexUsage.CachedTokens, codexUsage.CacheWriteTokens, responseModel, originalReq.Model)
			record.InputTokens = tokens.InputTokens
			record.OutputTokens = codexUsage.OutputTokens
			record.CacheCreationInputTokens = tokens.CacheCreationInputTokens
			record.CacheReadInputTokens = tokens.CacheReadInputTokens

			if pm := pricing.GetManager(); pm != nil {
				var multipliers *pricing.PriceMultipliers
				if channelMult := upstream.GetPriceMultipliers(pricingModel); channelMult != nil {
					multipliers = &pricing.PriceMultipliers{
						InputMultiplier:         channelMult.GetEffectiveMultiplier("input"),
						OutputMultiplier:        channelMult.GetEffectiveMultiplier("output"),
						CacheCreationMultiplier: channelMult.GetEffectiveMultiplier("cacheCreation"),
						CacheReadMultiplier:     channelMult.GetEffectiveMultiplier("cacheRead"),
					}
				}
				breakdown := pm.CalculateCostForServiceTier(
					pricingModel,
					tokens.InputTokens,
					codexUsage.OutputTokens,
					tokens.CacheCreationInputTokens,
					tokens.CacheReadInputTokens,
					multipliers, billingServiceTier(upstream, effectiveServiceTier))
				record.Price = breakdown.TotalCost
				record.InputCost = breakdown.InputCost
				record.OutputCost = breakdown.OutputCost
				record.CacheCreationCost = breakdown.CacheCreationCost
				record.CacheReadCost = breakdown.CacheReadCost
			}
		}
		record.PricedByTargetModel = pricingModel == responseModel && responseModel != "" && responseModel != originalReq.Model

		if err := reqLogManager.Update(requestLogID, record); err != nil {
			log.Printf("⚠️ failed to update request log: %v", err)
		}

		// Save debug log if enabled
		SaveDebugLog(c, cfgManager, reqLogManager, requestLogID, resp.StatusCode, resp.Header, bodyBytes)

		// Track usage for quota (count 2xx and 400 as successful - 400 is client error but still counts as a request)
		if (resp.StatusCode >= 200 && resp.StatusCode < 300) || resp.StatusCode == 400 {
			trackResponsesUsage(usageManager, upstream, originalReq.Model, record.Price)
		}
	}

	if originalReq.Store == nil || *originalReq.Store {
		sess, err := sessionManager.GetOrCreateSession(originalReq.PreviousResponseID)
		if err == nil {
			previousID := sess.LastResponseID

			inputItems, _ := parseInputToItems(originalReq.Input)
			for _, item := range inputItems {
				sessionManager.AppendMessage(sess.ID, item, 0)
			}

			for _, item := range responsesResp.Output {
				sessionManager.AppendMessage(sess.ID, item, 0)
			}

			sessionManager.AddTokens(sess.ID, responsesResp.Usage.TotalTokens)

			sessionManager.UpdateLastResponseID(sess.ID, responsesResp.ID)

			sessionManager.RecordResponseMapping(responsesResp.ID, sess.ID)

			if previousID != "" {
				responsesResp.PreviousID = previousID
			}
		}
	}

	utils.ForwardResponseHeaders(resp.Header, c.Writer)

	c.JSON(200, responsesResp)
}

// responsesDrainTimeout bounds how long an abandoned stream is read for its usage.
const responsesDrainTimeout = 5 * time.Minute

type CodexUsage struct {
	InputTokens      int
	OutputTokens     int
	CachedTokens     int
	CacheWriteTokens int
	TotalTokens      int
}

type responsesTerminalSSEState struct {
	lastEvent string
}

func (s *responsesTerminalSSEState) Observe(line string) bool {
	if s == nil {
		return false
	}

	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		s.lastEvent = ""
		return false
	}

	if strings.HasPrefix(trimmed, "event:") {
		s.lastEvent = strings.TrimSpace(strings.TrimPrefix(trimmed, "event:"))
		return false
	}

	if !strings.HasPrefix(trimmed, "data:") {
		return false
	}

	payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
	if payload == "[DONE]" || utils.IsBillableResponsesTerminal(s.lastEvent) {
		return true
	}

	return utils.IsBillableResponsesTerminal(gjson.Get(payload, "type").String())
}

func isResponsesFinalizationSSELine(line string, lastEvent string) bool {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "data:") {
		return false
	}

	payload := strings.TrimSpace(strings.TrimPrefix(trimmed, "data:"))
	if payload == "" || payload == "[DONE]" {
		return true
	}

	eventType := strings.TrimSpace(gjson.Get(payload, "type").String())
	if eventType == "" {
		eventType = strings.TrimSpace(lastEvent)
	}

	return isResponsesFinalizationEventType(eventType)
}

func isResponsesFinalizationEventType(eventType string) bool {
	eventType = strings.TrimSpace(eventType)
	if utils.IsBillableResponsesTerminal(eventType) {
		return true
	}
	return strings.HasPrefix(eventType, "response.") && strings.HasSuffix(eventType, ".done")
}

func shouldUseFirstResponsesStreamPayload(upstreamType string) bool {
	switch strings.ToLower(strings.TrimSpace(upstreamType)) {
	case "responses", "openai-oauth":
		return true
	default:
		return false
	}
}

// responsesSSEData returns the JSON payload of an SSE data line, reporting false for any
// line that carries none — a comment, an event name, a blank separator, or the terminal
// [DONE] marker.
func responsesSSEData(line string) (string, bool) {
	var jsonStr string
	if strings.HasPrefix(line, "data: ") {
		jsonStr = strings.TrimPrefix(line, "data: ")
	} else if strings.HasPrefix(line, "data:") {
		jsonStr = strings.TrimPrefix(line, "data:")
	} else {
		return "", false
	}
	if jsonStr == "[DONE]" {
		return "", false
	}
	return jsonStr, true
}

// empty reports whether no tokens were reported. A nil receiver is empty.
func (u *CodexUsage) empty() bool {
	return u == nil || (u.InputTokens == 0 && u.OutputTokens == 0)
}

func extractCodexUsageFromSSE(line string) (*CodexUsage, string) {
	jsonStr, ok := responsesSSEData(line)
	if !ok {
		return nil, ""
	}

	var event struct {
		Type     string `json:"type"`
		Response struct {
			Model string `json:"model"`
			Usage struct {
				InputTokens        int `json:"input_tokens"`
				InputTokensDetails struct {
					CachedTokens     int `json:"cached_tokens"`
					CacheWriteTokens int `json:"cache_write_tokens"`
				} `json:"input_tokens_details"`
				OutputTokens int `json:"output_tokens"`
				TotalTokens  int `json:"total_tokens"`
			} `json:"usage"`
		} `json:"response"`
	}

	if err := json.Unmarshal([]byte(jsonStr), &event); err != nil {
		return nil, ""
	}

	if !utils.IsBillableResponsesTerminal(event.Type) {
		return nil, ""
	}

	return &CodexUsage{
		InputTokens:      event.Response.Usage.InputTokens,
		OutputTokens:     event.Response.Usage.OutputTokens,
		CachedTokens:     event.Response.Usage.InputTokensDetails.CachedTokens,
		CacheWriteTokens: event.Response.Usage.InputTokensDetails.CacheWriteTokens,
		TotalTokens:      event.Response.Usage.TotalTokens,
	}, event.Response.Model
}

func extractCodexUsageFromJSON(body []byte) (*CodexUsage, string) {
	var resp struct {
		Model string `json:"model"`
		Usage struct {
			InputTokens        int `json:"input_tokens"`
			InputTokensDetails struct {
				CachedTokens     int `json:"cached_tokens"`
				CacheWriteTokens int `json:"cache_write_tokens"`
			} `json:"input_tokens_details"`
			OutputTokens int `json:"output_tokens"`
			TotalTokens  int `json:"total_tokens"`
		} `json:"usage"`
	}

	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, ""
	}

	return &CodexUsage{
		InputTokens:      resp.Usage.InputTokens,
		OutputTokens:     resp.Usage.OutputTokens,
		CachedTokens:     resp.Usage.InputTokensDetails.CachedTokens,
		CacheWriteTokens: resp.Usage.InputTokensDetails.CacheWriteTokens,
		TotalTokens:      resp.Usage.TotalTokens,
	}, resp.Model
}

// The model arrives in response.created, the first frame Codex sends, so a small budget is
// enough to find it. The caps stop a stream that never reports one — or one whose first
// frames are unusually large — from being buffered without bound before anything reaches
// the client.
const (
	responsesModelPeekLines = 32
	responsesModelPeekBytes = 64 * 1024
)

// responsesModelCheck carries what a composite rule needs in order to judge the model an
// upstream reports. A nil check, a nil mapping, or a rule with no accepted list all mean
// no check — which covers every direct (non-composite) route and is the default for
// composite rules too.
type responsesModelCheck struct {
	Mapping   *config.CompositeMapping
	SentModel string
	// onMismatch records the substitution so routing can skip this channel for a while.
	// Nil leaves every request free to probe the channel again.
	onMismatch func(served string)
}

func (m *responsesModelCheck) enabled() bool {
	return m != nil && m.Mapping != nil && len(m.Mapping.AcceptedResponseModels) > 0
}

// responsesModelCheckFor builds the check for a selection. Only composite routes carry one:
// a direct channel has no rule stating what it is expected to answer with.
func responsesModelCheckFor(selection *scheduler.SelectionResult, channelScheduler *scheduler.ChannelScheduler) *responsesModelCheck {
	if selection == nil || selection.CompositeUpstream == nil || selection.CompositeMapping == nil {
		return nil
	}

	check := &responsesModelCheck{Mapping: selection.CompositeMapping, SentModel: selection.ResolvedModel}
	if channelScheduler != nil && selection.Upstream != nil {
		channelID, model := selection.Upstream.ID, selection.ResolvedModel
		check.onMismatch = func(string) {
			channelScheduler.ModelCooldown().Record(channelID, model, channelScheduler.ModelMismatchCooldown())
		}
	}
	return check
}

// responsesModelAccepted reports the model an upstream served and whether the rule that
// routed the request accepts it. The body is restored either way, so a rejected response
// can still be read by the caller and an accepted one is untouched.
func responsesModelAccepted(check *responsesModelCheck, resp *http.Response, isStream bool) (string, bool) {
	if !check.enabled() || resp == nil {
		return "", true
	}

	// Must branch, not compute both: reading a stream as a whole body would buffer every
	// frame until the upstream finished, turning a streamed answer into a batched one.
	var served string
	if isStream {
		served = peekResponsesStreamModel(resp)
	} else {
		served = peekResponsesBodyModel(resp)
	}

	if config.ResponseModelAccepted(check.Mapping, check.SentModel, served) {
		return served, true
	}
	if check.onMismatch != nil {
		check.onMismatch(served)
	}
	return served, false
}

// responsesModelMismatchFailover builds the failover error for a substituted model. The
// status is the upstream's own — a substitution arrives as a success, and recording it as
// anything else would misreport what happened.
func responsesModelMismatchFailover(status int, served string) *struct {
	Status       int
	Body         []byte
	FailoverInfo string
} {
	return &struct {
		Status       int
		Body         []byte
		FailoverInfo string
	}{
		Status:       status,
		FailoverInfo: requestlog.FormatFailoverInfo(status, "model_mismatch", requestlog.FailoverActionFailover, served),
	}
}

// extractResponsesSSEModel returns the model named by a Responses SSE frame, or "" when the
// frame names none.
func extractResponsesSSEModel(line string) string {
	jsonStr, ok := responsesSSEData(line)
	if !ok {
		return ""
	}

	var event struct {
		Response struct {
			Model string `json:"model"`
		} `json:"response"`
	}
	if err := json.Unmarshal([]byte(jsonStr), &event); err != nil {
		return ""
	}
	return strings.TrimSpace(event.Response.Model)
}

// restoreResponseBody puts consumed bytes back in front of the rest of a response body, so
// a caller that peeked sees a body indistinguishable from one it never touched.
func restoreResponseBody(resp *http.Response, consumed []byte, rest io.Reader) {
	original := resp.Body
	resp.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(consumed), rest), original}
}

// peekResponsesStreamModel reads far enough into an SSE body to learn which model the
// upstream says it is serving, then restores everything it read.
//
// Returning "" means the stream named no model within the peek budget. Callers must read
// that as "no evidence" rather than as a mismatch: failing over on silence would spend a
// request to learn nothing.
func peekResponsesStreamModel(resp *http.Response) string {
	if resp == nil || resp.Body == nil {
		return ""
	}

	var consumed bytes.Buffer
	// Bounded at the reader, not just by the line count: a body with no newline at all would
	// otherwise be pulled into memory whole while looking for one.
	limited := &io.LimitedReader{R: resp.Body, N: responsesModelPeekBytes}
	reader := bufio.NewReader(limited)
	model := ""

	for lines := 0; lines < responsesModelPeekLines; lines++ {
		rawLine, err := reader.ReadString('\n')
		consumed.WriteString(rawLine)

		if rawLine != "" {
			line := strings.TrimSuffix(strings.TrimSuffix(rawLine, "\n"), "\r")
			if found := extractResponsesSSEModel(line); found != "" {
				model = found
				break
			}
		}
		if err != nil {
			break
		}
	}

	// Anything the reader buffered past the last line still belongs to the client, and the
	// body continues beyond the peek limit, so both are put back in order.
	restoreResponseBody(resp, consumed.Bytes(), io.MultiReader(reader, resp.Body))
	return model
}

// peekResponsesBodyModel is the non-streaming counterpart: the whole body is already the
// evidence, so it is read, inspected and restored.
func peekResponsesBodyModel(resp *http.Response) string {
	if resp == nil || resp.Body == nil {
		return ""
	}

	bodyBytes, err := io.ReadAll(resp.Body)
	restoreResponseBody(resp, bodyBytes, bytes.NewReader(nil))
	if err != nil {
		return ""
	}

	_, model := extractCodexUsageFromJSON(bodyBytes)
	return strings.TrimSpace(model)
}

func parseInputToItems(input interface{}) ([]types.ResponsesItem, error) {
	switch v := input.(type) {
	case string:
		return []types.ResponsesItem{{Type: "text", Content: v}}, nil
	case []interface{}:
		items := []types.ResponsesItem{}
		for _, item := range v {
			itemMap, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			itemType, _ := itemMap["type"].(string)
			content := itemMap["content"]
			items = append(items, types.ResponsesItem{Type: itemType, Content: content})
		}
		return items, nil
	default:
		return nil, fmt.Errorf("unsupported input type")
	}
}

func extractConversationID(c *gin.Context, bodyBytes []byte) string {
	// 1. HTTP Header: Conversation_id
	if convID := c.GetHeader("Conversation_id"); convID != "" {
		return convID
	}

	// 2. HTTP Header: X-Claude-Code-Session-Id / Session_id
	if sessID := utils.GetSessionIDHeader(c.Request.Header); sessID != "" {
		return sessID
	}

	var req struct {
		PromptCacheKey string `json:"prompt_cache_key"`
		Metadata       struct {
			UserID string `json:"user_id"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(bodyBytes, &req); err == nil {
		if req.PromptCacheKey != "" {
			return req.PromptCacheKey
		}
		// 4. Fallback: metadata.user_id
		if req.Metadata.UserID != "" {
			return req.Metadata.UserID
		}
	}

	return ""
}

func isCodexResponsesModel(model string) bool {
	model = strings.ToLower(strings.TrimSpace(model))
	return strings.Contains(model, "codex")
}

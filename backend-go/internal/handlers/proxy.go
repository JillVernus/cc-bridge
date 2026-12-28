package handlers

import (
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
	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/httpclient"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/pricing"
	"github.com/JillVernus/cc-bridge/internal/providers"
	"github.com/JillVernus/cc-bridge/internal/quota"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/scheduler"
	"github.com/JillVernus/cc-bridge/internal/types"
	"github.com/JillVernus/cc-bridge/internal/utils"
	"github.com/gin-gonic/gin"
)

func ProxyHandler(envCfg *config.EnvConfig, cfgManager *config.ConfigManager, channelScheduler *scheduler.ChannelScheduler, reqLogManager *requestlog.Manager) gin.HandlerFunc {
	return ProxyHandlerWithAPIKey(envCfg, cfgManager, channelScheduler, reqLogManager, nil, nil, nil, nil)
}

func ProxyHandlerWithAPIKey(envCfg *config.EnvConfig, cfgManager *config.ConfigManager, channelScheduler *scheduler.ChannelScheduler, reqLogManager *requestlog.Manager, apiKeyManager *apikey.Manager, usageManager *quota.UsageManager, failoverTracker *config.FailoverTracker, channelRateLimiter *middleware.ChannelRateLimiter) gin.HandlerFunc {
	return gin.HandlerFunc(func(c *gin.Context) {
		if _, exists := c.Get(middleware.ContextKeyAPIKeyID); !exists {
			middleware.ProxyAuthMiddlewareWithAPIKey(envCfg, apiKeyManager)(c)
			if c.IsAborted() {
				return
			}
		}

		// Check endpoint permission
		if vk, exists := c.Get(middleware.ContextKeyValidatedKey); exists {
			if validatedKey, ok := vk.(*apikey.ValidatedKey); ok && validatedKey != nil {
				if !validatedKey.CheckEndpointPermission("messages") {
					c.JSON(403, gin.H{
						"error": "Endpoint /v1/messages not allowed for this API key",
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

		if rejectInvalidJSON(c, bodyBytes) || rejectAmbiguousRequest(c, bodyBytes) {
			return
		}

		var claudeReq types.ClaudeRequest
		if len(bodyBytes) > 0 {
			claudeReq = parseClaudeRequestForRouting(bodyBytes)
		}

		// Check model permission
		if vk, exists := c.Get(middleware.ContextKeyValidatedKey); exists {
			if validatedKey, ok := vk.(*apikey.ValidatedKey); ok && validatedKey != nil {
				if !validatedKey.CheckModelPermission(claudeReq.Model) {
					c.JSON(403, gin.H{
						"error": fmt.Sprintf("Model %s not allowed for this API key", claudeReq.Model),
						"code":  "MODEL_NOT_ALLOWED",
					})
					return
				}
			}
		}

		compoundUserID := extractUserID(bodyBytes)
		userID, sessionID := parseClaudeCodeUserID(compoundUserID)
		if sessionID == "" {
			sessionID = utils.GetSessionIDHeader(c.Request.Header)
		}

		var apiKeyID *int64
		if id, exists := c.Get(middleware.ContextKeyAPIKeyID); exists {
			if idVal, ok := id.(int64); ok {
				apiKeyID = &idVal
			}
		}

		var requestLogID string
		if reqLogManager != nil {
			pendingLog := &requestlog.RequestLog{
				Status:      requestlog.StatusPending,
				InitialTime: startTime,
				Model:       claudeReq.Model,
				Stream:      claudeReq.Stream,
				Endpoint:    "/v1/messages",
				ClientID:    userID,
				SessionID:   sessionID,
				APIKeyID:    apiKeyID,
			}
			if err := reqLogManager.Add(pendingLog); err != nil {
				log.Printf("⚠️ failed to create pending request log: %v", err)
			} else {
				requestLogID = pendingLog.ID
			}
		}

		isMultiChannel := applyAPIKeyModelAssignment(c, "messages", claudeReq.Model) || channelScheduler.NeedsFailoverRouting(false, claudeReq.Model)

		// Get allowed channels from API key permissions
		var allowedChannelsMsg []string
		var allowedChannelsResp []string
		if vk, exists := c.Get(middleware.ContextKeyValidatedKey); exists {
			if validatedKey, ok := vk.(*apikey.ValidatedKey); ok && validatedKey != nil {
				allowedChannelsMsg = validatedKey.GetAllowedChannelsByType("messages")
				allowedChannelsResp = validatedKey.GetAllowedChannelsByType("responses")
			}
		}

		if isMultiChannel {
			handleMultiChannelProxy(c, envCfg, cfgManager, channelScheduler, bodyBytes, claudeReq, userID, sessionID, apiKeyID, startTime, reqLogManager, requestLogID, usageManager, allowedChannelsMsg, allowedChannelsResp, failoverTracker, channelRateLimiter)
		} else {
			handleSingleChannelProxy(c, envCfg, cfgManager, channelScheduler, bodyBytes, claudeReq, startTime, reqLogManager, requestLogID, usageManager, allowedChannelsMsg, allowedChannelsResp, failoverTracker, userID, sessionID, apiKeyID, channelRateLimiter)
		}
	})
}

func parseClaudeRequestForRouting(bodyBytes []byte) types.ClaudeRequest {
	var req types.ClaudeRequest
	if len(bodyBytes) == 0 {
		return req
	}

	if err := json.Unmarshal(bodyBytes, &req); err == nil {
		return req
	}

	// Fallback for payloads that are valid JSON but not strictly compatible with
	// ClaudeRequest (for example nullable/non-standard fields). We only need
	// routing-critical fields here.
	var raw map[string]interface{}
	if err := json.Unmarshal(bodyBytes, &raw); err != nil {
		return req
	}

	if model, ok := raw["model"].(string); ok {
		req.Model = strings.TrimSpace(model)
	}

	switch stream := raw["stream"].(type) {
	case bool:
		req.Stream = stream
	case string:
		req.Stream = strings.EqualFold(strings.TrimSpace(stream), "true")
	}

	return req
}

func extractUserID(bodyBytes []byte) string {
	var req struct {
		Metadata struct {
			UserID string `json:"user_id"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(bodyBytes, &req); err == nil {
		return req.Metadata.UserID
	}
	return ""
}

// - Legacy: user_<hash>_account__session_<session_uuid>
// - JSON:   {"device_id":"...","account_uuid":"...","session_id":"..."}
func parseClaudeCodeUserID(compoundUserID string) (userID string, sessionID string) {
	compoundUserID = strings.TrimSpace(compoundUserID)
	if compoundUserID == "" {
		return "", ""
	}

	if strings.HasPrefix(compoundUserID, "{") {
		var parsed struct {
			DeviceID    string `json:"device_id"`
			AccountUUID string `json:"account_uuid"`
			SessionID   string `json:"session_id"`
		}
		if json.Unmarshal([]byte(compoundUserID), &parsed) == nil && parsed.DeviceID != "" {
			uid := parsed.DeviceID
			if parsed.AccountUUID != "" {
				uid = parsed.AccountUUID
			}
			return uid, parsed.SessionID
		}
	}

	const delimiter = "_account__session_"
	idx := strings.Index(compoundUserID, delimiter)
	if idx == -1 {
		return compoundUserID, ""
	}

	userID = strings.TrimSpace(compoundUserID[:idx])
	sessionID = strings.TrimSpace(compoundUserID[idx+len(delimiter):])
	return userID, sessionID
}

func resolveRequestLogChannelContext(selection *scheduler.SelectionResult, fallback *config.UpstreamConfig) (int, string) {
	if selection != nil && selection.CompositeUpstream != nil && selection.CompositeChannelIndex >= 0 {
		return selection.CompositeChannelIndex, strings.TrimSpace(selection.CompositeUpstream.Name)
	}
	if selection != nil && selection.Upstream != nil {
		return selection.ChannelIndex, strings.TrimSpace(selection.Upstream.Name)
	}
	if fallback != nil {
		return fallback.Index, strings.TrimSpace(fallback.Name)
	}
	return -1, ""
}

func isChannelAllowed(channelID string, allowed []string) bool {
	if len(allowed) == 0 {
		return true
	}
	for _, id := range allowed {
		if id == channelID {
			return true
		}
	}
	return false
}

func isResolvedTargetAllowedForPool(channelID string, pool string, allowedMessages []string, allowedResponses []string) bool {
	switch config.NormalizeCompositeTargetPool(pool) {
	case config.CompositeTargetPoolResponses:
		return isChannelAllowed(channelID, allowedResponses)
	default:
		return isChannelAllowed(channelID, allowedMessages)
	}
}

var getValidOAuthTokenForMessagesBridge = func(tokens *config.OAuthTokens) (string, string, *config.OAuthTokens, error) {
	return codexTokenManager.GetValidToken(tokens)
}

var refreshOAuthTokensForMessagesBridge = func(refreshToken string, retries int) (*config.OAuthTokens, error) {
	return codexTokenManager.RefreshTokensWithRetry(refreshToken, retries)
}

// handleMultiChannelProxy handles multi-channel proxy requests with failover support.
// When a channel fails and there are more channels to try, it logs the failed attempt
// with StatusFailover and creates a new pending log for the next attempt.
func handleMultiChannelProxy(
	c *gin.Context,
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	channelScheduler *scheduler.ChannelScheduler,
	bodyBytes []byte,
	claudeReq types.ClaudeRequest,
	clientID string,
	sessionID string,
	apiKeyID *int64,
	startTime time.Time,
	reqLogManager *requestlog.Manager,
	requestLogID string,
	usageManager *quota.UsageManager,
	allowedChannelsMsg []string,
	allowedChannelsResp []string,
	failoverTracker *config.FailoverTracker,
	channelRateLimiter *middleware.ChannelRateLimiter,
) {
	failedChannels := make(map[int]bool)
	var lastError error
	var lastResolvedTargetPermissionErr error
	var sawNonPermissionFailure bool
	var lastFailoverError *struct {
		Status       int
		Body         []byte
		FailoverInfo string
	}
	var lastFailedUpstream *config.UpstreamConfig

	// Get active channel count as max retry attempts
	maxChannelAttempts := channelScheduler.GetActiveChannelCount(false)
	if scheduler.AssignedChannel(c.Request.Context(), "messages") != "" {
		maxChannelAttempts++
	}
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
			selection, err = channelScheduler.GetNextCompositeFailover(currentSelection, false, failedChannels, nil, false)
			if err != nil {
				// If there were remaining failover entries but none could be selected,
				// treat it as non-permission exhaustion (e.g., missing credentials/unavailable targets).
				if len(currentSelection.FailoverChain) > 0 {
					sawNonPermissionFailure = true
				}
				if lastFailoverError == nil && lastResolvedTargetPermissionErr != nil && !sawNonPermissionFailure {
					httpStatus := http.StatusForbidden
					errMsg := lastResolvedTargetPermissionErr.Error()
					if reqLogManager != nil && requestLogID != "" {
						record := &requestlog.RequestLog{
							Status:       requestlog.StatusError,
							CompleteTime: time.Now(),
							DurationMs:   time.Since(startTime).Milliseconds(),
							Model:        claudeReq.Model,
							HTTPStatus:   httpStatus,
							Error:        errMsg,
						}
						logChannelIndex, logChannelName := resolveRequestLogChannelContext(currentSelection, lastFailedUpstream)
						if logChannelIndex >= 0 || logChannelName != "" {
							record.ChannelID = logChannelIndex
							record.ChannelName = logChannelName
						}
						if lastFailedUpstream != nil {
							record.Type = lastFailedUpstream.ServiceType
							record.ProviderName = lastFailedUpstream.Name
						}
						_ = reqLogManager.Update(requestLogID, record)
					}
					clientErrMsg := channelNotAllowedClientDetail(c, errMsg)
					errJSON := fmt.Sprintf(`{"error":"channel not allowed","details":"%s","code":"CHANNEL_NOT_ALLOWED"}`, clientErrMsg)
					SaveErrorDebugLog(c, cfgManager, reqLogManager, requestLogID, httpStatus, []byte(errJSON))
					c.JSON(httpStatus, gin.H{
						"error":   "channel not allowed",
						"details": clientErrMsg,
						"code":    "CHANNEL_NOT_ALLOWED",
					})
					return
				}

				// Composite failover chain exhausted - do NOT try other channels
				// Return error to client immediately (sticky composite behavior)
				log.Printf("💥 [Composite] Failover chain exhausted for '%s': %v", currentSelection.CompositeUpstream.Name, err)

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
						Status:        requestlog.StatusError,
						CompleteTime:  time.Now(),
						DurationMs:    time.Since(startTime).Milliseconds(),
						Model:         claudeReq.Model,
						HTTPStatus:    httpStatus,
						Error:         errMsg,
						UpstreamError: upstreamErr,
						FailoverInfo:  failoverInfo,
					}
					logChannelIndex, logChannelName := resolveRequestLogChannelContext(currentSelection, lastFailedUpstream)
					if logChannelIndex >= 0 || logChannelName != "" {
						record.ChannelID = logChannelIndex
						record.ChannelName = logChannelName
					}
					if lastFailedUpstream != nil {
						record.Type = lastFailedUpstream.ServiceType
						record.ProviderName = lastFailedUpstream.Name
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
			selection, err = channelScheduler.SelectChannel(c.Request.Context(), clientID, failedChannels, false, allowedChannelsMsg, claudeReq.Model)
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
		if !isResolvedTargetAllowedForPool(strings.TrimSpace(upstream.ID), selection.TargetPool, allowedChannelsMsg, allowedChannelsResp) {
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
		metricsModel := claudeReq.Model
		if selection.ResolvedModel != "" {
			metricsModel = selection.ResolvedModel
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
		logChannelName := strings.TrimSpace(metricsChannelName)

		if shouldLogInfo {
			attemptNum := channelAttempt
			if attemptNum <= 0 {
				attemptNum = 1
			}
			if selection.CompositeUpstream != nil {
				// Routed through a composite channel
				log.Printf("🎯 [Multi-Channel] [Composite: %d] %s → [Channel: %d] %s (reason: %s, model: %s, attempt %d/%d)",
					selection.CompositeChannelIndex, selection.CompositeUpstream.Name, channelIndex, upstream.Name, selection.Reason, selection.ResolvedModel, attemptNum, maxChannelAttempts)
			} else {
				log.Printf("🎯 [Multi-Channel] Selected channel: [%d] %s (reason: %s, attempt %d/%d)",
					channelIndex, upstream.Name, selection.Reason, attemptNum, maxChannelAttempts)
			}
		}

		// Check per-channel concurrency limit before RPM, so RPM counts requests as they are sent
		concurrency := acquireChannelConcurrency(c, channelRateLimiter, upstream, targetLimiterPool(selection.TargetPool))
		if !concurrency.Allowed {
			if c.Request.Context().Err() != nil {
				finalizeSlotWaitDisconnect(reqLogManager, requestLogID, startTime, claudeReq.Model, "/v1/messages", upstream, logChannelIndex, logChannelName)
				return
			}
			if stopAssignedCapacityFailure(c, reqLogManager, requestLogID, startTime, claudeReq.Model, upstream, targetLimiterPool(selection.TargetPool), concurrency.Error) {
				return
			}

			failedKey := channelIndex
			if selection.FailedChannelKey >= 0 {
				failedKey = selection.FailedChannelKey
			}
			failedChannels[failedKey] = true
			sawNonPermissionFailure = true
			lastError = concurrency.Error
			lastFailedUpstream = upstream
			continue
		}
		defer concurrency.Release()

		// Check per-channel rate limit (if configured)
		if channelRateLimiter != nil && upstream.RateLimitRpm > 0 {
			rateLimitType := targetLimiterPool(selection.TargetPool)
			result := channelRateLimiter.Acquire(c.Request.Context(), upstream, rateLimitType)
			if !result.Allowed {
				if stopAssignedCapacityFailure(c, reqLogManager, requestLogID, startTime, claudeReq.Model, upstream, targetLimiterPool(selection.TargetPool), result.Error) {
					concurrency.Release()
					return
				}
				if result.Queued {
					// Request was queued but timed out or client disconnected
					log.Printf("⏰ [Channel Rate Limit] Channel %d (%s): request failed after queue - %v",
						channelIndex, upstream.Name, result.Error)
				} else {
					// Rate limit exceeded, queue full or disabled
					log.Printf("🚫 [Channel Rate Limit] Channel %d (%s): %v",
						channelIndex, upstream.Name, result.Error)
				}
				channelScheduler.RecordFailureWithStatusDetail(metricsChannelIndex, false, 429, metricsModel, metricsChannelName, metricsRoutedChannelName)
				// Mark channel as failed for this request and try next channel.
				// Use scheduler-provided failure key to avoid cross-pool index collisions.
				failedKey := channelIndex
				if selection.FailedChannelKey >= 0 {
					failedKey = selection.FailedChannelKey
				}
				failedChannels[failedKey] = true
				sawNonPermissionFailure = true
				lastError = result.Error
				lastFailedUpstream = upstream
				concurrency.Release()
				continue
			}
			if result.Queued {
				log.Printf("✅ [Channel Rate Limit] Channel %d (%s): request released after %v queue wait",
					channelIndex, upstream.Name, result.WaitDuration)
			}
		}

		// Try all keys for this channel
		success, failoverErr, updatedLogID := tryChannelWithAllKeys(
			c,
			envCfg,
			cfgManager,
			upstream,
			bodyBytes,
			claudeReq,
			&startTime,
			reqLogManager,
			requestLogID,
			usageManager,
			failoverTracker,
			logChannelIndex,
			logChannelName,
			clientID,
			sessionID,
			apiKeyID,
		)
		concurrency.Release()
		requestLogID = updatedLogID // Update requestLogID in case it was changed during retry_wait
		sawNonPermissionFailure = true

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
				channelScheduler.RecordFailureWithStatusDetail(metricsChannelIndex, false, failureStatus, metricsModel, metricsChannelName, metricsRoutedChannelName)
			} else {
				channelScheduler.RecordSuccessWithStatusDetail(metricsChannelIndex, false, handledStatus, metricsModel, metricsChannelName, metricsRoutedChannelName)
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
		channelScheduler.RecordFailureWithStatusDetail(metricsChannelIndex, false, failureStatus, metricsModel, metricsChannelName, metricsRoutedChannelName)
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
					Status:        requestlog.StatusFailover,
					CompleteTime:  completeTime,
					DurationMs:    durationMsFromStart(startTime, completeTime),
					Type:          upstream.ServiceType,
					ProviderName:  upstream.Name,
					ServiceTier:   serviceTierForFastMode(isFastModeForMessagesBridge(claudeReq.Speed, upstream.ServiceType)),
					Model:         claudeReq.Model,
					ChannelID:     logChannelIndex,
					ChannelName:   logChannelName,
					HTTPStatus:    httpStatus,
					Error:         errorMsg,
					UpstreamError: upstreamErr,
					FailoverInfo:  failoverInfoStr,
				}
				if err := reqLogManager.Update(requestLogID, failoverRecord); err != nil {
					log.Printf("⚠️ Failed to update failover log: %v", err)
				}

				// Create new pending log for next channel attempt
				newPendingLog := &requestlog.RequestLog{
					Status:      requestlog.StatusPending,
					InitialTime: time.Now(),
					Model:       claudeReq.Model,
					Stream:      claudeReq.Stream,
					Endpoint:    "/v1/messages",
					ChannelID:   logChannelIndex,
					ChannelName: logChannelName,
					ClientID:    clientID,
					SessionID:   sessionID,
					APIKeyID:    apiKeyID,
				}
				if err := reqLogManager.Add(newPendingLog); err != nil {
					log.Printf("⚠️ Failed to create failover pending log: %v", err)
				} else {
					requestLogID = newPendingLog.ID
					startTime = newPendingLog.InitialTime
				}
			}

			log.Printf("⚠️ [Composite] Channel [%d] %s failed, trying next in failover chain (%d remaining)",
				channelIndex, upstream.Name, len(selection.FailoverChain))

			if failoverErr != nil {
				lastFailoverError = failoverErr
			}
			lastError = fmt.Errorf("channel [%d] %s failed", channelIndex, upstream.Name)
			lastFailedUpstream = upstream
			continue // Continue loop - composite failover will be handled at top
		}

		// For composite channels with no more failover chain, the error handling
		// will be triggered at the top of the next iteration

		// Check if there are more channels to try (non-composite case)
		hasMoreChannels := channelAttempt < maxChannelAttempts

		if hasMoreChannels {
			// Failover case: log this failed attempt and create new pending log for next attempt
			if reqLogManager != nil && requestLogID != "" {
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
					Status:        requestlog.StatusFailover,
					CompleteTime:  completeTime,
					DurationMs:    completeTime.Sub(startTime).Milliseconds(),
					Type:          upstream.ServiceType,
					ProviderName:  upstream.Name,
					ServiceTier:   serviceTierForFastMode(isFastModeForMessagesBridge(claudeReq.Speed, upstream.ServiceType)),
					Model:         claudeReq.Model,
					ChannelID:     logChannelIndex,
					ChannelName:   logChannelName,
					HTTPStatus:    httpStatus,
					Error:         errorMsg,
					UpstreamError: upstreamErr,
					FailoverInfo:  failoverInfo,
				}
				if err := reqLogManager.Update(requestLogID, failoverRecord); err != nil {
					log.Printf("⚠️ Failed to update failover log: %v", err)
				}

				// Create new pending log for next channel attempt
				newPendingLog := &requestlog.RequestLog{
					Status:      requestlog.StatusPending,
					InitialTime: time.Now(),
					Model:       claudeReq.Model,
					Stream:      claudeReq.Stream,
					Endpoint:    "/v1/messages",
					ChannelID:   logChannelIndex,
					ChannelName: logChannelName,
					ClientID:    clientID,
					SessionID:   sessionID,
					APIKeyID:    apiKeyID,
				}
				if err := reqLogManager.Add(newPendingLog); err != nil {
					log.Printf("⚠️ Failed to create failover pending log: %v", err)
				} else {
					requestLogID = newPendingLog.ID
					startTime = newPendingLog.InitialTime
				}
			}

			log.Printf("⚠️ [Multi-Channel] Channel [%d] %s all keys failed, trying next channel", channelIndex, upstream.Name)
		}

		if failoverErr != nil {
			lastFailoverError = failoverErr
		}
		lastError = fmt.Errorf("channel [%d] %s failed", channelIndex, upstream.Name)
		lastFailedUpstream = upstream
	}

	// All channels failed
	log.Printf("💥 [Multi-Channel] All channels failed")

	// Update request log with final error status (this is the last attempt, no more failovers)
	if reqLogManager != nil && requestLogID != "" {
		httpStatus := 503
		errMsg := "all channels unavailable"
		upstreamErr := ""
		failoverInfo := ""
		if lastFailoverError != nil && lastFailoverError.Status != 0 {
			httpStatus = lastFailoverError.Status
			upstreamErr = string(lastFailoverError.Body)
			failoverInfo = lastFailoverError.FailoverInfo
		}
		if lastError != nil {
			errMsg = lastError.Error()
		}
		if lastResolvedTargetPermissionErr != nil && lastFailoverError == nil && !sawNonPermissionFailure {
			httpStatus = 403
			errMsg = lastResolvedTargetPermissionErr.Error()
		} else if lastError != nil && errors.Is(lastError, scheduler.ErrNoAllowedChannels) {
			httpStatus = 403
		}
		completeTime := time.Now()
		record := &requestlog.RequestLog{
			Status:        requestlog.StatusError,
			CompleteTime:  completeTime,
			DurationMs:    durationMsFromStart(startTime, completeTime),
			Model:         claudeReq.Model,
			HTTPStatus:    httpStatus,
			Error:         errMsg,
			UpstreamError: upstreamErr,
			FailoverInfo:  failoverInfo,
		}
		logChannelIndex, logChannelName := resolveRequestLogChannelContext(currentSelection, lastFailedUpstream)
		if logChannelIndex >= 0 || logChannelName != "" {
			record.ChannelID = logChannelIndex
			record.ChannelName = logChannelName
		}
		if lastFailedUpstream != nil {
			record.Type = lastFailedUpstream.ServiceType
			record.ProviderName = lastFailedUpstream.Name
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
		// Check if this is a permission error (no allowed channels)
		if lastResolvedTargetPermissionErr != nil && lastFailoverError == nil && !sawNonPermissionFailure {
			errMsg := lastResolvedTargetPermissionErr.Error()
			clientErrMsg := channelNotAllowedClientDetail(c, errMsg)
			errJSON := fmt.Sprintf(`{"error":"channel not allowed","details":"%s","code":"CHANNEL_NOT_ALLOWED"}`, clientErrMsg)
			SaveErrorDebugLog(c, cfgManager, reqLogManager, requestLogID, 403, []byte(errJSON))
			c.JSON(403, gin.H{
				"error":   "channel not allowed",
				"details": clientErrMsg,
				"code":    "CHANNEL_NOT_ALLOWED",
			})
		} else if lastError != nil && errors.Is(lastError, scheduler.ErrNoAllowedChannels) {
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
			errJSON := fmt.Sprintf(`{"error":"all channels unavailable","details":"%s"}`, clientErrMsg)
			SaveErrorDebugLog(c, cfgManager, reqLogManager, requestLogID, 503, []byte(errJSON))
			c.JSON(503, gin.H{
				"error":   "all channels unavailable",
				"details": clientErrMsg,
			})
		}
	}
}

// tryChannelWithAllKeys tries all API keys for a channel.
// Returns (success bool, lastFailoverError *struct{Status int; Body []byte; FailoverInfo string}, updatedRequestLogID string)
func tryChannelWithAllKeys(
	c *gin.Context,
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	upstream *config.UpstreamConfig,
	bodyBytes []byte,
	claudeReq types.ClaudeRequest,
	startTime *time.Time,
	reqLogManager *requestlog.Manager,
	requestLogID string,
	usageManager *quota.UsageManager,
	failoverTracker *config.FailoverTracker,
	logChannelIndex int,
	logChannelName string,
	clientID string,
	sessionID string,
	apiKeyID *int64,
) (bool, *struct {
	Status       int
	Body         []byte
	FailoverInfo string
}, string) {
	if upstream.ServiceType == "openai-oauth" {
		success, failoverErr := tryMessagesChannelWithOAuth(c, envCfg, cfgManager, upstream, bodyBytes, claudeReq, startTime, reqLogManager, requestLogID, usageManager, logChannelIndex, logChannelName)
		return success, failoverErr, requestLogID
	}

	if len(upstream.APIKeys) == 0 {
		return false, nil, requestLogID
	}

	provider := providers.GetProvider(upstream.ServiceType)
	if provider == nil {
		return false, nil, requestLogID
	}
	if strings.TrimSpace(logChannelName) == "" {
		logChannelName = strings.TrimSpace(upstream.Name)
	}
	if logChannelIndex < 0 {
		logChannelIndex = upstream.Index
	}
	currentServiceTier := serviceTierForFastMode(isFastModeForMessagesBridge(claudeReq.Speed, upstream.ServiceType))
	serviceTierOverridden := false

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

		c.Request.Body = io.NopCloser(bytes.NewReader(bodyBytes))

		var apiKey string
		var err error

		// If we have a pinned key from a previous retry-same-key decision, use it
		if pinnedKey != "" {
			apiKey = pinnedKey
			pinnedKey = "" // Clear after use
			// Don't increment attempt for retry-same-key
		} else {
			apiKey, err = cfgManager.GetNextAPIKey(upstream, failedKeys)
			if err != nil {
				break
			}
			attempt++ // Only increment when trying a new key
		}

		if envCfg.ShouldLog("info") {
			log.Printf("🔑 using API key: %s (text %d/%d)", maskAPIKey(apiKey), attempt+1, maxRetries)
		}

		providerReq, _, err := provider.ConvertToProviderRequest(c, upstream, apiKey)
		if err != nil {
			failedKeys[apiKey] = true
			continue
		}
		if upstream.ServiceType == "responses" {
			currentServiceTier, serviceTierOverridden, err = applyMessagesServiceTierOverride(providerReq, upstream)
			if err != nil {
				log.Printf("failed to apply Messages bridge service tier: %v", err)
				failedKeys[apiKey] = true
				continue
			}
		}
		applyMessagesUserAgentPolicy(c, cfgManager, upstream, providerReq)
		ApplyOutboundHeaderPolicy(c, cfgManager, providerReq)

		sentAt := time.Now()
		currentStartTime = sentAt
		resp, err := sendRequest(providerReq, upstream, envCfg, claudeReq.Stream)
		if resp != nil {
			currentStartTime = upstreamRequestSentAtFromResponse(resp, sentAt)
		}
		if err != nil {
			if c.Request.Context().Err() != nil {
				if reqLogManager != nil && currentRequestLogID != "" {
					completeTime := time.Now()
					record := &requestlog.RequestLog{
						Status:                requestlog.StatusError,
						CompleteTime:          completeTime,
						DurationMs:            durationMsFromStart(currentStartTime, completeTime),
						Type:                  upstream.ServiceType,
						ProviderName:          upstream.Name,
						ServiceTier:           currentServiceTier,
						ServiceTierOverridden: serviceTierOverridden,
						HTTPStatus:            499,
						ChannelID:             logChannelIndex,
						ChannelName:           logChannelName,
						Error:                 "client disconnected during upstream request",
					}
					_ = reqLogManager.Update(currentRequestLogID, record)
				}
				return false, nil, currentRequestLogID
			}
			failedKeys[apiKey] = true
			cfgManager.MarkKeyAsFailed(apiKey)
			log.Printf("⚠️ API key failed: %v", err)
			continue
		}

		// Content filter: detect errors hidden in HTTP 200 response bodies.
		// On match, convert to a real error response and let the existing failover logic handle it.
		if resp.StatusCode >= 200 && resp.StatusCode < 300 && upstream.ContentFilter != nil && upstream.ContentFilter.Enabled {
			var filterResult contentFilterResult
			var bufferedBody []byte

			if claudeReq.Stream {
				var filterErr error
				filterResult, bufferedBody, filterErr = checkContentFilterOnStream(resp, upstream.ContentFilter)
				if filterErr != nil {
					log.Printf("⚠️ Content filter stream read error: %v", filterErr)
					failedKeys[apiKey] = true
					continue
				}
			} else {
				bodyData, readErr := io.ReadAll(resp.Body)
				resp.Body.Close()
				if readErr != nil {
					log.Printf("⚠️ Content filter body read error: %v", readErr)
					failedKeys[apiKey] = true
					continue
				}
				bufferedBody = bodyData
				filterResult = checkContentFilterOnBody(bodyData, upstream.ContentFilter)
			}

			if filterResult.Matched {
				syntheticStatus := filterResult.MatchedStatusCode
				if syntheticStatus == 0 {
					syntheticStatus = 429
				}
				resp.StatusCode = syntheticStatus
				log.Printf("🚫 [Content Filter] Channel %d (%s): matched keyword %q, converting to HTTP %d for failover",
					upstream.Index, upstream.Name, filterResult.MatchedKeyword, syntheticStatus)

				errorBody, _ := json.Marshal(map[string]interface{}{
					"error": map[string]interface{}{
						"message": fmt.Sprintf("content_filter: %s", filterResult.AssembledText),
						"type":    "content_filter_match",
						"keyword": filterResult.MatchedKeyword,
					},
				})
				bufferedBody = errorBody
			}

			resp.Body = io.NopCloser(bytes.NewReader(bufferedBody))
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			respBodyBytes, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			respBodyBytes = utils.DecompressGzipIfNeeded(resp, respBodyBytes)

			// Handle 429 errors with smart subtype detection
			if resp.StatusCode == 429 && failoverTracker != nil {
				// Unified failover logic: always use admin failover settings
				failoverConfig := cfgManager.GetFailoverConfig()
				decision := failoverTracker.DecideAction(upstream.Index, apiKey, resp.StatusCode, respBodyBytes, &failoverConfig)

				switch decision.Action {
				case config.ActionRetrySameKey:
					// Wait and retry with same key (tracker handles attempt counting)
					log.Printf("⏳ 429 %s: waiting %v then retrying the same key (max: %d)", decision.Reason, decision.Wait, decision.MaxAttempts)

					failoverInfo := requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionRetryWait, fmt.Sprintf("%.0fs", decision.Wait.Seconds()))

					// AUDIT: Log this retry_wait attempt before waiting
					if reqLogManager != nil && currentRequestLogID != "" {
						completeTime := time.Now()
						retryWaitRecord := &requestlog.RequestLog{
							Status:                requestlog.StatusRetryWait,
							CompleteTime:          completeTime,
							DurationMs:            durationMsFromStart(currentStartTime, completeTime),
							Type:                  upstream.ServiceType,
							ProviderName:          upstream.Name,
							ServiceTier:           currentServiceTier,
							ServiceTierOverridden: serviceTierOverridden,
							HTTPStatus:            resp.StatusCode,
							ChannelID:             logChannelIndex,
							ChannelName:           logChannelName,
							Error:                 fmt.Sprintf("429 %s - retrying after %v", decision.Reason, decision.Wait),
							UpstreamError:         string(respBodyBytes),
							FailoverInfo:          failoverInfo,
						}
						if err := reqLogManager.Update(currentRequestLogID, retryWaitRecord); err != nil {
							log.Printf("⚠️ Failed to update retry_wait log: %v", err)
						}

						// Save debug log for this 429 error response
						SaveDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, resp.StatusCode, resp.Header, respBodyBytes)

						// Create new pending log for the retry attempt
						newPendingLog := &requestlog.RequestLog{
							Status:                requestlog.StatusPending,
							InitialTime:           time.Now(),
							Model:                 claudeReq.Model,
							ServiceTier:           currentServiceTier,
							ServiceTierOverridden: serviceTierOverridden,
							Stream:                claudeReq.Stream,
							Endpoint:              "/v1/messages",
							ChannelID:             logChannelIndex,
							ChannelName:           logChannelName,
							ClientID:              clientID,
							SessionID:             sessionID,
							APIKeyID:              apiKeyID,
						}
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
								Status:                requestlog.StatusError,
								CompleteTime:          completeTime,
								DurationMs:            durationMsFromStart(currentStartTime, completeTime),
								Type:                  upstream.ServiceType,
								ProviderName:          upstream.Name,
								ServiceTier:           currentServiceTier,
								ServiceTierOverridden: serviceTierOverridden,
								HTTPStatus:            499,
								ChannelID:             logChannelIndex,
								ChannelName:           logChannelName,
								Error:                 "client disconnected during retry wait",
							}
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
					log.Printf("⚠️ 429 %s: switching to the next key immediately", decision.Reason)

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
						// Calculate suspension duration: use quota reset time if available, default 5 min
						suspendedUntil := time.Now().Add(5 * time.Minute)
						if upstream.QuotaResetAt != nil && upstream.QuotaResetAt.After(time.Now()) {
							suspendedUntil = *upstream.QuotaResetAt
							log.Printf("⏸️ [Messages] Channel [%d] %s: using QuotaResetAt %s for suspension",
								upstream.Index, upstream.Name, suspendedUntil.Format(time.RFC3339))
						} else {
							log.Printf("⏸️ [Messages] Channel [%d] %s: using default 5min suspension (QuotaResetAt: %v)",
								upstream.Index, upstream.Name, upstream.QuotaResetAt)
						}
						channelType := "messages" // Multi-channel proxy is always Messages API
						if err := reqLogManager.SuspendChannel(upstream.Index, channelType, suspendedUntil, decision.Reason); err != nil {
							log.Printf("⚠️ Failed to suspend channel [%d] (%s): %v", upstream.Index, channelType, err)
						}
					}
					log.Printf("⏸️ 429 %s: channel suspended, trying next channel", decision.Reason)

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
							Status:                requestlog.StatusError,
							CompleteTime:          completeTime,
							DurationMs:            durationMsFromStart(currentStartTime, completeTime),
							Type:                  upstream.ServiceType,
							ProviderName:          upstream.Name,
							ServiceTier:           currentServiceTier,
							ServiceTierOverridden: serviceTierOverridden,
							HTTPStatus:            resp.StatusCode,
							ChannelID:             logChannelIndex,
							ChannelName:           logChannelName,
							Error:                 fmt.Sprintf("429 %s (returning error)", decision.Reason),
							UpstreamError:         string(respBodyBytes),
							FailoverInfo:          requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionReturnErr, decision.Reason),
						}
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
					log.Printf("⏳ %d %s: waiting %v then retrying the same key (max: %d)", resp.StatusCode, decision.Reason, decision.Wait, decision.MaxAttempts)

					failoverInfo := requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionRetryWait, fmt.Sprintf("%.0fs", decision.Wait.Seconds()))

					// AUDIT: Log this retry_wait attempt before waiting
					if reqLogManager != nil && currentRequestLogID != "" {
						completeTime := time.Now()
						retryWaitRecord := &requestlog.RequestLog{
							Status:                requestlog.StatusRetryWait,
							CompleteTime:          completeTime,
							DurationMs:            durationMsFromStart(currentStartTime, completeTime),
							Type:                  upstream.ServiceType,
							ProviderName:          upstream.Name,
							ServiceTier:           currentServiceTier,
							ServiceTierOverridden: serviceTierOverridden,
							HTTPStatus:            resp.StatusCode,
							ChannelID:             logChannelIndex,
							ChannelName:           logChannelName,
							Error:                 fmt.Sprintf("%d %s - retrying after %v", resp.StatusCode, decision.Reason, decision.Wait),
							UpstreamError:         string(respBodyBytes),
							FailoverInfo:          failoverInfo,
						}
						if err := reqLogManager.Update(currentRequestLogID, retryWaitRecord); err != nil {
							log.Printf("⚠️ Failed to update retry_wait log: %v", err)
						}

						// Save debug log for this error response
						SaveDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, resp.StatusCode, resp.Header, respBodyBytes)

						// Create new pending log for the retry attempt
						newPendingLog := &requestlog.RequestLog{
							Status:                requestlog.StatusPending,
							InitialTime:           time.Now(),
							Model:                 claudeReq.Model,
							ServiceTier:           currentServiceTier,
							ServiceTierOverridden: serviceTierOverridden,
							Stream:                claudeReq.Stream,
							Endpoint:              "/v1/messages",
							ChannelID:             logChannelIndex,
							ChannelName:           logChannelName,
							ClientID:              clientID,
							SessionID:             sessionID,
							APIKeyID:              apiKeyID,
						}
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
								Status:                requestlog.StatusError,
								CompleteTime:          completeTime,
								DurationMs:            durationMsFromStart(currentStartTime, completeTime),
								Type:                  upstream.ServiceType,
								ProviderName:          upstream.Name,
								ServiceTier:           currentServiceTier,
								ServiceTierOverridden: serviceTierOverridden,
								HTTPStatus:            499,
								ChannelID:             logChannelIndex,
								ChannelName:           logChannelName,
								Error:                 "client disconnected during retry wait",
							}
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
					log.Printf("⚠️ %d %s: switching to the next key", resp.StatusCode, decision.Reason)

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
							log.Printf("⏸️ [Messages] Channel [%d] %s: using QuotaResetAt %s for suspension",
								upstream.Index, upstream.Name, suspendedUntil.Format(time.RFC3339))
						} else {
							log.Printf("⏸️ [Messages] Channel [%d] %s: using default 5min suspension (QuotaResetAt: %v)",
								upstream.Index, upstream.Name, upstream.QuotaResetAt)
						}
						channelType := "messages"
						if err := reqLogManager.SuspendChannel(upstream.Index, channelType, suspendedUntil, decision.Reason); err != nil {
							log.Printf("⚠️ Failed to suspend channel [%d] (%s): %v", upstream.Index, channelType, err)
						}
					}
					log.Printf("⏸️ %d %s: channel suspended, trying next channel", resp.StatusCode, decision.Reason)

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
							Status:                requestlog.StatusError,
							CompleteTime:          completeTime,
							DurationMs:            durationMsFromStart(currentStartTime, completeTime),
							Type:                  upstream.ServiceType,
							ProviderName:          upstream.Name,
							ServiceTier:           currentServiceTier,
							ServiceTierOverridden: serviceTierOverridden,
							HTTPStatus:            resp.StatusCode,
							ChannelID:             logChannelIndex,
							ChannelName:           logChannelName,
							Error:                 fmt.Sprintf("upstream returned status %d", resp.StatusCode),
							UpstreamError:         string(respBodyBytes),
							FailoverInfo:          requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionReturnErr, ""),
						}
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
						Status:                requestlog.StatusError,
						CompleteTime:          completeTime,
						DurationMs:            durationMsFromStart(currentStartTime, completeTime),
						Type:                  upstream.ServiceType,
						ProviderName:          upstream.Name,
						ServiceTier:           currentServiceTier,
						ServiceTierOverridden: serviceTierOverridden,
						HTTPStatus:            resp.StatusCode,
						ChannelID:             logChannelIndex,
						ChannelName:           logChannelName,
						Error:                 fmt.Sprintf("upstream returned status %d", resp.StatusCode),
						UpstreamError:         string(respBodyBytes),
						FailoverInfo:          requestlog.FormatFailoverInfo(resp.StatusCode, "", requestlog.FailoverActionReturnErr, ""),
					}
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

		if failoverTracker != nil {
			failoverTracker.ResetOnSuccess(upstream.Index, apiKey)
		}
		if len(deprioritizeCandidates) > 0 {
			for key := range deprioritizeCandidates {
				_ = cfgManager.DeprioritizeAPIKey(key)
			}
		}

		if claudeReq.Stream {
			handleStreamResponse(c, resp, provider, envCfg, cfgManager, currentStartTime, upstream, reqLogManager, currentRequestLogID, claudeReq.Model, usageManager, logChannelIndex, logChannelName, currentServiceTier, serviceTierOverridden)
		} else {
			handleNormalResponse(c, resp, provider, envCfg, cfgManager, currentStartTime, upstream, reqLogManager, currentRequestLogID, claudeReq.Model, usageManager, logChannelIndex, logChannelName, currentServiceTier, serviceTierOverridden)
		}
		return true, nil, currentRequestLogID
	}

	return false, lastFailoverError, currentRequestLogID
}

func convertClaudeBodyToResponsesRequest(c *gin.Context, upstream *config.UpstreamConfig, bodyBytes []byte) ([]byte, types.ResponsesRequest, error) {
	var responsesReq types.ResponsesRequest

	provider := &providers.ResponsesUpstreamProvider{}
	c.Request.Body = io.NopCloser(bytes.NewReader(bodyBytes))

	// API key is irrelevant here: we only need the converted request payload.
	providerReq, _, err := provider.ConvertToProviderRequest(c, upstream, "oauth-placeholder")
	if err != nil {
		return nil, responsesReq, err
	}
	if providerReq.Body == nil {
		return nil, responsesReq, fmt.Errorf("converted responses request body is empty")
	}
	defer providerReq.Body.Close()

	responsesBody, err := io.ReadAll(providerReq.Body)
	if err != nil {
		return nil, responsesReq, err
	}
	if len(responsesBody) > 0 {
		if err := json.Unmarshal(responsesBody, &responsesReq); err != nil {
			return nil, responsesReq, err
		}
	}

	return responsesBody, responsesReq, nil
}

func tryMessagesChannelWithOAuth(
	c *gin.Context,
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	upstream *config.UpstreamConfig,
	bodyBytes []byte,
	claudeReq types.ClaudeRequest,
	startTime *time.Time,
	reqLogManager *requestlog.Manager,
	requestLogID string,
	usageManager *quota.UsageManager,
	logChannelIndex int,
	logChannelName string,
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

	makeError := func(status int, msg string) *struct {
		Status       int
		Body         []byte
		FailoverInfo string
	} {
		return &struct {
			Status       int
			Body         []byte
			FailoverInfo string
		}{
			Status: status,
			Body:   []byte(fmt.Sprintf(`{"error":"%s"}`, msg)),
		}
	}

	if upstream.OAuthTokens == nil {
		return false, makeError(503, "OAuth tokens not configured for this channel")
	}

	accessToken, accountID, updatedTokens, err := getValidOAuthTokenForMessagesBridge(upstream.OAuthTokens)
	if err != nil {
		return false, makeError(401, fmt.Sprintf("Failed to get valid OAuth token: %s", err.Error()))
	}

	if updatedTokens != nil {
		if err := cfgManager.UpdateResponsesOAuthTokensByName(upstream.Name, updatedTokens); err != nil {
			log.Printf("⚠️ [OAuth] failed to save refreshed token: %v", err)
		}
	}

	responsesBody, responsesReq, err := convertClaudeBodyToResponsesRequest(c, upstream, bodyBytes)
	if err != nil {
		return false, makeError(500, fmt.Sprintf("Failed to convert Claude request to Responses format: %s", err.Error()))
	}
	// Keep stream intent aligned with the original Claude request.
	responsesReq.Stream = claudeReq.Stream

	providerReq, serviceTierOverridden, err := buildCodexOAuthRequest(c, cfgManager, upstream, responsesBody, responsesReq, accessToken, accountID, false, false)
	if err != nil {
		return false, makeError(500, fmt.Sprintf("Failed to build OAuth request: %s", err.Error()))
	}
	ApplyOutboundHeaderPolicy(c, cfgManager, providerReq)

	sentAt := time.Now()
	if startTime != nil {
		*startTime = sentAt
	}
	resp, err := sendResponsesRequest(providerReq, upstream, envCfg, responsesReq.Stream)
	if resp != nil && startTime != nil {
		*startTime = upstreamRequestSentAtFromResponse(resp, sentAt)
	}
	if err != nil {
		return false, makeError(502, fmt.Sprintf("Request failed: %s", err.Error()))
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		respBodyBytes, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		respBodyBytes = utils.DecompressGzipIfNeeded(resp, respBodyBytes)

		if resp.StatusCode == 401 {
			log.Printf("🔄 [OAuth] 401 error; trying forced token refresh...")
			newTokens, refreshErr := refreshOAuthTokensForMessagesBridge(upstream.OAuthTokens.RefreshToken, 2)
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

	// Keep quota/status bookkeeping behavior consistent with existing responses OAuth path.
	quotaChannelIndex, quotaStableID, quotaChannelName := resolveOAuthQuotaUpdateContext(upstream, logChannelIndex, logChannelName)
	quota.GetManager().UpdateFromHeadersForChannel(quotaChannelIndex, quotaStableID, quotaChannelName, resp.Header)
	quotaRefreshCtx := codexOAuthQuotaRefreshContextFromUpstream(cfgManager, upstream, logChannelIndex, logChannelName, accessToken, accountID)

	provider := &providers.ResponsesUpstreamProvider{}
	currentServiceTier, _, _ := resolveResponsesServiceTierLogMetadata(responsesBody, upstream, false)
	attemptStart := sentAt
	if startTime != nil && !startTime.IsZero() {
		attemptStart = *startTime
	}
	if claudeReq.Stream {
		handleStreamResponse(c, resp, provider, envCfg, cfgManager, attemptStart, upstream, reqLogManager, requestLogID, claudeReq.Model, usageManager, logChannelIndex, logChannelName, currentServiceTier, serviceTierOverridden)
	} else {
		handleNormalResponse(c, resp, provider, envCfg, cfgManager, attemptStart, upstream, reqLogManager, requestLogID, claudeReq.Model, usageManager, logChannelIndex, logChannelName, currentServiceTier, serviceTierOverridden)
	}
	if quotaRefreshCtx != nil {
		go refreshCodexOAuthQuotaAfterCompletion(quotaRefreshCtx)
	}

	return true, nil
}

func handleSingleChannelProxy(
	c *gin.Context,
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	channelScheduler *scheduler.ChannelScheduler,
	bodyBytes []byte,
	claudeReq types.ClaudeRequest,
	startTime time.Time,
	reqLogManager *requestlog.Manager,
	requestLogID string,
	usageManager *quota.UsageManager,
	allowedChannelsMsg []string,
	allowedChannelsResp []string,
	failoverTracker *config.FailoverTracker,
	clientID string,
	sessionID string,
	apiKeyID *int64,
	channelRateLimiter *middleware.ChannelRateLimiter,
) {
	finalizePendingWithErrorAt := func(errStartTime time.Time, status int, errMsg string, channel *config.UpstreamConfig, channelIndex *int, channelName string) {
		if reqLogManager == nil || requestLogID == "" {
			return
		}
		completeTime := time.Now()
		record := &requestlog.RequestLog{
			Status:       requestlog.StatusError,
			CompleteTime: completeTime,
			DurationMs:   durationMsFromStart(errStartTime, completeTime),
			Model:        claudeReq.Model,
			Endpoint:     "/v1/messages",
			HTTPStatus:   status,
			Error:        errMsg,
		}
		if channel != nil {
			record.Type = channel.ServiceType
			record.ProviderName = channel.Name
			record.ServiceTier = serviceTierForFastMode(isFastModeForMessagesBridge(claudeReq.Speed, channel.ServiceType))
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
	finalizePendingWithError := func(status int, errMsg string, channel *config.UpstreamConfig, channelIndex *int, channelName string) {
		finalizePendingWithErrorAt(startTime, status, errMsg, channel, channelIndex, channelName)
	}

	upstream, err := cfgManager.GetCurrentUpstream()
	if err != nil {
		finalizePendingWithError(503, "No channels configured. Please add a channel in the admin UI.", nil, nil, "")
		WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, 503, gin.H{
			"error": "No channels configured. Please add a channel in the admin UI.",
			"code":  "NO_UPSTREAM",
		})
		return
	}

	// Check if this channel is allowed by API key permissions
	if !isChannelAllowed(strings.TrimSpace(upstream.ID), allowedChannelsMsg) {
		channelIndex := upstream.Index
		finalizePendingWithError(403, fmt.Sprintf("Channel %s not allowed for this API key", upstream.Name), upstream, &channelIndex, upstream.Name)
		errMsg := channelNotAllowedClientDetail(c, fmt.Sprintf("Channel %s not allowed for this API key", upstream.Name))
		WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, 403, gin.H{
			"error": errMsg,
			"code":  "CHANNEL_NOT_ALLOWED",
		})
		return
	}

	// Composite channels don't have API keys - they route to other channels.
	// openai-oauth channels use OAuth tokens instead of API keys.
	if len(upstream.APIKeys) == 0 && !config.IsCompositeChannel(upstream) && upstream.ServiceType != "openai-oauth" {
		channelIndex := upstream.Index
		errMsg := fmt.Sprintf("Current channel \"%s\" has no API keys configured", upstream.Name)
		finalizePendingWithError(503, errMsg, upstream, &channelIndex, upstream.Name)
		clientErrMsg := channelsUnavailableClientDetail(c, errMsg)
		WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, 503, gin.H{
			"error": clientErrMsg,
			"code":  "NO_API_KEYS",
		})
		return
	}

	// Resolve composite channel to target channel
	metricsModel := claudeReq.Model
	metricsChannelIndex := upstream.Index
	metricsChannelName := upstream.Name
	metricsRoutedChannelName := ""
	resolvedTargetPool := config.CompositeTargetPoolMessages
	if config.IsCompositeChannel(upstream) {
		compositeName := upstream.Name
		compositeIndex := upstream.Index
		cfg := cfgManager.GetConfig()
		resolved, found := config.ResolveCompositeMappingWithPools(upstream, claudeReq.Model, cfg.Upstream, cfg.ResponsesUpstream)
		if !found {
			channelIndex := upstream.Index
			errMsg := fmt.Sprintf("Composite channel '%s' has no mapping for model '%s'", upstream.Name, claudeReq.Model)
			finalizePendingWithError(400, errMsg, upstream, &channelIndex, upstream.Name)
			clientErrMsg := channelsUnavailableClientDetail(c, errMsg)
			WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, 400, gin.H{
				"error": clientErrMsg,
				"code":  "NO_COMPOSITE_MAPPING",
			})
			return
		}
		targetIndex := resolved.TargetIndex
		resolvedTargetPool = config.NormalizeCompositeTargetPool(resolved.TargetPool)

		var targetUpstream config.UpstreamConfig
		switch resolvedTargetPool {
		case config.CompositeTargetPoolResponses:
			if targetIndex < 0 || targetIndex >= len(cfg.ResponsesUpstream) {
				channelIndex := upstream.Index
				errMsg := fmt.Sprintf("Composite channel '%s' target channel ID '%s' not found", upstream.Name, resolved.TargetChannelID)
				finalizePendingWithError(503, errMsg, upstream, &channelIndex, upstream.Name)
				clientErrMsg := channelsUnavailableClientDetail(c, errMsg)
				WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, 503, gin.H{
					"error": clientErrMsg,
					"code":  "COMPOSITE_TARGET_NOT_FOUND",
				})
				return
			}
			targetUpstream = cfg.ResponsesUpstream[targetIndex]
		default:
			if targetIndex < 0 || targetIndex >= len(cfg.Upstream) {
				channelIndex := upstream.Index
				errMsg := fmt.Sprintf("Composite channel '%s' target channel ID '%s' not found", upstream.Name, resolved.TargetChannelID)
				finalizePendingWithError(503, errMsg, upstream, &channelIndex, upstream.Name)
				clientErrMsg := channelsUnavailableClientDetail(c, errMsg)
				WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, 503, gin.H{
					"error": clientErrMsg,
					"code":  "COMPOSITE_TARGET_NOT_FOUND",
				})
				return
			}
			targetUpstream = cfg.Upstream[targetIndex]
		}

		if !isResolvedTargetAllowedForPool(strings.TrimSpace(targetUpstream.ID), resolvedTargetPool, allowedChannelsMsg, allowedChannelsResp) {
			channelIndex := upstream.Index
			finalizePendingWithError(403, fmt.Sprintf("Composite target channel %s not allowed for this API key", targetUpstream.Name), upstream, &channelIndex, upstream.Name)
			errMsg := channelNotAllowedClientDetail(c, fmt.Sprintf("Composite target channel %s not allowed for this API key", targetUpstream.Name))
			WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, 403, gin.H{
				"error": errMsg,
				"code":  "CHANNEL_NOT_ALLOWED",
			})
			return
		}
		log.Printf("🔀 [Single-Channel Composite] '%s' → target [%d] '%s' (pool: %s) for model '%s' (resolved: '%s')",
			upstream.Name, targetIndex, targetUpstream.Name, resolvedTargetPool, claudeReq.Model, resolved.TargetModel)
		metricsChannelIndex = compositeIndex
		metricsChannelName = compositeName
		metricsRoutedChannelName = targetUpstream.Name
		upstream = &targetUpstream
		if resolved.TargetModel != "" {
			metricsModel = resolved.TargetModel
		}
	}
	logChannelIndex := metricsChannelIndex
	logChannelName := strings.TrimSpace(metricsChannelName)

	recordSingleSuccess := func(statusCode int) {
		channelScheduler.RecordSuccessWithStatusDetail(metricsChannelIndex, false, statusCode, metricsModel, metricsChannelName, metricsRoutedChannelName)
	}
	recordSingleFailure := func(statusCode int) {
		channelScheduler.RecordFailureWithStatusDetail(metricsChannelIndex, false, statusCode, metricsModel, metricsChannelName, metricsRoutedChannelName)
	}

	// Check per-channel concurrency limit before RPM, so RPM counts requests as they are sent
	concurrency := acquireChannelConcurrency(c, channelRateLimiter, upstream, targetLimiterPool(resolvedTargetPool))
	if !concurrency.Allowed {
		if c.Request.Context().Err() != nil {
			finalizeSlotWaitDisconnect(reqLogManager, requestLogID, startTime, claudeReq.Model, "/v1/messages", upstream, logChannelIndex, logChannelName)
			return
		}
		if reqLogManager != nil && requestLogID != "" {
			completeTime := time.Now()
			record := &requestlog.RequestLog{
				Status:       requestlog.StatusError,
				CompleteTime: completeTime,
				DurationMs:   completeTime.Sub(startTime).Milliseconds(),
				Model:        claudeReq.Model,
				Type:         upstream.ServiceType,
				ProviderName: upstream.Name,
				ServiceTier:  serviceTierForFastMode(isFastModeForMessagesBridge(claudeReq.Speed, upstream.ServiceType)),
				HTTPStatus:   429,
				ChannelID:    logChannelIndex,
				ChannelName:  logChannelName,
				Endpoint:     "/v1/messages",
				Error:        concurrency.Error.Error(),
			}
			_ = reqLogManager.Update(requestLogID, record)
		}
		WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, 429, gin.H{
			"error":   "Too Many Requests",
			"message": "Channel concurrency limit reached",
		})
		return
	}
	defer concurrency.Release()

	// Check per-channel rate limit (if configured)
	if channelRateLimiter != nil && upstream.RateLimitRpm > 0 {
		rateLimitType := "messages"
		if resolvedTargetPool == config.CompositeTargetPoolResponses {
			rateLimitType = "responses"
		}
		result := channelRateLimiter.Acquire(c.Request.Context(), upstream, rateLimitType)
		if !result.Allowed {
			log.Printf("🚫 [Channel Rate Limit] Channel %d (%s): %v", upstream.Index, upstream.Name, result.Error)
			channelScheduler.RecordFailureWithStatusDetail(metricsChannelIndex, false, 429, metricsModel, metricsChannelName, metricsRoutedChannelName)
			if reqLogManager != nil && requestLogID != "" {
				completeTime := time.Now()
				record := &requestlog.RequestLog{
					Status:       requestlog.StatusError,
					CompleteTime: completeTime,
					DurationMs:   completeTime.Sub(startTime).Milliseconds(),
					Model:        claudeReq.Model,
					Type:         upstream.ServiceType,
					ProviderName: upstream.Name,
					ServiceTier:  serviceTierForFastMode(isFastModeForMessagesBridge(claudeReq.Speed, upstream.ServiceType)),
					HTTPStatus:   429,
					ChannelID:    logChannelIndex,
					ChannelName:  logChannelName,
					Endpoint:     "/v1/messages",
					Error:        fmt.Sprintf("channel rate limit exceeded (%d RPM)", upstream.RateLimitRpm),
				}
				_ = reqLogManager.Update(requestLogID, record)
			}
			WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, 429, gin.H{
				"error":   "Too Many Requests",
				"message": fmt.Sprintf("Channel rate limit exceeded (%d RPM)", upstream.RateLimitRpm),
			})
			return
		}
		if result.Queued {
			log.Printf("✅ [Channel Rate Limit] Channel %d (%s): request released after %v queue wait",
				upstream.Index, upstream.Name, result.WaitDuration)
		}
	}

	// Handle Responses OAuth channel through the messages->responses bridge.
	if upstream.ServiceType == "openai-oauth" {
		oauthStartTime := startTime
		success, failoverErr := tryMessagesChannelWithOAuth(c, envCfg, cfgManager, upstream, bodyBytes, claudeReq, &oauthStartTime, reqLogManager, requestLogID, usageManager, logChannelIndex, logChannelName)
		if !success && failoverErr != nil {
			status := failoverErr.Status
			if status == 0 {
				status = 500
			}
			channelIndex := logChannelIndex
			errMsg := strings.TrimSpace(string(failoverErr.Body))
			if errMsg == "" {
				errMsg = fmt.Sprintf("upstream returned status %d", status)
			}
			finalizePendingWithErrorAt(oauthStartTime, status, errMsg, upstream, &channelIndex, logChannelName)
			recordSingleFailure(status)
			WriteUpstreamErrorWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, status, failoverErr.Body)
		} else if success {
			handledStatus := c.Writer.Status()
			if handledStatus <= 0 {
				handledStatus = http.StatusOK
			}
			if handledStatus >= http.StatusBadRequest {
				recordSingleFailure(handledStatus)
			} else {
				recordSingleSuccess(handledStatus)
			}
		} else {
			channelIndex := logChannelIndex
			finalizePendingWithErrorAt(oauthStartTime, 500, "oauth bridge request failed", upstream, &channelIndex, logChannelName)
			recordSingleFailure(500)
		}
		return
	}

	provider := providers.GetProvider(upstream.ServiceType)
	if provider == nil {
		channelIndex := logChannelIndex
		finalizePendingWithError(400, "Unsupported service type", upstream, &channelIndex, logChannelName)
		c.JSON(400, gin.H{"error": "Unsupported service type"})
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
	currentStartTime := startTime
	currentRequestLogID := requestLogID
	currentServiceTier := serviceTierForFastMode(isFastModeForMessagesBridge(claudeReq.Speed, upstream.ServiceType))
	serviceTierOverridden := false

	for attempt := 0; attempt < maxRetries || retryWaitPending; {
		retryWaitPending = false // Clear at start of each iteration

		c.Request.Body = io.NopCloser(bytes.NewReader(bodyBytes))

		var apiKey string
		var err error

		// If we have a pinned key from a previous retry-same-key decision, use it
		if pinnedKey != "" {
			apiKey = pinnedKey
			pinnedKey = "" // Clear after use
			// Don't increment attempt for retry-same-key
		} else {
			apiKey, err = cfgManager.GetNextAPIKey(upstream, failedKeys)
			if err != nil {
				lastError = err
				break
			}
			attempt++ // Only increment when trying a new key
		}

		if envCfg.ShouldLog("info") {
			log.Printf("🎯 using upstream: %s - %s (text %d/%d)", upstream.Name, upstream.BaseURL, attempt+1, maxRetries)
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
		if upstream.ServiceType == "responses" {
			currentServiceTier, serviceTierOverridden, err = applyMessagesServiceTierOverride(providerReq, upstream)
			if err != nil {
				log.Printf("failed to apply Messages bridge service tier: %v", err)
				failedKeys[apiKey] = true
				continue
			}
		}
		applyMessagesUserAgentPolicy(c, cfgManager, upstream, providerReq)
		ApplyOutboundHeaderPolicy(c, cfgManager, providerReq)

		if envCfg.EnableRequestLogs {
			log.Printf("📥 received request: %s %s", c.Request.Method, c.Request.URL.Path)
			if envCfg.IsDevelopment() {
				logBody := lastOriginalBodyBytes
				if len(logBody) == 0 && c.Request.Body != nil {
					bodyFromContext, _ := io.ReadAll(c.Request.Body)
					c.Request.Body = io.NopCloser(bytes.NewReader(bodyFromContext))
					logBody = bodyFromContext
				}
				formattedBody := utils.FormatJSONBytesForLog(logBody, 500)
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
		resp, err := sendRequest(providerReq, upstream, envCfg, claudeReq.Stream)
		if resp != nil {
			currentStartTime = upstreamRequestSentAtFromResponse(resp, sentAt)
		}
		if err != nil {
			if c.Request.Context().Err() != nil {
				if reqLogManager != nil && currentRequestLogID != "" {
					completeTime := time.Now()
					record := &requestlog.RequestLog{
						Status:                requestlog.StatusError,
						CompleteTime:          completeTime,
						DurationMs:            durationMsFromStart(currentStartTime, completeTime),
						Model:                 claudeReq.Model,
						Type:                  upstream.ServiceType,
						ProviderName:          upstream.Name,
						ServiceTier:           currentServiceTier,
						ServiceTierOverridden: serviceTierOverridden,
						HTTPStatus:            499,
						ChannelID:             logChannelIndex,
						ChannelName:           logChannelName,
						Endpoint:              "/v1/messages",
						Error:                 "client disconnected during upstream request",
					}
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

		// Content filter: detect errors hidden in HTTP 200 response bodies.
		if resp.StatusCode >= 200 && resp.StatusCode < 300 && upstream.ContentFilter != nil && upstream.ContentFilter.Enabled {
			var filterResult contentFilterResult
			var bufferedBody []byte

			if claudeReq.Stream {
				var filterErr error
				filterResult, bufferedBody, filterErr = checkContentFilterOnStream(resp, upstream.ContentFilter)
				if filterErr != nil {
					log.Printf("⚠️ Content filter stream read error: %v", filterErr)
					failedKeys[apiKey] = true
					continue
				}
			} else {
				bodyData, readErr := io.ReadAll(resp.Body)
				resp.Body.Close()
				if readErr != nil {
					log.Printf("⚠️ Content filter body read error: %v", readErr)
					failedKeys[apiKey] = true
					continue
				}
				bufferedBody = bodyData
				filterResult = checkContentFilterOnBody(bodyData, upstream.ContentFilter)
			}

			if filterResult.Matched {
				syntheticStatus := filterResult.MatchedStatusCode
				if syntheticStatus == 0 {
					syntheticStatus = 429
				}
				resp.StatusCode = syntheticStatus
				log.Printf("🚫 [Content Filter] Channel %d (%s): matched keyword %q, converting to HTTP %d for failover",
					upstream.Index, upstream.Name, filterResult.MatchedKeyword, syntheticStatus)

				errorBody, _ := json.Marshal(map[string]interface{}{
					"error": map[string]interface{}{
						"message": fmt.Sprintf("content_filter: %s", filterResult.AssembledText),
						"type":    "content_filter_match",
						"keyword": filterResult.MatchedKeyword,
					},
				})
				bufferedBody = errorBody
			}

			resp.Body = io.NopCloser(bytes.NewReader(bufferedBody))
		}

		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			respBodyBytes, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			respBodyBytes = utils.DecompressGzipIfNeeded(resp, respBodyBytes)

			// Handle 429 errors with smart subtype detection
			if resp.StatusCode == 429 && failoverTracker != nil {
				// Unified failover logic: always use admin failover settings
				failoverConfig := cfgManager.GetFailoverConfig()
				decision := failoverTracker.DecideAction(upstream.Index, apiKey, resp.StatusCode, respBodyBytes, &failoverConfig)

				switch decision.Action {
				case config.ActionRetrySameKey:
					// Wait and retry with same key (tracker handles attempt counting)
					log.Printf("⏳ 429 %s: waiting %v then retrying the same key (max: %d)", decision.Reason, decision.Wait, decision.MaxAttempts)

					failoverInfo := requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionRetryWait, fmt.Sprintf("%.0fs", decision.Wait.Seconds()))

					// AUDIT: Log this retry_wait attempt before waiting
					if reqLogManager != nil && currentRequestLogID != "" {
						completeTime := time.Now()
						retryWaitRecord := &requestlog.RequestLog{
							Status:                requestlog.StatusRetryWait,
							CompleteTime:          completeTime,
							DurationMs:            durationMsFromStart(currentStartTime, completeTime),
							Type:                  upstream.ServiceType,
							ProviderName:          upstream.Name,
							ServiceTier:           currentServiceTier,
							ServiceTierOverridden: serviceTierOverridden,
							HTTPStatus:            resp.StatusCode,
							ChannelID:             logChannelIndex,
							ChannelName:           logChannelName,
							Error:                 fmt.Sprintf("429 %s - retrying after %v", decision.Reason, decision.Wait),
							UpstreamError:         string(respBodyBytes),
							FailoverInfo:          failoverInfo,
						}
						if err := reqLogManager.Update(currentRequestLogID, retryWaitRecord); err != nil {
							log.Printf("⚠️ Failed to update retry_wait log: %v", err)
						}

						// Save debug log for this 429 error response
						SaveDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, resp.StatusCode, resp.Header, respBodyBytes)

						// Create new pending log for the retry attempt
						newPendingLog := &requestlog.RequestLog{
							Status:                requestlog.StatusPending,
							InitialTime:           time.Now(),
							Model:                 claudeReq.Model,
							ServiceTier:           currentServiceTier,
							ServiceTierOverridden: serviceTierOverridden,
							Stream:                claudeReq.Stream,
							Endpoint:              "/v1/messages",
							ChannelID:             logChannelIndex,
							ChannelName:           logChannelName,
							ClientID:              clientID,
							SessionID:             sessionID,
							APIKeyID:              apiKeyID,
						}
						if err := reqLogManager.Add(newPendingLog); err != nil {
							log.Printf("⚠️ Failed to create retry pending log: %v", err)
						} else {
							currentRequestLogID = newPendingLog.ID
							currentStartTime = newPendingLog.InitialTime
						}
					}

					select {
					case <-time.After(decision.Wait):
						currentStartTime = time.Now() // exclude on-hold wait from duration metrics
						pinnedKey = apiKey            // Pin for next attempt
						retryWaitPending = true       // Allow loop to continue
						continue
					case <-c.Request.Context().Done():
						// Client disconnected
						channelIndex := logChannelIndex
						finalizePendingWithError(499, "client disconnected during retry wait", upstream, &channelIndex, logChannelName)
						return
					}

				case config.ActionFailoverKey:
					// Immediate failover to next key
					lastError = fmt.Errorf("429 %s", decision.Reason)
					failedKeys[apiKey] = true
					if decision.MarkKeyFailed {
						cfgManager.MarkKeyAsFailed(apiKey)
					}
					log.Printf("⚠️ 429 %s: switching to the next key immediately", decision.Reason)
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
						if err := reqLogManager.SuspendChannel(upstream.Index, "messages", suspendedUntil, decision.Reason); err != nil {
							log.Printf("⚠️ Failed to suspend channel [%d] (messages): %v", upstream.Index, err)
						}
					}
					log.Printf("⏸️ 429 %s: channel suspended in single-channel mode, returning error", decision.Reason)

					// Update request log and return error to client
					if reqLogManager != nil && currentRequestLogID != "" {
						completeTime := time.Now()
						record := &requestlog.RequestLog{
							Status:                requestlog.StatusError,
							CompleteTime:          completeTime,
							DurationMs:            durationMsFromStart(currentStartTime, completeTime),
							Type:                  upstream.ServiceType,
							ProviderName:          upstream.Name,
							ServiceTier:           currentServiceTier,
							ServiceTierOverridden: serviceTierOverridden,
							HTTPStatus:            resp.StatusCode,
							ChannelID:             logChannelIndex,
							ChannelName:           logChannelName,
							Error:                 fmt.Sprintf("429 %s (channel suspended)", decision.Reason),
							UpstreamError:         string(respBodyBytes),
							FailoverInfo:          requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionSuspended, "no fallback"),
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
						log.Printf("⚠️ 429 %s (returning error)", decision.Reason)
					}
					if reqLogManager != nil && currentRequestLogID != "" {
						completeTime := time.Now()
						record := &requestlog.RequestLog{
							Status:                requestlog.StatusError,
							CompleteTime:          completeTime,
							DurationMs:            durationMsFromStart(currentStartTime, completeTime),
							Type:                  upstream.ServiceType,
							ProviderName:          upstream.Name,
							ServiceTier:           currentServiceTier,
							ServiceTierOverridden: serviceTierOverridden,
							HTTPStatus:            resp.StatusCode,
							ChannelID:             logChannelIndex,
							ChannelName:           logChannelName,
							Error:                 fmt.Sprintf("429 %s (returning error)", decision.Reason),
							UpstreamError:         string(respBodyBytes),
							FailoverInfo:          requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionReturnErr, decision.Reason),
						}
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
					log.Printf("⏳ %d %s: waiting %v then retrying the same key (max: %d)", resp.StatusCode, decision.Reason, decision.Wait, decision.MaxAttempts)

					failoverInfo := requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionRetryWait, fmt.Sprintf("%.0fs", decision.Wait.Seconds()))

					// AUDIT: Log this retry_wait attempt before waiting
					if reqLogManager != nil && currentRequestLogID != "" {
						completeTime := time.Now()
						retryWaitRecord := &requestlog.RequestLog{
							Status:                requestlog.StatusRetryWait,
							CompleteTime:          completeTime,
							DurationMs:            durationMsFromStart(currentStartTime, completeTime),
							Type:                  upstream.ServiceType,
							ProviderName:          upstream.Name,
							ServiceTier:           currentServiceTier,
							ServiceTierOverridden: serviceTierOverridden,
							HTTPStatus:            resp.StatusCode,
							ChannelID:             logChannelIndex,
							ChannelName:           logChannelName,
							Error:                 fmt.Sprintf("%d %s - retrying after %v", resp.StatusCode, decision.Reason, decision.Wait),
							UpstreamError:         string(respBodyBytes),
							FailoverInfo:          failoverInfo,
						}
						if err := reqLogManager.Update(currentRequestLogID, retryWaitRecord); err != nil {
							log.Printf("⚠️ Failed to update retry_wait log: %v", err)
						}

						// Save debug log for this error response
						SaveDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, resp.StatusCode, resp.Header, respBodyBytes)

						// Create new pending log for the retry attempt
						newPendingLog := &requestlog.RequestLog{
							Status:                requestlog.StatusPending,
							InitialTime:           time.Now(),
							Model:                 claudeReq.Model,
							ServiceTier:           currentServiceTier,
							ServiceTierOverridden: serviceTierOverridden,
							Stream:                claudeReq.Stream,
							Endpoint:              "/v1/messages",
							ChannelID:             logChannelIndex,
							ChannelName:           logChannelName,
							ClientID:              clientID,
							SessionID:             sessionID,
							APIKeyID:              apiKeyID,
						}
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
						channelIndex := logChannelIndex
						finalizePendingWithError(499, "client disconnected during retry wait", upstream, &channelIndex, logChannelName)
						return
					}

				case config.ActionFailoverKey:
					// Failover to next key
					lastError = fmt.Errorf("upstream error: %d", resp.StatusCode)
					failedKeys[apiKey] = true
					if decision.MarkKeyFailed {
						cfgManager.MarkKeyAsFailed(apiKey)
					}
					log.Printf("⚠️ %d %s: switching to the next key", resp.StatusCode, decision.Reason)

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
					// Suspend channel
					if reqLogManager != nil && decision.SuspendChannel {
						suspendedUntil := time.Now().Add(5 * time.Minute)
						if upstream.QuotaResetAt != nil && upstream.QuotaResetAt.After(time.Now()) {
							suspendedUntil = *upstream.QuotaResetAt
							log.Printf("⏸️ [Messages] Channel [%d] %s: using QuotaResetAt %s for suspension",
								upstream.Index, upstream.Name, suspendedUntil.Format(time.RFC3339))
						} else {
							log.Printf("⏸️ [Messages] Channel [%d] %s: using default 5min suspension (QuotaResetAt: %v)",
								upstream.Index, upstream.Name, upstream.QuotaResetAt)
						}
						channelType := "messages"
						if err := reqLogManager.SuspendChannel(upstream.Index, channelType, suspendedUntil, decision.Reason); err != nil {
							log.Printf("⚠️ Failed to suspend channel [%d] (%s): %v", upstream.Index, channelType, err)
						}
					}
					log.Printf("⏸️ %d %s: channel suspended", resp.StatusCode, decision.Reason)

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
							FailoverInfo:  requestlog.FormatFailoverInfo(resp.StatusCode, decision.Reason, requestlog.FailoverActionSuspended, ""),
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
						log.Printf("⚠️ upstream returned error: %d", resp.StatusCode)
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
						_ = reqLogManager.Update(currentRequestLogID, record)
					}
					SaveDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, resp.StatusCode, resp.Header, respBodyBytes)
					recordSingleFailure(resp.StatusCode)
					writeUpstreamErrorResponse(c, resp.StatusCode, respBodyBytes)
					return
				}
			} else {
				// No failover tracker - return error to client
				if envCfg.EnableResponseLogs {
					log.Printf("⚠️ upstream returned error: %d", resp.StatusCode)
					if envCfg.IsDevelopment() {
						formattedBody := utils.FormatJSONBytesForLog(respBodyBytes, 500)
						log.Printf("📦 Upstream response body:\n%s", formattedBody)
					}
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
						Error:         fmt.Sprintf("upstream returned status %d", resp.StatusCode),
						UpstreamError: string(respBodyBytes),
						FailoverInfo:  requestlog.FormatFailoverInfo(resp.StatusCode, "", requestlog.FailoverActionReturnErr, ""),
					}
					_ = reqLogManager.Update(currentRequestLogID, record)
				}
				SaveDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, resp.StatusCode, resp.Header, respBodyBytes)
				recordSingleFailure(resp.StatusCode)
				writeUpstreamErrorResponse(c, resp.StatusCode, respBodyBytes)
				return
			}
		}

		if failoverTracker != nil {
			failoverTracker.ResetOnSuccess(upstream.Index, apiKey)
		}
		if len(deprioritizeCandidates) > 0 {
			for key := range deprioritizeCandidates {
				if err := cfgManager.DeprioritizeAPIKey(key); err != nil {
					log.Printf("⚠️ key downgrade failed: %v", err)
				}
			}
		}

		if claudeReq.Stream {
			recordSingleSuccess(resp.StatusCode)
			handleStreamResponse(c, resp, provider, envCfg, cfgManager, currentStartTime, upstream, reqLogManager, currentRequestLogID, claudeReq.Model, usageManager, logChannelIndex, logChannelName, currentServiceTier, serviceTierOverridden)
		} else {
			recordSingleSuccess(resp.StatusCode)
			handleNormalResponse(c, resp, provider, envCfg, cfgManager, currentStartTime, upstream, reqLogManager, currentRequestLogID, claudeReq.Model, usageManager, logChannelIndex, logChannelName, currentServiceTier, serviceTierOverridden)
		}
		return
	}

	// All keys failed
	log.Printf("💥 All API keys failed")

	if reqLogManager != nil && currentRequestLogID != "" {
		httpStatus := 500
		errMsg := "all API keys are unavailable"
		upstreamErr := ""
		failoverInfo := ""
		if lastFailoverError != nil && lastFailoverError.Status != 0 {
			httpStatus = lastFailoverError.Status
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
			Model:         claudeReq.Model,
			Type:          upstream.ServiceType,
			ProviderName:  upstream.Name,
			HTTPStatus:    httpStatus,
			ChannelID:     logChannelIndex,
			ChannelName:   logChannelName,
			Endpoint:      "/v1/messages",
			Error:         errMsg,
			UpstreamError: upstreamErr,
			FailoverInfo:  failoverInfo,
		}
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
		errJSON := fmt.Sprintf(`{"error":"all upstream API keys are unavailable","details":"%s"}`, clientErrMsg)
		SaveErrorDebugLog(c, cfgManager, reqLogManager, currentRequestLogID, 500, []byte(errJSON))
		c.JSON(500, gin.H{
			"error":   "all upstream API keys are unavailable",
			"details": clientErrMsg,
		})
	}
}

func sendRequest(req *http.Request, upstream *config.UpstreamConfig, envCfg *config.EnvConfig, isStream bool) (*http.Response, error) {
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

	if isStream && upstream.ServiceType == "claude" {
		req.Header.Set("Accept", "text/event-stream")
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

// trackMessagesUsage tracks usage for Messages API channels based on quota type
func trackMessagesUsage(usageManager *quota.UsageManager, upstream *config.UpstreamConfig, model string, cost float64) {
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

	if err := usageManager.IncrementUsage(upstream.Index, amount); err != nil {
		log.Printf("⚠️ quota usage tracking failed (Messages, channelIndex=%d): %v", upstream.Index, err)
	}
}

func handleNormalResponse(
	c *gin.Context,
	resp *http.Response,
	provider providers.Provider,
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	startTime time.Time,
	upstream *config.UpstreamConfig,
	reqLogManager *requestlog.Manager,
	requestLogID string,
	requestModel string,
	usageManager *quota.UsageManager,
	logChannelIndex int,
	logChannelName string,
	serviceTier string,
	serviceTierOverridden bool,
) {
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		c.JSON(500, gin.H{"error": "Failed to read response"})
		return
	}

	completeTime := time.Now()
	durationBase := upstreamRequestSentAtFromResponse(resp, startTime)
	durationMs := durationMsFromStart(durationBase, completeTime)

	if envCfg.EnableResponseLogs {
		log.Printf("⏱️ response completed: %dms, status: %d", durationMs, resp.StatusCode)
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

	claudeResp, err := provider.ConvertToClaudeResponse(providerResp)
	if err != nil {
		c.JSON(500, gin.H{"error": "Failed to convert response"})
		return
	}

	closeNotify := c.Writer.CloseNotify()
	go func() {
		select {
		case <-closeNotify:
			if !c.Writer.Written() {
				if envCfg.EnableResponseLogs {
					responseTime := durationMsFromStart(durationBase, time.Now())
					log.Printf("⏱️ response interrupted: %dms, status: %d", responseTime, resp.StatusCode)
				}
			}
		case <-time.After(10 * time.Second):
			return
		}
	}()

	utils.ForwardResponseHeaders(resp.Header, c.Writer)

	c.JSON(200, claudeResp)

	if envCfg.EnableResponseLogs {
		responseTime := durationMsFromStart(durationBase, time.Now())
		log.Printf("⏱️ response send completed: %dms, status: %d", responseTime, resp.StatusCode)
	}

	if reqLogManager != nil && requestLogID != "" {
		var usage *types.Usage
		var responseModel string

		if claudeResp != nil {
			usage = claudeResp.Usage
		}

		var respMap map[string]interface{}
		if err := json.Unmarshal(bodyBytes, &respMap); err == nil {
			if m, ok := respMap["model"].(string); ok {
				responseModel = m
			}
		}

		pricingModel := pricing.GetManager().SelectModel(requestModel, responseModel)

		record := &requestlog.RequestLog{
			Status:                requestlog.StatusCompleted,
			CompleteTime:          completeTime,
			DurationMs:            durationMs,
			Type:                  upstream.ServiceType,
			ProviderName:          upstream.Name,
			ServiceTier:           serviceTier,
			ServiceTierOverridden: serviceTierOverridden,
			ResponseModel:         responseModel,
			HTTPStatus:            resp.StatusCode,
			ChannelID:             logChannelIndex,
			ChannelName:           logChannelName,
		}

		if usage != nil {
			record.InputTokens = usage.InputTokens
			record.OutputTokens = usage.OutputTokens
			record.CacheCreationInputTokens = usage.CacheCreationInputTokens
			record.CacheReadInputTokens = usage.CacheReadInputTokens
			record.TotalTokens = usage.TotalTokens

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
					usage.InputTokens,
					usage.OutputTokens,
					usage.CacheCreationInputTokens,
					usage.CacheReadInputTokens,
					multipliers, billingServiceTier(upstream, serviceTier))
				record.Price = breakdown.TotalCost
				record.InputCost = breakdown.InputCost
				record.OutputCost = breakdown.OutputCost
				record.CacheCreationCost = breakdown.CacheCreationCost
				record.CacheReadCost = breakdown.CacheReadCost
			}
		}
		record.PricedByTargetModel = pricingModel == responseModel && responseModel != "" && responseModel != requestModel

		if err := reqLogManager.Update(requestLogID, record); err != nil {
			log.Printf("⚠️ failed to update request log: %v", err)
		}

		// Save debug log if enabled
		SaveDebugLog(c, cfgManager, reqLogManager, requestLogID, resp.StatusCode, resp.Header, bodyBytes)

		// Track usage for quota (count 2xx and 400 as successful - 400 is client error but still counts as a request)
		if (resp.StatusCode >= 200 && resp.StatusCode < 300) || resp.StatusCode == 400 {
			trackMessagesUsage(usageManager, upstream, requestModel, record.Price)
		}
	}
}

func handleStreamResponse(
	c *gin.Context,
	resp *http.Response,
	provider providers.Provider,
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	startTime time.Time,
	upstream *config.UpstreamConfig,
	reqLogManager *requestlog.Manager,
	requestLogID string,
	requestModel string,
	usageManager *quota.UsageManager,
	logChannelIndex int,
	logChannelName string,
	serviceTier string,
	serviceTierOverridden bool,
) {
	defer resp.Body.Close()

	// Check if upstream returned a non-SSE response (e.g., JSON error with HTTP 200)
	// This can happen when upstream returns an error but with 200 status code
	contentType := resp.Header.Get("Content-Type")
	if strings.Contains(contentType, "application/json") && !strings.Contains(contentType, "text/event-stream") {
		// Read the response body. The stream client does not limit successful responses.
		bodyBytes, err := io.ReadAll(httpclient.LimitBody(resp.Body))
		if err != nil {
			log.Printf("⚠️ Failed to read non-SSE response body: %v", err)
			c.JSON(500, gin.H{"error": "Failed to read response"})
			return
		}

		completeTime := time.Now()
		durationBase := upstreamRequestSentAtFromResponse(resp, startTime)
		durationMs := durationMsFromStart(durationBase, completeTime)

		// Check if this is an error response
		var errResp map[string]interface{}
		isError := false
		if err := json.Unmarshal(bodyBytes, &errResp); err == nil {
			if _, hasError := errResp["error"]; hasError {
				isError = true
			}
		}

		if envCfg.EnableResponseLogs {
			log.Printf("⚠️ Upstream returned non-SSE response (Content-Type: %s) for streaming request", contentType)
			if envCfg.IsDevelopment() {
				formattedBody := utils.FormatJSONBytesForLog(bodyBytes, 500)
				log.Printf("📦 Non-SSE response body:\n%s", formattedBody)
			}
		}

		// Update request log
		if reqLogManager != nil && requestLogID != "" {
			status := requestlog.StatusCompleted
			errorMsg := ""
			if isError {
				status = requestlog.StatusError
				errorMsg = "upstream returned error with HTTP 200"
			}
			record := &requestlog.RequestLog{
				Status:        status,
				CompleteTime:  completeTime,
				DurationMs:    durationMs,
				Type:          upstream.ServiceType,
				ProviderName:  upstream.Name,
				HTTPStatus:    resp.StatusCode,
				ChannelID:     logChannelIndex,
				ChannelName:   logChannelName,
				Error:         errorMsg,
				UpstreamError: string(bodyBytes),
			}
			if err := reqLogManager.Update(requestLogID, record); err != nil {
				log.Printf("⚠️ failed to update request log: %v", err)
			}

			// Save debug log
			SaveDebugLog(c, cfgManager, reqLogManager, requestLogID, resp.StatusCode, resp.Header, bodyBytes)
		}

		// Forward the response to client
		if isError {
			writeUpstreamErrorResponse(c, resp.StatusCode, bodyBytes)
			return
		}
		c.Data(resp.StatusCode, contentType, bodyBytes)
		return
	}

	eventChan, errChan, err := provider.HandleStreamResponse(resp.Body)
	if err != nil {
		c.JSON(500, gin.H{"error": "Failed to handle stream response"})
		return
	}

	var logBuffer bytes.Buffer
	var synthesizer *utils.StreamSynthesizer
	var delivered utils.OutputEstimator
	// /v1/messages always emits Claude-style SSE to clients after provider conversion.
	firstTokenDetector := streamDetectorForServiceType("claude")
	var firstTokenTime *time.Time
	var firstStreamPayloadTime *time.Time

	// We need synthesizer to extract usage/model for request logs from streaming payloads.
	needsSynthesizer := reqLogManager != nil
	streamLoggingEnabled := envCfg.IsDevelopment() && envCfg.EnableResponseLogs

	// Check if debug logging is enabled (need to capture response body)
	debugLogEnabled := cfgManager.GetDebugLogConfig().Enabled

	if streamLoggingEnabled || needsSynthesizer {
		// "claude" for every upstream, because the events seen here are already converted.
		synthesizer = utils.NewStreamSynthesizerForModel("claude", requestModel)
	}

	w := c.Writer
	flusher, ok := w.(http.Flusher)
	if !ok {
		log.Printf("⚠️ ResponseWriter does not support Flush")
		return
	}

	clientGone := false
	streamStarted := false
	pendingInitialEvents := make([]string, 0, 2)
	startStream := func() {
		if streamStarted {
			return
		}

		utils.ForwardResponseHeaders(resp.Header, c.Writer)

		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		c.Header("Connection", "keep-alive")
		c.Header("X-Accel-Buffering", "no")

		c.Status(http.StatusOK)
		streamStarted = true
		flusher.Flush()
	}

	writeStreamEvent := func(event string) {
		startStream()
		if !clientGone {
			_, err := w.Write([]byte(event))
			if err != nil {
				clientGone = true
				errMsg := err.Error()
				if strings.Contains(errMsg, "broken pipe") || strings.Contains(errMsg, "connection reset") {
					if envCfg.ShouldLog("info") {
						log.Printf("ℹ️ client disconnected (normal behavior), continuing to receive upstream data...")
					}
				} else {
					log.Printf("⚠️ stream write error: %v", err)
				}
			} else {
				flusher.Flush()
			}
		}
	}

	finalizeStreamSuccess := func() {
		for _, pendingEvent := range pendingInitialEvents {
			writeStreamEvent(pendingEvent)
		}
		pendingInitialEvents = pendingInitialEvents[:0]

		completeTime := time.Now()
		durationBase := upstreamRequestSentAtFromResponse(resp, startTime)
		durationMs := durationMsFromStart(durationBase, completeTime)

		if envCfg.EnableResponseLogs {
			log.Printf("⏱️ Response completed: %dms", durationMs)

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
			var usage *utils.StreamUsage
			responseModel := ""

			if synthesizer != nil {
				usage = synthesizer.GetUsage()
				responseModel = synthesizer.GetModel()
			}
			if usage != nil && usage.InputTokens == 0 && usage.CacheReadInputTokens == 0 && usage.CacheCreationInputTokens == 0 && delivered.Tokens() > 0 {
				// The upstream reported no usage for a stream it completed.
				usage.InputTokens = utils.EstimateRequestTokens(debugRequestBody(c))
				usage.OutputTokens = max(usage.OutputTokens, delivered.Tokens())
			}

			pricingModel := pricing.GetManager().SelectModel(requestModel, responseModel)
			if firstTokenTime == nil && firstStreamPayloadTime != nil {
				firstTokenTime = firstStreamPayloadTime
			}

			record := &requestlog.RequestLog{
				Status:                requestlog.StatusCompleted,
				CompleteTime:          completeTime,
				DurationMs:            durationMs,
				FirstTokenTime:        firstTokenTime,
				FirstTokenDurationMs:  firstTokenDurationFromStart(durationBase, firstTokenTime),
				Type:                  upstream.ServiceType,
				ProviderName:          upstream.Name,
				ServiceTier:           serviceTier,
				ServiceTierOverridden: serviceTierOverridden,
				ResponseModel:         responseModel,
				HTTPStatus:            resp.StatusCode,
				ChannelID:             logChannelIndex,
				ChannelName:           logChannelName,
			}

			if usage != nil {
				record.InputTokens = usage.InputTokens
				record.OutputTokens = usage.OutputTokens
				record.CacheCreationInputTokens = usage.CacheCreationInputTokens
				record.CacheReadInputTokens = usage.CacheReadInputTokens
				record.TotalTokens = usage.TotalTokens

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
						usage.InputTokens,
						usage.OutputTokens,
						usage.CacheCreationInputTokens,
						usage.CacheReadInputTokens,
						multipliers, billingServiceTier(upstream, serviceTier))
					record.Price = breakdown.TotalCost
					record.InputCost = breakdown.InputCost
					record.OutputCost = breakdown.OutputCost
					record.CacheCreationCost = breakdown.CacheCreationCost
					record.CacheReadCost = breakdown.CacheReadCost
				}
			}
			record.PricedByTargetModel = pricingModel == responseModel && responseModel != "" && responseModel != requestModel

			if err := reqLogManager.Update(requestLogID, record); err != nil {
				log.Printf("⚠️ failed to update request log: %v", err)
			}

			// Save debug log if enabled (use logBuffer for stream response body)
			SaveDebugLog(c, cfgManager, reqLogManager, requestLogID, resp.StatusCode, resp.Header, logBuffer.Bytes())

			// Track usage for quota (stream responses are successful when channel closed)
			trackMessagesUsage(usageManager, upstream, requestModel, record.Price)
		}
	}

	finalizeStreamError := func(streamErr error) {
		log.Printf("💥 stream transfer error: %v", streamErr)

		if envCfg.EnableResponseLogs && envCfg.IsDevelopment() {
			if synthesizer != nil {
				synthesizedContent := synthesizer.GetSynthesizedContent()
				if synthesizedContent != "" && !synthesizer.IsParseFailed() {
					log.Printf("🛰️  upstream stream synthesized content (partial):\n%s", strings.TrimSpace(synthesizedContent))
				} else if logBuffer.Len() > 0 {
					log.Printf("🛰️  upstream stream raw content (partial):\n%s", logBuffer.String())
				}
			}
		}
		if reqLogManager != nil && requestLogID != "" {
			completeTime := time.Now()
			durationBase := upstreamRequestSentAtFromResponse(resp, startTime)
			if firstTokenTime == nil && firstStreamPayloadTime != nil {
				firstTokenTime = firstStreamPayloadTime
			}
			record := &requestlog.RequestLog{
				Status:                requestlog.StatusError,
				CompleteTime:          completeTime,
				DurationMs:            durationMsFromStart(durationBase, completeTime),
				FirstTokenTime:        firstTokenTime,
				FirstTokenDurationMs:  firstTokenDurationFromStart(durationBase, firstTokenTime),
				Type:                  upstream.ServiceType,
				ProviderName:          upstream.Name,
				ServiceTier:           serviceTier,
				ServiceTierOverridden: serviceTierOverridden,
				HTTPStatus:            resp.StatusCode,
				ChannelID:             logChannelIndex,
				ChannelName:           logChannelName,
				Error:                 streamErr.Error(),
				UpstreamError:         logBuffer.String(),
			}
			_ = reqLogManager.Update(requestLogID, record)
			SaveDebugLog(c, cfgManager, reqLogManager, requestLogID, resp.StatusCode, resp.Header, logBuffer.Bytes())
		}
	}

	finalizeEarlyClaudeSSEError := func(errorMsg string) {
		finalizeStreamError(errors.New(errorMsg))
		body, _ := json.Marshal(gin.H{
			"error":   "upstream returned Claude stream error",
			"message": errorMsg,
		})
		writeUpstreamErrorResponse(c, http.StatusBadGateway, body)
	}

	eventStream := eventChan
	errorStream := errChan
	for {
		if eventStream == nil && errorStream == nil {
			finalizeStreamSuccess()
			return
		}

		select {
		case event, ok := <-eventStream:
			if !ok {
				eventStream = nil
				continue
			}

			markFirstSSEPayloadInChunkIfPresent(event, &firstStreamPayloadTime)
			if firstTokenDetector != nil && firstTokenTime == nil {
				markFirstTokenIfDetected(firstTokenDetector.ObserveChunk(event), &firstTokenTime)
			}
			if streamLoggingEnabled || needsSynthesizer || debugLogEnabled {
				if streamLoggingEnabled || debugLogEnabled {
					logBuffer.WriteString(event)
				}
				if synthesizer != nil {
					delivered.ObserveSSE(event)
					lines := strings.Split(event, "\n")
					for _, line := range lines {
						synthesizer.ProcessLine(line)
					}
				}
			}

			// Every provider's stream is Claude-style SSE after conversion, so
			// in-band Anthropic error events (emitted by converted providers
			// on upstream failure or truncated streams) are recognized for all
			// service types, not just "claude" passthrough.
			if errorMsg, ok := claudeSSEErrorMessage(event); ok {
				if streamStarted {
					writeStreamEvent(sanitizeSSEErrors(shouldSanitizeUpstreamError(c), event))
					finalizeStreamError(errors.New(errorMsg))
				} else {
					finalizeEarlyClaudeSSEError(errorMsg)
				}
				return
			}
			if upstream.ServiceType == "claude" {
				if !streamStarted && shouldBufferInitialClaudeSSEEvent(event) {
					pendingInitialEvents = append(pendingInitialEvents, event)
					continue
				}
			}

			for _, pendingEvent := range pendingInitialEvents {
				writeStreamEvent(pendingEvent)
			}
			pendingInitialEvents = pendingInitialEvents[:0]

			writeStreamEvent(event)

		case streamErr, ok := <-errorStream:
			if !ok {
				errorStream = nil
				continue
			}
			if streamErr != nil {
				finalizeStreamError(streamErr)
				return
			}
		}
	}
}

func shouldBufferInitialClaudeSSEEvent(event string) bool {
	for _, line := range strings.Split(event, "\n") {
		if strings.TrimSpace(line) == "event: message_start" {
			return true
		}
	}
	return false
}

func claudeSSEErrorMessage(event string) (string, bool) {
	for _, line := range strings.Split(event, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "data:") {
			continue
		}

		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}

		var payload struct {
			Type  string `json:"type"`
			Error struct {
				Type    string `json:"type"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal([]byte(data), &payload); err != nil || payload.Type != "error" {
			continue
		}

		if payload.Error.Message != "" {
			return payload.Error.Message, true
		}
		if payload.Error.Type != "" {
			return payload.Error.Type, true
		}
		return "upstream returned Claude stream error", true
	}
	return "", false
}

func shouldRetryWithNextKey(statusCode int, bodyBytes []byte) (bool, bool) {
	if statusCode == 401 || statusCode == 403 {
		return true, false
	}

	if statusCode == 429 {
		return true, true
	}

	isQuotaRelated := false

	var errResp map[string]interface{}
	if err := json.Unmarshal(bodyBytes, &errResp); err == nil {
		if errObj, ok := errResp["error"].(map[string]interface{}); ok {
			if msg, ok := errObj["message"].(string); ok {
				msgLower := strings.ToLower(msg)
				if strings.Contains(msgLower, "insufficient") ||
					strings.Contains(msgLower, "invalid") ||
					strings.Contains(msgLower, "unauthorized") ||
					strings.Contains(msgLower, "quota") ||
					strings.Contains(msgLower, "rate limit") ||
					strings.Contains(msg, "request limit") ||
					strings.Contains(msgLower, "credit") ||
					strings.Contains(msgLower, "balance") {

					if strings.Contains(msgLower, "insufficient credits") ||
						strings.Contains(msgLower, "insufficient") ||
						strings.Contains(msgLower, "credit") ||
						strings.Contains(msgLower, "balance") ||
						strings.Contains(msgLower, "quota") ||
						strings.Contains(msg, "request limit") {
						isQuotaRelated = true
					}
					return true, isQuotaRelated
				}
			}

			if errType, ok := errObj["type"].(string); ok {
				errTypeLower := strings.ToLower(errType)
				if strings.Contains(errTypeLower, "permission") ||
					strings.Contains(errTypeLower, "insufficient") ||
					strings.Contains(errTypeLower, "over_quota") ||
					strings.Contains(errTypeLower, "billing") {

					if strings.Contains(errTypeLower, "over_quota") ||
						strings.Contains(errTypeLower, "billing") ||
						strings.Contains(errTypeLower, "insufficient") {
						isQuotaRelated = true
					}
					return true, isQuotaRelated
				}
			}
		}
	}

	if statusCode >= 500 {
		return true, false
	}

	return false, false
}

func maskAPIKey(key string) string {
	if key == "" {
		return ""
	}

	length := len(key)
	if length <= 10 {
		if length <= 5 {
			return "***"
		}
		return key[:3] + "***" + key[length-2:]
	}

	return key[:8] + "***" + key[length-5:]
}

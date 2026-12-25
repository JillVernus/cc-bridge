package handlers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/converters"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/pricing"
	"github.com/JillVernus/cc-bridge/internal/quota"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/scheduler"
	"github.com/JillVernus/cc-bridge/internal/types"
	"github.com/JillVernus/cc-bridge/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

type chatExecuteError struct {
	StopFailover   bool
	StatusCode     int
	Body           []byte
	FirstTokenTime *time.Time
	FirstTokenBase time.Time
	// Usage is set when the client left a stream that had already delivered output, which is
	// charged like a finished one. Such a request is over: it is not retried.
	Usage *chatUsageMetrics
	Err   error
}

type chatUsageMetrics struct {
	InputTokens              int
	OutputTokens             int
	CacheCreationInputTokens int
	CacheReadInputTokens     int
	TotalTokens              int
	ResponseModel            string
}

func (e *chatExecuteError) Error() string {
	if e == nil {
		return ""
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	if len(e.Body) > 0 {
		return string(e.Body)
	}
	if e.StatusCode > 0 {
		return fmt.Sprintf("upstream returned status %d", e.StatusCode)
	}
	return "chat upstream error"
}

// ChatCompletionsHandler handles /v1/chat/completions requests.
func ChatCompletionsHandler(
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	channelScheduler *scheduler.ChannelScheduler,
	reqLogManager *requestlog.Manager,
) gin.HandlerFunc {
	return ChatCompletionsHandlerWithAPIKey(envCfg, cfgManager, channelScheduler, reqLogManager, nil, nil, nil, nil)
}

// ChatCompletionsHandlerWithAPIKey handles /v1/chat/completions requests with API key auth.
func ChatCompletionsHandlerWithAPIKey(
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	channelScheduler *scheduler.ChannelScheduler,
	reqLogManager *requestlog.Manager,
	apiKeyManager *apikey.Manager,
	usageManager *quota.UsageManager,
	failoverTracker *config.FailoverTracker,
	channelRateLimiter *middleware.ChannelRateLimiter,
) gin.HandlerFunc {
	return gin.HandlerFunc(func(c *gin.Context) {
		c.Set("modelAssignmentFailoverTracker", failoverTracker)

		if _, exists := c.Get(middleware.ContextKeyAPIKeyID); !exists {
			middleware.ProxyAuthMiddlewareWithAPIKey(envCfg, apiKeyManager)(c)
			if c.IsAborted() {
				return
			}
		}

		if vk, exists := c.Get(middleware.ContextKeyValidatedKey); exists {
			if validatedKey, ok := vk.(*apikey.ValidatedKey); ok && validatedKey != nil {
				if !validatedKey.CheckEndpointPermission("chat") {
					c.JSON(http.StatusForbidden, gin.H{
						"error": "Endpoint /v1/chat/completions not allowed for this API key",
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
			c.JSON(http.StatusBadRequest, gin.H{"error": "Failed to read request body"})
			return
		}
		c.Request.Body = io.NopCloser(bytes.NewReader(bodyBytes))
		StoreDebugRequestData(c, bodyBytes)

		var req types.ChatCompletionsRequest
		if err := json.Unmarshal(bodyBytes, &req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{
				"error": "Invalid chat completions request body",
				"code":  "INVALID_REQUEST_BODY",
			})
			return
		}

		if vk, exists := c.Get(middleware.ContextKeyValidatedKey); exists {
			if validatedKey, ok := vk.(*apikey.ValidatedKey); ok && validatedKey != nil {
				if !validatedKey.CheckModelPermission(req.Model) {
					c.JSON(http.StatusForbidden, gin.H{
						"error": fmt.Sprintf("Model %s not allowed for this API key", req.Model),
						"code":  "MODEL_NOT_ALLOWED",
					})
					return
				}
			}
		}

		userID, sessionID := parseClaudeCodeUserID(strings.TrimSpace(req.User))
		if sessionID == "" {
			sessionID = utils.GetSessionIDHeader(c.Request.Header)
		}
		reasoningEffort := extractChatReasoningEffort(&req, bodyBytes)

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
				Model:           req.Model,
				ReasoningEffort: reasoningEffort,
				Stream:          req.Stream,
				Endpoint:        "/v1/chat/completions",
				ClientID:        userID,
				SessionID:       sessionID,
				APIKeyID:        apiKeyID,
			}
			if err := reqLogManager.Add(pendingLog); err != nil {
				log.Printf("⚠️ text chat pending text: %v", err)
			} else {
				requestLogID = pendingLog.ID
			}
		}

		var allowedChannels []string
		if vk, exists := c.Get(middleware.ContextKeyValidatedKey); exists {
			if validatedKey, ok := vk.(*apikey.ValidatedKey); ok && validatedKey != nil {
				allowedChannels = validatedKey.GetAllowedChannelsByType("chat")
			}
		}

		if applyAPIKeyModelAssignment(c, "chat", req.Model) || channelScheduler.IsChatMultiChannelMode() {
			handleChatMultiChannel(c, envCfg, cfgManager, channelScheduler, reqLogManager, usageManager, channelRateLimiter, &req, startTime, requestLogID, allowedChannels)
			return
		}

		handleChatSingleChannel(c, envCfg, cfgManager, channelScheduler, reqLogManager, usageManager, channelRateLimiter, &req, startTime, requestLogID, allowedChannels)
	})
}

func handleChatSingleChannel(
	c *gin.Context,
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	channelScheduler *scheduler.ChannelScheduler,
	reqLogManager *requestlog.Manager,
	usageManager *quota.UsageManager,
	channelRateLimiter *middleware.ChannelRateLimiter,
	req *types.ChatCompletionsRequest,
	startTime time.Time,
	requestLogID string,
	allowedChannels []string,
) {
	upstream, err := cfgManager.GetCurrentChatUpstream()
	if err != nil {
		finalizeChatErrorLog(reqLogManager, requestLogID, startTime, time.Time{}, req.Model, nil, http.StatusServiceUnavailable, "No Chat channels configured", nil, nil)
		WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, http.StatusServiceUnavailable, gin.H{"error": "No Chat channels configured"})
		return
	}

	if len(allowedChannels) > 0 {
		allowed := false
		for _, id := range allowedChannels {
			if id == upstream.ID {
				allowed = true
				break
			}
		}
		if !allowed {
			finalizeChatErrorLog(reqLogManager, requestLogID, startTime, time.Time{}, req.Model, upstream, http.StatusForbidden, "Channel not allowed", nil, nil)
			WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, http.StatusForbidden, gin.H{
				"error": "channel not allowed",
				"code":  "CHANNEL_NOT_ALLOWED",
			})
			return
		}
	}

	// Check per-channel concurrency limit before RPM, so RPM counts requests as they are sent
	concurrency := acquireChannelConcurrency(c, channelRateLimiter, upstream, "chat")
	if !concurrency.Allowed {
		if c.Request.Context().Err() != nil {
			finalizeChatErrorLog(reqLogManager, requestLogID, startTime, time.Time{}, req.Model, upstream, 499, slotWaitDisconnectedError, nil, nil)
			return
		}
		finalizeChatErrorLog(reqLogManager, requestLogID, startTime, time.Time{}, req.Model, upstream, http.StatusTooManyRequests, concurrency.Error.Error(), nil, nil)
		WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, http.StatusTooManyRequests, gin.H{"error": "channel concurrency limit reached"})
		return
	}
	defer concurrency.Release()

	if channelRateLimiter != nil && upstream.RateLimitRpm > 0 {
		result := channelRateLimiter.Acquire(c.Request.Context(), upstream, "chat")
		if !result.Allowed {
			channelScheduler.RecordChatFailureWithStatusDetail(upstream.Index, http.StatusTooManyRequests, req.Model, upstream.Name)
			finalizeChatErrorLog(reqLogManager, requestLogID, startTime, time.Time{}, req.Model, upstream, http.StatusTooManyRequests, result.Error.Error(), nil, nil)
			WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, http.StatusTooManyRequests, gin.H{"error": "channel rate limit exceeded"})
			return
		}
	}

	statusCode, firstTokenTime, firstTokenBase, usage, err := executeChatRequest(c, envCfg, cfgManager, upstream, req, requestLogID, reqLogManager)
	if err != nil {
		usage := chatErrorUsage(err)
		if usage == nil {
			channelScheduler.RecordChatFailureWithStatusDetail(upstream.Index, extractChatStatus(err), req.Model, upstream.Name)
		}
		finalizeChatErrorLog(reqLogManager, requestLogID, startTime, firstTokenBase, req.Model, upstream, extractChatStatus(err), err.Error(), firstTokenTime, usage)
		if usage != nil {
			return // the client is gone
		}
		respondChatExecutionError(c, cfgManager, reqLogManager, requestLogID, err)
		return
	}

	channelScheduler.RecordChatSuccessWithStatusDetail(upstream.Index, statusCode, req.Model, upstream.Name)
	finalizeChatSuccessLog(reqLogManager, requestLogID, startTime, firstTokenBase, req.Model, upstream, statusCode, firstTokenTime, usage)
	trackMessagesUsage(usageManager, upstream, req.Model, 0)
}

func handleChatMultiChannel(
	c *gin.Context,
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	channelScheduler *scheduler.ChannelScheduler,
	reqLogManager *requestlog.Manager,
	usageManager *quota.UsageManager,
	channelRateLimiter *middleware.ChannelRateLimiter,
	req *types.ChatCompletionsRequest,
	startTime time.Time,
	requestLogID string,
	allowedChannels []string,
) {
	failedChannels := make(map[int]bool)
	maxAttempts := channelScheduler.GetActiveChatChannelCount()
	if scheduler.AssignedChannel(c.Request.Context(), "chat") != "" {
		maxAttempts++
	}
	if maxAttempts <= 0 {
		finalizeChatErrorLog(reqLogManager, requestLogID, startTime, time.Time{}, req.Model, nil, http.StatusServiceUnavailable, "No active Chat channels", nil, nil)
		WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, http.StatusServiceUnavailable, gin.H{"error": "No active Chat channels"})
		return
	}

	var lastErr error
	var lastUpstream *config.UpstreamConfig

	for i := 0; i < maxAttempts; i++ {
		selection, err := channelScheduler.SelectChatChannel(c.Request.Context(), failedChannels, allowedChannels)
		if err != nil {
			lastErr = err
			break
		}

		upstream := selection.Upstream
		channelIndex := selection.ChannelIndex
		lastUpstream = upstream

		// Check per-channel concurrency limit before RPM, so RPM counts requests as they are sent
		concurrency := acquireChannelConcurrency(c, channelRateLimiter, upstream, "chat")
		if !concurrency.Allowed {
			if c.Request.Context().Err() != nil {
				finalizeChatErrorLog(reqLogManager, requestLogID, startTime, time.Time{}, req.Model, upstream, 499, slotWaitDisconnectedError, nil, nil)
				return
			}
			if stopAssignedCapacityFailure(c, reqLogManager, requestLogID, startTime, req.Model, upstream, "chat", concurrency.Error) {
				return
			}

			failedChannels[channelIndex] = true
			lastErr = concurrency.Error
			continue
		}
		defer concurrency.Release()

		if channelRateLimiter != nil && upstream.RateLimitRpm > 0 {
			result := channelRateLimiter.Acquire(c.Request.Context(), upstream, "chat")
			if !result.Allowed {
				if stopAssignedCapacityFailure(c, reqLogManager, requestLogID, startTime, req.Model, upstream, "chat", result.Error) {
					concurrency.Release()
					return
				}
				channelScheduler.RecordChatFailureWithStatusDetail(channelIndex, http.StatusTooManyRequests, req.Model, upstream.Name)
				failedChannels[channelIndex] = true
				lastErr = result.Error
				concurrency.Release()
				continue
			}
		}

		statusCode, firstTokenTime, firstTokenBase, usage, err := executeChatRequest(c, envCfg, cfgManager, upstream, req, requestLogID, reqLogManager)
		concurrency.Release()
		if err != nil {
			chargedUsage := chatErrorUsage(err)
			if chargedUsage == nil {
				channelScheduler.RecordChatFailureWithStatusDetail(channelIndex, extractChatStatus(err), req.Model, upstream.Name)
			}
			failedChannels[channelIndex] = true
			lastErr = err
			var ce *chatExecuteError
			if errors.As(err, &ce) && ce != nil {
				if ce.FirstTokenTime == nil {
					ce.FirstTokenTime = firstTokenTime
				}
				if ce.FirstTokenBase.IsZero() {
					ce.FirstTokenBase = firstTokenBase
				}
			}
			if c.Request.Context().Err() != nil || chargedUsage != nil {
				errFirstTokenTime := firstTokenTime
				errFirstTokenBase := firstTokenBase
				if ce != nil {
					if errFirstTokenTime == nil {
						errFirstTokenTime = ce.FirstTokenTime
					}
					if errFirstTokenBase.IsZero() {
						errFirstTokenBase = ce.FirstTokenBase
					}
				}
				finalizeChatErrorLog(reqLogManager, requestLogID, startTime, errFirstTokenBase, req.Model, upstream, 499, err.Error(), errFirstTokenTime, chargedUsage)
				return
			}
			if ce != nil && ce.StopFailover {
				break
			}
			continue
		}

		channelScheduler.RecordChatSuccessWithStatusDetail(channelIndex, statusCode, req.Model, upstream.Name)
		finalizeChatSuccessLog(reqLogManager, requestLogID, startTime, firstTokenBase, req.Model, upstream, statusCode, firstTokenTime, usage)
		trackMessagesUsage(usageManager, upstream, req.Model, 0)
		return
	}

	statusCode := http.StatusServiceUnavailable
	if errors.Is(lastErr, scheduler.ErrNoAllowedChannels) {
		statusCode = http.StatusForbidden
	}
	if ce, ok := lastErr.(*chatExecuteError); ok && ce.StatusCode > 0 {
		statusCode = ce.StatusCode
	}

	var lastFirstTokenTime *time.Time
	var lastFirstTokenBase time.Time
	if ce, ok := lastErr.(*chatExecuteError); ok && ce != nil {
		lastFirstTokenTime = ce.FirstTokenTime
		lastFirstTokenBase = ce.FirstTokenBase
	}
	finalizeChatErrorLog(reqLogManager, requestLogID, startTime, lastFirstTokenBase, req.Model, lastUpstream, statusCode, errStringOrDefault(lastErr, "all chat channels unavailable"), lastFirstTokenTime, nil)
	respondChatExecutionErrorWithFallback(c, cfgManager, reqLogManager, requestLogID, lastErr, statusCode)
}

func executeChatRequest(
	c *gin.Context,
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	upstream *config.UpstreamConfig,
	req *types.ChatCompletionsRequest,
	requestLogID string,
	reqLogManager *requestlog.Manager,
) (int, *time.Time, time.Time, *chatUsageMetrics, error) {
	if upstream == nil {
		return 0, nil, time.Time{}, nil, &chatExecuteError{StatusCode: http.StatusServiceUnavailable, Err: fmt.Errorf("chat upstream is nil")}
	}
	if len(upstream.APIKeys) == 0 {
		return 0, nil, time.Time{}, nil, &chatExecuteError{StatusCode: http.StatusServiceUnavailable, Err: fmt.Errorf("chat upstream has no API keys")}
	}

	failedKeys := make(map[string]bool)
	maxKeyAttempts := len(upstream.APIKeys)
	retryKey := ""
	var lastSentAt time.Time

	for keyAttempt := 0; keyAttempt < maxKeyAttempts; keyAttempt++ {
		apiKey, err := cfgManager.GetNextChatAPIKey(upstream, failedKeys)
		if retryKey != "" {
			apiKey, err = retryKey, nil
			retryKey = ""
		}
		if err != nil {
			return 0, nil, lastSentAt, nil, &chatExecuteError{StatusCode: http.StatusServiceUnavailable, FirstTokenBase: lastSentAt, Err: err}
		}

		var providerReq *http.Request
		svcType := strings.ToLower(strings.TrimSpace(upstream.ServiceType))
		switch svcType {
		case "claude":
			providerReq, err = buildClaudeRequestForChat(c, upstream, apiKey, req)
		case "gemini":
			providerReq, err = buildGeminiRequestForChat(c, upstream, apiKey, req)
		case "openai", "openai_chat", "openaiold":
			providerReq, err = buildOpenAIRequestForChat(c, upstream, apiKey, req)
		default:
			providerReq, err = buildOpenAIRequestForChat(c, upstream, apiKey, req)
		}
		if err != nil {
			failedKeys[apiKey] = true
			cfgManager.MarkKeyAsFailed(apiKey)
			continue
		}
		ApplyOutboundHeaderPolicy(c, cfgManager, providerReq)

		sentAt := time.Now()
		lastSentAt = sentAt
		resp, err := sendRequest(providerReq, upstream, envCfg, req.Stream)
		if err != nil {
			if c.Request.Context().Err() != nil {
				return 0, nil, sentAt, nil, &chatExecuteError{StatusCode: 499, FirstTokenBase: sentAt, Err: c.Request.Context().Err()}
			}
			failedKeys[apiKey] = true
			cfgManager.MarkKeyAsFailed(apiKey)
			continue
		}

		statusCode, firstTokenTime, firstTokenBase, usage, execErr := handleChatUpstreamResponse(c, cfgManager, upstream, req, resp, requestLogID, reqLogManager)
		if !firstTokenBase.IsZero() {
			lastSentAt = firstTokenBase
		}
		if execErr != nil {
			if chatErrorUsage(execErr) != nil {
				return statusCode, firstTokenTime, firstTokenBase, nil, execErr
			}
			if upstream.ID != "" && upstream.ID == scheduler.AssignedChannel(c.Request.Context(), "chat") && !c.Writer.Written() {
				if value, exists := c.Get("modelAssignmentFailoverTracker"); exists {
					if tracker, ok := value.(*config.FailoverTracker); ok && tracker != nil {
						fc := cfgManager.GetFailoverConfig()
						var ce *chatExecuteError
						if errors.As(execErr, &ce) {
							decision := tracker.DecideAction(upstream.Index, apiKey, ce.StatusCode, ce.Body, &fc)
							applyAssignedFailoverState(cfgManager, reqLogManager, upstream, "chat", apiKey, ce.StatusCode, decision)
							switch decision.Action {
							case config.ActionNone:
								ce.StopFailover = true
								return statusCode, firstTokenTime, firstTokenBase, nil, ce
							case config.ActionRetrySameKey:
								timer := time.NewTimer(decision.Wait)
								select {
								case <-c.Request.Context().Done():
									timer.Stop()
									ce.StopFailover = true
									return statusCode, firstTokenTime, firstTokenBase, nil, ce
								case <-timer.C:
								}
								retryKey = apiKey
								keyAttempt--
								continue
							}
						}
					}
				}
			}

			var ce *chatExecuteError
			if errors.As(execErr, &ce) {
				if ce.FirstTokenTime == nil {
					ce.FirstTokenTime = firstTokenTime
				}
				if ce.FirstTokenBase.IsZero() {
					ce.FirstTokenBase = firstTokenBase
				}
				if ce.StatusCode >= 400 && ce.StatusCode < 500 && ce.StatusCode != http.StatusTooManyRequests {
					return 0, ce.FirstTokenTime, ce.FirstTokenBase, nil, ce
				}
			}
			failedKeys[apiKey] = true
			if statusCode == http.StatusUnauthorized || statusCode == http.StatusForbidden || statusCode == http.StatusTooManyRequests {
				cfgManager.MarkKeyAsFailed(apiKey)
			}
			if keyAttempt == maxKeyAttempts-1 {
				return 0, firstTokenTime, firstTokenBase, nil, execErr
			}
			continue
		}

		if value, exists := c.Get("modelAssignmentFailoverTracker"); exists {
			if tracker, ok := value.(*config.FailoverTracker); ok && tracker != nil && upstream.ID != "" && upstream.ID == scheduler.AssignedChannel(c.Request.Context(), "chat") {
				tracker.ResetOnSuccess(upstream.Index, apiKey)
			}
		}
		return statusCode, firstTokenTime, firstTokenBase, usage, nil
	}

	return 0, nil, lastSentAt, nil, &chatExecuteError{StatusCode: http.StatusServiceUnavailable, FirstTokenBase: lastSentAt, Err: fmt.Errorf("all chat keys exhausted")}
}

func handleChatUpstreamResponse(
	c *gin.Context,
	cfgManager *config.ConfigManager,
	upstream *config.UpstreamConfig,
	req *types.ChatCompletionsRequest,
	resp *http.Response,
	requestLogID string,
	reqLogManager *requestlog.Manager,
) (int, *time.Time, time.Time, *chatUsageMetrics, error) {
	defer resp.Body.Close()
	firstTokenBase := upstreamRequestSentAtFromResponse(resp, time.Time{})

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		bodyBytes, _ := io.ReadAll(resp.Body)
		bodyBytes = utils.DecompressGzipIfNeeded(resp, bodyBytes)
		SaveDebugLog(c, cfgManager, reqLogManager, requestLogID, resp.StatusCode, resp.Header, bodyBytes)
		return resp.StatusCode, nil, firstTokenBase, nil, &chatExecuteError{StatusCode: resp.StatusCode, Body: bodyBytes, FirstTokenBase: firstTokenBase, Err: fmt.Errorf("upstream returned status %d", resp.StatusCode)}
	}

	svcType := strings.ToLower(strings.TrimSpace(upstream.ServiceType))
	if req.Stream {
		utils.ForwardResponseHeaders(resp.Header, c.Writer)
		c.Header("Content-Type", "text/event-stream")
		c.Header("Cache-Control", "no-cache")
		c.Header("Connection", "keep-alive")
		c.Header("X-Accel-Buffering", "no")
		c.Status(resp.StatusCode)

		capture := &bytes.Buffer{}
		detector := utils.NewFirstTokenDetector(utils.FirstTokenProtocolOpenAIChatSSE)
		var err error
		var firstTokenTime *time.Time
		// Converted upstreams report usage through the collector, because the
		// bytes sent to the client carry no usage chunk unless the client asked
		// for one.
		var collector *converters.ChatStreamUsage
		switch svcType {
		case "claude":
			collector = &converters.ChatStreamUsage{}
			firstTokenTime, err = streamClaudeToChat(c, resp.Body, req, capture, detector, collector)
		case "gemini":
			collector = &converters.ChatStreamUsage{}
			firstTokenTime, err = streamGeminiToChat(c, resp.Body, req, capture, detector, collector)
		case "openai", "openai_chat", "openaiold":
			firstTokenTime, err = streamOpenAIToChat(c, resp.Body, req, capture, detector)
		default:
			firstTokenTime, err = streamOpenAIToChat(c, resp.Body, req, capture, detector)
		}
		SaveDebugLog(c, cfgManager, reqLogManager, requestLogID, resp.StatusCode, resp.Header, capture.Bytes())
		usage := extractChatUsageFromSSE(capture.Bytes(), req.Model)
		if collected := chatUsageFromCollector(collector); collected != nil {
			usage = collected
		}
		var delivered utils.OutputEstimator
		delivered.ObserveSSE(capture.String())
		clientLeft := err != nil && isClientStreamDisconnect(c.Request.Context().Err(), err)
		if delivered.Tokens() > 0 && (err == nil || clientLeft) {
			usage = completeChatUsage(c, usage, delivered.Tokens())
		}
		if clientLeft && delivered.Tokens() > 0 {
			return resp.StatusCode, firstTokenTime, firstTokenBase, nil, &chatExecuteError{StatusCode: 499, FirstTokenTime: firstTokenTime, FirstTokenBase: firstTokenBase, Usage: usage, Err: err}
		}
		if err != nil {
			return resp.StatusCode, firstTokenTime, firstTokenBase, nil, &chatExecuteError{StatusCode: http.StatusInternalServerError, FirstTokenTime: firstTokenTime, FirstTokenBase: firstTokenBase, Err: err}
		}
		return resp.StatusCode, firstTokenTime, firstTokenBase, usage, nil
	}

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return http.StatusInternalServerError, nil, firstTokenBase, nil, &chatExecuteError{StatusCode: http.StatusInternalServerError, FirstTokenBase: firstTokenBase, Err: err}
	}
	bodyBytes = utils.DecompressGzipIfNeeded(resp, bodyBytes)

	var outBytes []byte
	contentType := "application/json"

	switch svcType {
	case "claude":
		outBytes, err = converters.ConvertClaudeJSONToChatJSON(bodyBytes, req.Model)
		if err != nil {
			return http.StatusInternalServerError, nil, firstTokenBase, nil, &chatExecuteError{StatusCode: http.StatusInternalServerError, FirstTokenBase: firstTokenBase, Err: err}
		}
	case "gemini":
		chatResp, convErr := converters.ConvertGeminiToChatResponse(bodyBytes, req.Model)
		if convErr != nil {
			return http.StatusInternalServerError, nil, firstTokenBase, nil, &chatExecuteError{StatusCode: http.StatusInternalServerError, FirstTokenBase: firstTokenBase, Err: convErr}
		}
		outBytes, err = json.Marshal(chatResp)
		if err != nil {
			return http.StatusInternalServerError, nil, firstTokenBase, nil, &chatExecuteError{StatusCode: http.StatusInternalServerError, FirstTokenBase: firstTokenBase, Err: err}
		}
	case "openai", "openai_chat", "openaiold":
		outBytes = bodyBytes
		if ct := resp.Header.Get("Content-Type"); ct != "" {
			contentType = ct
		}
	default:
		outBytes = bodyBytes
		if ct := resp.Header.Get("Content-Type"); ct != "" {
			contentType = ct
		}
	}

	utils.ForwardResponseHeaders(resp.Header, c.Writer)
	c.Data(resp.StatusCode, contentType, sanitizeStreamErrorPayload(shouldSanitizeUpstreamError(c), outBytes))
	SaveDebugLog(c, cfgManager, reqLogManager, requestLogID, resp.StatusCode, resp.Header, outBytes)

	return resp.StatusCode, nil, firstTokenBase, extractChatUsageFromJSON(outBytes, req.Model), nil
}

func chatRequestContext(c *gin.Context) context.Context {
	if c != nil && c.Request != nil {
		return c.Request.Context()
	}
	return context.Background()
}

func buildClaudeRequestForChat(c *gin.Context, upstream *config.UpstreamConfig, apiKey string, req *types.ChatCompletionsRequest) (*http.Request, error) {
	redirected := *req
	redirected.Model = config.RedirectModel(req.Model, upstream)

	claudeReq, err := converters.ConvertChatToClaudeRequest(&redirected)
	if err != nil {
		return nil, err
	}
	bodyBytes, err := json.Marshal(claudeReq)
	if err != nil {
		return nil, err
	}

	targetURL := joinClaudeMessagesURL(upstream.BaseURL)
	httpReq, err := http.NewRequestWithContext(chatRequestContext(c), http.MethodPost, targetURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}

	httpReq.Header = utils.PrepareUpstreamHeaders(c, httpReq.URL.Host)
	utils.SetAuthenticationHeader(httpReq.Header, apiKey)
	utils.EnsureCompatibleUserAgent(httpReq.Header, "claude")
	return httpReq, nil
}

func buildGeminiRequestForChat(c *gin.Context, upstream *config.UpstreamConfig, apiKey string, req *types.ChatCompletionsRequest) (*http.Request, error) {
	redirected := *req
	redirected.Model = config.RedirectModel(req.Model, upstream)

	geminiReq, err := converters.ConvertChatToGeminiRequest(&redirected)
	if err != nil {
		return nil, err
	}
	bodyBytes, err := json.Marshal(geminiReq)
	if err != nil {
		return nil, err
	}

	action := "generateContent"
	if req.Stream {
		action = "streamGenerateContent?alt=sse"
	}
	targetURL := fmt.Sprintf("%s/models/%s:%s", strings.TrimSuffix(upstream.BaseURL, "/"), redirected.Model, action)

	httpReq, err := http.NewRequestWithContext(chatRequestContext(c), http.MethodPost, targetURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}

	httpReq.Header = utils.PrepareMinimalHeaders(httpReq.URL.Host)
	utils.SetGeminiAuthenticationHeader(httpReq.Header, apiKey)
	_ = c
	return httpReq, nil
}

func buildOpenAIRequestForChat(c *gin.Context, upstream *config.UpstreamConfig, apiKey string, req *types.ChatCompletionsRequest) (*http.Request, error) {
	redirected := *req
	redirected.Model = config.RedirectModel(req.Model, upstream)
	// The bridge needs the usage chunk to bill the stream, whether or not the client wants to see it.
	redirected.StreamOptions = nil
	if redirected.Stream && !upstream.StreamUsageUnsupported {
		redirected.StreamOptions = &types.StreamOptions{IncludeUsage: true}
	}
	bodyBytes, err := json.Marshal(&redirected)
	if err != nil {
		return nil, err
	}

	targetURL := joinOpenAIChatCompletionsURL(upstream.BaseURL)
	httpReq, err := http.NewRequestWithContext(chatRequestContext(c), http.MethodPost, targetURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}

	httpReq.Header = utils.PrepareMinimalHeaders(httpReq.URL.Host)
	utils.SetAuthenticationHeader(httpReq.Header, apiKey)
	return httpReq, nil
}

func streamClaudeToChat(c *gin.Context, body io.ReadCloser, req *types.ChatCompletionsRequest, capture *bytes.Buffer, detector *utils.FirstTokenDetector, usage *converters.ChatStreamUsage) (*time.Time, error) {
	converted, err := converters.ConvertClaudeStreamToChat(c.Request.Context(), body, req.Model, req.ShouldIncludeUsage(), usage)
	if err != nil {
		return nil, err
	}
	defer converted.Close()
	return streamReaderToClient(c, converted, capture, detector)
}

func streamGeminiToChat(c *gin.Context, body io.ReadCloser, req *types.ChatCompletionsRequest, capture *bytes.Buffer, detector *utils.FirstTokenDetector, usage *converters.ChatStreamUsage) (*time.Time, error) {
	outCh, errCh := converters.ConvertGeminiStreamToChat(c.Request.Context(), body, req.Model, req.ShouldIncludeUsage(), usage)
	return streamChunkChannelToClient(c, outCh, errCh, capture, detector, false, false)
}

func streamOpenAIToChat(c *gin.Context, body io.ReadCloser, req *types.ChatCompletionsRequest, capture *bytes.Buffer, detector *utils.FirstTokenDetector) (*time.Time, error) {
	outCh, errCh := converters.ConvertOpenAIStreamToChat(c.Request.Context(), body)
	return streamChunkChannelToClient(c, outCh, errCh, capture, detector, true, !req.ShouldIncludeUsage())
}

func streamReaderToClient(c *gin.Context, reader io.Reader, capture *bytes.Buffer, detector *utils.FirstTokenDetector) (*time.Time, error) {
	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		return nil, fmt.Errorf("response writer does not support flushing")
	}

	var firstTokenTime *time.Time
	var firstStreamPayloadTime *time.Time
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := scanner.Text() + "\n"
		markFirstSSEPayloadInChunkIfPresent(line, &firstStreamPayloadTime)
		if detector != nil && firstTokenTime == nil {
			markFirstTokenIfDetected(detector.ObserveChunk(line), &firstTokenTime)
		}
		if _, err := c.Writer.Write([]byte(line)); err != nil {
			if firstTokenTime == nil && firstStreamPayloadTime != nil {
				firstTokenTime = firstStreamPayloadTime
			}
			return firstTokenTime, err
		}
		if capture != nil {
			capture.WriteString(line)
		}
		flusher.Flush()
	}
	if firstTokenTime == nil && firstStreamPayloadTime != nil {
		firstTokenTime = firstStreamPayloadTime
	}
	return firstTokenTime, scanner.Err()
}

// isChatUsageOnlyChunk reports whether an SSE chunk is the extra one that include_usage adds.
func isChatUsageOnlyChunk(chunk string) bool {
	data, ok := strings.CutPrefix(strings.TrimSpace(chunk), "data:")
	if !ok {
		return false
	}
	event := gjson.Parse(data)
	return event.Get("usage").IsObject() && event.Get("choices.#").Int() == 0
}

// streamChunkChannelToClient relays chunks to the client. With hideUsage the usage chunk, which the
// client did not ask for, is only captured for billing.
func streamChunkChannelToClient(c *gin.Context, outCh <-chan string, errCh <-chan error, capture *bytes.Buffer, detector *utils.FirstTokenDetector, upstreamDoneMarker bool, hideUsage bool) (*time.Time, error) {
	flusher, ok := c.Writer.(http.Flusher)
	if !ok {
		return nil, fmt.Errorf("response writer does not support flushing")
	}

	sanitizeErrors := shouldSanitizeUpstreamError(c)
	var firstTokenTime *time.Time
	var firstStreamPayloadTime *time.Time
stream:
	for {
		select {
		case chunk, ok := <-outCh:
			if !ok {
				break stream
			}
			markFirstSSEPayloadInChunkIfPresent(chunk, &firstStreamPayloadTime)
			if detector != nil && firstTokenTime == nil {
				markFirstTokenIfDetected(detector.ObserveChunk(chunk), &firstTokenTime)
			}
			if hideUsage && isChatUsageOnlyChunk(chunk) {
				if capture != nil {
					capture.WriteString(chunk)
				}
				continue
			}
			if _, err := c.Writer.Write([]byte(sanitizeSSEErrors(sanitizeErrors, chunk))); err != nil {
				if firstTokenTime == nil && firstStreamPayloadTime != nil {
					firstTokenTime = firstStreamPayloadTime
				}
				return firstTokenTime, err
			}
			if capture != nil {
				capture.WriteString(chunk)
			}
			flusher.Flush()
			// A forwarded upstream [DONE] completes the response without waiting for EOF.
			if upstreamDoneMarker && strings.TrimSpace(chunk) == "data: [DONE]" {
				break stream
			}
		case err, ok := <-errCh:
			if ok && err != nil {
				if firstTokenTime == nil && firstStreamPayloadTime != nil {
					firstTokenTime = firstStreamPayloadTime
				}
				return firstTokenTime, err
			}
		case <-c.Request.Context().Done():
			if firstTokenTime == nil && firstStreamPayloadTime != nil {
				firstTokenTime = firstStreamPayloadTime
			}
			return firstTokenTime, c.Request.Context().Err()
		}
	}
	if firstTokenTime == nil {
		firstTokenTime = firstStreamPayloadTime
	}
	return firstTokenTime, nil
}

func finalizeChatSuccessLog(reqLogManager *requestlog.Manager, requestLogID string, startTime time.Time, firstTokenBase time.Time, requestModel string, upstream *config.UpstreamConfig, statusCode int, firstTokenTime *time.Time, usage *chatUsageMetrics) {
	if reqLogManager == nil || requestLogID == "" {
		return
	}
	completeTime := time.Now()
	durationBase := firstTokenBase
	if durationBase.IsZero() {
		durationBase = startTime
	}
	record := &requestlog.RequestLog{
		Status:               requestlog.StatusCompleted,
		CompleteTime:         completeTime,
		DurationMs:           durationMsFromStart(durationBase, completeTime),
		FirstTokenTime:       firstTokenTime,
		FirstTokenDurationMs: firstTokenDurationFromStart(durationBase, firstTokenTime),
		Model:                requestModel,
		Endpoint:             "/v1/chat/completions",
		HTTPStatus:           statusCode,
	}
	applyChatUsage(record, requestModel, upstream, usage)
	if upstream != nil {
		record.Type = upstream.ServiceType
		record.ProviderName = upstream.Name
		record.ChannelID = upstream.Index
		record.ChannelName = upstream.Name
	}
	_ = reqLogManager.Update(requestLogID, record)
}

// applyChatUsage copies usage onto the record and prices it. A nil usage leaves the record as it is.
func applyChatUsage(record *requestlog.RequestLog, requestModel string, upstream *config.UpstreamConfig, usage *chatUsageMetrics) {
	if usage == nil {
		return
	}
	record.InputTokens = usage.InputTokens
	record.OutputTokens = usage.OutputTokens
	record.CacheCreationInputTokens = usage.CacheCreationInputTokens
	record.CacheReadInputTokens = usage.CacheReadInputTokens
	record.ResponseModel = usage.ResponseModel
	applyChatPricing(record, requestModel, upstream, usage)
}

func applyChatPricing(record *requestlog.RequestLog, requestModel string, upstream *config.UpstreamConfig, usage *chatUsageMetrics) {
	if record == nil || usage == nil {
		return
	}
	pm := pricing.GetManager()
	if pm == nil {
		return
	}

	pricingModel := pm.SelectModel(requestModel, usage.ResponseModel)

	var multipliers *pricing.PriceMultipliers
	if upstream != nil {
		if channelMult := upstream.GetPriceMultipliers(pricingModel); channelMult != nil {
			multipliers = &pricing.PriceMultipliers{
				InputMultiplier:         channelMult.GetEffectiveMultiplier("input"),
				OutputMultiplier:        channelMult.GetEffectiveMultiplier("output"),
				CacheCreationMultiplier: channelMult.GetEffectiveMultiplier("cacheCreation"),
				CacheReadMultiplier:     channelMult.GetEffectiveMultiplier("cacheRead"),
			}
		}
	}

	breakdown := pm.CalculateCostWithBreakdown(
		pricingModel,
		usage.InputTokens,
		usage.OutputTokens,
		usage.CacheCreationInputTokens,
		usage.CacheReadInputTokens,
		multipliers,
	)
	record.Price = breakdown.TotalCost
	record.InputCost = breakdown.InputCost
	record.OutputCost = breakdown.OutputCost
	record.CacheCreationCost = breakdown.CacheCreationCost
	record.CacheReadCost = breakdown.CacheReadCost
	record.PricedByTargetModel = pricingModel == usage.ResponseModel && usage.ResponseModel != "" && usage.ResponseModel != requestModel
}

func extractChatUsageFromJSON(body []byte, requestModel string) *chatUsageMetrics {
	var resp struct {
		Model string `json:"model"`
		Usage *struct {
			PromptTokens        int `json:"prompt_tokens"`
			CompletionTokens    int `json:"completion_tokens"`
			TotalTokens         int `json:"total_tokens"`
			PromptTokensDetails struct {
				CachedTokens     int `json:"cached_tokens"`
				CacheWriteTokens int `json:"cache_write_tokens"`
			} `json:"prompt_tokens_details"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(body, &resp); err != nil || resp.Usage == nil {
		return nil
	}

	tokens := utils.NormalizeOpenAIInputTokens(
		resp.Usage.PromptTokens,
		resp.Usage.PromptTokensDetails.CachedTokens,
		resp.Usage.PromptTokensDetails.CacheWriteTokens,
		resp.Model,
		requestModel,
	)

	return &chatUsageMetrics{
		InputTokens:              tokens.InputTokens,
		OutputTokens:             resp.Usage.CompletionTokens,
		CacheCreationInputTokens: tokens.CacheCreationInputTokens,
		CacheReadInputTokens:     tokens.CacheReadInputTokens,
		TotalTokens:              resp.Usage.TotalTokens,
		ResponseModel:            resp.Model,
	}
}

// chatUsageFromCollector turns converter-observed usage into the metrics struct
// used for pricing.
//
// Anthropic's input_tokens is the non-cached input count, so the cache fields are
// added rather than subtracted, and the value is used as-is instead of going
// through NormalizeOpenAIInputTokens, which assumes OpenAI's semantics where
// cached tokens sit inside the prompt count. ResponseModel stays empty so pricing
// falls back to the request model.
func chatUsageFromCollector(usage *converters.ChatStreamUsage) *chatUsageMetrics {
	snapshot := usage.Snapshot()
	if !snapshot.Seen {
		return nil
	}

	return &chatUsageMetrics{
		InputTokens:              snapshot.InputTokens,
		OutputTokens:             snapshot.OutputTokens,
		CacheCreationInputTokens: snapshot.CacheCreationInputTokens,
		CacheReadInputTokens:     snapshot.CacheReadInputTokens,
		TotalTokens: snapshot.InputTokens + snapshot.OutputTokens +
			snapshot.CacheCreationInputTokens + snapshot.CacheReadInputTokens,
	}
}

// completeChatUsage fills in what the upstream did not report for a stream that delivered output:
// all of it when the upstream never sends usage, or the output when the client left before the end.
func completeChatUsage(c *gin.Context, reported *chatUsageMetrics, deliveredTokens int) *chatUsageMetrics {
	usage := chatUsageMetrics{}
	if reported != nil {
		usage = *reported
	}
	if usage.InputTokens == 0 && usage.CacheReadInputTokens == 0 && usage.CacheCreationInputTokens == 0 {
		usage.InputTokens = utils.EstimateRequestTokens(debugRequestBody(c))
		usage.OutputTokens = max(usage.OutputTokens, deliveredTokens)
	} else if c.Request.Context().Err() != nil {
		// Claude reports the input first and the final output count last.
		usage.OutputTokens = max(usage.OutputTokens, deliveredTokens)
	}
	usage.TotalTokens = usage.InputTokens + usage.OutputTokens + usage.CacheCreationInputTokens + usage.CacheReadInputTokens
	return &usage
}

func extractChatUsageFromSSE(body []byte, requestModel string) *chatUsageMetrics {
	scanner := bufio.NewScanner(bytes.NewReader(body))
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)

	var usage *chatUsageMetrics
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "" || data == "[DONE]" {
			continue
		}
		if parsed := extractChatUsageFromJSON([]byte(data), requestModel); parsed != nil {
			usage = parsed
		}
	}
	return usage
}

func finalizeChatErrorLog(reqLogManager *requestlog.Manager, requestLogID string, startTime time.Time, firstTokenBase time.Time, requestModel string, upstream *config.UpstreamConfig, statusCode int, errMsg string, firstTokenTime *time.Time, usage *chatUsageMetrics) {
	if reqLogManager == nil || requestLogID == "" {
		return
	}
	completeTime := time.Now()
	durationBase := firstTokenBase
	if durationBase.IsZero() {
		durationBase = startTime
	}
	record := &requestlog.RequestLog{
		Status:               requestlog.StatusError,
		CompleteTime:         completeTime,
		DurationMs:           durationMsFromStart(durationBase, completeTime),
		FirstTokenTime:       firstTokenTime,
		FirstTokenDurationMs: firstTokenDurationFromStart(durationBase, firstTokenTime),
		Model:                requestModel,
		Endpoint:             "/v1/chat/completions",
		HTTPStatus:           statusCode,
		Error:                errMsg,
	}
	applyChatUsage(record, requestModel, upstream, usage)
	if upstream != nil {
		record.Type = upstream.ServiceType
		record.ProviderName = upstream.Name
		record.ChannelID = upstream.Index
		record.ChannelName = upstream.Name
	}
	_ = reqLogManager.Update(requestLogID, record)
}

func respondChatExecutionError(
	c *gin.Context,
	cfgManager *config.ConfigManager,
	reqLogManager *requestlog.Manager,
	requestLogID string,
	err error,
) {
	respondChatExecutionErrorWithFallback(c, cfgManager, reqLogManager, requestLogID, err, http.StatusInternalServerError)
}

func respondChatExecutionErrorWithFallback(
	c *gin.Context,
	cfgManager *config.ConfigManager,
	reqLogManager *requestlog.Manager,
	requestLogID string,
	err error,
	fallbackStatus int,
) {
	statusCode := fallbackStatus
	body := []byte(errStringOrDefault(err, "chat request failed"))

	if ce, ok := err.(*chatExecuteError); ok {
		if ce.StatusCode > 0 {
			statusCode = ce.StatusCode
		}
		if len(ce.Body) > 0 {
			body = ce.Body
		}
	}

	if shouldSanitizeUpstreamError(c) {
		WriteUpstreamErrorWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, statusCode, body)
		return
	}

	var errObj map[string]interface{}
	if json.Unmarshal(body, &errObj) == nil {
		SaveErrorDebugLog(c, cfgManager, reqLogManager, requestLogID, statusCode, body)
		writeUpstreamErrorResponse(c, statusCode, body)
		return
	}

	WriteJSONWithOptionalDebugLog(c, cfgManager, reqLogManager, requestLogID, statusCode, gin.H{"error": string(body)})
}

// chatErrorUsage returns the usage to charge for a request that ended in err, or nil.
func chatErrorUsage(err error) *chatUsageMetrics {
	var ce *chatExecuteError
	if errors.As(err, &ce) && ce != nil {
		return ce.Usage
	}
	return nil
}

func extractChatStatus(err error) int {
	if ce, ok := err.(*chatExecuteError); ok && ce.StatusCode > 0 {
		return ce.StatusCode
	}
	if errors.Is(err, scheduler.ErrNoAllowedChannels) {
		return http.StatusForbidden
	}
	return http.StatusInternalServerError
}

func errStringOrDefault(err error, fallback string) string {
	if err == nil {
		return fallback
	}
	msg := strings.TrimSpace(err.Error())
	if msg == "" {
		return fallback
	}
	return msg
}

func joinClaudeMessagesURL(baseURL string) string {
	base := strings.TrimSuffix(baseURL, "/")
	versionPattern := regexp.MustCompile(`/v\d+[a-z]*$`)
	if versionPattern.MatchString(base) {
		return base + "/messages"
	}
	return base + "/v1/messages"
}

func joinOpenAIChatCompletionsURL(baseURL string) string {
	base := strings.TrimSuffix(baseURL, "/")
	versionPattern := regexp.MustCompile(`/v\d+[a-z]*$`)
	if versionPattern.MatchString(base) {
		return base + "/chat/completions"
	}
	return base + "/v1/chat/completions"
}

const maxChatReasoningEffort = 32

func extractChatReasoningEffort(req *types.ChatCompletionsRequest, bodyBytes []byte) string {
	effort := ""
	if req != nil {
		effort = req.ReasoningEffort
	}
	if strings.TrimSpace(effort) == "" && len(bodyBytes) > 0 {
		effort = gjson.GetBytes(bodyBytes, "reasoning.effort").String()
	}
	effort = strings.ToLower(strings.TrimSpace(effort))
	if len(effort) > maxChatReasoningEffort {
		return effort[:maxChatReasoningEffort]
	}
	return effort
}

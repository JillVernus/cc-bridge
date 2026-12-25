package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/continuethinking"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/pricing"
	"github.com/JillVernus/cc-bridge/internal/providers"
	"github.com/JillVernus/cc-bridge/internal/quota"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/types"
	"github.com/JillVernus/cc-bridge/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// ctRequestContext is the request-scoped state a continue-thinking continuation
// round needs to rebuild and send one upstream request. It is captured by the
// opener closure passed into FoldStream.
type ctRequestContext struct {
	c            *gin.Context
	cfgManager   *config.ConfigManager
	upstream     *config.UpstreamConfig
	envCfg       *config.EnvConfig
	responsesReq types.ResponsesRequest
	// provider is the Responses provider used for API-key ("responses" serviceType)
	// continuation rounds (URL/header rebuild). nil for the OAuth path.
	provider *providers.ResponsesProvider
	// apiKey is the round-1 API key that succeeded; reused for all continuation
	// rounds of an API-key "responses" channel. Empty for the OAuth path.
	apiKey string
}

// maybeContinueThinkingOpener returns a RoundOpener for the given channel, or
// nil when continue-thinking is disabled, the channel is not a native Responses
// service type, or rebuild context is missing. This is the single gate;
// handleResponsesSuccess only folds when the returned opener is non-nil.
//
// Two opener paths exist, selected by serviceType:
//   - "openai-oauth" (Codex OAuth): rebuilds via buildCodexOAuthRequest with
//     preserveEncryptedReasoning=true, because the OAuth sanitizer would
//     otherwise strip the replayed encrypted reasoning the fold depends on.
//   - "responses" (API key): rebuilds directly with Authorization: Bearer,
//     preserving the replayed encrypted reasoning (no sanitizer runs on this
//     path). This is the path that hits the 516 reasoning-token cap when using
//     Codex through an API-key Responses endpoint.
func maybeContinueThinkingOpener(
	upstream *config.UpstreamConfig,
	ctCtx *ctRequestContext,
) continuethinking.RoundOpener {
	if upstream == nil || !upstream.ContinueThinkingEnabled {
		return nil
	}
	if ctCtx == nil {
		return nil
	}
	switch strings.ToLower(strings.TrimSpace(upstream.ServiceType)) {
	case "openai-oauth":
		return openCodexOAuthContinueRound(ctCtx)
	case "responses":
		if ctCtx.provider == nil || ctCtx.apiKey == "" {
			return nil
		}
		return openAPIKeyResponsesContinueRound(ctCtx)
	default:
		return nil
	}
}

// openCodexOAuthContinueRound rebuilds a continuation round for a Codex OAuth
// channel, preserving replayed encrypted reasoning, and sends it.
func openCodexOAuthContinueRound(ctCtx *ctRequestContext) continuethinking.RoundOpener {
	return func(ctx context.Context, payload map[string]any) (*http.Response, error) {
		bodyBytes, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}

		// Re-resolve a valid access token per continuation round (tokens may
		// refresh between rounds).
		accessToken, accountID, _, tokenErr := codexTokenManager.GetValidToken(ctCtx.upstream.OAuthTokens)
		if tokenErr != nil {
			return nil, tokenErr
		}

		req, _, reqErr := buildCodexOAuthRequest(
			ctCtx.c, ctCtx.cfgManager, ctCtx.upstream, bodyBytes, ctCtx.responsesReq,
			accessToken, accountID, true, true, // preserveEncryptedReasoning=true
		)
		if reqErr != nil {
			return nil, reqErr
		}
		return sendResponsesRequest(req, ctCtx.upstream, ctCtx.envCfg, ctCtx.responsesReq.Stream)
	}
}

// openAPIKeyResponsesContinueRound rebuilds a continuation round for an API-key
// "responses" channel: same target URL + Authorization: Bearer as round 1, with
// the fold payload (which carries the replayed encrypted reasoning) as the body.
// No sanitizer runs on this path, so the encrypted reasoning is preserved.
func openAPIKeyResponsesContinueRound(ctCtx *ctRequestContext) continuethinking.RoundOpener {
	return func(ctx context.Context, payload map[string]any) (*http.Response, error) {
		bodyBytes, err := json.Marshal(payload)
		if err != nil {
			return nil, err
		}

		stream := false
		if s, ok := payload["stream"].(bool); ok {
			stream = s
		}
		model := ""
		if m, ok := payload["model"].(string); ok {
			model = m
		}

		targetURL := ctCtx.provider.BuildTargetURL(ctCtx.upstream, model, stream)
		req, err := http.NewRequest("POST", targetURL, bytes.NewReader(bodyBytes))
		if err != nil {
			return nil, err
		}

		// Mirror round-1 header handling: transparent proxy headers minus client
		// auth, then the channel's own Authorization: Bearer.
		req.Header = utils.PrepareUpstreamHeaders(ctCtx.c, req.URL.Host)
		req.Header.Del("authorization")
		req.Header.Del("x-api-key")
		req.Header.Del("x-goog-api-key")
		utils.SetAuthenticationHeader(req.Header, ctCtx.apiKey)
		req.Header.Set("Content-Type", "application/json")

		applyResponsesUserAgentPolicy(ctCtx.c, ctCtx.cfgManager, ctCtx.upstream, req)
		ApplyOutboundHeaderPolicy(ctCtx.c, ctCtx.cfgManager, req)

		return sendResponsesRequest(req, ctCtx.upstream, ctCtx.envCfg, stream)
	}
}

// ensureContinueThinkingInclude parses a request body, forces the
// `reasoning.encrypted_content` include flag into it, and returns the re-serialized
// bytes. Used on round 1 so the truncation round carries replayable encrypted
// reasoning. Falls back to the original bytes on any parse/marshal error.
func ensureContinueThinkingInclude(bodyBytes []byte) []byte {
	var reqMap map[string]any
	if err := json.Unmarshal(bodyBytes, &reqMap); err != nil || reqMap == nil {
		return bodyBytes
	}
	if !utils.EnsureResponsesEncryptedReasoningInclude(reqMap) {
		return bodyBytes // already present
	}
	out, err := json.Marshal(reqMap)
	if err != nil {
		return bodyBytes
	}
	return out
}

// continueThinkingApplies reports whether the fold should run for this upstream.
// It gates on the native Responses service types (no Chat→Responses conversion
// is involved — the fold operates on native Responses SSE).
func continueThinkingApplies(upstream *config.UpstreamConfig) bool {
	if upstream == nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(upstream.ServiceType)) {
	case "responses", "openai-oauth":
		return true
	default:
		return false
	}
}

// runContinueThinkingFold drives the continue-thinking fold for one client
// request. It consumes the round-1 upstream response body, writes the folded
// downstream SSE stream to the client, and finalizes a request log entry per
// upstream round (round 1 = the existing client-request log; continuation
// rounds = new pending logs marked with FailoverInfo), satisfying the
// "N rounds folded -> N log entries" requirement.
func runContinueThinkingFold(
	c *gin.Context,
	resp *http.Response,
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	originalReq *types.ResponsesRequest,
	originalRequestJSON []byte,
	reqLogManager *requestlog.Manager,
	requestLogID string,
	usageManager *quota.UsageManager,
	upstream *config.UpstreamConfig,
	logChannelIndex int,
	logChannelName string,
	isFastMode bool,
	effectiveServiceTier string,
	serviceTierOverridden bool,
	startTime time.Time,
	round1RequestSentAt time.Time,
	opener continuethinking.RoundOpener,
) {
	flusher, _ := c.Writer.(http.Flusher)
	c.Status(resp.StatusCode)

	// Parse the client request body into a map for continuation-round rebuilds.
	var baseBody map[string]any
	if err := json.Unmarshal(originalRequestJSON, &baseBody); err != nil || baseBody == nil {
		baseBody = map[string]any{}
	}
	if _, ok := baseBody["model"].(string); !ok && originalReq != nil {
		baseBody["model"] = originalReq.Model
	}
	origInput, _ := baseBody["input"].([]any)

	channelName := strings.TrimSpace(logChannelName)
	if channelName == "" {
		channelName = strings.TrimSpace(upstream.Name)
	}
	channelIndex := logChannelIndex
	if channelIndex < 0 {
		channelIndex = upstream.Index
	}
	debugLogEnabled := cfgManager.GetDebugLogConfig().Enabled

	// Resolve the original request's client identity once from the pre-created
	// round-1 log row so continuation rounds (Add path) are attributed to the
	// same client as the original request.
	client := clientAttributionFromLog(reqLogManager, requestLogID)
	pendingRoundLogIDs := make(map[int]string)

	// Round-1 upstream request body for the per-round debug trace: prefer the
	// body captured in the gin context (set by the debug middleware), else fall
	// back to the original client request JSON.
	round1ReqBody := originalRequestJSON
	if rb, ok := c.Get(ContextKeyDebugRequestBody); ok {
		if b, ok := rb.([]byte); ok && len(b) > 0 {
			round1ReqBody = b
		}
	}
	if client.reasoningEffort == "" {
		client.reasoningEffort = utils.ExtractResponsesReasoningEffort(round1ReqBody, c.GetHeader("X-Codex-Turn-Metadata"))
	}

	deps := continuethinking.Deps{
		Round1Body:          resp.Body,
		Round1StatusCode:    resp.StatusCode,
		Round1Headers:       resp.Header,
		Round1RequestBody:   round1ReqBody,
		Round1RequestSentAt: round1RequestSentAt,
		BaseBody:            baseBody,
		OrigInput:           origInput,
		OpenRound:           opener,
		OnRoundStart: func(round int, requestBody []byte, sentAt time.Time) string {
			if reqLogManager == nil || requestLogID == "" {
				return ""
			}
			id := createContinueThinkingPendingRoundLog(
				reqLogManager, round, requestBody, sentAt, upstream, originalReq,
				channelIndex, channelName, effectiveServiceTier, serviceTierOverridden, "sse", client,
			)
			if id != "" {
				pendingRoundLogIDs[round] = id
			}
			return id
		},
		OnRoundOpenFailed: func(round int, roundLogID string, sentAt time.Time, statusCode int, err error) {
			if reqLogManager == nil || roundLogID == "" {
				return
			}
			markContinueThinkingPendingRoundError(
				reqLogManager, roundLogID, round, sentAt, statusCode, err, upstream,
				originalReq, channelIndex, channelName, effectiveServiceTier, serviceTierOverridden, "sse",
			)
		},
		OnRoundUsage: func(round int, u continuethinking.RoundUsage) {
			if reqLogManager == nil || requestLogID == "" {
				return
			}
			roundLogID := requestLogID
			if round > 1 {
				roundLogID = pendingRoundLogIDs[round]
			}
			roundLogID = finalizeContinueThinkingRoundLog(
				reqLogManager, roundLogID, round, u, upstream, originalReq,
				channelIndex, channelName, isFastMode, effectiveServiceTier, serviceTierOverridden, startTime, "sse", client,
			)
			if debugLogEnabled && roundLogID != "" && !(round == 1 && roundLogID == requestLogID) {
				saveContinueThinkingRoundDebug(reqLogManager, cfgManager, c, roundLogID, u.Trace)
			}
			if u.Status == requestlog.StatusCompleted {
				trackResponsesUsage(usageManager, upstream, modelOf(originalReq), 0)
			}
		},
		Log: func(format string, args ...any) {
			if envCfg != nil && envCfg.ShouldLog("info") {
				log.Printf(format, args...)
			}
		},
	}

	out := continuethinking.FoldStream(c.Request.Context(), deps)
	var written bytes.Buffer
	if err := writeFoldedSSEFrames(c, out, flusher, &written); err != nil {
		if envCfg != nil && envCfg.ShouldLog("warn") {
			log.Printf("⚠️ continue-thinking: downstream write error: %v", err)
		}
		if reqLogManager != nil && requestLogID != "" {
			status, httpStatus, errMsg := classifyStreamingRequestLogOutcome(resp.StatusCode, c.Request.Context().Err(), err)
			// The row already holds what the rounds cost, and Update writes every column, so only
			// the outcome changes. A client that hangs up here still pays for the answer.
			if row, getErr := reqLogManager.GetByID(requestLogID); getErr != nil || row == nil {
				log.Printf("⚠️ continue-thinking: failed to load request log %s: %v", requestLogID, getErr)
			} else {
				row.Status, row.HTTPStatus, row.Error = status, httpStatus, errMsg
				if updateErr := reqLogManager.Update(requestLogID, row); updateErr != nil {
					log.Printf("⚠️ continue-thinking: failed to record the disconnect on request log %s: %v", requestLogID, updateErr)
				}
			}
		}
	}
	if debugLogEnabled && reqLogManager != nil && requestLogID != "" {
		SaveDebugLog(c, cfgManager, reqLogManager, requestLogID, resp.StatusCode, resp.Header, written.Bytes())
	}
}

func writeFoldedSSEFrames(c *gin.Context, out []byte, flusher http.Flusher, capture *bytes.Buffer) error {
	for len(out) > 0 {
		frameEnd := bytes.Index(out, []byte("\n\n"))
		if frameEnd < 0 {
			if err := writeFoldedSSEChunk(c, out, capture); err != nil {
				return err
			}
			if flusher != nil {
				flusher.Flush()
			}
			return nil
		}

		frame := out[:frameEnd+2]
		if err := writeFoldedSSEChunk(c, frame, capture); err != nil {
			return err
		}
		if flusher != nil {
			flusher.Flush()
		}
		out = out[frameEnd+2:]
	}
	return nil
}

func writeFoldedSSEChunk(c *gin.Context, chunk []byte, capture *bytes.Buffer) error {
	wire := []byte(sanitizeSSEErrors(shouldSanitizeUpstreamError(c), string(chunk)))
	n, err := c.Writer.Write(wire)
	if capture != nil {
		if n == len(wire) {
			capture.Write(chunk) // the log keeps the upstream's own wording
		} else if n > 0 {
			capture.Write(wire[:n])
		}
	}
	if err != nil {
		return err
	}
	if n != len(wire) {
		return io.ErrShortWrite
	}
	return nil
}

// clientAttribution carries the original request's client identity so every
// continue-thinking log row (including Add-path rows: WebSocket turns and SSE
// continuation rounds) records the same ClientID/SessionID/APIKeyID as the
// original request. The main log is the source of truth for per-client request
// counts and cost, so attribution must never be dropped on the fold path.
type clientAttribution struct {
	clientID        string
	sessionID       string
	apiKeyID        *int64
	reasoningEffort string
}

// clientAttributionFromLog reads the client identity off an already-created
// request-log row (the SSE path pre-creates the round-1 row with attribution via
// responses.go). Used so SSE continuation rounds (Add path) inherit the same
// client identity as the original request. Returns zero-value attribution when
// the row cannot be read.
func clientAttributionFromLog(reqLogManager *requestlog.Manager, requestLogID string) clientAttribution {
	if reqLogManager == nil || requestLogID == "" {
		return clientAttribution{}
	}
	row, err := reqLogManager.GetByID(requestLogID)
	if err != nil || row == nil {
		return clientAttribution{}
	}
	return clientAttribution{
		clientID:        row.ClientID,
		sessionID:       row.SessionID,
		apiKeyID:        row.APIKeyID,
		reasoningEffort: row.ReasoningEffort,
	}
}

// clientAttributionFromFrame parses the client identity from a `response.create`
// frame plus the gin request context, mirroring observeClientMessage on the raw
// WebSocket proxy path (prompt_cache_key -> codex/sessionID; else the
// conversation id from headers; apiKeyID from the auth middleware context). The
// WebSocket fold has no pre-created log row, so it derives attribution here to
// keep every folded row attributed to the original client.
func clientAttributionFromFrame(c *gin.Context, createFrame []byte) clientAttribution {
	var attr clientAttribution
	var header http.Header
	if c != nil && c.Request != nil {
		header = c.Request.Header
		if id, exists := c.Get(middleware.ContextKeyAPIKeyID); exists {
			if idVal, ok := id.(int64); ok {
				attr.apiKeyID = &idVal
			}
		}
	}
	attr.reasoningEffort = utils.ExtractResponsesReasoningEffort(createFrame, "")

	promptCacheKey := strings.TrimSpace(gjson.GetBytes(createFrame, "prompt_cache_key").String())
	if promptCacheKey != "" {
		attr.clientID = "codex"
		attr.sessionID = promptCacheKey
		return attr
	}
	compoundUserID := extractConversationIDFromHeaders(header, createFrame)
	attr.clientID, attr.sessionID = parseClaudeCodeUserID(compoundUserID)
	return attr
}

func createContinueThinkingPendingRoundLog(
	reqLogManager *requestlog.Manager,
	round int,
	requestBody []byte,
	sentAt time.Time,
	upstream *config.UpstreamConfig,
	originalReq *types.ResponsesRequest,
	logChannelIndex int,
	logChannelName string,
	effectiveServiceTier string,
	serviceTierOverridden bool,
	transport string,
	client clientAttribution,
) string {
	if reqLogManager == nil || sentAt.IsZero() {
		return ""
	}

	model := modelOf(originalReq)
	if model == "" {
		model = strings.TrimSpace(gjson.GetBytes(requestBody, "model").String())
	}

	providerType := ""
	providerName := ""
	if upstream != nil {
		providerType = upstream.ServiceType
		providerName = upstream.Name
	}

	reasoningEffort := client.reasoningEffort
	if reasoningEffort == "" {
		reasoningEffort = utils.ExtractResponsesReasoningEffort(requestBody, "")
	}

	record := &requestlog.RequestLog{
		Status:          requestlog.StatusPending,
		InitialTime:     sentAt,
		Type:            providerType,
		ProviderName:    providerName,
		Model:           model,
		ReasoningEffort: reasoningEffort,
		Stream:          true,
		Transport:       transport,
		ChannelID:       logChannelIndex,
		ChannelName:     logChannelName,
		Endpoint:        "/v1/responses",
		FailoverInfo:    "continue_thinking round " + itoaInt(round),
		ClientID:        client.clientID,
		SessionID:       client.sessionID,
		APIKeyID:        client.apiKeyID,
	}
	applyResponsesServiceTierMetadata(record, effectiveServiceTier, serviceTierOverridden)
	if err := reqLogManager.Add(record); err != nil {
		log.Printf("⚠️ continue-thinking round-%d pending log create failed: %v", round, err)
		return ""
	}
	return record.ID
}

func markContinueThinkingPendingRoundError(
	reqLogManager *requestlog.Manager,
	requestLogID string,
	round int,
	sentAt time.Time,
	statusCode int,
	err error,
	upstream *config.UpstreamConfig,
	originalReq *types.ResponsesRequest,
	logChannelIndex int,
	logChannelName string,
	effectiveServiceTier string,
	serviceTierOverridden bool,
	transport string,
) {
	if reqLogManager == nil || requestLogID == "" {
		return
	}
	if statusCode <= 0 {
		statusCode = http.StatusBadGateway
	}
	completeTime := time.Now()
	durationMs := completeTime.Sub(sentAt).Milliseconds()
	if durationMs < 0 {
		durationMs = 0
	}

	providerType := ""
	providerName := ""
	if upstream != nil {
		providerType = upstream.ServiceType
		providerName = upstream.Name
	}

	errMsg := errStringOrDefault(err, "continue-thinking continuation round failed to open")
	record := &requestlog.RequestLog{
		Status:        requestlog.StatusError,
		CompleteTime:  completeTime,
		DurationMs:    durationMs,
		Type:          providerType,
		ProviderName:  providerName,
		Model:         modelOf(originalReq),
		HTTPStatus:    statusCode,
		Stream:        true,
		Transport:     transport,
		ChannelID:     logChannelIndex,
		ChannelName:   logChannelName,
		Error:         errMsg,
		UpstreamError: errMsg,
		FailoverInfo:  "continue_thinking round " + itoaInt(round),
	}
	applyResponsesServiceTierMetadata(record, effectiveServiceTier, serviceTierOverridden)
	if updateErr := reqLogManager.Update(requestLogID, record); updateErr != nil {
		log.Printf("⚠️ continue-thinking round-%d pending log error update failed: %v", round, updateErr)
	}
}

// finalizeContinueThinkingRoundLog writes/finalizes one request log entry for a
// continue-thinking round. If requestLogID is provided, the existing pending row
// is finalized in place; otherwise a new completed row is appended.
func finalizeContinueThinkingRoundLog(
	reqLogManager *requestlog.Manager,
	requestLogID string,
	round int,
	u continuethinking.RoundUsage,
	upstream *config.UpstreamConfig,
	originalReq *types.ResponsesRequest,
	logChannelIndex int,
	logChannelName string,
	isFastMode bool,
	effectiveServiceTier string,
	serviceTierOverridden bool,
	startTime time.Time,
	transport string,
	client clientAttribution,
) string {
	completeTime := time.Now()
	tokens := utils.NormalizeOpenAIInputTokens(u.InputTokens, u.CachedTokens, u.CacheWriteTokens, u.ResponseModel, modelOf(originalReq))
	costBreakdown := computeContinueThinkingCost(upstream, originalReq, u, tokens, effectiveServiceTier)

	// Per-round timing: TTFT = first upstream payload − request dispatch;
	// duration = request dispatch → round complete. Round 1's dispatch base is
	// the client request start; continuation rounds carry their own dispatch
	// stamp. All three timing fields are populated for every round.
	var firstTokenTime *time.Time
	var firstTokenDurationMs int64
	var durationMs int64
	if !u.FirstEventAt.IsZero() {
		ft := u.FirstEventAt
		firstTokenTime = &ft
		base := u.RequestSentAt
		if base.IsZero() {
			base = startTime
		}
		firstTokenDurationMs = ft.Sub(base).Milliseconds()
		if firstTokenDurationMs < 0 {
			firstTokenDurationMs = 0
		}
	}
	durationBase := u.RequestSentAt
	if durationBase.IsZero() {
		durationBase = startTime
	}
	if !u.RoundCompleteAt.IsZero() {
		durationMs = u.RoundCompleteAt.Sub(durationBase).Milliseconds()
	} else {
		durationMs = completeTime.Sub(durationBase).Milliseconds()
	}
	if durationMs < 0 {
		durationMs = 0
	}

	failoverInfo := continueThinkingLogMarker(round, u.ContinueThinkingRole)
	if failoverInfo == "" && round > 1 {
		failoverInfo = "continue_thinking round " + itoaInt(round)
	}

	reasoningEffort := client.reasoningEffort
	if reasoningEffort == "" {
		reasoningEffort = u.Trace.ReasoningEffort
	}

	record := &requestlog.RequestLog{
		Status:                   orLogStatus(u.Status, requestlog.StatusCompleted),
		CompleteTime:             completeTime,
		DurationMs:               durationMs,
		FirstTokenTime:           firstTokenTime,
		FirstTokenDurationMs:     firstTokenDurationMs,
		Type:                     upstream.ServiceType,
		ProviderName:             upstream.Name,
		Model:                    modelOf(originalReq),
		ResponseModel:            u.ResponseModel,
		HTTPStatus:               u.HTTPStatus,
		ReasoningEffort:          reasoningEffort,
		Transport:                transport,
		Stream:                   true,
		ChannelID:                logChannelIndex,
		ChannelName:              logChannelName,
		Endpoint:                 "/v1/responses",
		InputTokens:              tokens.InputTokens,
		OutputTokens:             u.OutputTokens,
		CacheCreationInputTokens: tokens.CacheCreationInputTokens,
		CacheReadInputTokens:     tokens.CacheReadInputTokens,
		FailoverInfo:             failoverInfo,
	}
	if costBreakdown != nil {
		record.Price = costBreakdown.TotalCost
		record.InputCost = costBreakdown.InputCost
		record.OutputCost = costBreakdown.OutputCost
		record.CacheCreationCost = costBreakdown.CacheCreationCost
		record.CacheReadCost = costBreakdown.CacheReadCost
	}
	applyResponsesServiceTierMetadata(record, effectiveServiceTier, serviceTierOverridden)

	// Existing row (round 1 client request, or a pre-created continuation row):
	// finalize it in place. Otherwise append a completed row.
	if requestLogID != "" {
		if err := reqLogManager.Update(requestLogID, record); err != nil {
			log.Printf("⚠️ continue-thinking round-%d log update failed: %v", round, err)
			return ""
		}
		return requestLogID
	}

	// New log entry. Continuation rounds (round > 1) are marked via FailoverInfo
	// so folded rounds are distinguishable in the main log.
	// Row start time: round 1 (e.g. a WebSocket turn with no pre-created row) begins
	// at the client request start; continuation rounds begin when that round was
	// dispatched upstream. Falling back to completeTime keeps the row well-formed if
	// no dispatch stamp is available.
	initialTime := u.RequestSentAt
	if round == 1 {
		initialTime = startTime
	}
	if initialTime.IsZero() {
		initialTime = completeTime
	}
	pending := &requestlog.RequestLog{
		Status:                   record.Status,
		InitialTime:              initialTime,
		CompleteTime:             completeTime,
		DurationMs:               record.DurationMs,
		FirstTokenTime:           record.FirstTokenTime,
		FirstTokenDurationMs:     record.FirstTokenDurationMs,
		Type:                     record.Type,
		ProviderName:             record.ProviderName,
		Model:                    record.Model,
		ResponseModel:            record.ResponseModel,
		HTTPStatus:               record.HTTPStatus,
		ReasoningEffort:          record.ReasoningEffort,
		Stream:                   true,
		Transport:                transport,
		ChannelID:                record.ChannelID,
		ChannelName:              record.ChannelName,
		Endpoint:                 "/v1/responses",
		InputTokens:              record.InputTokens,
		OutputTokens:             record.OutputTokens,
		CacheCreationInputTokens: record.CacheCreationInputTokens,
		CacheReadInputTokens:     record.CacheReadInputTokens,
		Price:                    record.Price,
		InputCost:                record.InputCost,
		OutputCost:               record.OutputCost,
		CacheCreationCost:        record.CacheCreationCost,
		CacheReadCost:            record.CacheReadCost,
		FailoverInfo:             failoverInfo,
		// Carry the original request's client identity so Add-path rows (WS turns
		// and SSE continuation rounds) are attributed to the same client as the
		// original request. The main log aggregates request count and cost per
		// client, so every original metric must be recorded regardless of whether
		// continue-thinking is enabled.
		ClientID:  client.clientID,
		SessionID: client.sessionID,
		APIKeyID:  client.apiKeyID,
	}
	applyResponsesServiceTierMetadata(pending, effectiveServiceTier, serviceTierOverridden)
	if err := reqLogManager.Add(pending); err != nil {
		log.Printf("⚠️ continue-thinking round-%d log create failed: %v", round, err)
		return ""
	}
	return pending.ID
}

func continueThinkingLogMarker(round int, role string) string {
	switch role {
	case "hold":
		return "continue_thinking hold round " + itoaInt(round)
	case "folded_return":
		return "continue_thinking folded_return round " + itoaInt(round)
	default:
		return ""
	}
}

// saveContinueThinkingRoundDebug persists a per-round debug log entry (request
// body + raw response bytes) for a folded continue-thinking round. Mirrors
// SaveDebugLog but sources the bodies from the fold's per-round trace rather
// than the gin context (continuation rounds are built inside the fold). Request
// method/path/headers come from the client's gin context so every folded row
// carries request headers (matching non-fold rows); response headers come from
// the round trace, falling back to a WebSocket-appropriate default when the
// transport has no per-round HTTP response headers.
func saveContinueThinkingRoundDebug(
	reqLogManager *requestlog.Manager,
	cfgManager *config.ConfigManager,
	c *gin.Context,
	roundLogID string,
	trace continuethinking.RoundTrace,
) {
	if reqLogManager == nil || roundLogID == "" {
		return
	}
	maxBodySize := 1024 * 1024
	if cfgManager != nil {
		debugCfg := cfgManager.GetDebugLogConfig()
		maxBodySize = debugCfg.GetMaxBodySize()
	}

	// Request method/path/headers from the client request context so every folded
	// row records request headers just like non-fold rows.
	requestMethod := ""
	requestPath := "/v1/responses"
	requestHeaders := map[string]string{}
	if c != nil && c.Request != nil {
		requestMethod = c.Request.Method
		if c.Request.URL != nil {
			requestPath = c.Request.URL.Path
		}
		requestHeaders = requestlog.HttpHeadersToMap(c.Request.Header)
	}

	// Response headers: use the round's upstream response headers when present
	// (SSE); WebSocket rounds have no per-round HTTP response, so fall back to the
	// same synthetic header the raw WebSocket proxy records.
	responseHeaders := requestlog.HttpHeadersToMap(trace.ResponseHeaders)
	if len(responseHeaders) == 0 {
		responseHeaders = map[string]string{"Content-Type": "application/jsonl"}
	}

	entry := &requestlog.DebugLogEntry{
		RequestID:        roundLogID,
		RequestMethod:    requestMethod,
		RequestPath:      requestPath,
		RequestHeaders:   requestHeaders,
		RequestBodySize:  len(trace.RequestBody),
		ResponseStatus:   trace.ResponseStatus,
		ResponseHeaders:  responseHeaders,
		ResponseBodySize: len(trace.ResponseBody),
	}
	if maxBodySize > 0 && len(trace.RequestBody) > maxBodySize {
		entry.RequestBody = string(trace.RequestBody[:maxBodySize]) + "\n... [truncated]"
	} else {
		entry.RequestBody = string(trace.RequestBody)
	}
	if maxBodySize > 0 && len(trace.ResponseBody) > maxBodySize {
		entry.ResponseBody = string(trace.ResponseBody[:maxBodySize]) + "\n... [truncated]"
	} else {
		entry.ResponseBody = string(trace.ResponseBody)
	}
	go func() {
		if err := reqLogManager.AddDebugLog(entry); err != nil {
			log.Printf("⚠️ continue-thinking: failed to save round debug log: %v", err)
		}
	}()
}

// computeContinueThinkingCost mirrors the pricing logic in handleResponsesSuccess:
// use the configured billing model. Returns nil when no pricing manager is available.
func computeContinueThinkingCost(
	upstream *config.UpstreamConfig,
	originalReq *types.ResponsesRequest,
	u continuethinking.RoundUsage,
	tokens utils.OpenAIInputTokenBreakdown,
	serviceTier string,
) *pricing.CostBreakdown {
	pm := pricing.GetManager()
	if pm == nil {
		return nil
	}
	pricingModel := pm.SelectModel(modelOf(originalReq), u.ResponseModel)
	if pricingModel == "" {
		return nil
	}
	var multipliers *pricing.PriceMultipliers
	if channelMult := upstream.GetPriceMultipliers(pricingModel); channelMult != nil {
		multipliers = &pricing.PriceMultipliers{
			InputMultiplier:         channelMult.GetEffectiveMultiplier("input"),
			OutputMultiplier:        channelMult.GetEffectiveMultiplier("output"),
			CacheCreationMultiplier: channelMult.GetEffectiveMultiplier("cacheCreation"),
			CacheReadMultiplier:     channelMult.GetEffectiveMultiplier("cacheRead"),
		}
	}
	b := pm.CalculateCostForServiceTier(pricingModel, tokens.InputTokens, u.OutputTokens, tokens.CacheCreationInputTokens, tokens.CacheReadInputTokens, multipliers, billingServiceTier(upstream, serviceTier))
	return &b
}

func modelOf(req *types.ResponsesRequest) string {
	if req == nil {
		return ""
	}
	return req.Model
}

func orLogStatus(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func itoaInt(i int) string {
	if i == 0 {
		return "0"
	}
	neg := i < 0
	if neg {
		i = -i
	}
	var buf [20]byte
	pos := len(buf)
	for i > 0 {
		pos--
		buf[pos] = byte('0' + i%10)
		i /= 10
	}
	if neg {
		pos--
		buf[pos] = '-'
	}
	return string(buf[pos:])
}

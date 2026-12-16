package forwardproxy

import (
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/JillVernus/cc-bridge/internal/pricing"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/utils"
	"github.com/tidwall/gjson"
)

type interceptedRequestKind struct {
	logType            string
	streamServiceType  string
	firstTokenProtocol utils.FirstTokenProtocol
}

var geminiModelPathPattern = regexp.MustCompile(`/models/([^/:]+)`)

// forwardProxyChannelName labels captured traffic in the request log's channel column.
// It is display only — ChannelUID ("subscription:forward-proxy") is the stable identifier
// the admin UI keys off, so this string can change without breaking row classification.
// It is persisted per row, so a change applies to new rows only.
const forwardProxyChannelName = "Forward Proxied"

// forwardProxyLogType is the logType detectInterceptedRequestKind falls back to when a path
// matches no known AI protocol. isAIEndpoint keys the capture decision off this sentinel, so
// the gate and the classifier cannot drift apart.
const forwardProxyLogType = "forward-proxy"

// forwardProxyChannelUID is the stable identifier the admin UI keys off to classify a row as
// forward-proxied traffic. Unlike forwardProxyChannelName it must not change.
//
// Defined in requestlog because the by-provider aggregates there match on it too, and a second
// copy of the literal is a second thing to keep in step.
const forwardProxyChannelUID = requestlog.ForwardProxyChannelUID

// The subscriptions this proxy relays, named by vendor and plan rather than by the host the
// traffic was addressed to. Both ChatGPT accounts reach the same domain, so the domain cannot
// tell them apart — and it is the subscription, not the host, that the summary card totals.
const (
	// "Official Claude" rather than the plan, which this traffic never names: the OAuth bearer is
	// opaque and the unified headers report utilization without limits, so pro/max/team is only
	// readable from a profile call the proxy may never see. Short enough to leave the column room.
	anthropicSubscriptionChannelName = "Official Claude"
	chatGPTChannelName               = "ChatGPT"
	// Devin traffic (server.codeium.com) is authenticated by the session token
	// the CLI holds, so — like ChatGPT — the subscription label applies to every
	// request on the chat endpoint, not only to ones whose credential parses.
	devinChannelName = "Devin"
)

// forwardProxyChannelNameForRequest retains the vendor/plan observed at capture time.
// Account identity is stored separately, so current labels can be resolved without rewriting logs.
// This name remains the display/grouping fallback for records without account identity.
func forwardProxyChannelNameForRequest(req *http.Request) string {
	if req == nil {
		return forwardProxyChannelName
	}
	return forwardProxyChannelNameFor(detectInterceptedRequestKind(req.URL.Path).logType, req.Header)
}

// forwardProxyChannelNameFor names the subscription from the traffic's protocol and its
// credential. Traffic that names no subscription — API-key Claude, Gemini, anything unrecognised —
// keeps the bare label rather than claiming one that was never read.
func forwardProxyChannelNameFor(logType string, h http.Header) string {
	if logType == codeiumLogType {
		return devinChannelName
	}
	if logType == "claude" {
		// The credential, not just the path: a /v1/messages call authenticated with an API key is
		// not a subscription, and labelling it one would be a lie the summary card then totals.
		if isAnthropicSubscriptionRequest(h) {
			return anthropicSubscriptionChannelName
		}
		return forwardProxyChannelName
	}

	account, ok := codexAccountFromRequestHeaders(h)
	if !ok {
		return forwardProxyChannelName
	}
	if plan := strings.TrimSpace(account.PlanType); plan != "" {
		return chatGPTChannelName + " (" + plan + ")"
	}
	// An account with no plan claim is still a ChatGPT subscription; it just cannot say which.
	return chatGPTChannelName
}

// subscriptionAccountKey labels attribution only; it never authenticates the request.
func subscriptionAccountKey(req *http.Request, responseHeader http.Header) string {
	if req == nil {
		return ""
	}
	if detectInterceptedRequestKind(req.URL.Path).logType == "claude" {
		if isAnthropicSubscriptionRequest(req.Header) {
			if org := strings.TrimSpace(responseHeader.Get("Anthropic-Organization-Id")); org != "" {
				return "claude:" + org
			}
		}
		return ""
	}
	if account, ok := codexAccountFromRequestHeaders(req.Header); ok {
		return "codex:" + account.AccountID
	}
	return ""
}

func (s *Server) observeSubscriptionIdentity(req *http.Request, h http.Header, pendingID string) {
	key := subscriptionAccountKey(req, h)
	if pendingID != "" && strings.HasPrefix(key, "claude:") && s.requestLogManager != nil {
		if err := s.requestLogManager.SetSubscriptionAccountKey(pendingID, key); err != nil {
			log.Printf("[fwd-proxy] failed to attribute subscription request: %v", err)
		}
	}
}

// anthropicOAuthTokenPrefix is what a Claude Code access token looks like. API keys are `sk-ant-api…`
// and arrive in x-api-key instead, so the prefix distinguishes the two without reading the secret.
const anthropicOAuthTokenPrefix = "sk-ant-oat"

// isAnthropicSubscriptionRequest reports whether Claude traffic is authenticated by a subscription
// rather than by an API key.
//
// Two independent signals, because either alone can be absent: the OAuth access token's prefix,
// and the oauth beta Claude Code negotiates in Anthropic-Beta. Neither is verified here — this
// labels traffic that is being relayed regardless, it authenticates nothing.
func isAnthropicSubscriptionRequest(h http.Header) bool {
	if h == nil {
		return false
	}

	token := strings.TrimSpace(h.Get("Authorization"))
	if idx := strings.IndexByte(token, ' '); idx > 0 {
		token = strings.TrimSpace(token[idx+1:])
	}
	if strings.HasPrefix(strings.ToLower(token), anthropicOAuthTokenPrefix) {
		return true
	}

	for _, beta := range h.Values("Anthropic-Beta") {
		for _, feature := range strings.Split(beta, ",") {
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(feature)), "oauth-") {
				return true
			}
		}
	}
	return false
}

func detectInterceptedRequestKind(path string) interceptedRequestKind {
	lowerPath := strings.ToLower(strings.TrimSpace(path))

	switch {
	case isAnthropicEndpoint(lowerPath):
		return interceptedRequestKind{
			logType:            "claude",
			streamServiceType:  "claude",
			firstTokenProtocol: utils.FirstTokenProtocolClaudeSSE,
		}
	case strings.Contains(lowerPath, "/responses"):
		return interceptedRequestKind{
			logType:            "responses",
			streamServiceType:  "responses",
			firstTokenProtocol: utils.FirstTokenProtocolResponsesSSE,
		}
	case strings.Contains(lowerPath, "/chat/completions"):
		return interceptedRequestKind{
			logType:            "openai",
			streamServiceType:  "openai",
			firstTokenProtocol: utils.FirstTokenProtocolOpenAIChatSSE,
		}
	case isGeminiEndpoint(lowerPath):
		return interceptedRequestKind{
			logType:            "gemini",
			streamServiceType:  "gemini",
			firstTokenProtocol: utils.FirstTokenProtocolGeminiRaw,
		}
	case isCodeiumChatEndpoint(lowerPath):
		// Connect-RPC/protobuf, not SSE — the response is parsed by
		// codeiumStreamParser, so there is no firstTokenProtocol to register.
		return interceptedRequestKind{
			logType: codeiumLogType,
		}
	default:
		return interceptedRequestKind{
			logType: forwardProxyLogType,
		}
	}
}

func isGeminiEndpoint(path string) bool {
	return strings.Contains(path, ":generatecontent") ||
		strings.Contains(path, ":streamgeneratecontent") ||
		strings.Contains(path, "/v1/gemini")
}

// createInterceptedPendingLog builds the pending row. The second return value
// is the decoded Codeium request (nil for other protocols): the chat body is
// decoded exactly once here and the same info feeds the completion record and
// the debug render, so a long conversation is not gunzipped and re-walked
// three more times in a turn.
func createInterceptedPendingLog(
	req *http.Request,
	startTime time.Time,
	providerDisplayName string,
	reqBody []byte,
	originalXInitiator string,
	effectiveXInitiator string,
	hostOnly string,
) (*requestlog.RequestLog, *codeiumRequestInfo) {
	kind := detectInterceptedRequestKind(req.URL.Path)

	var reqInfo *codeiumRequestInfo
	var clientID, sessionID, model, effort string
	var stream bool
	subKey := subscriptionAccountKey(req, nil)

	if kind.logType == codeiumLogType {
		// Account identity, session, model and effort all ride inside the
		// protobuf body — the header-based lookups cannot see them.
		reqInfo = decodeCodeiumRequest(reqBody, req.Header.Get("Content-Encoding"))
		if reqInfo.err != nil {
			log.Printf("[fwd-proxy] codeium request decode failed path=%s wire_bytes=%d messages=%d: %v",
				req.URL.Path, reqInfo.wireBytes, reqInfo.messages, reqInfo.err)
		}
		clientID, sessionID = codeiumClientSession(reqInfo)
		model, stream = reqInfo.model, true
		effort = codeiumModelEffort(reqInfo.model)
		subKey = reqInfo.subscriptionKey()
	} else {
		clientID, sessionID = extractInterceptedClientSession(kind.logType, reqBody)
		model, stream = extractInterceptedRequestMeta(kind.logType, req.URL.Path, reqBody)
		effort = extractInterceptedReasoningEffortWithHeader(kind.logType, reqBody, req.Header.Get("X-Codex-Turn-Metadata"))
	}

	return &requestlog.RequestLog{
		Status:                 requestlog.StatusPending,
		InitialTime:            startTime,
		Type:                   kind.logType,
		ProviderName:           providerDisplayName,
		Model:                  model,
		ReasoningEffort:        effort,
		ServiceTier:            extractInterceptedServiceTier(kind.logType, reqBody),
		Stream:                 stream,
		Endpoint:               req.URL.Path,
		Domain:                 hostOnly,
		ChannelID:              0,
		ChannelUID:             forwardProxyChannelUID,
		ChannelName:            forwardProxyChannelNameForRequest(req),
		SubscriptionAccountKey: subKey,
		ClientID:               clientID,
		SessionID:              sessionID,
		OriginalXInitiator:     strings.TrimSpace(originalXInitiator),
		EffectiveXInitiator:    strings.TrimSpace(effectiveXInitiator),
		CreatedAt:              time.Now(),
	}, reqInfo
}

// createInterceptedCompletionRecord takes the resolved channel label rather than deriving it the
// way the pending log does: the WebSocket transport's frames carry no credentials at all, so its
// tracker resolves the label once from the handshake and hands the same value to every response.
func createInterceptedCompletionRecord(path string, channelName string, usage *utils.StreamUsage, httpStatus int, startTime, endTime time.Time, providerDisplayName string, firstTokenTime *time.Time) *requestlog.RequestLog {
	kind := detectInterceptedRequestKind(path)
	if usage == nil {
		usage = &utils.StreamUsage{}
	}

	status := requestlog.StatusCompleted
	if httpStatus >= 400 {
		status = requestlog.StatusError
	}

	durationMs := endTime.Sub(startTime).Milliseconds()
	var firstTokenDurationMs int64
	if firstTokenTime != nil {
		firstTokenDurationMs = firstTokenTime.Sub(startTime).Milliseconds()
		if firstTokenDurationMs < 0 {
			firstTokenDurationMs = 0
		}
	}

	totalTokens := usage.InputTokens + usage.OutputTokens + usage.CacheCreationInputTokens + usage.CacheReadInputTokens

	var totalCost float64
	var inputCost, outputCost, cacheCreationCost, cacheReadCost float64
	if pm := pricing.GetManager(); pm != nil {
		breakdown := pm.CalculateCostWithBreakdown(
			usage.Model,
			usage.InputTokens,
			usage.OutputTokens,
			usage.CacheCreationInputTokens,
			usage.CacheReadInputTokens,
			nil,
		)
		totalCost = breakdown.TotalCost
		inputCost = breakdown.InputCost
		outputCost = breakdown.OutputCost
		cacheCreationCost = breakdown.CacheCreationCost
		cacheReadCost = breakdown.CacheReadCost
	}

	return &requestlog.RequestLog{
		Status:                   status,
		CompleteTime:             endTime,
		DurationMs:               durationMs,
		FirstTokenTime:           firstTokenTime,
		FirstTokenDurationMs:     firstTokenDurationMs,
		Type:                     kind.logType,
		ProviderName:             providerDisplayName,
		ResponseModel:            usage.Model,
		InputTokens:              usage.InputTokens,
		OutputTokens:             usage.OutputTokens,
		CacheCreationInputTokens: usage.CacheCreationInputTokens,
		CacheReadInputTokens:     usage.CacheReadInputTokens,
		TotalTokens:              totalTokens,
		Price:                    totalCost,
		InputCost:                inputCost,
		OutputCost:               outputCost,
		CacheCreationCost:        cacheCreationCost,
		CacheReadCost:            cacheReadCost,
		HTTPStatus:               httpStatus,
		ChannelUID:               forwardProxyChannelUID,
		ChannelName:              channelName,
	}
}

func (s *Server) finalizeInterceptedCompletionRecord(pendingLogID, hostOnly string, window xInitiatorCostWindowRef, record *requestlog.RequestLog) {
	if s == nil || record == nil {
		return
	}

	if s.requestLogManager != nil && pendingLogID != "" {
		if err := s.requestLogManager.Update(pendingLogID, record); err != nil {
			log.Printf("[fwd-proxy] failed to update request log: %v", err)
		}
	}

	s.applyWindowedCostCompletion(hostOnly, window, record.CompleteTime, record.Price)
}

func parseInterceptedJSONResponse(path, requestModel string, body []byte) *utils.StreamUsage {
	kind := detectInterceptedRequestKind(path)

	switch kind.logType {
	case "claude":
		_, usage := parseJSONResponse(body)
		return usage
	case "responses":
		return parseResponsesJSONUsage(body, requestModel)
	case "openai":
		return parseOpenAIChatJSONUsage(body, requestModel)
	case "gemini":
		return parseGeminiJSONUsage(body)
	case codeiumLogType:
		// Reaching this path means the response content type was neither
		// Connect nor protobuf (isCodeiumContentType routes those to
		// proxyCodeiumResponse) — typically a JSON or HTML upstream error.
		// Parsing is best-effort: it finds nothing on JSON and still yields
		// usage if an unusual deployment ever replies with a bare message.
		parser := &codeiumStreamParser{unary: true}
		_, _ = parser.Write(body)
		parser.finish()
		return parser.GetUsage()
	default:
		return parseGenericJSONUsage(body)
	}
}

func newInterceptedStreamParser(path, requestModel string) *StreamParserWriter {
	kind := detectInterceptedRequestKind(path)
	if kind.streamServiceType == "" {
		return NewTypedStreamParserWriter("auto", "", requestModel)
	}
	return NewTypedStreamParserWriter(kind.streamServiceType, kind.firstTokenProtocol, requestModel)
}

func extractInterceptedClientSession(logType string, body []byte) (clientID, sessionID string) {
	if len(body) == 0 {
		return "", ""
	}

	metadataUserID := strings.TrimSpace(gjson.GetBytes(body, "metadata.user_id").String())
	if metadataUserID != "" {
		if logType == "claude" {
			return extractClientSession(body)
		}
		clientID, sessionID = parseClaudeCodeUserID(metadataUserID)
	}

	if clientID == "" {
		clientID = strings.TrimSpace(gjson.GetBytes(body, "user").String())
	}
	if sessionID == "" {
		sessionID = strings.TrimSpace(gjson.GetBytes(body, "prompt_cache_key").String())
	}

	return clientID, sessionID
}

// maxInterceptedReasoningEffort bounds a client-supplied effort before it reaches the log column,
// matching what the hook-ingest handler already accepts.
const maxInterceptedReasoningEffort = 32

// extractInterceptedReasoningEffort reads the reasoning effort a captured request asked for, so
// the log's effort badge works on proxied traffic and not only on the Responses WebSocket, which
// until now was the one path that recorded it.
//
// Values are not whitelisted. The set grows — Claude's own `effort` parameter arrived with the
// effort-2025-11-24 beta — and dropping an unrecognised value would silently blank the badge for
// the newest one; the frontend already styles anything it does not know as neutral.
func extractInterceptedReasoningEffort(logType string, body []byte) string {
	return extractInterceptedReasoningEffortWithHeader(logType, body, "")
}

func extractInterceptedReasoningEffortWithHeader(logType string, body []byte, turnMetadataHeader string) string {
	if len(body) == 0 && strings.TrimSpace(turnMetadataHeader) == "" {
		return ""
	}

	switch logType {
	case "claude":
		return claudeInterceptedReasoningEffort(body)
	case "responses":
		return utils.ExtractResponsesReasoningEffort(body, turnMetadataHeader)
	case "openai":
		return normalizeInterceptedReasoningEffort(firstNonEmptyString(
			gjson.GetBytes(body, "reasoning_effort").String(),
			gjson.GetBytes(body, "reasoning.effort").String(),
		))
	case "gemini":
		return geminiInterceptedReasoningEffort(body)
	default:
		return ""
	}
}

// claudeInterceptedReasoningEffort reads Claude's effort, which a current client states outright
// and an older one only implies.
//
// Claude Code negotiates the effort-2025-11-24 beta and sends `output_config.effort` alongside
// adaptive thinking. Before that parameter existed the same intent was expressed as a thinking
// budget, so a budget is bucketed back into an effort using the inverse of the mapping
// convertReasoningEffortToThinking already applies in the other direction — rather than a second,
// independently invented table that could disagree with it.
func claudeInterceptedReasoningEffort(body []byte) string {
	if effort := normalizeInterceptedReasoningEffort(gjson.GetBytes(body, "output_config.effort").String()); effort != "" {
		return effort
	}

	// Thinking turned off is not an effort level: the badge would claim a reasoning setting for a
	// request that asked for none.
	if strings.EqualFold(strings.TrimSpace(gjson.GetBytes(body, "thinking.type").String()), "disabled") {
		return ""
	}

	switch budget := gjson.GetBytes(body, "thinking.budget_tokens").Int(); {
	case budget >= 20000:
		return "high"
	case budget >= 10000:
		return "medium"
	case budget > 0:
		return "low"
	default:
		return ""
	}
}

// geminiInterceptedReasoningEffort reads Gemini/Antigravity's thinkingLevel.
// Standard proto enum values arrive as strings ("MINIMAL", "LOW", "MEDIUM", "HIGH"), while
// Antigravity serializes xhigh as the numeric proto enum value 100 in JSON.
func geminiInterceptedReasoningEffort(body []byte) string {
	effort := normalizeInterceptedReasoningEffort(firstNonEmptyString(
		gjson.GetBytes(body, "request.generationConfig.thinkingConfig.thinkingLevel").String(),
		gjson.GetBytes(body, "generationConfig.thinkingConfig.thinkingLevel").String(),
		gjson.GetBytes(body, "request.generation_config.thinking_config.thinking_level").String(),
		gjson.GetBytes(body, "generation_config.thinking_config.thinking_level").String(),
	))
	effort = strings.TrimPrefix(effort, "thinking_level_")
	switch effort {
	case "", "0", "unspecified":
		return ""
	case "100", "extra_high", "extra-high", "x_high", "x-high":
		return "xhigh"
	default:
		return effort
	}
}

func normalizeInterceptedReasoningEffort(effort string) string {
	return utils.NormalizeReasoningEffort(effort)
}

// Claude's speed and OpenAI's service_tier share the log table's priority indicator.
func extractInterceptedServiceTier(logType string, body []byte) string {
	fast := strings.EqualFold(strings.TrimSpace(gjson.GetBytes(body, "speed").String()), "fast")
	switch logType {
	case "claude":
		if fast {
			return "priority"
		}
	case "responses", "openai":
		tier := strings.TrimSpace(gjson.GetBytes(body, "service_tier").String())
		if strings.EqualFold(tier, "priority") || (logType == "responses" && tier == "" && fast) {
			return "priority"
		}
		return tier
	}
	return ""
}

func extractInterceptedRequestMeta(logType string, path string, body []byte) (model string, stream bool) {
	if len(body) > 0 {
		model = strings.TrimSpace(gjson.GetBytes(body, "model").String())
		stream = gjson.GetBytes(body, "stream").Bool()
	}

	if logType == "gemini" {
		if model == "" {
			model = extractGeminiModelFromPath(path)
		}
		stream = stream || strings.Contains(strings.ToLower(path), ":streamgeneratecontent")
	}

	return model, stream
}

func extractGeminiModelFromPath(path string) string {
	matches := geminiModelPathPattern.FindStringSubmatch(path)
	if len(matches) < 2 {
		return ""
	}
	return strings.TrimSpace(matches[1])
}

func parseResponsesJSONUsage(body []byte, requestModel string) *utils.StreamUsage {
	usage := &utils.StreamUsage{
		Model: firstNonEmptyString(
			strings.TrimSpace(gjson.GetBytes(body, "model").String()),
			strings.TrimSpace(gjson.GetBytes(body, "response.model").String()),
		),
	}

	// A streamed "response.completed" event nests everything under "response", so every
	// lookup falls back to that shape. This is the form Codex sends over its WebSocket
	// transport and in the final SSE event of the HTTP transport.
	rawInputTokens := firstNonZeroInt(body,
		"usage.input_tokens", "usage.prompt_tokens",
		"response.usage.input_tokens", "response.usage.prompt_tokens")
	outputTokens := firstNonZeroInt(body,
		"usage.output_tokens", "usage.completion_tokens",
		"response.usage.output_tokens", "response.usage.completion_tokens")
	cacheReadTokens := firstNonZeroInt(body,
		"usage.cache_read_input_tokens",
		"usage.input_tokens_details.cached_tokens",
		"usage.prompt_tokens_details.cached_tokens",
		"response.usage.cache_read_input_tokens",
		"response.usage.input_tokens_details.cached_tokens",
		"response.usage.prompt_tokens_details.cached_tokens")
	cacheWriteTokens := firstNonZeroInt(body,
		"usage.input_tokens_details.cache_write_tokens",
		"usage.prompt_tokens_details.cache_write_tokens",
		"response.usage.input_tokens_details.cache_write_tokens",
		"response.usage.prompt_tokens_details.cache_write_tokens")

	tokens := utils.NormalizeOpenAIInputTokens(rawInputTokens, cacheReadTokens, cacheWriteTokens, usage.Model, requestModel)
	usage.InputTokens = tokens.InputTokens
	usage.CacheCreationInputTokens = tokens.CacheCreationInputTokens
	usage.CacheReadInputTokens = tokens.CacheReadInputTokens

	usage.OutputTokens = outputTokens
	usage.TotalTokens = firstNonZeroInt(body, "usage.total_tokens", "response.usage.total_tokens")
	return usage
}

// firstNonZeroInt returns the first of paths that resolves to a non-zero integer.
func firstNonZeroInt(body []byte, paths ...string) int {
	for _, path := range paths {
		if value := int(gjson.GetBytes(body, path).Int()); value != 0 {
			return value
		}
	}
	return 0
}

func parseOpenAIChatJSONUsage(body []byte, requestModel string) *utils.StreamUsage {
	model := strings.TrimSpace(gjson.GetBytes(body, "model").String())
	rawInputTokens := int(gjson.GetBytes(body, "usage.prompt_tokens").Int())
	cacheReadTokens := int(gjson.GetBytes(body, "usage.prompt_tokens_details.cached_tokens").Int())
	cacheWriteTokens := int(gjson.GetBytes(body, "usage.prompt_tokens_details.cache_write_tokens").Int())
	tokens := utils.NormalizeOpenAIInputTokens(rawInputTokens, cacheReadTokens, cacheWriteTokens, model, requestModel)

	return &utils.StreamUsage{
		Model:                    model,
		InputTokens:              tokens.InputTokens,
		OutputTokens:             int(gjson.GetBytes(body, "usage.completion_tokens").Int()),
		CacheCreationInputTokens: tokens.CacheCreationInputTokens,
		CacheReadInputTokens:     tokens.CacheReadInputTokens,
		TotalTokens:              int(gjson.GetBytes(body, "usage.total_tokens").Int()),
	}
}

func parseGeminiJSONUsage(body []byte) *utils.StreamUsage {
	inputTokens := int(gjson.GetBytes(body, "usageMetadata.promptTokenCount").Int())
	outputTokens := int(gjson.GetBytes(body, "usageMetadata.candidatesTokenCount").Int())
	totalTokens := int(gjson.GetBytes(body, "usageMetadata.totalTokenCount").Int())

	if inputTokens == 0 {
		inputTokens = int(gjson.GetBytes(body, "cpaUsageMetadata.promptTokenCount").Int())
	}
	if outputTokens == 0 {
		outputTokens = int(gjson.GetBytes(body, "cpaUsageMetadata.candidatesTokenCount").Int())
	}
	if totalTokens == 0 {
		totalTokens = int(gjson.GetBytes(body, "cpaUsageMetadata.totalTokenCount").Int())
	}

	return &utils.StreamUsage{
		Model:        firstNonEmptyString(strings.TrimSpace(gjson.GetBytes(body, "modelVersion").String()), strings.TrimSpace(gjson.GetBytes(body, "model").String())),
		InputTokens:  inputTokens,
		OutputTokens: outputTokens,
		TotalTokens:  totalTokens,
	}
}

func parseGenericJSONUsage(body []byte) *utils.StreamUsage {
	return &utils.StreamUsage{
		Model: firstNonEmptyString(
			strings.TrimSpace(gjson.GetBytes(body, "model").String()),
			strings.TrimSpace(gjson.GetBytes(body, "modelVersion").String()),
		),
	}
}

func firstNonEmptyString(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

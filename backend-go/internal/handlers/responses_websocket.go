package handlers

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/pricing"
	"github.com/JillVernus/cc-bridge/internal/quota"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/scheduler"
	"github.com/JillVernus/cc-bridge/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const codexResponsesWebSocketBetaHeaderValue = "responses_websockets=2026-02-06"

var responsesWebSocketUpgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin: func(r *http.Request) bool {
		return true
	},
}

// upgradeResponsesWebSocketClient upgrades the client connection and gives its messages the size
// limit that POST /v1/responses applies to request bodies.
func upgradeResponsesWebSocketClient(c *gin.Context, envCfg *config.EnvConfig) (*websocket.Conn, error) {
	conn, err := responsesWebSocketUpgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return nil, err
	}
	maxBodyMB := 20
	if envCfg != nil && envCfg.MaxRequestBodyMB > 0 {
		maxBodyMB = envCfg.MaxRequestBodyMB
	}
	conn.SetReadLimit(int64(maxBodyMB) * 1024 * 1024)
	return conn, nil
}

// ResponsesWebSocketHandler handles optional WebSocket transport for /v1/responses.
func ResponsesWebSocketHandler(
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	channelScheduler *scheduler.ChannelScheduler,
	reqLogManager *requestlog.Manager,
	apiKeyManager *apikey.Manager,
	failoverTracker *config.FailoverTracker,
	channelRateLimiter *middleware.ChannelRateLimiter,
	creditChecker middleware.CreditChecker,
	apiRateLimiter *middleware.RateLimiter,
) gin.HandlerFunc {
	return func(c *gin.Context) {
		if cfgManager == nil {
			c.JSON(http.StatusNotFound, gin.H{
				"error":   "Responses WebSocket disabled",
				"message": "Responses WebSocket transport is not configured",
				"path":    c.Request.URL.Path,
			})
			return
		}

		if envCfg != nil {
			if _, exists := c.Get(middleware.ContextKeyAPIKeyID); !exists {
				middleware.ProxyAuthMiddlewareWithAPIKey(envCfg, apiKeyManager)(c)
				if c.IsAborted() {
					return
				}
			}
		}

		if vk, exists := c.Get(middleware.ContextKeyValidatedKey); exists {
			if validatedKey, ok := vk.(*apikey.ValidatedKey); ok && validatedKey != nil {
				if !validatedKey.CheckEndpointPermission("responses") {
					c.JSON(http.StatusForbidden, gin.H{
						"error": "Endpoint /v1/responses not allowed for this API key",
						"code":  "ENDPOINT_NOT_ALLOWED",
					})
					return
				}
			}
		}

		// Built before the upgrade, while the gin context still holds the validated key and the
		// rate-limit bucket identity; the relay then re-checks per request frame.
		authorizer := newResponsesWebSocketRequestAuthorizer(c, creditChecker, apiRateLimiter, apiKeyManager)

		if value, exists := c.Get(middleware.ContextKeyValidatedKey); exists {
			if key, ok := value.(*apikey.ValidatedKey); ok && key != nil {
				for _, assignment := range key.ModelAssignments {
					if assignment.Pool == "responses" {
						serveAssignedResponsesWebSocket(c, envCfg, cfgManager, channelScheduler, reqLogManager, channelRateLimiter, authorizer, failoverTracker)
						return
					}
				}
			}
		}
		upstream, selection, err := selectResponsesWebSocketUpstream(c, cfgManager, channelScheduler)
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{
				"error":   "Responses WebSocket disabled",
				"message": err.Error(),
				"path":    c.Request.URL.Path,
			})
			return
		}

		// Composite channels route per model, which is only known once the client sends
		// its first response.create frame. Upgrade first, then resolve and dial.
		if config.IsCompositeChannel(upstream) {
			serveCompositeResponsesWebSocket(c, envCfg, cfgManager, channelScheduler, reqLogManager, channelRateLimiter, selection, authorizer)
			return
		}

		if channelRateLimiter != nil {
			result := channelRateLimiter.Acquire(c.Request.Context(), upstream, "responses")
			if !result.Allowed {
				status := http.StatusTooManyRequests
				if result.Error == c.Request.Context().Err() {
					status = http.StatusRequestTimeout
				}
				errText := "channel rate limit exceeded"
				if result.Error != nil {
					errText = result.Error.Error()
				}
				c.JSON(status, gin.H{"error": errText})
				return
			}
		}

		upstreamURL, upstreamHeaders, err := buildResponsesWebSocketUpstream(c, cfgManager, upstream)
		if err != nil {
			status := http.StatusServiceUnavailable
			if strings.Contains(err.Error(), "OAuth") || strings.Contains(err.Error(), "token") {
				status = http.StatusUnauthorized
			}
			body, _ := json.Marshal(gin.H{"error": err.Error()})
			writeUpstreamErrorResponse(c, status, body)
			return
		}

		clientConn, err := upgradeResponsesWebSocketClient(c, envCfg)
		if err != nil {
			return
		}
		defer clientConn.Close()

		upstreamConn, resp, err := dialResponsesWebSocket(c.Request.Context(), upstreamURL, upstreamHeaders, upstream)
		if err != nil {
			if resp != nil {
				_ = clientConn.WriteMessage(websocket.TextMessage, upstreamErrorWebSocketMessage(c, resp.StatusCode, http.StatusText(resp.StatusCode)))
			} else {
				_ = clientConn.WriteMessage(websocket.TextMessage, upstreamErrorWebSocketMessage(c, http.StatusBadGateway, err.Error()))
			}
			if channelScheduler != nil && selection != nil {
				channelScheduler.RecordFailure(selection.ChannelIndex, true)
			}
			return
		}
		defer upstreamConn.Close()

		authorizer.bindRoute(func(key *apikey.ValidatedKey) bool {
			return isChannelAllowed(upstream.ID, key.GetAllowedChannelsByType("responses"))
		})

		channelIndex := -1
		if selection != nil {
			channelIndex = selection.ChannelIndex
		}
		unregisterWebSocket := activeResponsesWebSockets.Register(channelIndex, strings.TrimSpace(upstream.ID), clientConn, upstreamConn)
		defer unregisterWebSocket()

		// Continue-thinking fold: when enabled for a native Responses channel,
		// intercept upstream frames, silently fire continuation rounds on 518n-2
		// reasoning truncation, and fold N rounds into ONE downstream response so
		// the client never sees truncated reasoning. Otherwise raw bidirectional
		// relay.
		if upstream.ContinueThinkingEnabled && continueThinkingApplies(upstream) {
			fc := &wsFoldContext{
				c:           c,
				envCfg:      envCfg,
				cfgManager:  cfgManager,
				reqLog:      reqLogManager,
				scheduler:   channelScheduler,
				upstream:    upstream,
				channelID:   channelIndex,
				channelName: strings.TrimSpace(upstream.Name),
				authorizer:  authorizer,
			}
			err = foldResponsesWebSocketFrames(fc, clientConn, upstreamConn)
			// The fold performs its own per-round logging; skip the raw tracker's
			// finalize to avoid a spurious error row.
			if err != nil && responsesWebSocketCloseStatus(err) != 499 && channelScheduler != nil && selection != nil {
				channelScheduler.RecordFailure(selection.ChannelIndex, true)
			}
			return
		}

		logTracker := newResponsesWebSocketLogTracker(c, cfgManager, reqLogManager, upstream, selection, channelScheduler)
		err = proxyResponsesWebSocketFrames(clientConn, upstreamConn, logTracker, nil, authorizer)
		logTracker.finish(err)

		// Record connection-level failures when no individual requests were made
		// (e.g., connection failed before first request, auth failure, network error)
		if err != nil && responsesWebSocketCloseStatus(err) != 499 && channelScheduler != nil && selection != nil {
			if !logTracker.hadAnyRequests() {
				channelScheduler.RecordFailure(responsesWebSocketMetricsIndex(selection), true)
			}
		}
	}
}

func selectResponsesWebSocketUpstream(c *gin.Context, cfgManager *config.ConfigManager, channelScheduler *scheduler.ChannelScheduler) (*config.UpstreamConfig, *scheduler.SelectionResult, error) {
	var allowedChannels []string
	if vk, exists := c.Get(middleware.ContextKeyValidatedKey); exists {
		if validatedKey, ok := vk.(*apikey.ValidatedKey); ok && validatedKey != nil {
			allowedChannels = validatedKey.GetAllowedChannelsByType("responses")
		}
	}

	cfg := cfgManager.GetConfig()

	if channelScheduler != nil {
		excludedChannels := responsesWebSocketExcludedChannels(cfg)
		// Composite routing needs the model, which arrives after the upgrade, so the
		// composite is returned unresolved and resolved by the caller.
		selection, err := channelScheduler.SelectChannelDeferredComposite(c.Request.Context(), "", excludedChannels, true, allowedChannels)
		if err != nil {
			return nil, nil, err
		}
		if selection == nil || selection.Upstream == nil {
			return nil, nil, fmt.Errorf("no Responses channel selected")
		}
		if !isResponsesWebSocketSelectable(cfg, selection.Upstream) {
			return nil, nil, fmt.Errorf("no WebSocket-enabled Responses channels available")
		}
		return selection.Upstream, selection, nil
	}

	for i := range cfg.ResponsesUpstream {
		upstream := cfg.ResponsesUpstream[i]
		if config.GetChannelStatus(&upstream) == "disabled" || !isResponsesWebSocketSelectable(cfg, &upstream) {
			continue
		}
		if len(allowedChannels) > 0 && !channelIDAllowed(upstream.ID, allowedChannels) {
			continue
		}
		upstream.Index = i
		return &upstream, &scheduler.SelectionResult{Upstream: &upstream, ChannelIndex: i, CompositeChannelIndex: -1}, nil
	}
	return nil, nil, fmt.Errorf("no WebSocket-enabled Responses channels available")
}

func responsesWebSocketExcludedChannels(cfg config.Config) map[int]bool {
	excluded := make(map[int]bool)
	for i := range cfg.ResponsesUpstream {
		if !isResponsesWebSocketSelectable(cfg, &cfg.ResponsesUpstream[i]) {
			excluded[i] = true
		}
	}
	return excluded
}

// isResponsesWebSocketSelectable reports whether a top-level Responses channel can
// serve a WebSocket session: either a directly eligible channel, or a composite whose
// routing rules can reach at least one eligible target.
func isResponsesWebSocketSelectable(cfg config.Config, upstream *config.UpstreamConfig) bool {
	if isResponsesWebSocketEligible(upstream) {
		return true
	}
	return isResponsesWebSocketRoutableComposite(cfg, upstream)
}

// isResponsesWebSocketRoutableComposite reports whether a composite channel opted into
// WebSocket transport and has at least one WebSocket-eligible target.
func isResponsesWebSocketRoutableComposite(cfg config.Config, upstream *config.UpstreamConfig) bool {
	if upstream == nil || !config.IsCompositeChannel(upstream) || !upstream.ResponsesWebSocketEnabled {
		return false
	}
	for i := range upstream.CompositeMappings {
		for _, target := range config.CompositeMappingChain(upstream, &upstream.CompositeMappings[i]) {
			// Only Responses-pool targets can serve a Responses WebSocket; a legacy
			// composite's Messages-pool targets never make it routable.
			if config.NormalizeCompositeTargetPool(target.Pool) != config.CompositeTargetPoolResponses {
				continue
			}
			for j := range cfg.ResponsesUpstream {
				candidate := &cfg.ResponsesUpstream[j]
				if strings.TrimSpace(candidate.ID) == target.ChannelID && isResponsesWebSocketEligible(candidate) {
					return true
				}
			}
		}
	}
	return false
}

func isResponsesWebSocketEligible(upstream *config.UpstreamConfig) bool {
	if upstream == nil {
		return false
	}
	if !upstream.ResponsesWebSocketEnabled {
		return false
	}
	// Degrade detection only reads HTTP responses.
	if upstream.DegradeCheck != nil && upstream.DegradeCheck.Enabled {
		return false
	}
	return !strings.EqualFold(strings.TrimSpace(upstream.ServiceType), "composite")
}

// responsesWebSocketTargetFilter adapts isResponsesWebSocketEligible to the scheduler's
// pool-aware filter. Only Responses-pool targets can serve a Responses WebSocket, so a
// legacy composite's Messages-pool targets are never dialed.
func responsesWebSocketTargetFilter(target *config.UpstreamConfig, targetPool string) bool {
	if config.NormalizeCompositeTargetPool(targetPool) != config.CompositeTargetPoolResponses {
		return false
	}
	return isResponsesWebSocketEligible(target)
}

// responsesWebSocketMetricsIndex returns the channel index metrics are attributed to.
// Composite sessions are recorded against the composite, matching the HTTP path.
func responsesWebSocketMetricsIndex(selection *scheduler.SelectionResult) int {
	if selection == nil {
		return -1
	}
	if selection.CompositeUpstream != nil && selection.CompositeChannelIndex >= 0 {
		return selection.CompositeChannelIndex
	}
	return selection.ChannelIndex
}

// responsesWebSocketFirstFrameTimeout bounds how long a composite session waits for
// the first model-bearing request before giving up on the deferred route.
const responsesWebSocketFirstFrameTimeout = 60 * time.Second

// maxResponsesWebSocketPendingFrames caps the frames buffered while waiting for the
// first response.create on a composite session.
const maxResponsesWebSocketPendingFrames = 8

// serveCompositeResponsesWebSocket runs a WebSocket session for a composite channel.
// The client is upgraded first, the route is resolved from the first model-bearing
// request, and the resulting upstream connection owns the rest of the session.
func serveCompositeResponsesWebSocket(
	c *gin.Context,
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	channelScheduler *scheduler.ChannelScheduler,
	reqLogManager *requestlog.Manager,
	channelRateLimiter *middleware.ChannelRateLimiter,
	deferredSelection *scheduler.SelectionResult,
	authorizer *responsesWebSocketRequestAuthorizer,
) {
	if channelScheduler == nil || deferredSelection == nil || deferredSelection.Upstream == nil {
		c.JSON(http.StatusNotFound, gin.H{
			"error":   "Responses WebSocket disabled",
			"message": "composite Responses WebSocket routing is unavailable",
			"path":    c.Request.URL.Path,
		})
		return
	}

	composite := deferredSelection.Upstream
	compositeIndex := deferredSelection.ChannelIndex
	sanitize := shouldSanitizeUpstreamError(c)

	clientConn, err := upgradeResponsesWebSocketClient(c, envCfg)
	if err != nil {
		return
	}
	defer clientConn.Close()

	firstFrame, pendingFrames, err := readFirstResponsesCreateFrame(clientConn)
	if err != nil {
		_ = clientConn.WriteMessage(websocket.TextMessage, responsesWebSocketErrorFrame(sanitize, http.StatusBadRequest, "composite_route_unresolved", err.Error()))
		return
	}

	model := strings.TrimSpace(gjson.GetBytes(firstFrame, "model").String())
	// The composite passed the top-level ACL, which says nothing about the channel it
	// routes to. The resolved target is re-checked against the allow-list of its own pool
	// before it can be dialed.
	allowedChannelsMsg, allowedChannelsResp := responsesAllowedChannels(c)
	targetFilter := scheduler.CombineCompositeTargetFilters(
		responsesWebSocketTargetFilter,
		responsesCompositeACLFilter(allowedChannelsMsg, allowedChannelsResp),
	)
	selection, upstreamConn, errFrame := connectCompositeResponsesWebSocket(c, cfgManager, channelScheduler, channelRateLimiter, deferredSelection, model, targetFilter, sanitize)
	if upstreamConn == nil {
		_ = clientConn.WriteMessage(websocket.TextMessage, errFrame)
		return
	}
	upstream := selection.Upstream
	defer upstreamConn.Close()
	log.Printf("🔀 [Composite/Responses WS] '%s' → target [%d] '%s' for model '%s' (resolved: '%s')",
		composite.Name, selection.ChannelIndex, upstream.Name, model, selection.ResolvedModel)

	unregisterWebSocket := activeResponsesWebSockets.Register(selection.ChannelIndex, strings.TrimSpace(upstream.ID), clientConn, upstreamConn)
	defer unregisterWebSocket()

	authorizer.bindRoute(func(key *apikey.ValidatedKey) bool {
		allowedMessages, allowedResponses := key.GetAllowedChannelsByType("messages"), key.GetAllowedChannelsByType("responses")
		return isChannelAllowed(composite.ID, allowedResponses) &&
			isResolvedTargetAllowedForPool(upstream.ID, selection.TargetPool, allowedMessages, allowedResponses)
	})
	guard := &responsesWebSocketRouteGuard{
		composite:       composite,
		targetChannelID: strings.TrimSpace(upstream.ID),
		sanitize:        sanitize,
		scheduler:       channelScheduler,
	}

	logTracker := newResponsesWebSocketLogTracker(c, cfgManager, reqLogManager, upstream, selection, channelScheduler)

	// Replay the frames consumed while resolving the route, in their original order.
	replayed := append(append([][]byte{}, pendingFrames...), firstFrame)
	for _, frame := range replayed {
		payload, overridden := prepareResponsesWebSocketClientPayload(upstream, frame)
		// These frames were buffered before the route was known, so they have not passed the
		// relay's per-request authorization yet.
		if errFrame, ok := authorizer.authorize(payload); !ok {
			_ = clientConn.WriteMessage(websocket.TextMessage, errFrame)
			return
		}
		if routed, errFrame, ok := guard.apply(payload); ok {
			payload = routed
		} else {
			_ = clientConn.WriteMessage(websocket.TextMessage, errFrame)
			return
		}
		logTracker.observeClientMessage(payload, strings.TrimSpace(gjson.GetBytes(frame, "model").String()), overridden)
		sentAt := time.Now()
		if strings.TrimSpace(gjson.GetBytes(payload, "type").String()) == "response.create" {
			logTracker.markUpstreamRequestSent(sentAt)
		}
		if err := upstreamConn.WriteMessage(websocket.TextMessage, payload); err != nil {
			logTracker.finish(err)
			return
		}
	}

	if envCfg != nil && envCfg.ShouldLog("info") {
		log.Printf("🎯 [Composite/Responses WS] session bound to '%s' for the rest of the connection", upstream.Name)
	}

	relayErr := proxyResponsesWebSocketFrames(clientConn, upstreamConn, logTracker, guard, authorizer)
	logTracker.finish(relayErr)

	if relayErr != nil && responsesWebSocketCloseStatus(relayErr) != 499 && !logTracker.hadAnyRequests() {
		channelScheduler.RecordFailure(compositeIndex, true)
	}
}

// connectCompositeResponsesWebSocket opens the connection for a composite session: the
// channel the rule assigns, or the first of its backups that can be reached. Nothing has
// been sent upstream yet, so moving on is safe. Without a connection it returns the error
// frame for the client.
func connectCompositeResponsesWebSocket(
	c *gin.Context,
	cfgManager *config.ConfigManager,
	channelScheduler *scheduler.ChannelScheduler,
	channelRateLimiter *middleware.ChannelRateLimiter,
	deferredSelection *scheduler.SelectionResult,
	model string,
	targetFilter scheduler.CompositeTargetFilter,
	sanitize bool,
) (*scheduler.SelectionResult, *websocket.Conn, []byte) {
	composite := deferredSelection.Upstream
	failedChannels := make(map[int]bool)
	var lastFailure []byte

	// Every round marks one more channel of the rule as failed, so the rule runs out.
	for {
		selection, err := channelScheduler.ResolveCompositeForModel(deferredSelection, model, true, failedChannels, targetFilter)
		if err != nil {
			if lastFailure != nil {
				// The reason of the last channel says more than "no channel left".
				channelScheduler.RecordFailure(deferredSelection.ChannelIndex, true)
				return nil, nil, lastFailure
			}
			status := http.StatusServiceUnavailable
			code := "composite_target_unavailable"
			if errors.Is(err, scheduler.ErrCompositeNoRouteForModel) {
				status = http.StatusBadRequest
				code = "composite_no_route"
			}
			log.Printf("⚠️ [Composite/Responses WS] '%s' could not route model '%s': %v", composite.Name, model, err)
			return nil, nil, responsesWebSocketErrorFrame(sanitize, status, code, err.Error())
		}
		upstream := selection.Upstream
		failedChannels[selection.FailedChannelKey] = true

		if channelRateLimiter != nil && upstream.RateLimitRpm > 0 {
			if result := channelRateLimiter.Acquire(c.Request.Context(), upstream, "responses"); !result.Allowed {
				errText := "channel rate limit exceeded"
				if result.Error != nil {
					errText = result.Error.Error()
				}
				log.Printf("⚠️ [Composite/Responses WS] '%s' → target '%s' is rate limited: %s", composite.Name, upstream.Name, errText)
				lastFailure = responsesWebSocketErrorFrame(sanitize, http.StatusTooManyRequests, "rate_limited", errText)
				continue
			}
		}

		upstreamURL, upstreamHeaders, buildErr := buildResponsesWebSocketUpstream(c, cfgManager, upstream)
		if buildErr != nil {
			log.Printf("⚠️ [Composite/Responses WS] '%s' → target '%s' not connectable: %v", composite.Name, upstream.Name, buildErr)
			lastFailure = responsesWebSocketErrorFrame(sanitize, http.StatusBadGateway, "composite_target_unavailable",
				fmt.Sprintf("composite channel '%s' could not connect its assigned channel for model '%s'", composite.Name, model))
			continue
		}
		upstreamConn, dialResp, dialErr := dialResponsesWebSocket(c.Request.Context(), upstreamURL, upstreamHeaders, upstream)
		if dialErr != nil {
			status := http.StatusBadGateway
			if dialResp != nil {
				status = dialResp.StatusCode
			}
			log.Printf("⚠️ [Composite/Responses WS] '%s' → target '%s' dial failed (status %d): %v", composite.Name, upstream.Name, status, dialErr)
			lastFailure = responsesWebSocketErrorFrame(sanitize, status, "composite_target_unavailable",
				fmt.Sprintf("composite channel '%s' could not reach its assigned channel for model '%s'", composite.Name, model))
			continue
		}
		return selection, upstreamConn, nil
	}
}

// readFirstResponsesCreateFrame reads client frames until the first response.create
// arrives, buffering anything sent before it so nothing is lost.
func readFirstResponsesCreateFrame(clientConn *websocket.Conn) ([]byte, [][]byte, error) {
	_ = clientConn.SetReadDeadline(time.Now().Add(responsesWebSocketFirstFrameTimeout))
	defer func() { _ = clientConn.SetReadDeadline(time.Time{}) }()

	var pending [][]byte
	for {
		msgType, payload, err := clientConn.ReadMessage()
		if err != nil {
			return nil, nil, fmt.Errorf("no request received before routing timeout: %w", err)
		}
		if msgType != websocket.TextMessage && msgType != websocket.BinaryMessage {
			continue
		}
		if hasAmbiguousRequestKeys(payload) {
			return nil, nil, errors.New(ambiguousRequestMessage)
		}
		if strings.TrimSpace(gjson.GetBytes(payload, "type").String()) == "response.create" {
			return append([]byte(nil), payload...), pending, nil
		}
		if len(pending) >= maxResponsesWebSocketPendingFrames {
			return nil, nil, fmt.Errorf("too many frames before the first response.create request")
		}
		pending = append(pending, append([]byte(nil), payload...))
	}
}

// responsesWebSocketRouteGuard keeps a composite WebSocket session on the upstream it
// was bound to. A request whose model routes elsewhere is rejected with a reconnect
// error instead of being silently moved: provider-owned response IDs, encrypted
// reasoning state, and in-flight tool calls are not portable between channels.
type responsesWebSocketRouteGuard struct {
	slots           *responsesWebSocketAssignmentSlots
	assignedModel   string
	assignmentKey   *apikey.ValidatedKey
	composite       *config.UpstreamConfig
	targetChannelID string
	sanitize        bool
	scheduler       *scheduler.ChannelScheduler

	checkMu    sync.Mutex
	modelCheck *responsesModelCheck // for the request in flight, until its answer names a model
}

// acceptsAnswer checks the model an upstream frame names against the rule of the request in
// flight. Codex names it in response.created, before any output, so a rejected answer never
// reaches the client.
func (g *responsesWebSocketRouteGuard) acceptsAnswer(payload []byte) (string, bool) {
	if g == nil {
		return "", true
	}
	g.checkMu.Lock()
	defer g.checkMu.Unlock()
	if g.modelCheck == nil {
		return "", true
	}
	served := strings.TrimSpace(gjson.GetBytes(payload, "response.model").String())
	if served == "" {
		return "", true
	}
	check := g.modelCheck
	g.modelCheck = nil
	return served, check.accepts(served)
}

// apply validates and rewrites an outgoing client frame. It returns ok=false with an
// error frame when the request must not be forwarded on this connection.
func (g *responsesWebSocketRouteGuard) apply(payload []byte) ([]byte, []byte, bool) {
	if g == nil || strings.TrimSpace(gjson.GetBytes(payload, "type").String()) != "response.create" {
		return payload, nil, true
	}

	model := strings.TrimSpace(gjson.GetBytes(payload, "model").String())
	if model == "" {
		return payload, nil, true
	}

	if g.assignedModel != "" {
		if model != g.assignedModel && (g.assignmentKey == nil || g.assignmentKey.AssignedChannel("responses", model) != g.targetChannelID) {
			if g.assignmentKey != nil && g.assignmentKey.AssignedChannel("responses", model) == "" && g.assignmentKey.AssignedChannel("responses", g.assignedModel) == "" {
				return payload, nil, true
			}
			return nil, responsesWebSocketErrorFrame(g.sanitize, http.StatusConflict, "model_assignment_reconnect_required", "reconnect to use a different model"), false
		}
		if g.composite == nil {
			return payload, nil, true
		}
	}
	// Uses the same legacy-aware matcher as the scheduler, so a stored rule set means the
	// same thing here as it does on the HTTP path.
	mapping, matched, _ := config.MatchCompositeMappingForModel(g.composite, model)
	if !matched {
		return nil, responsesWebSocketErrorFrame(g.sanitize, http.StatusBadRequest, "composite_no_route",
			fmt.Sprintf("composite channel '%s' has no route for model '%s'", g.composite.Name, model)), false
	}

	routable := false
	for _, target := range config.CompositeMappingChain(g.composite, mapping) {
		if target.ChannelID == g.targetChannelID {
			routable = true
			break
		}
	}
	if !routable {
		return nil, responsesWebSocketErrorFrame(g.sanitize, http.StatusConflict, "composite_reconnect_required",
			fmt.Sprintf("model '%s' routes to a different channel; reconnect to start a new session", model)), false
	}

	resolved := config.ResolveResponsesCompositeModel(mapping, model)
	g.checkMu.Lock()
	g.modelCheck = newResponsesModelCheck(mapping, resolved, g.targetChannelID, g.scheduler)
	g.checkMu.Unlock()
	if resolved != model {
		if rewritten, err := sjson.SetBytes(payload, "model", resolved); err == nil {
			return rewritten, nil, true
		}
		log.Printf("⚠️ [Composite/Responses WS] failed to apply target model '%s'", resolved)
	}
	return payload, nil, true
}

// responsesWebSocketErrorFrame builds a protocol-compatible error frame. Details are
// suppressed for portal users so composite internals stay private; the machine-readable
// code is always preserved so clients can react (for example, reconnect).
func responsesWebSocketErrorFrame(sanitize bool, status int, code string, message string) []byte {
	if sanitize {
		message = upstreamErrorUserMessage
	}
	body, _ := json.Marshal(gin.H{
		"type":   "error",
		"status": status,
		"error": gin.H{
			"message": message,
			"code":    code,
		},
	})
	return body
}

func channelIDAllowed(channelID string, allowedChannels []string) bool {
	channelID = strings.TrimSpace(channelID)
	for _, allowed := range allowedChannels {
		if channelID != "" && channelID == strings.TrimSpace(allowed) {
			return true
		}
	}
	return false
}

func buildResponsesWebSocketURL(httpURL string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(httpURL))
	if err != nil {
		return "", err
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http":
		parsed.Scheme = "ws"
	case "https":
		parsed.Scheme = "wss"
	default:
		return "", fmt.Errorf("unsupported responses websocket URL scheme %q", parsed.Scheme)
	}
	if strings.TrimSpace(parsed.Host) == "" {
		return "", fmt.Errorf("responses websocket URL host is empty")
	}
	return parsed.String(), nil
}

func buildResponsesWebSocketUpstream(c *gin.Context, cfgManager *config.ConfigManager, upstream *config.UpstreamConfig) (string, http.Header, error) {
	if strings.EqualFold(strings.TrimSpace(upstream.ServiceType), "openai-oauth") {
		if upstream.OAuthTokens == nil {
			return "", nil, fmt.Errorf("OAuth tokens not configured for this channel")
		}
		accessToken, accountID, updatedTokens, err := codexTokenManager.GetValidToken(upstream.OAuthTokens)
		if err != nil {
			return "", nil, fmt.Errorf("failed to get valid OAuth token: %w", err)
		}
		if updatedTokens != nil {
			if saveErr := cfgManager.UpdateResponsesOAuthTokensByName(upstream.Name, updatedTokens); saveErr != nil {
				// Do not fail the in-flight request when persistence fails; the
				// refreshed token is still valid for this connection.
				fmt.Printf("⚠️ [OAuth WebSocket] failed to save refreshed token: %v\n", saveErr)
			}
		}
		upstreamURL, err := buildResponsesWebSocketURL(codexOAuthResponsesEndpoint)
		if err != nil {
			return "", nil, err
		}
		return upstreamURL, buildCodexOAuthWebSocketHeaders(c, cfgManager, accessToken, accountID), nil
	}

	// WebSocket dials use their own key selection so a channel can spread concurrent
	// connections across keys without disturbing the HTTP Responses path.
	apiKey, err := cfgManager.GetNextResponsesWebSocketAPIKey(upstream, map[string]bool{})
	if err != nil {
		return "", nil, err
	}
	upstreamURL, err := buildResponsesWebSocketAPIURL(upstream.BaseURL)
	if err != nil {
		return "", nil, err
	}
	return upstreamURL, buildAPIKeyResponsesWebSocketHeaders(c, cfgManager, apiKey), nil
}

func buildResponsesWebSocketAPIURL(baseURL string) (string, error) {
	baseURL = strings.TrimSuffix(strings.TrimSpace(baseURL), "/")
	if baseURL == "" {
		return "", fmt.Errorf("responses websocket base URL is empty")
	}

	parsed, err := url.Parse(baseURL)
	if err != nil {
		return "", err
	}
	path := strings.TrimSuffix(parsed.Path, "/")
	switch {
	case strings.HasSuffix(path, "/responses"):
		// Already points at a Responses endpoint.
	case regexp.MustCompile(`/v\d+[a-z]*$`).MatchString(path):
		parsed.Path = path + "/responses"
	default:
		parsed.Path = path + "/v1/responses"
	}
	return buildResponsesWebSocketURL(parsed.String())
}

func buildCodexOAuthWebSocketHeaders(c *gin.Context, cfgManager *config.ConfigManager, accessToken string, accountID string) http.Header {
	headers := http.Header{}
	incoming := c.Request.Header
	copyOptionalHeader(headers, incoming, "x-codex-turn-state")
	copyOptionalHeader(headers, incoming, "x-codex-turn-metadata")
	copyOptionalHeader(headers, incoming, "x-client-request-id")
	copyOptionalHeader(headers, incoming, "x-responsesapi-include-timing-metrics")
	copyOptionalHeader(headers, incoming, "Version")
	copyOptionalHeader(headers, incoming, "Conversation_id")
	copyOptionalHeader(headers, incoming, "Session_id")
	copyOptionalHeader(headers, incoming, "X-Claude-Code-Session-Id")

	headers.Set("Authorization", "Bearer "+accessToken)
	headers.Set("ChatGPT-Account-ID", accountID)
	headers.Set("Originator", strings.TrimSpace(c.GetHeader("Originator")))
	if headers.Get("Originator") == "" {
		headers.Set("Originator", "codex_cli_rs")
	}
	headers.Set("User-Agent", resolveResponsesUserAgentForOAuth(c, cfgManager))

	beta := strings.TrimSpace(c.GetHeader("OpenAI-Beta"))
	if beta == "" || !strings.Contains(beta, "responses_websockets=") {
		beta = codexResponsesWebSocketBetaHeaderValue
	}
	headers.Set("OpenAI-Beta", beta)

	return headers
}

func buildAPIKeyResponsesWebSocketHeaders(c *gin.Context, cfgManager *config.ConfigManager, apiKey string) http.Header {
	headers := http.Header{}
	incoming := c.Request.Header
	copyOptionalHeader(headers, incoming, "x-codex-turn-state")
	copyOptionalHeader(headers, incoming, "x-codex-turn-metadata")
	copyOptionalHeader(headers, incoming, "x-client-request-id")
	copyOptionalHeader(headers, incoming, "x-responsesapi-include-timing-metrics")
	copyOptionalHeader(headers, incoming, "Version")
	copyOptionalHeader(headers, incoming, "Conversation_id")
	copyOptionalHeader(headers, incoming, "Session_id")
	copyOptionalHeader(headers, incoming, "X-Claude-Code-Session-Id")

	headers.Set("Authorization", "Bearer "+apiKey)
	if userAgent := strings.TrimSpace(c.GetHeader("User-Agent")); userAgent != "" {
		headers.Set("User-Agent", userAgent)
	} else {
		headers.Set("User-Agent", cfgManager.GetUserAgentConfig().Responses.Latest)
	}

	beta := strings.TrimSpace(c.GetHeader("OpenAI-Beta"))
	if beta == "" || !strings.Contains(beta, "responses_websockets=") {
		beta = codexResponsesWebSocketBetaHeaderValue
	}
	headers.Set("OpenAI-Beta", beta)

	return headers
}

func copyOptionalHeader(dst http.Header, src http.Header, key string) {
	if value := strings.TrimSpace(src.Get(key)); value != "" {
		dst.Set(key, value)
	}
}

func dialResponsesWebSocket(ctx interface{ Done() <-chan struct{} }, upstreamURL string, headers http.Header, upstream *config.UpstreamConfig) (*websocket.Conn, *http.Response, error) {
	dialer := websocket.Dialer{
		Proxy:            http.ProxyFromEnvironment,
		HandshakeTimeout: 30 * time.Second,
	}
	if upstream != nil && upstream.InsecureSkipVerify {
		dialer.TLSClientConfig = &tls.Config{InsecureSkipVerify: true}
	}
	conn, resp, err := dialer.Dial(upstreamURL, headers)
	if conn != nil {
		conn.EnableWriteCompression(false)
	}
	return conn, resp, err
}

type responsesWebSocketLogTracker struct {
	assignmentSlots *responsesWebSocketAssignmentSlots
	mu              sync.Mutex
	manager         *requestlog.Manager
	cfgManager      *config.ConfigManager
	scheduler       *scheduler.ChannelScheduler
	apiKeyID        *int64
	upstream        *config.UpstreamConfig
	channelID       int
	channelName     string
	header          http.Header

	requestLogID  string
	startTime     time.Time
	requestSentAt time.Time
	model         string
	serviceTier   string
	completed     bool
	rejectedModel string // the model of an answer the composite rule does not accept
	requestCount  int    // Track number of requests seen

	firstTokenDetector *utils.FirstTokenDetector
	firstTokenTime     *time.Time
	firstPayloadTime   *time.Time

	debugEnabled  bool
	debugMaxBytes int
	debugRequest  []byte
	debugResponse bytes.Buffer

	// What an unfinished turn is charged when the client hangs up on it.
	delivered     utils.OutputEstimator // text relayed in the current turn
	contextTokens int                   // input and output of the last turn, which the next one resumes
	clientLeft    bool
}

func newResponsesWebSocketLogTracker(c *gin.Context, cfgManager *config.ConfigManager, manager *requestlog.Manager, upstream *config.UpstreamConfig, selection *scheduler.SelectionResult, sch *scheduler.ChannelScheduler) *responsesWebSocketLogTracker {
	tracker := &responsesWebSocketLogTracker{
		manager:    manager,
		cfgManager: cfgManager,
		scheduler:  sch,
		upstream:   upstream,
		header:     http.Header{},
	}
	if cfgManager != nil {
		debugCfg := cfgManager.GetDebugLogConfig()
		tracker.debugEnabled = debugCfg.Enabled
		tracker.debugMaxBytes = debugCfg.GetMaxBodySize()
	}
	if c != nil && c.Request != nil {
		tracker.header = c.Request.Header.Clone()
		if id, exists := c.Get(middleware.ContextKeyAPIKeyID); exists {
			if idVal, ok := id.(int64); ok {
				tracker.apiKeyID = &idVal
			}
		}
	}
	tracker.channelID, tracker.channelName = resolveResponsesRequestLogChannelContext(selection, upstream)
	return tracker
}

func (t *responsesWebSocketLogTracker) observeClientMessage(payload []byte, requestModel string, overridden bool) {
	if t == nil || t.manager == nil || strings.TrimSpace(gjson.GetBytes(payload, "type").String()) != "response.create" {
		return
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.requestLogID != "" && !t.completed {
		return
	}

	t.requestCount++ // Increment request counter
	t.startTime = time.Now()
	t.requestSentAt = t.startTime
	t.completed = false
	t.firstTokenTime = nil
	t.firstPayloadTime = nil
	t.firstTokenDetector = streamDetectorForServiceType(upstreamServiceType(t.upstream))
	t.debugRequest = append(t.debugRequest[:0], payload...)
	t.debugResponse.Reset()
	t.delivered = utils.OutputEstimator{}
	t.model = requestModel
	promptCacheKey := strings.TrimSpace(gjson.GetBytes(payload, "prompt_cache_key").String())
	compoundUserID := ""
	userID := ""
	sessionID := ""
	if promptCacheKey != "" {
		userID = "codex"
		sessionID = promptCacheKey
		compoundUserID = promptCacheKey
	} else {
		compoundUserID = extractConversationIDFromHeaders(t.header, payload)
		userID, sessionID = parseClaudeCodeUserID(compoundUserID)
	}

	serviceTier := normalizeResponsesServiceTier(gjson.GetBytes(payload, "service_tier").String())
	if serviceTier == "" && strings.EqualFold(gjson.GetBytes(payload, "speed").String(), "fast") {
		serviceTier = "priority"
	}
	t.serviceTier = serviceTier

	record := &requestlog.RequestLog{
		Status:                requestlog.StatusPending,
		InitialTime:           t.startTime,
		Type:                  upstreamServiceType(t.upstream),
		ProviderName:          upstreamName(t.upstream),
		Model:                 t.model,
		ReasoningEffort:       utils.ExtractResponsesReasoningEffort(payload, ""),
		ServiceTier:           serviceTier,
		ServiceTierOverridden: overridden,
		Stream:                true,
		Transport:             "ws",
		Endpoint:              "/v1/responses",
		ChannelID:             t.channelID,
		ChannelName:           t.channelName,
		ClientID:              userID,
		SessionID:             sessionID,
		APIKeyID:              t.apiKeyID,
	}
	if err := t.manager.Add(record); err != nil {
		log.Printf("⚠️ failed to create Responses WebSocket request log: %v", err)
		t.requestLogID = ""
		return
	}
	t.requestLogID = record.ID
}

func (t *responsesWebSocketLogTracker) markUpstreamRequestSent(sentAt time.Time) {
	if t == nil || sentAt.IsZero() {
		return
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.requestLogID == "" || t.completed {
		return
	}
	t.requestSentAt = sentAt
}

func (t *responsesWebSocketLogTracker) observeUpstreamMessage(payload []byte) {
	if t != nil {
		t.assignmentSlots.observe(payload)
	}
	if t == nil || t.manager == nil {
		return
	}

	t.captureDebugResponse(payload)
	t.observeFirstTokenPayload(payload)

	eventType := strings.TrimSpace(gjson.GetBytes(payload, "type").String())
	switch eventType {
	case "response.completed", "response.done", "response.incomplete":
		t.completeFromPayload(payload)
	case "error", "response.failed":
		errMsg := strings.TrimSpace(gjson.GetBytes(payload, "error.message").String())
		if errMsg == "" {
			errMsg = strings.TrimSpace(gjson.GetBytes(payload, "response.error.message").String())
		}
		if errMsg == "" {
			errMsg = "Responses WebSocket upstream error"
		}
		t.completeError(http.StatusBadGateway, errMsg)
	}
}

func (t *responsesWebSocketLogTracker) observeFirstTokenPayload(payload []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.requestLogID == "" || t.completed || len(strings.TrimSpace(string(payload))) == 0 {
		return
	}
	if !t.clientLeft {
		t.delivered.ObserveEvent(payload)
	}
	eventType := strings.TrimSpace(gjson.GetBytes(payload, "type").String())
	if t.firstPayloadTime == nil && !isResponsesWebSocketFirstTokenTerminal(eventType) {
		ts := time.Now()
		t.firstPayloadTime = &ts
	}
	if t.firstTokenDetector != nil && t.firstTokenTime == nil {
		markFirstTokenIfDetected(t.firstTokenDetector.ObserveLine("data: "+string(payload)), &t.firstTokenTime)
	}
}

func isResponsesWebSocketFirstTokenTerminal(eventType string) bool {
	eventType = strings.TrimSpace(eventType)
	if eventType == "" {
		return false
	}
	if eventType == "error" || eventType == "response.failed" || eventType == "response.incomplete" {
		return true
	}
	return isResponsesFinalizationEventType(eventType)
}

func (t *responsesWebSocketLogTracker) completeFromPayload(payload []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.requestLogID == "" || t.completed {
		return
	}

	completeTime := time.Now()
	firstTokenTime := t.firstTokenTime
	if shouldUseFirstResponsesStreamPayload(upstreamServiceType(t.upstream)) && t.firstPayloadTime != nil {
		firstTokenTime = t.firstPayloadTime
	} else if firstTokenTime == nil {
		firstTokenTime = t.firstPayloadTime
	}
	usage, responseModel := extractCodexUsageFromSSE("data: " + string(payload))
	if responseModel == "" {
		responseModel = strings.TrimSpace(gjson.GetBytes(payload, "response.model").String())
	}
	firstTokenBase := t.requestSentAt
	if firstTokenBase.IsZero() {
		firstTokenBase = t.startTime
	}
	record := &requestlog.RequestLog{
		Status:               requestlog.StatusCompleted,
		CompleteTime:         completeTime,
		DurationMs:           durationMsFromStart(firstTokenBase, completeTime),
		Type:                 upstreamServiceType(t.upstream),
		ProviderName:         upstreamName(t.upstream),
		Model:                t.model,
		ResponseModel:        responseModel,
		ServiceTier:          t.serviceTier,
		FirstTokenTime:       firstTokenTime,
		FirstTokenDurationMs: firstTokenDurationFromStart(firstTokenBase, firstTokenTime),
		HTTPStatus:           http.StatusOK,
		Stream:               true,
		Transport:            "ws",
		Endpoint:             "/v1/responses",
		ChannelID:            t.channelID,
		ChannelName:          t.channelName,
	}
	if usage.empty() && t.delivered.Tokens() > 0 {
		usage = t.estimateUsageLocked() // the upstream finished the turn without reporting usage
	}
	t.applyUsageLocked(record, usage)
	if err := t.manager.Update(t.requestLogID, record); err != nil {
		log.Printf("⚠️ failed to complete Responses WebSocket request log: %v", err)
		return
	}
	t.saveDebugLogLocked(http.StatusOK)
	t.completed = true

	// Record success metrics for this individual request
	if t.scheduler != nil {
		t.scheduler.RecordSuccessWithStatusDetail(t.channelID, true, http.StatusOK, t.model, t.channelName)
	}
	if refreshCtx := t.oauthQuotaRefreshContextLocked(); refreshCtx != nil {
		go refreshCodexOAuthQuotaAfterCompletion(refreshCtx)
	}
}

// estimateUsageLocked prices a turn from the request and the text relayed so far.
func (t *responsesWebSocketLogTracker) estimateUsageLocked() *CodexUsage {
	usage := &CodexUsage{InputTokens: utils.EstimateRequestTokens(t.debugRequest), OutputTokens: t.delivered.Tokens()}
	if gjson.GetBytes(t.debugRequest, "previous_response_id").String() != "" {
		// The request holds only what is new. The upstream resumes the rest from the last turn.
		usage.InputTokens += t.contextTokens
		usage.CachedTokens = t.contextTokens
	}
	return usage
}

// applyUsageLocked copies usage onto the record and prices it.
func (t *responsesWebSocketLogTracker) applyUsageLocked(record *requestlog.RequestLog, usage *CodexUsage) {
	if usage == nil {
		return
	}
	responseModel := record.ResponseModel
	t.contextTokens = usage.InputTokens + usage.OutputTokens
	tokens := utils.NormalizeOpenAIInputTokens(usage.InputTokens, usage.CachedTokens, usage.CacheWriteTokens, responseModel, t.model)
	record.InputTokens = tokens.InputTokens
	record.OutputTokens = usage.OutputTokens
	record.CacheCreationInputTokens = tokens.CacheCreationInputTokens
	record.CacheReadInputTokens = tokens.CacheReadInputTokens

	pricingModel := pricing.GetManager().SelectModel(t.model, responseModel)
	record.PricedByTargetModel = pricingModel == responseModel && responseModel != "" && responseModel != t.model
	if pm := pricing.GetManager(); pm != nil && pricingModel != "" {
		var multipliers *pricing.PriceMultipliers
		if t.upstream != nil {
			if channelMult := t.upstream.GetPriceMultipliers(pricingModel); channelMult != nil {
				multipliers = &pricing.PriceMultipliers{
					InputMultiplier:         channelMult.GetEffectiveMultiplier("input"),
					OutputMultiplier:        channelMult.GetEffectiveMultiplier("output"),
					CacheCreationMultiplier: channelMult.GetEffectiveMultiplier("cacheCreation"),
					CacheReadMultiplier:     channelMult.GetEffectiveMultiplier("cacheRead"),
				}
			}
		}
		breakdown := pm.CalculateCostForServiceTier(pricingModel, record.InputTokens, record.OutputTokens, record.CacheCreationInputTokens, record.CacheReadInputTokens, multipliers, billingServiceTier(t.upstream, record.ServiceTier))
		record.Price = breakdown.TotalCost
		record.InputCost = breakdown.InputCost
		record.OutputCost = breakdown.OutputCost
		record.CacheCreationCost = breakdown.CacheCreationCost
		record.CacheReadCost = breakdown.CacheReadCost
	}
}

type codexOAuthQuotaRefreshContext struct {
	cfgManager   *config.ConfigManager
	tokens       config.OAuthTokens
	upstreamName string
	channelID    int
	stableID     string
	channelName  string
}

func (t *responsesWebSocketLogTracker) oauthQuotaRefreshContextLocked() *codexOAuthQuotaRefreshContext {
	if t == nil || t.cfgManager == nil || t.upstream == nil || t.upstream.OAuthTokens == nil {
		return nil
	}
	if !strings.EqualFold(strings.TrimSpace(t.upstream.ServiceType), "openai-oauth") {
		return nil
	}

	channelName := strings.TrimSpace(t.channelName)
	if channelName == "" {
		channelName = strings.TrimSpace(t.upstream.Name)
	}

	return &codexOAuthQuotaRefreshContext{
		cfgManager:   t.cfgManager,
		tokens:       *t.upstream.OAuthTokens,
		upstreamName: strings.TrimSpace(t.upstream.Name),
		channelID:    t.channelID,
		stableID:     strings.TrimSpace(t.upstream.ID),
		channelName:  channelName,
	}
}

func refreshCodexOAuthQuotaAfterCompletion(refreshCtx *codexOAuthQuotaRefreshContext) {
	if refreshCtx == nil {
		return
	}

	accessToken, accountID, updatedTokens, err := codexTokenManager.GetValidToken(&refreshCtx.tokens)
	if err != nil {
		log.Printf("⚠️ [OAuth] failed to get token for quota refresh: %v", err)
		return
	}
	if updatedTokens != nil && refreshCtx.cfgManager != nil {
		if saveErr := refreshCtx.cfgManager.UpdateResponsesOAuthTokensByName(refreshCtx.upstreamName, updatedTokens); saveErr != nil {
			log.Printf("⚠️ [OAuth] failed to save refreshed token before quota refresh: %v", saveErr)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	codexInfo, err := fetchCodexOAuthUsageQuota(ctx, accessToken, accountID)
	if err != nil {
		log.Printf("⚠️ [OAuth] failed to refresh Codex quota after completion: %v", err)
		return
	}
	if err := quota.GetManager().UpdateCodexQuotaForChannel(refreshCtx.channelID, refreshCtx.stableID, refreshCtx.channelName, codexInfo); err != nil {
		log.Printf("⚠️ [OAuth] failed to persist Codex quota after completion: %v", err)
	}
}

// rejectAnswer ends the turn because the upstream answered with a model the rule does not accept.
func (t *responsesWebSocketLogTracker) rejectAnswer(payload []byte, served, message string) {
	if t == nil || t.manager == nil {
		return
	}
	t.captureDebugResponse(payload)
	t.mu.Lock()
	defer t.mu.Unlock()
	t.rejectedModel = served
	t.completeErrorLocked(http.StatusBadGateway, message)
}

func (t *responsesWebSocketLogTracker) completeError(status int, message string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.completeErrorLocked(status, message)
}

func (t *responsesWebSocketLogTracker) completeErrorLocked(status int, message string) {
	if t.requestLogID == "" || t.completed {
		return
	}
	completeTime := time.Now()
	firstTokenBase := t.requestSentAt
	if firstTokenBase.IsZero() {
		firstTokenBase = t.startTime
	}
	firstTokenTime := t.firstTokenTime
	if shouldUseFirstResponsesStreamPayload(upstreamServiceType(t.upstream)) && t.firstPayloadTime != nil {
		firstTokenTime = t.firstPayloadTime
	}
	record := &requestlog.RequestLog{
		Status:               requestlog.StatusError,
		CompleteTime:         completeTime,
		DurationMs:           durationMsFromStart(firstTokenBase, completeTime),
		Type:                 upstreamServiceType(t.upstream),
		ProviderName:         upstreamName(t.upstream),
		Model:                t.model,
		HTTPStatus:           status,
		FirstTokenTime:       firstTokenTime,
		FirstTokenDurationMs: firstTokenDurationFromStart(firstTokenBase, firstTokenTime),
		Stream:               true,
		Transport:            "ws",
		Endpoint:             "/v1/responses",
		ChannelID:            t.channelID,
		ChannelName:          t.channelName,
		Error:                message,
		UpstreamError:        message,
	}
	if status == 499 {
		record.UpstreamError = ""
	}
	if t.rejectedModel != "" {
		record.ResponseModel = t.rejectedModel
		record.FailoverInfo = requestlog.FormatFailoverInfo(http.StatusOK, "model_mismatch", requestlog.FailoverActionFailover, t.rejectedModel)
	}
	if t.clientLeft && t.delivered.Tokens() > 0 {
		t.applyUsageLocked(record, t.estimateUsageLocked())
	}
	if err := t.manager.Update(t.requestLogID, record); err != nil {
		log.Printf("⚠️ failed to mark Responses WebSocket request log error: %v", err)
		return
	}
	t.saveDebugLogLocked(status)
	t.completed = true

	// Client disconnects must not penalize upstream channel health.
	if t.scheduler != nil && status != 499 {
		t.scheduler.RecordFailureWithStatusDetail(t.channelID, true, status, t.model, t.channelName)
	}
}

func (t *responsesWebSocketLogTracker) captureDebugResponse(payload []byte) {
	if !t.debugEnabled {
		return
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.debugResponse.Len() > 0 {
		t.debugResponse.WriteByte('\n')
	}
	t.debugResponse.Write(payload)
}

func (t *responsesWebSocketLogTracker) saveDebugLogLocked(status int) {
	if !t.debugEnabled || t.manager == nil || t.requestLogID == "" {
		return
	}

	requestBody := t.truncateDebugBody(t.debugRequest)
	responseBody := t.truncateDebugBody(t.debugResponse.Bytes())
	entry := &requestlog.DebugLogEntry{
		RequestID:        t.requestLogID,
		RequestMethod:    http.MethodGet,
		RequestPath:      "/v1/responses",
		RequestHeaders:   requestlog.HttpHeadersToMap(t.header),
		RequestBody:      string(requestBody),
		RequestBodySize:  len(t.debugRequest),
		ResponseStatus:   status,
		ResponseHeaders:  map[string]string{"Content-Type": "application/jsonl"},
		ResponseBody:     string(responseBody),
		ResponseBodySize: t.debugResponse.Len(),
	}

	if err := t.manager.AddDebugLog(entry); err != nil {
		log.Printf("⚠️ Failed to save Responses WebSocket debug log: %v", err)
	}
}

func (t *responsesWebSocketLogTracker) truncateDebugBody(body []byte) []byte {
	if t.debugMaxBytes <= 0 || len(body) <= t.debugMaxBytes {
		return append([]byte(nil), body...)
	}
	truncated := append([]byte(nil), body[:t.debugMaxBytes]...)
	truncated = append(truncated, []byte("\n... [truncated]")...)
	return truncated
}

// clientGone records that the client side ended the connection, and reports whether a turn is still
// running upstream.
func (t *responsesWebSocketLogTracker) clientGone() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.clientLeft = true
	return t.requestLogID != "" && !t.completed
}

func (t *responsesWebSocketLogTracker) turnOpen() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.requestLogID != "" && !t.completed
}

func (t *responsesWebSocketLogTracker) finish(proxyErr error) {
	if t == nil || t.manager == nil {
		return
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if t.requestLogID == "" || t.completed {
		return
	}
	if proxyErr == nil {
		t.completeErrorLocked(499, "websocket closed before response.completed")
		return
	}
	t.completeErrorLocked(responsesWebSocketCloseStatus(proxyErr), proxyErr.Error())
}

func (t *responsesWebSocketLogTracker) hadAnyRequests() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.requestCount > 0
}

func extractConversationIDFromHeaders(headers http.Header, payload []byte) string {
	if convID := strings.TrimSpace(headers.Get("Conversation_id")); convID != "" {
		return convID
	}
	if sessID := strings.TrimSpace(headers.Get("X-Claude-Code-Session-Id")); sessID != "" {
		return sessID
	}
	if sessID := strings.TrimSpace(headers.Get("Session_id")); sessID != "" {
		return sessID
	}
	if promptCacheKey := strings.TrimSpace(gjson.GetBytes(payload, "prompt_cache_key").String()); promptCacheKey != "" {
		return promptCacheKey
	}
	if userID := strings.TrimSpace(gjson.GetBytes(payload, "metadata.user_id").String()); userID != "" {
		return userID
	}
	return ""
}

func upstreamServiceType(upstream *config.UpstreamConfig) string {
	if upstream == nil {
		return ""
	}
	return upstream.ServiceType
}

func upstreamName(upstream *config.UpstreamConfig) string {
	if upstream == nil {
		return ""
	}
	return upstream.Name
}

// The side identifies the observed failed connection, not the ultimate cause
// (a client read EOF may also originate in its intervening network/proxy).
type responsesWebSocketRelayError struct {
	side, operation string
	err             error
}

func (e *responsesWebSocketRelayError) Error() string {
	return fmt.Sprintf("websocket %s %s: %v", e.side, e.operation, e.err)
}

func (e *responsesWebSocketRelayError) Unwrap() error { return e.err }

// isResponsesWebSocketNormalClose reports whether the peer ended the session with a
// close handshake rather than losing the connection.
func isResponsesWebSocketNormalClose(err error) bool {
	return websocket.IsCloseError(err,
		websocket.CloseNormalClosure,
		websocket.CloseGoingAway,
		websocket.CloseNoStatusReceived)
}

func responsesWebSocketCloseStatus(err error) int {
	var relayErr *responsesWebSocketRelayError
	if errors.As(err, &relayErr) && relayErr.side == "client" {
		return 499
	}
	return http.StatusBadGateway
}

// responsesWebSocketDrainGrace is how long the upstream may still finish a turn after the client left,
// so that it can be billed from real usage. It is short because relays allow one response in flight
// per key: holding the old turn open would refuse the one the user sends right after interrupting.
const responsesWebSocketDrainGrace = 2 * time.Second

func proxyResponsesWebSocketFrames(clientConn *websocket.Conn, upstreamConn *websocket.Conn, logTracker *responsesWebSocketLogTracker, guard *responsesWebSocketRouteGuard, authorizer *responsesWebSocketRequestAuthorizer) error {
	closeOnce := sync.Once{}
	closeBoth := func() {
		closeOnce.Do(func() {
			_ = clientConn.Close()
			_ = upstreamConn.Close()
		})
	}

	// Whichever side ends first decides how the connection closes. When it is the client, an open
	// turn keeps the upstream side reading for a moment.
	var endOnce sync.Once
	var endErr error
	var draining atomic.Bool
	clientEnded := func(err error) {
		endOnce.Do(func() {
			endErr = err
			if !logTracker.clientGone() {
				closeBoth()
				return
			}
			draining.Store(true)
			_ = upstreamConn.SetReadDeadline(time.Now().Add(responsesWebSocketDrainGrace))
			_ = clientConn.Close()
		})
	}
	upstreamEnded := func(err error) {
		endOnce.Do(func() { endErr = err })
		closeBoth()
	}

	// Gorilla permits only one concurrent writer per connection. The upstream→client
	// goroutine writes relayed frames while the client→upstream goroutine writes guard
	// rejections, so every write to the client is serialized through this lock.
	var clientWriteMu sync.Mutex
	writeToConn := func(dst *websocket.Conn, msgType int, payload []byte) error {
		if dst == clientConn {
			clientWriteMu.Lock()
			defer clientWriteMu.Unlock()
		}
		return dst.WriteMessage(msgType, payload)
	}

	copyFrames := func(dst *websocket.Conn, src *websocket.Conn) error {
		for {
			msgType, payload, err := src.ReadMessage()
			if err != nil {
				// A close handshake is how a session ends, from either side. Reporting it
				// as a relay error makes every clean upstream teardown a 502 that also
				// counts against channel health, which trips the circuit breaker on a
				// channel that is working. Only an abrupt loss is classified by side.
				if isResponsesWebSocketNormalClose(err) {
					return nil
				}
				side := "upstream"
				if src == clientConn {
					side = "client"
				}
				return &responsesWebSocketRelayError{side: side, operation: "read", err: err}
			}
			if msgType != websocket.TextMessage && msgType != websocket.BinaryMessage {
				continue
			}
			// Before anything reads the frame's type or model.
			if src == clientConn && hasAmbiguousRequestKeys(payload) {
				if writeErr := writeToConn(clientConn, websocket.TextMessage, ambiguousFrameError()); writeErr != nil {
					return &responsesWebSocketRelayError{side: "client", operation: "write", err: writeErr}
				}
				continue
			}
			requestModel := strings.TrimSpace(gjson.GetBytes(payload, "model").String())
			var overridden bool
			if logTracker != nil && src == clientConn {
				payload, overridden = prepareResponsesWebSocketClientPayload(logTracker.upstream, payload)
			}
			// Authorization runs before routing: a request the key may not make must be refused
			// whether or not this connection could have carried it.
			if authorizer != nil && src == clientConn {
				if errFrame, ok := authorizer.authorize(payload); !ok {
					if writeErr := writeToConn(clientConn, websocket.TextMessage, errFrame); writeErr != nil {
						return &responsesWebSocketRelayError{side: "client", operation: "write", err: writeErr}
					}
					if authorizer.revoked {
						return nil // nothing on this connection can be authorized any more
					}
					continue
				}
			}
			if guard != nil && src == clientConn {
				routed, errFrame, ok := guard.apply(payload)
				if !ok {
					// Reject without forwarding: this connection owns its upstream and
					// must not carry a request that belongs to another channel.
					if writeErr := writeToConn(clientConn, websocket.TextMessage, errFrame); writeErr != nil {
						return &responsesWebSocketRelayError{side: "client", operation: "write", err: writeErr}
					}
					continue
				}
				payload = routed
			}
			if guard != nil && src == clientConn {
				if err := guard.slots.acquire(payload); err != nil {
					if writeErr := writeToConn(clientConn, websocket.TextMessage, responsesWebSocketErrorFrame(guard.sanitize, http.StatusTooManyRequests, "upstream_capacity_unavailable", err.Error())); writeErr != nil {
						return writeErr
					}
					continue
				}
			}
			if src == upstreamConn && !draining.Load() {
				if served, ok := guard.acceptsAnswer(payload); !ok {
					// This connection holds the state of the conversation, so the turn cannot
					// move to a backup here. Codex reconnects on this error and sends the
					// conversation again, which is then routed anew.
					message := fmt.Sprintf("the channel answered with model '%s', which the composite rule does not accept", served)
					logTracker.rejectAnswer(payload, served, message)
					if writeErr := writeToConn(clientConn, websocket.TextMessage, responsesWebSocketErrorFrame(guard.sanitize, http.StatusBadGateway, "response_model_not_accepted", message)); writeErr != nil {
						return &responsesWebSocketRelayError{side: "client", operation: "write", err: writeErr}
					}
					return nil
				}
			}
			if logTracker != nil {
				if src == clientConn {
					logTracker.observeClientMessage(payload, requestModel, overridden)
				} else {
					logTracker.observeUpstreamMessage(payload)
				}
			}
			if src == upstreamConn && draining.Load() {
				if !logTracker.turnOpen() {
					return nil
				}
				continue
			}
			if src == upstreamConn {
				// After the tracker, so the request log keeps the upstream's own wording.
				payload = sanitizeStreamErrorPayload(authorizer != nil && authorizer.sanitize, payload)
			}
			sentAt := time.Now()
			if logTracker != nil && src == clientConn && strings.TrimSpace(gjson.GetBytes(payload, "type").String()) == "response.create" {
				logTracker.markUpstreamRequestSent(sentAt)
			}
			if err := writeToConn(dst, msgType, payload); err != nil {
				if dst != clientConn {
					err = &responsesWebSocketRelayError{side: "upstream", operation: "write", err: err}
					upstreamEnded(err)
					return err
				}
				err = &responsesWebSocketRelayError{side: "client", operation: "write", err: err}
				clientEnded(err)
				if !draining.Load() {
					return err
				}
			}
		}
	}

	var sides sync.WaitGroup
	sides.Go(func() { clientEnded(copyFrames(upstreamConn, clientConn)) })
	sides.Go(func() { upstreamEnded(copyFrames(clientConn, upstreamConn)) })
	sides.Wait()
	return endErr
}

func prepareResponsesWebSocketClientPayload(upstream *config.UpstreamConfig, payload []byte) ([]byte, bool) {
	if upstream == nil || !isResponsesFastModeUpstream(upstream.ServiceType) {
		return payload, false
	}
	if strings.TrimSpace(gjson.GetBytes(payload, "type").String()) != "response.create" {
		return payload, false
	}

	resolved, _, _, overridden, err := resolveEffectiveResponsesServiceTier(payload, upstream)
	if err != nil {
		return payload, false
	}
	payload = resolved
	if upstream.ServiceType != "openai-oauth" {
		return payload, overridden
	}
	var frame map[string]interface{}
	if err := json.Unmarshal(payload, &frame); err != nil {
		return payload, overridden
	}
	sanitizeCodexOAuthEncryptedReasoningState(frame)
	sanitized, err := json.Marshal(frame)
	if err != nil {
		return payload, overridden
	}
	return sanitized, overridden
}

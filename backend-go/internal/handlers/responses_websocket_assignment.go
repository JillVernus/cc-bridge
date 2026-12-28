package handlers

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/scheduler"
	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/tidwall/gjson"
)

// serveAssignedResponsesWebSocket defers selection until the model arrives, then keeps provider state on that connection.
// Never replay an in-flight turn elsewhere: response IDs and encrypted reasoning belong to the connection.
func serveAssignedResponsesWebSocket(
	c *gin.Context,
	envCfg *config.EnvConfig,
	cfgManager *config.ConfigManager,
	channelScheduler *scheduler.ChannelScheduler,
	reqLogManager *requestlog.Manager,
	channelRateLimiter *middleware.ChannelRateLimiter,
	authorizer *responsesWebSocketRequestAuthorizer,
	failoverTracker *config.FailoverTracker,
) {
	if channelScheduler == nil {
		c.JSON(http.StatusNotFound, gin.H{
			"error":   "Responses WebSocket disabled",
			"message": "model-assigned Responses WebSocket routing is unavailable",
			"path":    c.Request.URL.Path,
		})
		return
	}

	sanitize := shouldSanitizeUpstreamError(c)

	clientConn, err := upgradeResponsesWebSocketClient(c, envCfg)
	if err != nil {
		return
	}
	defer clientConn.Close()

	firstFrame, pendingFrames, err := readFirstResponsesCreateFrame(clientConn)
	if err != nil {
		_ = clientConn.WriteMessage(websocket.TextMessage, responsesWebSocketErrorFrame(sanitize, http.StatusBadRequest, "route_unresolved", err.Error()))
		return
	}

	model := strings.TrimSpace(gjson.GetBytes(firstFrame, "model").String())
	if model == "" {
		_ = clientConn.WriteMessage(websocket.TextMessage, responsesWebSocketErrorFrame(sanitize, http.StatusBadRequest, "model_required", "the first request must specify a model"))
		return
	}

	// Re-check any resolved composite target against its own pool permissions.
	allowedChannelsMsg, allowedChannelsResp := responsesAllowedChannels(c)
	if value, exists := c.Get(middleware.ContextKeyValidatedKey); exists {
		if key, ok := value.(*apikey.ValidatedKey); ok && !key.CheckModelPermission(model) {
			_ = clientConn.WriteMessage(websocket.TextMessage, responsesWebSocketErrorFrame(sanitize, http.StatusForbidden, "model_not_allowed", "model is not allowed"))
			return
		}
	}
	applyAPIKeyModelAssignment(c, "responses", model)
	if assignedID := scheduler.AssignedChannel(c.Request.Context(), "responses"); assignedID != "" {
		for _, channel := range cfgManager.GetConfig().ResponsesUpstream {
			if channel.ID == assignedID && !isResponsesWebSocketEligible(&channel) {
				_ = clientConn.WriteMessage(websocket.TextMessage, responsesWebSocketErrorFrame(sanitize, http.StatusServiceUnavailable, "route_unavailable", "assigned upstream does not support Responses WebSocket"))
				return
			}
		}
	}
	selection, err := channelScheduler.SelectChannel(c.Request.Context(), "", responsesWebSocketExcludedChannels(cfgManager.GetConfig()), true, allowedChannelsResp, model)
	if err != nil {
		status, code := http.StatusServiceUnavailable, "route_unavailable"
		if errors.Is(err, scheduler.ErrCompositeNoRouteForModel) {
			status, code = http.StatusBadRequest, "composite_no_route"
		}
		_ = clientConn.WriteMessage(websocket.TextMessage, responsesWebSocketErrorFrame(sanitize, status, code, err.Error()))
		return
	}
	upstream := selection.Upstream

	var upstreamConn *websocket.Conn
	excluded := responsesWebSocketExcludedChannels(cfgManager.GetConfig())
	attempts := len(cfgManager.GetConfig().ResponsesUpstream) + 1
	channelAttempts := 0
	for channelAttempts < attempts {
		if !responsesWebSocketTargetFilter(upstream, selection.TargetPool) || !isResolvedTargetAllowedForPool(upstream.ID, selection.TargetPool, allowedChannelsMsg, allowedChannelsResp) {
			_ = clientConn.WriteMessage(websocket.TextMessage, responsesWebSocketErrorFrame(sanitize, http.StatusForbidden, "route_unavailable", "selected route is not allowed for this connection"))
			return
		}
		upstreamURL, upstreamHeaders, buildErr := buildResponsesWebSocketUpstream(c, cfgManager, upstream)
		if buildErr != nil {
			_ = clientConn.WriteMessage(websocket.TextMessage, responsesWebSocketErrorFrame(sanitize, http.StatusBadGateway, "upstream_unavailable", buildErr.Error()))
			return
		}
		var dialResp *http.Response
		upstreamConn, dialResp, err = dialResponsesWebSocket(c.Request.Context(), upstreamURL, upstreamHeaders, upstream)
		if err == nil {
			if failoverTracker != nil {
				failoverTracker.ResetOnSuccess(selection.ChannelIndex, strings.TrimPrefix(upstreamHeaders.Get("Authorization"), "Bearer "))
			}
			break
		}
		status := http.StatusBadGateway
		var body []byte
		if dialResp != nil {
			status = dialResp.StatusCode
			if dialResp.Body != nil {
				var readErr error
				body, readErr = io.ReadAll(io.LimitReader(dialResp.Body, 1<<20))
				if readErr != nil {
					log.Printf("failed to read WebSocket handshake error: %v", readErr)
				}
				dialResp.Body.Close()
			}
		}
		canFailover := false
		if failoverTracker != nil {
			fc := cfgManager.GetFailoverConfig()
			credential := strings.TrimPrefix(upstreamHeaders.Get("Authorization"), "Bearer ")
			decision := failoverTracker.DecideAction(selection.ChannelIndex, credential, status, body, &fc)
			applyAssignedFailoverState(cfgManager, reqLogManager, upstream, "responses", credential, status, decision)
			canFailover = decision.Action == config.ActionFailoverKey || decision.Action == config.ActionSuspendChan
			if decision.Action == config.ActionRetrySameKey {
				timer := time.NewTimer(decision.Wait)
				select {
				case <-c.Request.Context().Done():
					timer.Stop()
					return
				case <-timer.C:
				}
				continue
			}
		}
		if !canFailover {
			_ = clientConn.WriteMessage(websocket.TextMessage, responsesWebSocketErrorFrame(sanitize, status, "upstream_unavailable", "could not connect to the selected upstream"))
			return
		}
		channelAttempts++
		excluded[selection.ChannelIndex] = true
		selection, err = channelScheduler.SelectChannel(c.Request.Context(), "", excluded, true, allowedChannelsResp, model)
		if err != nil {
			_ = clientConn.WriteMessage(websocket.TextMessage, responsesWebSocketErrorFrame(sanitize, http.StatusServiceUnavailable, "route_unavailable", err.Error()))
			return
		}
		upstream = selection.Upstream
	}
	if upstreamConn == nil {
		_ = clientConn.WriteMessage(websocket.TextMessage, responsesWebSocketErrorFrame(sanitize, http.StatusServiceUnavailable, "upstream_unavailable", "all connection attempts failed"))
		return
	}
	defer upstreamConn.Close()
	log.Printf("[Model assignment/Responses WS] channel [%d] %s for model %s", selection.ChannelIndex, upstream.Name, model)

	unregisterWebSocket := activeResponsesWebSockets.Register(selection.ChannelIndex, strings.TrimSpace(upstream.ID), clientConn, upstreamConn)
	defer unregisterWebSocket()

	slotContext, cancelSlots := context.WithCancel(c.Request.Context())
	slots := &responsesWebSocketAssignmentSlots{ctx: slotContext, cancel: cancelSlots, limiter: channelRateLimiter, upstream: upstream}
	defer slots.close()
	authorizer.bindRoute(func(key *apikey.ValidatedKey) bool {
		allowedMessages, allowedResponses := key.GetAllowedChannelsByType("messages"), key.GetAllowedChannelsByType("responses")
		return isResolvedTargetAllowedForPool(upstream.ID, selection.TargetPool, allowedMessages, allowedResponses)
	})
	guard := &responsesWebSocketRouteGuard{
		composite:       selection.CompositeUpstream,
		targetChannelID: strings.TrimSpace(upstream.ID),
		sanitize:        sanitize,
		slots:           slots,
		scheduler:       channelScheduler,
	}

	guard.assignedModel = model
	if value, exists := c.Get(middleware.ContextKeyValidatedKey); exists {
		guard.assignmentKey, _ = value.(*apikey.ValidatedKey)
	}
	if upstream.ContinueThinkingEnabled && continueThinkingApplies(upstream) {
		fc := &wsFoldContext{c: c, envCfg: envCfg, cfgManager: cfgManager, reqLog: reqLogManager, scheduler: channelScheduler, upstream: upstream, channelID: selection.ChannelIndex, channelName: upstream.Name, authorizer: authorizer, routeGuard: guard}
		if err := foldResponsesWebSocketFrames(fc, clientConn, upstreamConn, append(pendingFrames, firstFrame)...); err != nil {
			log.Printf("model-assigned WebSocket fold ended: %v", err)
		}
		return
	}
	logTracker := newResponsesWebSocketLogTracker(c, cfgManager, reqLogManager, upstream, selection, channelScheduler)
	logTracker.assignmentSlots = slots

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
		if err := slots.acquire(payload); err != nil {
			_ = clientConn.WriteMessage(websocket.TextMessage, responsesWebSocketErrorFrame(sanitize, http.StatusTooManyRequests, "upstream_capacity_unavailable", err.Error()))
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

	relayErr := proxyResponsesWebSocketFrames(clientConn, upstreamConn, logTracker, guard, authorizer)
	logTracker.finish(relayErr)

	if relayErr != nil && responsesWebSocketCloseStatus(relayErr) != 499 && !logTracker.hadAnyRequests() {
		channelScheduler.RecordFailure(responsesWebSocketMetricsIndex(selection), true)
	}
}

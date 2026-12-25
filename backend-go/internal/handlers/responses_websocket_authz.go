package handlers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"

	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/credit"
	"github.com/JillVernus/cc-bridge/internal/middleware"
)

// responsesWebSocketRequestAuthorizer re-runs, for every `response.create` frame, the checks the
// HTTP path runs for every request.
//
// The transports are not equivalent: `POST /v1/responses` carries one billable request per
// authorised HTTP call, so route middleware is enough. `GET /v1/responses` authorises once at the
// upgrade and then carries an unbounded number of billable requests over one long-lived
// connection — Codex keeps a session open for as long as it is running. Anything checked only at
// the upgrade is therefore checked once and then never again:
//
//   - the API key's allowed models were not checked at all (CheckModelPermission had no
//     WebSocket call site), so a key restricted to one model could reach any model the selected
//     upstream serves;
//
//   - credit balance and the per-key request rate limit were checked at the upgrade, so a user
//     could keep submitting requests after exhausting their credit.
//
//   - the key itself was validated once, so revoking, disabling or rotating it, disabling its
//     owner or narrowing its permissions did not reach a connection that was already open.
//
// The key and the user are re-resolved per request rather than cached, matching the HTTP
// middleware: it costs the same lookups an HTTP request pays, and it is what makes a change take
// effect on an open connection instead of at the next reconnect.
type responsesWebSocketRequestAuthorizer struct {
	validatedKey *apikey.ValidatedKey

	// revalidate checks the key presented at the upgrade again. It takes the key itself, not its
	// ID, because rotation keeps the ID and replaces the secret. Nil without a key manager.
	revalidate func() *apikey.ValidatedKey
	// routeAllowed reports whether a key may still use the channel this connection is bound to.
	routeAllowed func(*apikey.ValidatedKey) bool
	// revoked is set once the key stops validating; the connection must then be closed. Only the
	// goroutine that reads client frames touches it.
	revoked bool

	// connCtx is the upgrade request's context, which lives as long as the relay does. The
	// credit lookup is bound to it so a closed connection cannot leave a query running.
	connCtx       context.Context
	creditChecker middleware.CreditChecker
	ownerUserID   string

	rateLimiter        *middleware.RateLimiter
	rateLimitClientKey string
	rateLimitCustomRPM int

	// sanitize hides upstream detail from portal users, exactly as the composite guard does.
	sanitize bool
}

// newResponsesWebSocketRequestAuthorizer captures what the per-frame checks need from the
// upgrade request. It returns nil when nothing is enforceable, so the relay keeps its fast path:
// a master-key deployment with no per-key restrictions authorises nothing per request today and
// must not start paying for a check that cannot fail.
func newResponsesWebSocketRequestAuthorizer(
	c *gin.Context,
	creditChecker middleware.CreditChecker,
	rateLimiter *middleware.RateLimiter,
	keyManager *apikey.Manager,
) *responsesWebSocketRequestAuthorizer {
	if c == nil {
		return nil
	}

	authorizer := &responsesWebSocketRequestAuthorizer{
		connCtx:  c.Request.Context(),
		sanitize: shouldSanitizeUpstreamError(c),
	}

	if vk, exists := c.Get(middleware.ContextKeyValidatedKey); exists {
		if validatedKey, ok := vk.(*apikey.ValidatedKey); ok && validatedKey != nil {
			authorizer.validatedKey = validatedKey
			if presented := middleware.PresentedAPIKey(c); keyManager != nil && presented != "" {
				authorizer.revalidate = func() *apikey.ValidatedKey { return keyManager.Validate(presented) }
			}
			if !middleware.IsNilCreditChecker(creditChecker) && strings.TrimSpace(validatedKey.OwnerUserID) != "" {
				authorizer.creditChecker = creditChecker
				authorizer.ownerUserID = strings.TrimSpace(validatedKey.OwnerUserID)
			}
		}
	}

	if rateLimiter != nil {
		authorizer.rateLimiter = rateLimiter
		authorizer.rateLimitClientKey = middleware.RateLimitClientKey(c)
		if rpm, exists := c.Get(middleware.ContextKeyRateLimitRPM); exists {
			if rpmValue, ok := rpm.(int); ok {
				authorizer.rateLimitCustomRPM = rpmValue
			}
		}
	}

	if authorizer.validatedKey == nil && authorizer.rateLimiter == nil {
		return nil
	}
	return authorizer
}

// bindRoute records which channel the connection was bound to, once that is known.
func (a *responsesWebSocketRequestAuthorizer) bindRoute(allowed func(*apikey.ValidatedKey) bool) {
	if a != nil {
		a.routeAllowed = allowed
	}
}

// refreshKey applies the key's current state. It returns ok=false with an error frame when the
// request, or the whole connection, is no longer allowed.
func (a *responsesWebSocketRequestAuthorizer) refreshKey() ([]byte, bool) {
	if a.revalidate == nil {
		return nil, true
	}
	key := a.revalidate()
	if key == nil {
		a.revoked = true
		return responsesWebSocketErrorFrame(a.sanitize, http.StatusUnauthorized, "unauthorized",
			"Invalid proxy access key"), false
	}
	a.validatedKey = key
	a.rateLimitCustomRPM = key.RateLimitRPM
	if !key.CheckEndpointPermission("responses") {
		return responsesWebSocketErrorFrame(a.sanitize, http.StatusForbidden, "ENDPOINT_NOT_ALLOWED",
			"Endpoint /v1/responses not allowed for this API key"), false
	}
	if a.routeAllowed != nil && !a.routeAllowed(key) {
		return responsesWebSocketErrorFrame(a.sanitize, http.StatusForbidden, "CHANNEL_NOT_ALLOWED",
			"channel not allowed for this API key"), false
	}
	return nil, true
}

// authorize decides whether a client frame may be forwarded. It returns ok=false with an error
// frame to send back instead, mirroring the composite route guard's contract.
//
// Only `response.create` is a request; everything else on this connection (cancellations, pings,
// protocol chatter) is relayed untouched.
func (a *responsesWebSocketRequestAuthorizer) authorize(payload []byte) ([]byte, bool) {
	if a == nil {
		return nil, true
	}
	if strings.TrimSpace(gjson.GetBytes(payload, "type").String()) != "response.create" {
		return nil, true
	}

	if errFrame, ok := a.refreshKey(); !ok {
		return errFrame, false
	}

	if a.validatedKey != nil {
		model := strings.TrimSpace(gjson.GetBytes(payload, "model").String())
		// An absent model means the upstream picks its default; there is nothing to match a
		// restriction against, and the HTTP path treats the empty string the same way.
		if model != "" && !a.validatedKey.CheckModelPermission(model) {
			return responsesWebSocketErrorFrame(a.sanitize, http.StatusForbidden, "MODEL_NOT_ALLOWED",
				fmt.Sprintf("Model %s not allowed for this API key", model)), false
		}
	}

	if a.rateLimiter != nil {
		if info := a.rateLimiter.CheckWithCustomLimit(a.rateLimitClientKey, a.rateLimitCustomRPM); !info.Allowed {
			log.Printf("🚫 [API Rate Limit] Client %s exceeded request limit over WebSocket (custom=%d)",
				a.rateLimitClientKey, a.rateLimitCustomRPM)
			return responsesWebSocketErrorFrame(a.sanitize, http.StatusTooManyRequests, "rate_limited",
				"Too Many Requests"), false
		}
	}

	if a.creditChecker != nil {
		ctx := a.connCtx
		if ctx == nil {
			ctx = context.Background()
		}
		user, err := a.creditChecker.ResolveUser(ctx, a.ownerUserID)
		if err != nil || user == nil {
			// The owner disappeared or cannot be read mid-connection; refuse the request rather
			// than bill an account we can no longer resolve.
			return responsesWebSocketErrorFrame(a.sanitize, http.StatusUnauthorized, "unauthorized",
				"Invalid proxy access key"), false
		}
		if err := a.creditChecker.CheckUserCanSpend(ctx, user.ID, user.Role); err != nil {
			if errors.Is(err, credit.ErrInsufficientCredit) {
				return responsesWebSocketErrorFrame(a.sanitize, http.StatusPaymentRequired, "INSUFFICIENT_CREDIT",
					"insufficient credit"), false
			}
			return responsesWebSocketErrorFrame(a.sanitize, http.StatusInternalServerError, "credit_check_failed",
				"credit check failed"), false
		}
	}

	return nil, true
}

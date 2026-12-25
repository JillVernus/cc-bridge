package middleware

import (
	"context"
	"crypto/subtle"
	"errors"
	"log"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/credit"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
)

// Context keys for storing validated API key info
const (
	ContextKeyAPIKeyID        = "apiKeyID"
	ContextKeyAPIKeyName      = "apiKeyName"
	ContextKeyAPIKeyIsAdmin   = "apiKeyIsAdmin"
	ContextKeyIsBootstrap     = "isBootstrapAdmin"
	ContextKeyRateLimitRPM    = "rateLimitRPM"
	ContextKeyValidatedKey    = "validatedKey" // Full ValidatedKey struct for permission checks
	ContextKeyAPIKeyOwnerID   = "apiKeyOwnerID"
	ContextKeyAPIKeyOwnerRole = "apiKeyOwnerRole"
	ContextKeyWebUserID       = "webUserID"
	ContextKeyWebUsername     = "webUsername"
	ContextKeyWebUserRole     = "webUserRole"
	ContextKeyWebUser         = "webUser"

	// Endpoint permission token for non-admin access to:
	// GET /api/messages/channels/current
	EndpointPermissionMessagesChannelCurrent = "messages_current_channel"
)

type CreditChecker interface {
	CheckUserCanSpend(ctx context.Context, userID, role string) error
	ResolveUser(ctx context.Context, userID string) (*webauth.User, error)
}

const (
	WebSessionCookieName = "cc_bridge_session"

	webSessionCookieName = WebSessionCookieName
	contextKeyWebSession = "webSession"
)

// secureCompare performs a constant-time comparison of two strings
// to prevent timing attacks
func secureCompare(a, b string) bool {
	// Both strings must be non-empty and equal length for constant-time comparison
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func WebAuthMiddleware(envCfg *config.EnvConfig, cfgManager *config.ConfigManager) gin.HandlerFunc {
	return WebAuthMiddlewareWithAPIKey(envCfg, cfgManager, nil)
}

func WebAuthMiddlewareWithAPIKey(envCfg *config.EnvConfig, cfgManager *config.ConfigManager, apiKeyManager *apikey.Manager) gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path

		if path == envCfg.HealthCheckPath {
			c.Next()
			return
		}

		if envCfg.IsDevelopment() && path == "/admin/dev/info" {
			if !validateAndSetContext(c, envCfg, apiKeyManager, true) {
				return
			}
			c.Next()
			return
		}

		if path == "/admin/config/reload" {
			if !validateAndSetContext(c, envCfg, apiKeyManager, true) {
				return
			}
			c.Next()
			return
		}

		if isStaticResource(path) {
			c.Next()
			return
		}

		if isProxyAPIPath(path) {
			c.Next()
			return
		}

		if path == "/api/messages/channels/current" {
			if !validateAndSetContext(c, envCfg, apiKeyManager, false) {
				return
			}
			if !checkMessagesCurrentChannelPermission(c) {
				return
			}
			c.Next()
			return
		}
		if path == "/api/logs/hooks/anthropic" {
			if !validateAndSetContext(c, envCfg, apiKeyManager, true) {
				return
			}
			c.Next()
			return
		}

		if !envCfg.EnableWebUI {
			c.JSON(404, gin.H{
				"error":   "Web UI disabled",
				"message": "This server is running in API-only mode. Please use the API endpoints.",
			})
			c.Abort()
			return
		}

		if path == "/" || path == "/index.html" || (!strings.Contains(path, ".") && !strings.HasPrefix(path, "/api")) {
			c.Next()
			return
		}

		if strings.HasPrefix(path, "/api") {
			// Special case: allow non-admin API keys with explicit endpoint permission.
			if path == "/api/messages/channels/current" {
				if !validateAndSetContext(c, envCfg, apiKeyManager, false) {
					return
				}
				if !checkMessagesCurrentChannelPermission(c) {
					return
				}
			} else {
				if !validateAndSetContext(c, envCfg, apiKeyManager, true) {
					return
				}
			}
		}

		c.Next()
	}
}

// validateAndSetContext validates the API key and sets context values
// Returns true if validation passed, false if request was aborted
func validateAndSetContext(c *gin.Context, envCfg *config.EnvConfig, apiKeyManager *apikey.Manager, requireAdmin bool) bool {
	providedKey := getAPIKey(c)
	clientIP := c.ClientIP()
	timestamp := time.Now().Format(time.RFC3339)
	logPath := sanitizePathForLogs(c.Request.URL.Path)

	// Try SQLite API keys first (if manager is available)
	if apiKeyManager != nil && providedKey != "" {
		if vk := apiKeyManager.Validate(providedKey); vk != nil {
			// Check admin requirement
			if requireAdmin && !vk.IsAdmin {
				log.Printf("🔒 [text] IP: %s | Path: %s | Time: %s | Key: %s",
					clientIP, logPath, timestamp, vk.Name)
				c.JSON(403, gin.H{
					"error":   "Forbidden",
					"message": "Admin privileges required",
				})
				c.Abort()
				return false
			}

			// Set context values
			c.Set(ContextKeyAPIKeyID, vk.ID)
			c.Set(ContextKeyAPIKeyName, vk.Name)
			c.Set(ContextKeyAPIKeyIsAdmin, vk.IsAdmin)
			c.Set(ContextKeyIsBootstrap, false)
			c.Set(ContextKeyRateLimitRPM, vk.RateLimitRPM)
			c.Set(ContextKeyValidatedKey, vk)
			if vk.OwnerRole != "" {
				c.Set(ContextKeyAPIKeyOwnerRole, vk.OwnerRole)
			}

			if envCfg.ShouldLog("info") {
				log.Printf("✅ [text] IP: %s | Path: %s | Time: %s | Key: %s",
					clientIP, logPath, timestamp, vk.Name)
			}
			return true
		}
	}

	// Fallback to bootstrap admin key (PROXY_ACCESS_KEY)
	if secureCompare(providedKey, envCfg.ProxyAccessKey) {
		// Bootstrap admin has full admin privileges
		c.Set(ContextKeyAPIKeyID, int64(0))
		c.Set(ContextKeyAPIKeyName, "master")
		c.Set(ContextKeyAPIKeyIsAdmin, true)
		c.Set(ContextKeyIsBootstrap, true)
		c.Set(ContextKeyValidatedKey, (*apikey.ValidatedKey)(nil))

		if envCfg.ShouldLog("info") {
			log.Printf("✅ [text] IP: %s | Path: %s | Time: %s | Key: master",
				clientIP, logPath, timestamp)
		}
		return true
	}

	// Authentication failed
	reason := "text"
	if providedKey == "" {
		reason = "text"
	}
	log.Printf("🔒 [authentication failed] IP: %s | Path: %s | Time: %s | Reason: %s",
		clientIP, logPath, timestamp, reason)

	c.JSON(401, gin.H{
		"error":   "Unauthorized",
		"message": "Invalid or missing access key",
	})
	c.Abort()
	return false
}

func isStaticResource(path string) bool {
	staticExtensions := []string{
		"/assets/", ".css", ".js", ".ico", ".png", ".jpg",
		".gif", ".svg", ".woff", ".woff2", ".ttf", ".eot",
	}

	for _, ext := range staticExtensions {
		if strings.HasPrefix(path, ext) || strings.HasSuffix(path, ext) {
			return true
		}
	}

	return false
}

// PresentedAPIKey returns the access key the client sent, for callers that must validate it again
// after the middleware has run.
func PresentedAPIKey(c *gin.Context) string {
	return getAPIKey(c)
}

func getAPIKey(c *gin.Context) string {
	if key := c.GetHeader("x-api-key"); key != "" {
		return key
	}

	// Gemini CLI / GenAI SDK API key header
	if key := c.GetHeader("x-goog-api-key"); key != "" {
		return key
	}

	if auth := c.GetHeader("Authorization"); auth != "" {
		return strings.TrimPrefix(auth, "Bearer ")
	}

	// SSE/EventSource doesn't support custom headers, check query param
	if key := c.Query("key"); key != "" {
		return key
	}

	return ""
}

func isProxyAPIPath(path string) bool {
	return strings.HasPrefix(path, "/v1/") || strings.HasPrefix(path, "/v1beta/") || strings.HasPrefix(path, "/v1alpha/")
}

func ProxyAuthMiddleware(envCfg *config.EnvConfig) gin.HandlerFunc {
	return ProxyAuthMiddlewareWithAPIKey(envCfg, nil)
}

func UseProxyAuthAndCreditMiddleware(group *gin.RouterGroup, envCfg *config.EnvConfig, apiKeyManager *apikey.Manager, checker CreditChecker) {
	group.Use(ProxyAuthMiddlewareWithAPIKey(envCfg, apiKeyManager))
	group.Use(CreditBalanceMiddleware(checker))
}

func CreditBalanceMiddleware(checker CreditChecker) gin.HandlerFunc {
	return func(c *gin.Context) {
		if isNilCreditChecker(checker) {
			c.Next()
			return
		}

		value, exists := c.Get(ContextKeyValidatedKey)
		if !exists || value == nil {
			c.Next()
			return
		}

		vk, ok := value.(*apikey.ValidatedKey)
		if !ok || vk == nil || strings.TrimSpace(vk.OwnerUserID) == "" {
			c.Next()
			return
		}

		user, err := checker.ResolveUser(c.Request.Context(), vk.OwnerUserID)
		if err != nil || user == nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Invalid proxy access key"})
			c.Abort()
			return
		}
		c.Set(ContextKeyAPIKeyOwnerID, user.ID)
		c.Set(ContextKeyAPIKeyOwnerRole, user.Role)

		if err := checker.CheckUserCanSpend(c.Request.Context(), user.ID, user.Role); err != nil {
			if errors.Is(err, credit.ErrInsufficientCredit) {
				c.JSON(http.StatusPaymentRequired, gin.H{
					"error": "insufficient credit",
					"code":  "INSUFFICIENT_CREDIT",
				})
				c.Abort()
				return
			}

			c.JSON(http.StatusInternalServerError, gin.H{"error": "credit check failed"})
			c.Abort()
			return
		}

		c.Next()
	}
}

// IsNilCreditChecker reports whether credit enforcement is effectively absent, including the
// typed-nil case a nil *Service stored in the interface produces. Exported for callers outside
// the gin middleware chain — the Responses WebSocket relay re-checks credit per request frame
// and needs the same "is this enforced at all?" answer the middleware uses.
func IsNilCreditChecker(checker CreditChecker) bool {
	return isNilCreditChecker(checker)
}

func isNilCreditChecker(checker CreditChecker) bool {
	if checker == nil {
		return true
	}

	value := reflect.ValueOf(checker)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Ptr, reflect.Slice:
		return value.IsNil()
	default:
		return false
	}
}

func ProxyAuthMiddlewareWithAPIKey(envCfg *config.EnvConfig, apiKeyManager *apikey.Manager) gin.HandlerFunc {
	return func(c *gin.Context) {
		providedKey := getAPIKey(c)

		// Try SQLite API keys first (if manager is available)
		if apiKeyManager != nil && providedKey != "" {
			if vk := apiKeyManager.Validate(providedKey); vk != nil {
				// Set context values for request logging
				c.Set(ContextKeyAPIKeyID, vk.ID)
				c.Set(ContextKeyAPIKeyName, vk.Name)
				c.Set(ContextKeyAPIKeyIsAdmin, vk.IsAdmin)
				c.Set(ContextKeyAPIKeyOwnerID, vk.OwnerUserID)
				c.Set(ContextKeyIsBootstrap, false)
				c.Set(ContextKeyRateLimitRPM, vk.RateLimitRPM)
				c.Set(ContextKeyValidatedKey, vk) // Store full ValidatedKey for permission checks
				if vk.OwnerRole != "" {
					c.Set(ContextKeyAPIKeyOwnerRole, vk.OwnerRole)
				}
				c.Next()
				return
			}
		}

		// Fallback to bootstrap admin key (PROXY_ACCESS_KEY)
		if secureCompare(providedKey, envCfg.ProxyAccessKey) {
			c.Set(ContextKeyAPIKeyID, int64(0))
			c.Set(ContextKeyAPIKeyName, "master")
			c.Set(ContextKeyAPIKeyIsAdmin, true)
			c.Set(ContextKeyIsBootstrap, true)
			c.Set(ContextKeyRateLimitRPM, 0)                           // Master key uses global limit
			c.Set(ContextKeyValidatedKey, (*apikey.ValidatedKey)(nil)) // Bootstrap key has no restrictions
			c.Next()
			return
		}

		if envCfg.ShouldLog("warn") {
			log.Printf("🔒 Invalid access key - IP: %s", c.ClientIP())
		}

		c.JSON(401, gin.H{
			"error": "Invalid proxy access key",
		})
		c.Abort()
	}
}

func WebSessionMiddleware(authSvc *webauth.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		sessionToken, err := c.Cookie(webSessionCookieName)
		if err != nil || strings.TrimSpace(sessionToken) == "" {
			c.Next()
			return
		}

		if !authenticateWebSession(c.Request.Context(), c, authSvc, sessionToken) {
			return
		}

		c.Next()
	}
}

func RequireWebAuth(authSvc *webauth.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		if hasWebUser(c) {
			c.Next()
			return
		}

		sessionToken, err := c.Cookie(webSessionCookieName)
		if err != nil || strings.TrimSpace(sessionToken) == "" {
			abortWebUnauthorized(c)
			return
		}
		if !authenticateWebSession(c.Request.Context(), c, authSvc, sessionToken) {
			return
		}

		c.Next()
	}
}

// EndWithWebSession cancels a long-lived request once its web session stops authenticating:
// revoked, expired, demoted (SetRole deletes the sessions) or user disabled. Use it after
// RequireWebAuth on streaming routes, which otherwise check the session only once.
func EndWithWebSession(authSvc *webauth.Service, interval time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		sessionToken, err := c.Cookie(webSessionCookieName)
		if err != nil {
			abortWebUnauthorized(c)
			return
		}
		ctx, cancel := context.WithCancel(c.Request.Context())
		defer cancel()
		c.Request = c.Request.WithContext(ctx)

		go func() {
			ticker := time.NewTicker(interval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					// Any error ends the stream, a database failure included: the client
					// reconnects by itself, and an unverifiable session must not keep reading.
					if _, _, err := authSvc.AuthenticateSession(ctx, sessionToken); err != nil {
						cancel()
						return
					}
				}
			}
		}()
		c.Next()
	}
}

func RequireAdminWebAuth(authSvc *webauth.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !hasWebUser(c) {
			sessionToken, err := c.Cookie(webSessionCookieName)
			if err != nil || strings.TrimSpace(sessionToken) == "" {
				abortWebUnauthorized(c)
				return
			}
			if !authenticateWebSession(c.Request.Context(), c, authSvc, sessionToken) {
				return
			}
		}

		if c.GetString(ContextKeyWebUserRole) != webauth.RoleAdmin {
			c.JSON(http.StatusForbidden, gin.H{
				"error":   "Forbidden",
				"message": "Admin privileges required",
			})
			c.Abort()
			return
		}

		c.Next()
	}
}

func RequireCSRF(authSvc *webauth.Service) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !isMutatingMethod(c.Request.Method) {
			c.Next()
			return
		}

		if !ValidateCSRFForSession(c, authSvc) {
			c.JSON(http.StatusForbidden, gin.H{
				"error":   "Forbidden",
				"message": "Invalid or missing CSRF token",
			})
			c.Abort()
			return
		}

		c.Next()
	}
}

func ValidateCSRFForSession(c *gin.Context, authSvc *webauth.Service) bool {
	if authSvc == nil {
		return false
	}

	session, ok := currentWebSession(c)
	if !ok {
		sessionToken, err := c.Cookie(webSessionCookieName)
		if err != nil || strings.TrimSpace(sessionToken) == "" {
			return false
		}
		if !authenticateWebSession(c.Request.Context(), c, authSvc, sessionToken) {
			return false
		}
		session, ok = currentWebSession(c)
		if !ok {
			return false
		}
	}

	return authSvc.ValidateCSRFToken(session, c.GetHeader("X-CSRF-Token"))
}

func authenticateWebSession(ctx context.Context, c *gin.Context, authSvc *webauth.Service, sessionToken string) bool {
	if authSvc == nil {
		abortWebUnauthorized(c)
		return false
	}

	user, session, err := authSvc.AuthenticateSession(ctx, sessionToken)
	if err != nil {
		abortWebUnauthorized(c)
		return false
	}

	c.Set(ContextKeyWebUserID, user.ID)
	c.Set(ContextKeyWebUsername, user.Username)
	c.Set(ContextKeyWebUserRole, user.Role)
	c.Set(ContextKeyWebUser, webauth.CurrentUser{
		ID:       user.ID,
		Username: user.Username,
		Role:     user.Role,
		Status:   user.Status,
	})
	c.Set(contextKeyWebSession, session)
	return true
}

func hasWebUser(c *gin.Context) bool {
	userID := c.GetString(ContextKeyWebUserID)
	return strings.TrimSpace(userID) != ""
}

func currentWebSession(c *gin.Context) (*webauth.Session, bool) {
	value, exists := c.Get(contextKeyWebSession)
	if !exists {
		return nil, false
	}
	session, ok := value.(*webauth.Session)
	return session, ok && session != nil
}

func abortWebUnauthorized(c *gin.Context) {
	c.JSON(http.StatusUnauthorized, gin.H{
		"error":   "Unauthorized",
		"message": "Invalid or missing web session",
	})
	c.Abort()
}

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func BlockPortalRoutesWhenWebUIDisabled(envCfg *config.EnvConfig) gin.HandlerFunc {
	return func(c *gin.Context) {
		if envCfg == nil || envCfg.EnableWebUI {
			c.Next()
			return
		}
		path := c.Request.URL.Path
		if !strings.HasPrefix(path, "/api/") {
			c.Next()
			return
		}
		if path == "/api/messages/channels/current" || path == "/api/logs/hooks/anthropic" {
			c.Next()
			return
		}

		c.JSON(http.StatusNotFound, gin.H{
			"error":   "Web UI disabled",
			"message": "Portal APIs are disabled because this server is running in API-only mode.",
		})
		c.Abort()
	}
}

func WebAuthMiddlewareWithAPIKeyAndFailureLimiter(envCfg *config.EnvConfig, cfgManager *config.ConfigManager, apiKeyManager *apikey.Manager, failureLimiter *AuthFailureRateLimiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		path := c.Request.URL.Path
		clientIP := c.ClientIP()

		if failureLimiter != nil && failureLimiter.IsBlocked(clientIP) {
			c.JSON(429, gin.H{
				"error":   "Too Many Requests",
				"message": "Your IP has been temporarily blocked due to repeated authentication failures",
			})
			c.Abort()
			return
		}

		if path == envCfg.HealthCheckPath {
			c.Next()
			return
		}

		if envCfg.IsDevelopment() && path == "/admin/dev/info" {
			if !validateAndSetContextWithFailureLimiter(c, envCfg, apiKeyManager, true, failureLimiter) {
				return
			}
			c.Next()
			return
		}

		if path == "/admin/config/reload" {
			if !validateAndSetContextWithFailureLimiter(c, envCfg, apiKeyManager, true, failureLimiter) {
				return
			}
			c.Next()
			return
		}

		if isStaticResource(path) {
			c.Next()
			return
		}

		if isProxyAPIPath(path) {
			c.Next()
			return
		}

		if path == "/api/messages/channels/current" {
			if !validateAndSetContextWithFailureLimiter(c, envCfg, apiKeyManager, false, failureLimiter) {
				return
			}
			if !checkMessagesCurrentChannelPermission(c) {
				return
			}
			c.Next()
			return
		}
		if path == "/api/logs/hooks/anthropic" {
			if !validateAndSetContextWithFailureLimiter(c, envCfg, apiKeyManager, true, failureLimiter) {
				return
			}
			c.Next()
			return
		}

		if !envCfg.EnableWebUI {
			c.JSON(404, gin.H{
				"error":   "Web UI disabled",
				"message": "This server is running in API-only mode. Please use the API endpoints.",
			})
			c.Abort()
			return
		}

		if path == "/" || path == "/index.html" || (!strings.Contains(path, ".") && !strings.HasPrefix(path, "/api")) {
			c.Next()
			return
		}

		if strings.HasPrefix(path, "/api") {
			// Special case: allow non-admin API keys with explicit endpoint permission.
			if path == "/api/messages/channels/current" {
				if !validateAndSetContextWithFailureLimiter(c, envCfg, apiKeyManager, false, failureLimiter) {
					return
				}
				if !checkMessagesCurrentChannelPermission(c) {
					return
				}
			} else {
				if !validateAndSetContextWithFailureLimiter(c, envCfg, apiKeyManager, true, failureLimiter) {
					return
				}
			}
		}

		c.Next()
	}
}

func validateAndSetContextWithFailureLimiter(c *gin.Context, envCfg *config.EnvConfig, apiKeyManager *apikey.Manager, requireAdmin bool, failureLimiter *AuthFailureRateLimiter) bool {
	providedKey := getAPIKey(c)
	clientIP := c.ClientIP()
	timestamp := time.Now().Format(time.RFC3339)
	logPath := sanitizePathForLogs(c.Request.URL.Path)

	// Try SQLite API keys first (if manager is available)
	if apiKeyManager != nil && providedKey != "" {
		if vk := apiKeyManager.Validate(providedKey); vk != nil {
			// Check admin requirement
			if requireAdmin && !vk.IsAdmin {
				log.Printf("🔒 [text] IP: %s | Path: %s | Time: %s | Key: %s",
					clientIP, logPath, timestamp, vk.Name)
				c.JSON(403, gin.H{
					"error":   "Forbidden",
					"message": "Admin privileges required",
				})
				c.Abort()
				return false
			}

			if failureLimiter != nil {
				failureLimiter.ClearFailures(clientIP, apiKeyCredential)
			}

			// Set context values
			c.Set(ContextKeyAPIKeyID, vk.ID)
			c.Set(ContextKeyAPIKeyName, vk.Name)
			c.Set(ContextKeyAPIKeyIsAdmin, vk.IsAdmin)
			c.Set(ContextKeyIsBootstrap, false)
			c.Set(ContextKeyRateLimitRPM, vk.RateLimitRPM)
			c.Set(ContextKeyValidatedKey, vk)
			if vk.OwnerRole != "" {
				c.Set(ContextKeyAPIKeyOwnerRole, vk.OwnerRole)
			}

			if envCfg.ShouldLog("info") {
				log.Printf("✅ [text] IP: %s | Path: %s | Time: %s | Key: %s",
					clientIP, logPath, timestamp, vk.Name)
			}
			return true
		}
	}

	// Fallback to bootstrap admin key (PROXY_ACCESS_KEY)
	if secureCompare(providedKey, envCfg.ProxyAccessKey) {
		if failureLimiter != nil {
			failureLimiter.ClearFailures(clientIP, apiKeyCredential)
		}

		// Bootstrap admin has full admin privileges
		c.Set(ContextKeyAPIKeyID, int64(0))
		c.Set(ContextKeyAPIKeyName, "master")
		c.Set(ContextKeyAPIKeyIsAdmin, true)
		c.Set(ContextKeyIsBootstrap, true)
		c.Set(ContextKeyRateLimitRPM, 0) // Master key uses global limit
		c.Set(ContextKeyValidatedKey, (*apikey.ValidatedKey)(nil))

		if envCfg.ShouldLog("info") {
			log.Printf("✅ [text] IP: %s | Path: %s | Time: %s | Key: master",
				clientIP, logPath, timestamp)
		}
		return true
	}

	if failureLimiter != nil {
		failureLimiter.RecordFailure(clientIP, apiKeyCredential)
	}

	reason := "text"
	if providedKey == "" {
		reason = "text"
	}
	log.Printf("🔒 [authentication failed] IP: %s | Path: %s | Time: %s | Reason: %s",
		clientIP, logPath, timestamp, reason)

	c.JSON(401, gin.H{
		"error":   "Unauthorized",
		"message": "Invalid or missing access key",
	})
	c.Abort()
	return false
}

func sanitizePathForLogs(path string) string {
	if !strings.HasPrefix(path, "/api/channels/") && !strings.HasPrefix(path, "/api/responses/channels/") {
		return path
	}

	keyMarker := "/keys/"
	i := strings.Index(path, keyMarker)
	if i == -1 {
		return path
	}

	after := path[i+len(keyMarker):]
	if after == "" || strings.HasPrefix(after, "index/") {
		return path
	}

	parts := strings.Split(after, "/")
	if len(parts) == 0 || parts[0] == "" {
		return path
	}

	parts[0] = "<redacted>"
	return path[:i+len(keyMarker)] + strings.Join(parts, "/")
}

// checkMessagesCurrentChannelPermission authorizes GET /api/messages/channels/current.
// Admin/bootstrap keys are always allowed.
// Non-admin keys must explicitly include EndpointPermissionMessagesChannelCurrent
// in allowedEndpoints.
func checkMessagesCurrentChannelPermission(c *gin.Context) bool {
	if isAdminVal, exists := c.Get(ContextKeyAPIKeyIsAdmin); exists {
		if isAdmin, ok := isAdminVal.(bool); ok && isAdmin {
			return true
		}
	}

	vkVal, exists := c.Get(ContextKeyValidatedKey)
	if !exists {
		c.JSON(403, gin.H{
			"error":   "Forbidden",
			"message": "Endpoint /api/messages/channels/current not allowed for this API key",
			"code":    "ENDPOINT_NOT_ALLOWED",
		})
		c.Abort()
		return false
	}

	vk, ok := vkVal.(*apikey.ValidatedKey)
	if !ok || vk == nil {
		c.JSON(403, gin.H{
			"error":   "Forbidden",
			"message": "Endpoint /api/messages/channels/current not allowed for this API key",
			"code":    "ENDPOINT_NOT_ALLOWED",
		})
		c.Abort()
		return false
	}

	for _, endpoint := range vk.AllowedEndpoints {
		if strings.EqualFold(endpoint, EndpointPermissionMessagesChannelCurrent) {
			return true
		}
	}

	c.JSON(403, gin.H{
		"error":   "Forbidden",
		"message": "Endpoint /api/messages/channels/current not allowed for this API key",
		"code":    "ENDPOINT_NOT_ALLOWED",
	})
	c.Abort()
	return false
}

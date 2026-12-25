package handlers

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/credit"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
)

const webSessionTTL = 7 * 24 * time.Hour

type AuthHandler struct {
	service        *webauth.Service
	secureCookie   bool
	failureLimiter *middleware.AuthFailureRateLimiter
}

func NewAuthHandler(service *webauth.Service, envCfg *config.EnvConfig) *AuthHandler {
	return &AuthHandler{
		service:      service,
		secureCookie: envCfg != nil && envCfg.IsProduction(),
	}
}

func (h *AuthHandler) SetFailureLimiter(limiter *middleware.AuthFailureRateLimiter) {
	h.failureLimiter = limiter
}

func (h *AuthHandler) Login(c *gin.Context) {
	clientIP := c.ClientIP()
	if h.failureLimiter != nil && h.failureLimiter.IsBlocked(clientIP) {
		c.JSON(http.StatusTooManyRequests, gin.H{
			"error":   "Too Many Requests",
			"message": "Your IP has been temporarily blocked due to repeated authentication failures",
		})
		return
	}

	// A cross-site page can only send JSON after a CORS preflight, which is refused, so this
	// keeps another site from signing the visitor into an account of its choosing.
	if c.ContentType() != "application/json" {
		c.JSON(http.StatusUnsupportedMediaType, gin.H{"error": "Unsupported Media Type", "message": "Content-Type must be application/json"})
		return
	}

	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64*1024)
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "Payload Too Large", "message": "Request body too large"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bad Request", "message": "Invalid JSON body"})
		return
	}

	credential := middleware.PortalLoginCredential(req.Username)
	sessionToken, csrfToken, user, err := h.service.Login(c.Request.Context(), req.Username, req.Password)
	if err != nil {
		if errors.Is(err, webauth.ErrInvalidCredentials) && h.failureLimiter != nil {
			h.failureLimiter.RecordFailure(clientIP, credential)
		}
		writeWebAuthError(c, err)
		return
	}

	if h.failureLimiter != nil {
		h.failureLimiter.ClearFailures(clientIP, credential)
	}
	h.setSessionCookie(c, sessionToken)
	c.JSON(http.StatusOK, gin.H{
		"user":      currentUserResponse(user),
		"csrfToken": csrfToken,
	})
}

func (h *AuthHandler) Logout(c *gin.Context) {
	sessionToken, err := c.Cookie(middleware.WebSessionCookieName)
	if err == nil && strings.TrimSpace(sessionToken) != "" {
		if err := h.service.Logout(c.Request.Context(), sessionToken); err != nil {
			writeWebAuthError(c, err)
			return
		}
	}

	h.clearSessionCookie(c)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (h *AuthHandler) Me(c *gin.Context) {
	sessionToken, err := c.Cookie(middleware.WebSessionCookieName)
	if err != nil || strings.TrimSpace(sessionToken) == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized", "message": "Invalid or missing web session"})
		return
	}

	user, session, err := h.service.AuthenticateSession(c.Request.Context(), sessionToken)
	if err != nil {
		writeWebAuthError(c, err)
		return
	}
	csrfToken, err := h.service.IssueCSRFToken(c.Request.Context(), session.ID)
	if err != nil {
		writeWebAuthError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"user":      currentUserResponse(user),
		"csrfToken": csrfToken,
	})
}

func (h *AuthHandler) ChangePassword(c *gin.Context) {
	var req struct {
		OldPassword string `json:"oldPassword"`
		NewPassword string `json:"newPassword"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bad Request", "message": "Invalid JSON body"})
		return
	}

	userID := c.GetString(middleware.ContextKeyWebUserID)
	if strings.TrimSpace(userID) == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized", "message": "Invalid or missing web session"})
		return
	}

	if err := h.service.ChangePassword(c.Request.Context(), userID, req.OldPassword, req.NewPassword); err != nil {
		writeWebAuthError(c, err)
		return
	}
	h.clearSessionCookie(c)
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (h *AuthHandler) setSessionCookie(c *gin.Context, value string) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     middleware.WebSessionCookieName,
		Value:    value,
		Path:     "/",
		Expires:  time.Now().UTC().Add(webSessionTTL),
		MaxAge:   int(webSessionTTL / time.Second),
		HttpOnly: true,
		Secure:   h.secureCookie,
		SameSite: http.SameSiteLaxMode,
	})
}

func (h *AuthHandler) clearSessionCookie(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     middleware.WebSessionCookieName,
		Value:    "",
		Path:     "/",
		Expires:  time.Unix(0, 0).UTC(),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   h.secureCookie,
		SameSite: http.SameSiteLaxMode,
	})
}

type UserHandler struct {
	service        *webauth.Service
	creditAccounts CreditAccountReader
}

type CreditAccountReader interface {
	GetAccount(ctx context.Context, userID string, role string) (*credit.Account, error)
}

func NewUserHandler(service *webauth.Service, creditReaders ...CreditAccountReader) *UserHandler {
	var creditAccounts CreditAccountReader
	if len(creditReaders) > 0 {
		creditAccounts = creditReaders[0]
	}
	return &UserHandler{service: service, creditAccounts: creditAccounts}
}

func (h *UserHandler) ListUsers(c *gin.Context) {
	users, err := h.service.ListUsers(c.Request.Context())
	if err != nil {
		writeWebAuthError(c, err)
		return
	}

	response := make([]webauth.CurrentUser, 0, len(users))
	for i := range users {
		userResponse := currentUserResponse(&users[i])
		if err := h.addCreditFields(c.Request.Context(), &userResponse, &users[i]); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal Server Error", "message": "credit account lookup failed"})
			return
		}
		response = append(response, userResponse)
	}
	c.JSON(http.StatusOK, gin.H{"users": response})
}

func (h *UserHandler) CreateUser(c *gin.Context) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Role     string `json:"role"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bad Request", "message": "Invalid JSON body"})
		return
	}
	if !validWebRole(req.Role) {
		writeWebAuthError(c, webauth.ErrInvalidRole)
		return
	}

	user, err := h.service.CreateUser(c.Request.Context(), req.Username, req.Password, req.Role)
	if err != nil {
		writeWebAuthError(c, err)
		return
	}

	c.JSON(http.StatusCreated, gin.H{"user": currentUserResponse(user)})
}

func (h *UserHandler) DisableUser(c *gin.Context) {
	if err := h.service.DisableUser(c.Request.Context(), currentActorID(c), c.Param("id")); err != nil {
		writeWebAuthError(c, err)
		return
	}

	h.writeUser(c, c.Param("id"))
}

func (h *UserHandler) EnableUser(c *gin.Context) {
	if err := h.service.EnableUser(c.Request.Context(), c.Param("id")); err != nil {
		writeWebAuthError(c, err)
		return
	}

	h.writeUser(c, c.Param("id"))
}

func (h *UserHandler) SetRole(c *gin.Context) {
	var req struct {
		Role string `json:"role"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bad Request", "message": "Invalid JSON body"})
		return
	}
	if !validWebRole(req.Role) {
		writeWebAuthError(c, webauth.ErrInvalidRole)
		return
	}

	if err := h.service.SetRole(c.Request.Context(), currentActorID(c), c.Param("id"), req.Role); err != nil {
		writeWebAuthError(c, err)
		return
	}

	h.writeUser(c, c.Param("id"))
}

func (h *UserHandler) SetPermissions(c *gin.Context) {
	var req struct {
		AllowedEndpoints []string `json:"allowedEndpoints"`
		AllowedModels    []string `json:"allowedModels"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bad Request", "message": "Invalid JSON body"})
		return
	}

	if err := h.service.SetPermissions(c.Request.Context(), c.Param("id"), req.AllowedEndpoints, req.AllowedModels); err != nil {
		writeWebAuthError(c, err)
		return
	}

	h.writeUser(c, c.Param("id"))
}

func (h *UserHandler) SetBillingProfile(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 64*1024)
	var req struct {
		CompanyName string `json:"companyName"`
		Address     string `json:"address"`
		Attn        string `json:"attn"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			c.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "Payload Too Large", "message": "Request body too large"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bad Request", "message": "Invalid JSON body"})
		return
	}

	if err := h.service.SetBillingProfile(c.Request.Context(), c.Param("id"), req.CompanyName, req.Address, req.Attn); err != nil {
		writeWebAuthError(c, err)
		return
	}

	h.writeUser(c, c.Param("id"))
}

func (h *UserHandler) ResetPassword(c *gin.Context) {
	var req struct {
		Password string `json:"password"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bad Request", "message": "Invalid JSON body"})
		return
	}

	if err := h.service.ResetPassword(c.Request.Context(), c.Param("id"), req.Password); err != nil {
		writeWebAuthError(c, err)
		return
	}

	h.writeUser(c, c.Param("id"))
}

func (h *UserHandler) RevokeSessions(c *gin.Context) {
	if err := h.service.RevokeSessions(c.Request.Context(), c.Param("id")); err != nil {
		writeWebAuthError(c, err)
		return
	}

	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func (h *UserHandler) writeUser(c *gin.Context, userID string) {
	user, err := h.service.GetUserByID(c.Request.Context(), userID)
	if err != nil {
		writeWebAuthError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"user": currentUserResponse(user)})
}

func (h *UserHandler) addCreditFields(ctx context.Context, response *webauth.CurrentUser, user *webauth.User) error {
	if response == nil || user == nil || h.creditAccounts == nil {
		return nil
	}
	if user.Role == webauth.RoleAdmin {
		response.CreditUnlimited = true
		return nil
	}

	account, err := h.creditAccounts.GetAccount(ctx, user.ID, user.Role)
	if err != nil {
		return err
	}
	response.CreditBalance = &account.Balance
	return nil
}

func currentActorID(c *gin.Context) string {
	return c.GetString(middleware.ContextKeyWebUserID)
}

func validWebRole(role string) bool {
	return role == webauth.RoleAdmin || role == webauth.RoleUser
}

func currentUserResponse(user *webauth.User) webauth.CurrentUser {
	if user == nil {
		return webauth.CurrentUser{}
	}
	return webauth.CurrentUser{
		ID:                 user.ID,
		Username:           user.Username,
		Role:               user.Role,
		Status:             user.Status,
		AllowedEndpoints:   user.AllowedEndpoints,
		AllowedModels:      user.AllowedModels,
		BillingCompanyName: user.BillingCompanyName,
		BillingAddress:     user.BillingAddress,
		BillingAttn:        user.BillingAttn,
	}
}

func writeWebAuthError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, webauth.ErrInvalidCredentials), errors.Is(err, webauth.ErrInvalidPassword), errors.Is(err, webauth.ErrInvalidSession):
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized", "message": err.Error()})
	case errors.Is(err, webauth.ErrDisabledUser):
		c.JSON(http.StatusForbidden, gin.H{"error": "Forbidden", "message": err.Error()})
	case errors.Is(err, webauth.ErrInvalidRole),
		errors.Is(err, webauth.ErrInvalidStatus),
		errors.Is(err, webauth.ErrPasswordRequired),
		errors.Is(err, webauth.ErrPasswordTooWeak),
		errors.Is(err, webauth.ErrInvalidBillingProfile):
		c.JSON(http.StatusBadRequest, gin.H{"error": "Bad Request", "message": err.Error()})
	case errors.Is(err, webauth.ErrDuplicateUsername), errors.Is(err, webauth.ErrLastActiveAdmin):
		c.JSON(http.StatusConflict, gin.H{"error": "Conflict", "message": err.Error()})
	case errors.Is(err, webauth.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"error": "Not Found", "message": err.Error()})
	default:
		log.Printf("⚠️ web auth operation failed: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Internal Server Error", "message": "web auth operation failed"})
	}
}

package handlers

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
)

const maxKeysPerUser = 20

// APIKeyOwnerResolver resolves portal users for API key ownership checks.
type APIKeyOwnerResolver func(ctx context.Context, userID string) (*webauth.User, error)

// APIKeyHandler handles API key management endpoints
type APIKeyHandler struct {
	manager       *apikey.Manager
	ownerResolver APIKeyOwnerResolver
}

// NewAPIKeyHandler creates a new API key handler
func NewAPIKeyHandler(manager *apikey.Manager) *APIKeyHandler {
	return &APIKeyHandler{manager: manager}
}

// NewAPIKeyHandlerWithOwnerResolver creates an API key handler with portal user lookups.
func NewAPIKeyHandlerWithOwnerResolver(manager *apikey.Manager, ownerResolver APIKeyOwnerResolver) *APIKeyHandler {
	if manager != nil && ownerResolver != nil {
		manager.SetOwnerStatusResolver(func(ownerUserID string) (bool, string, error) {
			user, err := ownerResolver(context.Background(), ownerUserID)
			if err != nil {
				return false, "", err
			}
			return user.Status == webauth.UserStatusActive, user.Role, nil
		})
		manager.SetOwnerPolicyResolver(func(ownerUserID string) ([]string, []string, error) {
			user, err := ownerResolver(context.Background(), ownerUserID)
			if err != nil {
				return nil, nil, err
			}
			return user.AllowedEndpoints, user.AllowedModels, nil
		})
	}
	return &APIKeyHandler{manager: manager, ownerResolver: ownerResolver}
}

// ListKeys returns all API keys
// GET /api/keys
func (h *APIKeyHandler) ListKeys(c *gin.Context) {
	filter := &apikey.APIKeyFilter{}

	if status := c.Query("status"); status != "" {
		filter.Status = status
	}
	if ownerUserID := c.Query("ownerUserId"); ownerUserID != "" {
		filter.OwnerUserID = ownerUserID
	}
	if limit := c.Query("limit"); limit != "" {
		if l, err := strconv.Atoi(limit); err == nil {
			filter.Limit = l
		}
	}
	if offset := c.Query("offset"); offset != "" {
		if o, err := strconv.Atoi(offset); err == nil {
			filter.Offset = o
		}
	}
	if current, ok := currentAPIKeyPortalUser(c); ok {
		filter.ViewerUserID = current.ID
		filter.ViewerRole = current.Role
		if current.Role != webauth.RoleAdmin {
			filter.OwnerUserID = current.ID
		}
	}

	result, err := h.manager.List(filter)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Return empty array instead of null
	if result.Keys == nil {
		result.Keys = []apikey.APIKey{}
	}

	c.JSON(http.StatusOK, result)
}

// CreateKey creates a new API key
// POST /api/keys
func (h *APIKeyHandler) CreateKey(c *gin.Context) {
	var req apikey.CreateAPIKeyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body: " + err.Error()})
		return
	}

	if req.Name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "name is required"})
		return
	}

	current, hasPortalUser := currentAPIKeyPortalUser(c)
	if hasPortalUser {
		if current.Role == webauth.RoleAdmin {
			if strings.TrimSpace(req.OwnerUserID) == "" {
				req.OwnerUserID = current.ID
			}
		} else {
			req.OwnerUserID = current.ID
			req.IsAdmin = false
			req.RateLimitRPM = 0
			req.AllowedEndpoints = nil
			req.AllowedChannelsMsg = nil
			req.AllowedChannelsResp = nil
			req.AllowedChannelsGemini = nil
			req.AllowedChannelsChat = nil
			req.AllowedModels = nil
			req.ModelAssignments = nil
		}
	}
	if strings.TrimSpace(req.OwnerUserID) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "ownerUserId is required"})
		return
	}
	owner, err := h.resolveOwner(c, req.OwnerUserID)
	if err != nil {
		writeAPIKeyOwnerError(c, err)
		return
	}
	if req.IsAdmin && owner.Role != webauth.RoleAdmin {
		c.JSON(http.StatusBadRequest, gin.H{"error": "admin API keys may only be owned by admin users"})
		return
	}
	const maxRateLimitRPM = 10000
	if req.RateLimitRPM < 0 || req.RateLimitRPM > maxRateLimitRPM {
		c.JSON(http.StatusBadRequest, gin.H{"error": "rateLimitRpm must be between 0 and 10000"})
		return
	}

	var result *apikey.CreateAPIKeyResponse
	if owner.Role == webauth.RoleUser {
		result, err = h.manager.CreateWithOwnerLimit(&req, maxKeysPerUser)
	} else {
		result, err = h.manager.Create(&req)
	}
	if err != nil {
		if errors.Is(err, apikey.ErrInvalidModelAssignment) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if errors.Is(err, apikey.ErrOwnerKeyLimitExceeded) {
			c.JSON(http.StatusBadRequest, gin.H{"error": "user API key limit reached"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	result.OwnerUsername = owner.Username

	c.JSON(http.StatusCreated, result)
}

// GetKey returns a single API key by ID
// GET /api/keys/:id
func (h *APIKeyHandler) GetKey(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}

	key, err := h.authorizedKey(c, id)
	if err != nil {
		writeAPIKeyManagerError(c, err)
		return
	}
	if key == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "API key not found"})
		return
	}

	c.JSON(http.StatusOK, key)
}

// UpdateKey updates an API key
// PUT /api/keys/:id
func (h *APIKeyHandler) UpdateKey(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}

	var req apikey.UpdateAPIKeyRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}

	if current, ok := currentAPIKeyPortalUser(c); ok {
		if _, err := h.requireAuthorizedKey(c, id); err != nil {
			writeAPIKeyManagerError(c, err)
			return
		}
		if current.Role != webauth.RoleAdmin {
			req = apikey.UpdateAPIKeyRequest{
				Name:        req.Name,
				Description: req.Description,
			}
		} else {
			if req.OwnerUserID != nil {
				c.JSON(http.StatusBadRequest, gin.H{"error": "API key owner cannot be changed"})
				return
			}
			if req.IsAdmin != nil && *req.IsAdmin {
				key, err := h.manager.GetByID(id)
				if err != nil {
					c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
					return
				}
				if key == nil {
					c.JSON(http.StatusNotFound, gin.H{"error": "API key not found"})
					return
				}
				owner, err := h.resolveOwner(c, key.OwnerUserID)
				if err != nil {
					writeAPIKeyOwnerError(c, err)
					return
				}
				if owner.Role != webauth.RoleAdmin {
					c.JSON(http.StatusBadRequest, gin.H{"error": "admin API keys may only be owned by admin users"})
					return
				}
			}
		}
	}

	if req.RateLimitRPM != nil {
		const maxRateLimitRPM = 10000
		if *req.RateLimitRPM < 0 || *req.RateLimitRPM > maxRateLimitRPM {
			c.JSON(http.StatusBadRequest, gin.H{"error": "rateLimitRpm must be between 0 and 10000"})
			return
		}
	}

	key, err := h.manager.Update(id, &req)
	if err != nil {
		if errors.Is(err, apikey.ErrInvalidModelAssignment) {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if err.Error() == "API key not found" {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, key)
}

// DeleteKey deletes an API key
// DELETE /api/keys/:id
func (h *APIKeyHandler) DeleteKey(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}

	if _, err := h.requireAuthorizedKey(c, id); err != nil {
		writeAPIKeyManagerError(c, err)
		return
	}

	if err := h.manager.Delete(id); err != nil {
		if err.Error() == "API key not found" {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "API key deleted"})
}

// RotateKey replaces an API key secret on the same record
// POST /api/keys/:id/rotate
func (h *APIKeyHandler) RotateKey(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}

	if _, err := h.requireAuthorizedKey(c, id); err != nil {
		writeAPIKeyManagerError(c, err)
		return
	}

	key, err := h.manager.Rotate(id)
	if err != nil {
		if err.Error() == "API key not found" {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		if err.Error() == "cannot rotate a revoked key" {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, key)
}

// EnableKey enables a disabled API key
// POST /api/keys/:id/enable
func (h *APIKeyHandler) EnableKey(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}

	if _, err := h.requireAuthorizedKey(c, id); err != nil {
		writeAPIKeyManagerError(c, err)
		return
	}

	if err := h.manager.Enable(id); err != nil {
		if err.Error() == "API key not found" {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		if err.Error() == "cannot enable a revoked key" {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "API key enabled"})
}

// DisableKey disables an API key
// POST /api/keys/:id/disable
func (h *APIKeyHandler) DisableKey(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}

	if _, err := h.requireAuthorizedKey(c, id); err != nil {
		writeAPIKeyManagerError(c, err)
		return
	}

	if err := h.manager.Disable(id); err != nil {
		if err.Error() == "API key not found" {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		if err.Error() == "cannot disable a revoked key" {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "API key disabled"})
}

// RevokeKey permanently revokes an API key
// POST /api/keys/:id/revoke
func (h *APIKeyHandler) RevokeKey(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid id"})
		return
	}

	if _, err := h.requireAuthorizedKey(c, id); err != nil {
		writeAPIKeyManagerError(c, err)
		return
	}

	if err := h.manager.Revoke(id); err != nil {
		if err.Error() == "API key not found" {
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "API key revoked"})
}

func (h *APIKeyHandler) authorizedKey(c *gin.Context, id int64) (*apikey.APIKey, error) {
	current, ok := currentAPIKeyPortalUser(c)
	if !ok || current.Role == webauth.RoleAdmin {
		return h.manager.GetByID(id)
	}
	return h.manager.GetByIDForOwner(id, current.ID)
}

func (h *APIKeyHandler) requireAuthorizedKey(c *gin.Context, id int64) (*apikey.APIKey, error) {
	key, err := h.authorizedKey(c, id)
	if err != nil {
		return nil, err
	}
	if key == nil {
		return nil, errors.New("API key not found")
	}
	return key, nil
}

func (h *APIKeyHandler) resolveOwner(c *gin.Context, ownerUserID string) (*webauth.User, error) {
	if current, ok := currentAPIKeyPortalUser(c); ok && current.ID == ownerUserID {
		status := current.Status
		if status == "" {
			status = webauth.UserStatusActive
		}
		if status != webauth.UserStatusActive {
			return nil, webauth.ErrDisabledUser
		}
		return &webauth.User{
			ID:       current.ID,
			Username: current.Username,
			Role:     current.Role,
			Status:   status,
		}, nil
	}
	if h.ownerResolver == nil {
		return nil, webauth.ErrNotFound
	}
	user, err := h.ownerResolver(c.Request.Context(), ownerUserID)
	if err != nil {
		return nil, err
	}
	if user.Status != webauth.UserStatusActive {
		return nil, webauth.ErrDisabledUser
	}
	return user, nil
}

func currentAPIKeyPortalUser(c *gin.Context) (webauth.CurrentUser, bool) {
	if value, exists := c.Get(middleware.ContextKeyWebUser); exists {
		switch user := value.(type) {
		case webauth.CurrentUser:
			return user, strings.TrimSpace(user.ID) != ""
		case *webauth.CurrentUser:
			if user != nil {
				return *user, strings.TrimSpace(user.ID) != ""
			}
		}
	}

	userID := c.GetString(middleware.ContextKeyWebUserID)
	if strings.TrimSpace(userID) == "" {
		return webauth.CurrentUser{}, false
	}
	return webauth.CurrentUser{
		ID:       userID,
		Username: c.GetString(middleware.ContextKeyWebUsername),
		Role:     c.GetString(middleware.ContextKeyWebUserRole),
	}, true
}

func writeAPIKeyOwnerError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, webauth.ErrNotFound):
		c.JSON(http.StatusBadRequest, gin.H{"error": "API key owner not found"})
	case errors.Is(err, webauth.ErrDisabledUser):
		c.JSON(http.StatusBadRequest, gin.H{"error": "API key owner is disabled"})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
	}
}

func writeAPIKeyManagerError(c *gin.Context, err error) {
	if err.Error() == "API key not found" {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
}

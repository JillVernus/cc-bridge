package apikey

import (
	"time"
)

// ModelAssignment pins an exact client model in an API pool to a stable channel ID.
type ModelAssignment struct {
	Pool      string `json:"pool"`
	Model     string `json:"model"`
	ChannelID string `json:"channelId"`
}

// API Key status constants
const (
	StatusActive   = "active"
	StatusDisabled = "disabled"
	StatusRevoked  = "revoked"
)

// APIKey represents an API key record
type APIKey struct {
	ID            int64      `json:"id"`
	Name          string     `json:"name"`
	KeyPrefix     string     `json:"keyPrefix"`   // First 8 chars for display "sk-abc1..."
	Description   string     `json:"description"` // Optional description
	Status        string     `json:"status"`      // active, disabled, revoked
	IsAdmin       bool       `json:"isAdmin"`
	RateLimitRPM  int        `json:"rateLimitRpm"` // Requests per minute (0 = use global)
	OwnerUserID   string     `json:"ownerUserId,omitempty"`
	OwnerUsername string     `json:"ownerUsername,omitempty"`
	CreatedAt     time.Time  `json:"createdAt"`
	UpdatedAt     time.Time  `json:"updatedAt"`
	LastUsedAt    *time.Time `json:"lastUsedAt,omitempty"`

	// Permission fields (nil/empty = unrestricted)
	AllowedEndpoints      []string          `json:"allowedEndpoints,omitempty"`      // ["messages"], ["responses"], ["gemini"], ["chat"], ["messages_current_channel"], or any combination
	AllowedChannelsMsg    []string          `json:"allowedChannelsMsg,omitempty"`    // stable channel IDs for /v1/messages
	AllowedChannelsResp   []string          `json:"allowedChannelsResp,omitempty"`   // stable channel IDs for /v1/responses
	AllowedChannelsGemini []string          `json:"allowedChannelsGemini,omitempty"` // stable channel IDs for /v1/gemini (GeminiUpstream)
	AllowedChannelsChat   []string          `json:"allowedChannelsChat,omitempty"`   // stable channel IDs for /v1/chat/completions (ChatUpstream)
	ModelAssignments      []ModelAssignment `json:"modelAssignments,omitempty"`
	AllowedModels         []string          `json:"allowedModels,omitempty"` // glob patterns: ["claude-sonnet-*"]
}

// CreateAPIKeyRequest represents a request to create a new API key
type CreateAPIKeyRequest struct {
	Name         string `json:"name" binding:"required"`
	Description  string `json:"description"`
	IsAdmin      bool   `json:"isAdmin"`
	RateLimitRPM int    `json:"rateLimitRpm"`
	OwnerUserID  string `json:"ownerUserId,omitempty"`

	// Permission fields (nil/empty = unrestricted)
	AllowedEndpoints      []string          `json:"allowedEndpoints,omitempty"` // Supports "messages_current_channel" for GET /api/messages/channels/current
	AllowedChannelsMsg    []string          `json:"allowedChannelsMsg,omitempty"`
	AllowedChannelsResp   []string          `json:"allowedChannelsResp,omitempty"`
	AllowedChannelsGemini []string          `json:"allowedChannelsGemini,omitempty"`
	AllowedChannelsChat   []string          `json:"allowedChannelsChat,omitempty"`
	ModelAssignments      []ModelAssignment `json:"modelAssignments,omitempty"`
	AllowedModels         []string          `json:"allowedModels,omitempty"`
}

// CreateAPIKeyResponse represents the response after creating a new API key
// This is the only time the full key is returned
type CreateAPIKeyResponse struct {
	APIKey
	Key string `json:"key"` // Full key, only returned once on creation
}

// UpdateAPIKeyRequest represents a request to update an API key
type UpdateAPIKeyRequest struct {
	Name         *string `json:"name"`
	Description  *string `json:"description"`
	RateLimitRPM *int    `json:"rateLimitRpm"`
	IsAdmin      *bool   `json:"isAdmin"`
	OwnerUserID  *string `json:"ownerUserId,omitempty"`

	// Permission fields (nil = no change, empty slice = clear/unrestrict)
	AllowedEndpoints      *[]string          `json:"allowedEndpoints,omitempty"`
	AllowedChannelsMsg    *[]string          `json:"allowedChannelsMsg,omitempty"`
	AllowedChannelsResp   *[]string          `json:"allowedChannelsResp,omitempty"`
	AllowedChannelsGemini *[]string          `json:"allowedChannelsGemini,omitempty"`
	AllowedChannelsChat   *[]string          `json:"allowedChannelsChat,omitempty"`
	ModelAssignments      *[]ModelAssignment `json:"modelAssignments,omitempty"`
	AllowedModels         *[]string          `json:"allowedModels,omitempty"`
}

// APIKeyListResponse represents the response for listing API keys
type APIKeyListResponse struct {
	Keys    []APIKey `json:"keys"`
	Total   int64    `json:"total"`
	HasMore bool     `json:"hasMore"`
}

// APIKeyFilter represents filter options for querying API keys
type APIKeyFilter struct {
	Status       string `json:"status,omitempty"`
	OwnerUserID  string `json:"ownerUserId,omitempty"`
	ViewerUserID string `json:"viewerUserId,omitempty"`
	ViewerRole   string `json:"viewerRole,omitempty"`
	Limit        int    `json:"limit,omitempty"`
	Offset       int    `json:"offset,omitempty"`
}

// ValidatedKey represents a validated API key with its metadata
// Used internally after authentication
type ValidatedKey struct {
	ID           int64
	Name         string
	IsAdmin      bool
	RateLimitRPM int
	OwnerUserID  string
	OwnerRole    string // the owner's current portal role; empty when the key has no owner

	// Permission fields
	AllowedEndpoints      []string
	AllowedChannelsMsg    []string
	AllowedChannelsResp   []string
	AllowedChannelsGemini []string
	AllowedChannelsChat   []string
	AllowedModels         []string
	ModelAssignments      []ModelAssignment

	// Owner policy fields. These are an account-level ceiling applied before
	// per-key endpoint/model restrictions.
	OwnerAllowedEndpoints []string
	OwnerAllowedModels    []string
}

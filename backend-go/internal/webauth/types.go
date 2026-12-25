package webauth

import (
	"errors"
	"time"
)

const (
	RoleAdmin = "admin"
	RoleUser  = "user"

	UserStatusActive   = "active"
	UserStatusDisabled = "disabled"
)

var (
	ErrNotFound              = errors.New("webauth: not found")
	ErrInvalidRole           = errors.New("webauth: invalid role")
	ErrInvalidStatus         = errors.New("webauth: invalid status")
	ErrDuplicateUsername     = errors.New("webauth: username already exists")
	ErrInvalidCredentials    = errors.New("webauth: invalid username or password")
	ErrDisabledUser          = errors.New("webauth: user is disabled")
	ErrLastActiveAdmin       = errors.New("webauth: cannot remove the last active admin")
	ErrBootstrapPassword     = errors.New("webauth: CC_BRIDGE_ADMIN_PASSWORD is required to bootstrap an admin")
	ErrSampleAdminPassword   = errors.New("webauth: CC_BRIDGE_ADMIN_PASSWORD is the published sample value; choose another")
	ErrInvalidSession        = errors.New("webauth: invalid session")
	ErrInvalidPassword       = errors.New("webauth: invalid password")
	ErrPasswordRequired      = errors.New("webauth: password is required")
	ErrPasswordTooWeak       = errors.New("webauth: password must be at least 12 characters")
	ErrAdminUsernameMissing  = errors.New("webauth: CC_BRIDGE_ADMIN_USERNAME is required")
	ErrInvalidBillingProfile = errors.New("billing profile is invalid or exceeds length limits")
)

type User struct {
	ID                 string     `json:"id"`
	Username           string     `json:"username"`
	UsernameNormalized string     `json:"-"`
	PasswordHash       string     `json:"-"`
	Role               string     `json:"role"`
	Status             string     `json:"status"`
	AllowedEndpoints   []string   `json:"allowedEndpoints,omitempty"`
	AllowedModels      []string   `json:"allowedModels,omitempty"`
	BillingCompanyName string     `json:"billingCompanyName,omitempty"`
	BillingAddress     string     `json:"billingAddress,omitempty"`
	BillingAttn        string     `json:"billingAttn,omitempty"`
	CreatedAt          time.Time  `json:"createdAt"`
	UpdatedAt          time.Time  `json:"updatedAt"`
	LastLoginAt        *time.Time `json:"lastLoginAt,omitempty"`
}

type Session struct {
	ID            string
	UserID        string
	TokenHash     string
	CSRFTokenHash string
	ExpiresAt     time.Time
	CreatedAt     time.Time
	LastSeenAt    *time.Time
}

type CurrentUser struct {
	ID                 string   `json:"id"`
	Username           string   `json:"username"`
	Role               string   `json:"role"`
	Status             string   `json:"status"`
	AllowedEndpoints   []string `json:"allowedEndpoints,omitempty"`
	AllowedModels      []string `json:"allowedModels,omitempty"`
	BillingCompanyName string   `json:"billingCompanyName,omitempty"`
	BillingAddress     string   `json:"billingAddress,omitempty"`
	BillingAttn        string   `json:"billingAttn,omitempty"`
	CreditBalance      *float64 `json:"creditBalance,omitempty"`
	CreditUnlimited    bool     `json:"creditUnlimited,omitempty"`
}

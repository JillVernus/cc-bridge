package config

import (
	cryptorand "crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/JillVernus/cc-bridge/internal/utils"
	"github.com/fsnotify/fsnotify"
)

type TokenPriceMultipliers struct {
	InputMultiplier         float64 `json:"inputMultiplier,omitempty"`
	OutputMultiplier        float64 `json:"outputMultiplier,omitempty"`
	CacheCreationMultiplier float64 `json:"cacheCreationMultiplier,omitempty"`
	CacheReadMultiplier     float64 `json:"cacheReadMultiplier,omitempty"`
}

// OAuthTokens stores OAuth authentication data for OpenAI OAuth channels
// Matches the structure of Codex CLI's auth.json tokens field
type OAuthTokens struct {
	AccessToken  string `json:"access_token"`           // OAuth2 access token for API calls
	AccountID    string `json:"account_id"`             // ChatGPT account ID (required for API headers)
	IDToken      string `json:"id_token,omitempty"`     // JWT ID token containing user info
	RefreshToken string `json:"refresh_token"`          // OAuth2 refresh token for token renewal
	LastRefresh  string `json:"last_refresh,omitempty"` // Timestamp of last token refresh
}

// ResponsesWebSocketConfig controls the optional /v1/responses WebSocket transport.
type ResponsesWebSocketConfig struct {
	Enabled bool `json:"enabled"`
}

const (
	CodexServiceTierOverrideOff            = "off"
	CodexServiceTierOverrideForceFast      = "force_fast"
	CodexServiceTierOverrideForceUltrafast = "force_ultrafast"
	CodexServiceTierOverrideForceDefault   = "force_default"

	ResponsesEncryptedReasoningModeAuto   = "auto"
	ResponsesEncryptedReasoningModeAlways = "always"
	ResponsesEncryptedReasoningModeOff    = "off"
)

// NormalizeCodexServiceTierOverride returns the canonical override mode for the
// given channel pool and service type.
func NormalizeCodexServiceTierOverride(channelType string, serviceType string, raw string) string {
	if !isEligibleCodexServiceTierOverrideChannel(channelType, serviceType) {
		return CodexServiceTierOverrideOff
	}

	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", CodexServiceTierOverrideOff:
		return CodexServiceTierOverrideOff
	case CodexServiceTierOverrideForceFast, "force_priority":
		return CodexServiceTierOverrideForceFast
	case CodexServiceTierOverrideForceUltrafast:
		return CodexServiceTierOverrideForceUltrafast
	case CodexServiceTierOverrideForceDefault:
		return CodexServiceTierOverrideForceDefault
	default:
		return CodexServiceTierOverrideOff
	}
}

func isEligibleCodexServiceTierOverrideChannel(channelType string, serviceType string) bool {
	return isNativeResponsesPoolChannel(channelType, serviceType)
}

func isNativeResponsesPoolChannel(channelType string, serviceType string) bool {
	if strings.ToLower(strings.TrimSpace(channelType)) != "responses" {
		return false
	}

	switch strings.ToLower(strings.TrimSpace(serviceType)) {
	case "responses", "openai-oauth":
		return true
	default:
		return false
	}
}

func isDirectResponsesChannel(channelType string, serviceType string) bool {
	return isNativeResponsesPoolChannel(channelType, serviceType) && strings.ToLower(strings.TrimSpace(serviceType)) == "responses"
}

// NormalizeResponsesEncryptedReasoningMode returns the canonical encrypted
// reasoning include mode for native Responses-pool channels.
func NormalizeResponsesEncryptedReasoningMode(channelType string, serviceType string, raw string) string {
	if !isDirectResponsesChannel(channelType, serviceType) {
		return ResponsesEncryptedReasoningModeOff
	}

	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", ResponsesEncryptedReasoningModeAuto:
		return ResponsesEncryptedReasoningModeAuto
	case ResponsesEncryptedReasoningModeAlways, "on":
		return ResponsesEncryptedReasoningModeAlways
	case ResponsesEncryptedReasoningModeOff:
		return ResponsesEncryptedReasoningModeOff
	default:
		return ResponsesEncryptedReasoningModeAuto
	}
}

func ShouldIncludeResponsesEncryptedReasoning(channelType string, serviceType string, mode string) bool {
	normalized := NormalizeResponsesEncryptedReasoningMode(channelType, serviceType, mode)
	return normalized == ResponsesEncryptedReasoningModeAuto || normalized == ResponsesEncryptedReasoningModeAlways
}

func normalizeUpstreamCodexServiceTierOverride(channelType string, upstream *UpstreamConfig) {
	if upstream == nil {
		return
	}
	upstream.CodexServiceTierOverride = NormalizeCodexServiceTierOverride(
		channelType,
		upstream.ServiceType,
		upstream.CodexServiceTierOverride,
	)
}

func normalizeUpstreamResponsesEncryptedReasoningMode(channelType string, upstream *UpstreamConfig) {
	if upstream == nil {
		return
	}
	upstream.ResponsesEncryptedReasoningMode = NormalizeResponsesEncryptedReasoningMode(
		channelType,
		upstream.ServiceType,
		upstream.ResponsesEncryptedReasoningMode,
	)
}

func normalizeUpstreamResponsesWebSocket(channelType string, upstream *UpstreamConfig) {
	if upstream == nil {
		return
	}
	// Responses-pool composites may opt in: the session is routed from the first
	// model-bearing request and dialed against a WebSocket-eligible target.
	if strings.ToLower(strings.TrimSpace(channelType)) != "responses" {
		upstream.ResponsesWebSocketEnabled = false
	}
	// Key rotation only applies to the WebSocket dial site, so it is meaningless
	// once the transport itself is off.
	if !upstream.ResponsesWebSocketEnabled {
		upstream.ResponsesWebSocketKeyRotation = false
	}
}

// normalizeUpstreamContinueThinking zeroes the continue-thinking toggle for any
// channel that is not a native Responses-pool channel (responses / openai-oauth),
// matching the eligibility gate used by the fold at request time.
func normalizeUpstreamContinueThinking(channelType string, upstream *UpstreamConfig) {
	if upstream == nil {
		return
	}
	if !isNativeResponsesPoolChannel(channelType, upstream.ServiceType) {
		upstream.ContinueThinkingEnabled = false
	}
}

func normalizeConfigCodexServiceTierOverrides(cfg *Config) {
	if cfg == nil {
		return
	}

	for i := range cfg.Upstream {
		normalizeUpstreamCodexServiceTierOverride("messages", &cfg.Upstream[i])
		normalizeUpstreamResponsesEncryptedReasoningMode("messages", &cfg.Upstream[i])
		normalizeUpstreamResponsesWebSocket("messages", &cfg.Upstream[i])
		normalizeUpstreamContinueThinking("messages", &cfg.Upstream[i])
		normalizeUpstreamDegradeCheck("messages", &cfg.Upstream[i])
	}
	for i := range cfg.ResponsesUpstream {
		normalizeUpstreamCodexServiceTierOverride("responses", &cfg.ResponsesUpstream[i])
		normalizeUpstreamResponsesEncryptedReasoningMode("responses", &cfg.ResponsesUpstream[i])
		normalizeUpstreamResponsesWebSocket("responses", &cfg.ResponsesUpstream[i])
		normalizeUpstreamContinueThinking("responses", &cfg.ResponsesUpstream[i])
		normalizeUpstreamDegradeCheck("responses", &cfg.ResponsesUpstream[i])
	}
	for i := range cfg.GeminiUpstream {
		normalizeUpstreamCodexServiceTierOverride("gemini", &cfg.GeminiUpstream[i])
		normalizeUpstreamResponsesEncryptedReasoningMode("gemini", &cfg.GeminiUpstream[i])
		normalizeUpstreamResponsesWebSocket("gemini", &cfg.GeminiUpstream[i])
		normalizeUpstreamContinueThinking("gemini", &cfg.GeminiUpstream[i])
		normalizeUpstreamDegradeCheck("gemini", &cfg.GeminiUpstream[i])
	}
	for i := range cfg.ChatUpstream {
		normalizeUpstreamCodexServiceTierOverride("chat", &cfg.ChatUpstream[i])
		normalizeUpstreamResponsesEncryptedReasoningMode("chat", &cfg.ChatUpstream[i])
		normalizeUpstreamResponsesWebSocket("chat", &cfg.ChatUpstream[i])
		normalizeUpstreamContinueThinking("chat", &cfg.ChatUpstream[i])
		normalizeUpstreamDegradeCheck("chat", &cfg.ChatUpstream[i])
	}
}

func migrateConfigResponsesWebSocket(cfg *Config) bool {
	if cfg == nil {
		return false
	}

	changed := false
	if cfg.ResponsesWebSocket.Enabled {
		for i := range cfg.ResponsesUpstream {
			if strings.EqualFold(strings.TrimSpace(cfg.ResponsesUpstream[i].ServiceType), "openai-oauth") &&
				!cfg.ResponsesUpstream[i].ResponsesWebSocketEnabled {
				cfg.ResponsesUpstream[i].ResponsesWebSocketEnabled = true
				changed = true
			}
		}
		cfg.ResponsesWebSocket.Enabled = false
		changed = true
	}

	for i := range cfg.Upstream {
		before := cfg.Upstream[i].ResponsesWebSocketEnabled
		normalizeUpstreamResponsesWebSocket("messages", &cfg.Upstream[i])
		changed = changed || before != cfg.Upstream[i].ResponsesWebSocketEnabled
	}
	for i := range cfg.ResponsesUpstream {
		before := cfg.ResponsesUpstream[i].ResponsesWebSocketEnabled
		normalizeUpstreamResponsesWebSocket("responses", &cfg.ResponsesUpstream[i])
		changed = changed || before != cfg.ResponsesUpstream[i].ResponsesWebSocketEnabled
	}
	for i := range cfg.GeminiUpstream {
		before := cfg.GeminiUpstream[i].ResponsesWebSocketEnabled
		normalizeUpstreamResponsesWebSocket("gemini", &cfg.GeminiUpstream[i])
		changed = changed || before != cfg.GeminiUpstream[i].ResponsesWebSocketEnabled
	}
	for i := range cfg.ChatUpstream {
		before := cfg.ChatUpstream[i].ResponsesWebSocketEnabled
		normalizeUpstreamResponsesWebSocket("chat", &cfg.ChatUpstream[i])
		changed = changed || before != cfg.ChatUpstream[i].ResponsesWebSocketEnabled
	}

	return changed
}

func (t *TokenPriceMultipliers) GetEffectiveMultiplier(tokenType string) float64 {
	var m float64
	switch tokenType {
	case "input":
		m = t.InputMultiplier
	case "output":
		m = t.OutputMultiplier
	case "cacheCreation":
		m = t.CacheCreationMultiplier
	case "cacheRead":
		m = t.CacheReadMultiplier
	}
	if m == 0 {
		return 1.0
	}
	return m
}

// ContentFilterRule defines a single content filter matching rule.
// When keyword is matched (case-insensitive substring), response is converted to StatusCode.
type ContentFilterRule struct {
	Keyword    string `json:"keyword"`              // Keyword to match in response text (case-insensitive substring)
	StatusCode int    `json:"statusCode,omitempty"` // HTTP status code to use when matched (default 429)
}

// ContentFilter defines per-channel response content filtering to detect errors
// returned as HTTP 200 with error text in the response body.
type ContentFilter struct {
	Enabled bool `json:"enabled"` // Whether content filtering is active
	// Rules for keyword-to-status mapping. First matched rule wins.
	Rules []ContentFilterRule `json:"rules,omitempty"`
	// Legacy fields (backward compatibility): if Rules is empty, these are used.
	Keywords   []string `json:"keywords,omitempty"`   // Legacy: keyword list
	StatusCode int      `json:"statusCode,omitempty"` // Legacy: shared status code for all keywords (default 429)
}

// CompositeMapping defines a model-to-channel mapping for composite channels
type CompositeTargetRef struct {
	Pool      string `json:"pool,omitempty"` // messages | responses (default: messages)
	ChannelID string `json:"channelId"`      // Target channel ID in the selected pool
}

const (
	CompositeTargetPoolMessages  = "messages"
	CompositeTargetPoolResponses = "responses"
)

type CompositeMapping struct {
	Pattern string `json:"pattern"` // Model pattern: "haiku", "sonnet", "opus" (mandatory, no wildcard)
	// MatchType is the explicit matching mode for Responses-pool composites:
	// exact | prefix | fallback. Messages-pool composites leave it empty and keep
	// their historical implicit "contains" matching.
	MatchType       string               `json:"matchType,omitempty"`
	TargetChannelID string               `json:"targetChannelId"`           // Primary target channel ID
	TargetPool      string               `json:"targetPool,omitempty"`      // Primary target pool: messages | responses (default messages)
	FailoverChain   []string             `json:"failoverChain,omitempty"`   // Ordered failover channel IDs (min 1 required)
	FailoverTargets []CompositeTargetRef `json:"failoverTargets,omitempty"` // Canonical failover targets (pool-aware)
	TargetModel     string               `json:"targetModel,omitempty"`     // Optional: override model name sent to target
	// AcceptedResponseModels lists the model-name prefixes this rule will accept from an
	// upstream. Empty disables the check, which is the default. It exists because an
	// upstream under capacity pressure may answer with a cheaper model than the one it was
	// asked for; a response outside this list is treated as a failure and falls over.
	AcceptedResponseModels []string `json:"acceptedResponseModels,omitempty"`
	// Deprecated: use TargetChannelID instead. Kept for migration only.
	TargetChannel int `json:"targetChannel,omitempty"` // Legacy: target channel index
}

type UpstreamConfig struct {
	Index                     int                              `json:"-"`            // Internal index, set at runtime (not persisted to JSON)
	ID                        string                           `json:"id,omitempty"` // Unique stable identifier for channel references
	BaseURL                   string                           `json:"baseUrl"`
	APIKeys                   []string                         `json:"apiKeys"`
	ServiceType               string                           `json:"serviceType"` // gemini, openai, openai_chat, openaiold, claude, openai-oauth
	Name                      string                           `json:"name,omitempty"`
	Description               string                           `json:"description,omitempty"`
	Website                   string                           `json:"website,omitempty"`
	InsecureSkipVerify        bool                             `json:"insecureSkipVerify,omitempty"`
	ModelMapping              map[string]string                `json:"modelMapping,omitempty"`
	ResponseHeaderTimeoutSecs int                              `json:"responseHeaderTimeout,omitempty"`
	Priority                  int                              `json:"priority"`
	Status                    string                           `json:"status"`
	PromotionUntil            *time.Time                       `json:"promotionUntil,omitempty"`
	PriceMultipliers          map[string]TokenPriceMultipliers `json:"priceMultipliers,omitempty"`
	// OpenAI OAuth configuration (for serviceType="openai-oauth")
	OAuthTokens *OAuthTokens `json:"oauthTokens,omitempty"`
	// Codex Responses service tier override for eligible channels.
	// Canonical values: off | force_fast | force_ultrafast | force_default.
	CodexServiceTierOverride     string `json:"codexServiceTierOverride,omitempty"`
	CodexPriorityStandardBilling bool   `json:"codexPriorityStandardBilling"`
	// StreamUsageUnsupported marks an OpenAI Chat upstream that rejects stream_options. Streams are
	// then requested without it, and priced from an estimate instead of reported usage.
	StreamUsageUnsupported bool `json:"streamUsageUnsupported,omitempty"`
	// Encrypted reasoning include mode for native Responses-pool channels.
	// Canonical values: auto | always | off.
	ResponsesEncryptedReasoningMode string `json:"responsesEncryptedReasoningMode,omitempty"`
	// Responses WebSocket transport support for compatible Responses-pool channels.
	ResponsesWebSocketEnabled bool `json:"responsesWebSocketEnabled,omitempty"`
	// Rotate API keys across Responses WebSocket connections. Upstreams that cap
	// in-flight responses per key drop the excess connections, so spreading
	// concurrent dials over distinct keys gives each its own slot. Scoped to the
	// WebSocket dial site only: the HTTP Responses path keeps using KeyLoadBalance,
	// because rotating there scatters prompt-cache locality on upstreams that key
	// their cache per credential. No effect on openai-oauth channels, which never
	// reach API-key selection.
	ResponsesWebSocketKeyRotation bool `json:"responsesWebSocketKeyRotation,omitempty"`
	// Continue-thinking (Codex reasoning-truncation fold) for native Responses-pool
	// channels. When enabled, the proxy detects the 518n-2 truncation fingerprint
	// and silently asks the model to continue thinking, folding multiple upstream
	// rounds into one downstream SSE response. Isolated in internal/continuethinking.
	ContinueThinkingEnabled bool `json:"continueThinkingEnabled,omitempty"`
	// Model degrade detection for API-key Responses channels.
	DegradeCheck       *DegradeCheck `json:"degradeCheck,omitempty"`
	QuotaType          string        `json:"quotaType,omitempty"` // "requests" | "credit" | "" (text)
	QuotaLimit         float64       `json:"quotaLimit,omitempty"`
	QuotaResetAt       *time.Time    `json:"quotaResetAt,omitempty"`
	QuotaResetInterval int           `json:"quotaResetInterval,omitempty"`
	QuotaResetUnit     string        `json:"quotaResetUnit,omitempty"` // "hours" | "days" | "weeks" | "months"
	QuotaModels        []string      `json:"quotaModels,omitempty"`
	QuotaResetMode     string        `json:"quotaResetMode,omitempty"` // "fixed" | "rolling", text "fixed"
	// Per-channel rate limiting (upstream protection)
	RateLimitRpm int  `json:"rateLimitRpm,omitempty"` // Requests per minute (0 = disabled)
	QueueEnabled bool `json:"queueEnabled,omitempty"` // Enable queue mode instead of reject
	QueueTimeout int  `json:"queueTimeout,omitempty"` // Max seconds to wait in queue (default 60)
	// Per-channel concurrency limit, for upstreams that cap in-flight requests and drop
	// the excess. Independent of the RPM limit above.
	MaxConcurrent           int  `json:"maxConcurrent,omitempty"`           // Max in-flight requests (0 = unlimited)
	ConcurrencyQueueEnabled bool `json:"concurrencyQueueEnabled,omitempty"` // Wait for a free slot instead of failing over
	ConcurrencyQueueTimeout int  `json:"concurrencyQueueTimeout,omitempty"` // Max seconds to wait for a slot (default 300)
	// Composite channel mappings (only for serviceType="composite")
	CompositeMappings []CompositeMapping `json:"compositeMappings,omitempty"`
	// Per-channel API key load balancing strategy (overrides global setting)
	// Valid values: "" (inherit global), "round-robin", "random", "failover"
	KeyLoadBalance string `json:"keyLoadBalance,omitempty"`
	// Content filter: detect errors returned as HTTP 200 with error text in body
	ContentFilter *ContentFilter `json:"contentFilter,omitempty"`
}

func (u *UpstreamConfig) GetResponseHeaderTimeout() int {
	if u.ResponseHeaderTimeoutSecs > 0 {
		return u.ResponseHeaderTimeoutSecs
	}
	return 120
}

func (u *UpstreamConfig) GetQueueTimeout() int {
	if u.QueueTimeout > 0 {
		return u.QueueTimeout
	}
	return 60
}

// GetConcurrencyQueueTimeout defaults well above the RPM queue timeout: a slot frees only
// when a whole response finishes, and streamed responses routinely run for minutes.
func (u *UpstreamConfig) GetConcurrencyQueueTimeout() int {
	if u.ConcurrencyQueueTimeout > 0 {
		return u.ConcurrencyQueueTimeout
	}
	return 300
}

func (u *UpstreamConfig) GetPriceMultipliers(model string) *TokenPriceMultipliers {
	if u.PriceMultipliers == nil {
		return nil
	}

	defaultMult, hasDefault := u.PriceMultipliers["_default"]

	var modelMult *TokenPriceMultipliers

	if m, ok := u.PriceMultipliers[model]; ok {
		modelMult = &m
	} else {
		for pattern, multipliers := range u.PriceMultipliers {
			if pattern != "_default" && strings.HasPrefix(model, pattern) {
				m := multipliers
				modelMult = &m
				break
			}
		}
	}

	if modelMult == nil {
		if hasDefault {
			return &defaultMult
		}
		return nil
	}

	if !hasDefault {
		return modelMult
	}

	combined := TokenPriceMultipliers{
		InputMultiplier:         multiplyEffective(modelMult.InputMultiplier, defaultMult.InputMultiplier),
		OutputMultiplier:        multiplyEffective(modelMult.OutputMultiplier, defaultMult.OutputMultiplier),
		CacheCreationMultiplier: multiplyEffective(modelMult.CacheCreationMultiplier, defaultMult.CacheCreationMultiplier),
		CacheReadMultiplier:     multiplyEffective(modelMult.CacheReadMultiplier, defaultMult.CacheReadMultiplier),
	}
	return &combined
}

func multiplyEffective(a, b float64) float64 {
	if a == 0 {
		a = 1.0
	}
	if b == 0 {
		b = 1.0
	}
	return a * b
}

// generateChannelID generates a unique channel ID (8 hex characters)
func generateChannelID() string {
	b := make([]byte, 4)
	cryptorand.Read(b)
	return hex.EncodeToString(b)
}

func channelIDExists(upstreams []UpstreamConfig, channelID string) bool {
	channelID = strings.TrimSpace(channelID)
	if channelID == "" {
		return false
	}
	for i := range upstreams {
		if upstreams[i].ID == channelID {
			return true
		}
	}
	return false
}

func channelIDExistsInConfig(cfg Config, channelID string) bool {
	return channelIDExists(cfg.Upstream, channelID) ||
		channelIDExists(cfg.ResponsesUpstream, channelID) ||
		channelIDExists(cfg.GeminiUpstream, channelID) ||
		channelIDExists(cfg.ChatUpstream, channelID)
}

func generateUniqueChannelID(existingIDs map[string]bool) string {
	for {
		channelID := generateChannelID()
		if !existingIDs[channelID] {
			return channelID
		}
	}
}

func ensureNewChannelID(cfg Config, upstream *UpstreamConfig) error {
	upstream.ID = strings.TrimSpace(upstream.ID)
	if upstream.ID == "" {
		upstream.ID = generateUniqueChannelID(collectChannelIDs(cfg))
		return nil
	}
	if strings.HasPrefix(upstream.ID, "__invalid_") {
		return fmt.Errorf("channel ID cannot start with reserved prefix '__invalid_'")
	}
	if channelIDExistsInConfig(cfg, upstream.ID) {
		return fmt.Errorf("duplicate channel ID: %s", upstream.ID)
	}
	return nil
}

func collectChannelIDs(cfg Config) map[string]bool {
	existingIDs := make(map[string]bool)
	for _, pool := range [][]UpstreamConfig{cfg.Upstream, cfg.ResponsesUpstream, cfg.GeminiUpstream, cfg.ChatUpstream} {
		for i := range pool {
			channelID := strings.TrimSpace(pool[i].ID)
			if channelID != "" {
				existingIDs[channelID] = true
			}
		}
	}
	return existingIDs
}

func ensureMissingChannelIDs(cfg *Config) {
	existingIDs := collectChannelIDs(*cfg)
	ensureMissingPoolChannelIDs(cfg.Upstream, existingIDs)
	ensureMissingPoolChannelIDs(cfg.ResponsesUpstream, existingIDs)
	ensureMissingPoolChannelIDs(cfg.GeminiUpstream, existingIDs)
	ensureMissingPoolChannelIDs(cfg.ChatUpstream, existingIDs)
}

func ensureMissingPoolChannelIDs(channels []UpstreamConfig, existingIDs map[string]bool) {
	for i := range channels {
		channels[i].ID = strings.TrimSpace(channels[i].ID)
		if channels[i].ID == "" {
			channels[i].ID = generateUniqueChannelID(existingIDs)
		}
		existingIDs[channels[i].ID] = true
	}
}

// ShouldCountQuota checks if the given model should be counted for quota
// Returns true if QuotaModels is empty (count all) or if model matches any pattern (substring match)
func (u *UpstreamConfig) ShouldCountQuota(model string) bool {
	if len(u.QuotaModels) == 0 {
		return true
	}
	modelLower := strings.ToLower(model)
	for _, pattern := range u.QuotaModels {
		if strings.Contains(modelLower, strings.ToLower(pattern)) {
			return true
		}
	}
	return false
}

type UpstreamUpdate struct {
	Name                      *string                          `json:"name"`
	ServiceType               *string                          `json:"serviceType"`
	BaseURL                   *string                          `json:"baseUrl"`
	APIKeys                   []string                         `json:"apiKeys"`
	Description               *string                          `json:"description"`
	Website                   *string                          `json:"website"`
	InsecureSkipVerify        *bool                            `json:"insecureSkipVerify"`
	ModelMapping              map[string]string                `json:"modelMapping"`
	ResponseHeaderTimeoutSecs *int                             `json:"responseHeaderTimeout"`
	Priority                  *int                             `json:"priority"`
	Status                    *string                          `json:"status"`
	PromotionUntil            *time.Time                       `json:"promotionUntil"`
	PriceMultipliers          map[string]TokenPriceMultipliers `json:"priceMultipliers"`
	// OpenAI OAuth configuration
	OAuthTokens *OAuthTokens `json:"oauthTokens"`
	// Codex Responses service tier override for eligible channels.
	// Canonical values: off | force_fast | force_ultrafast | force_default.
	CodexServiceTierOverride     *string `json:"codexServiceTierOverride"`
	CodexPriorityStandardBilling *bool   `json:"codexPriorityStandardBilling"`
	StreamUsageUnsupported       *bool   `json:"streamUsageUnsupported"`
	// Encrypted reasoning include mode for native Responses-pool channels.
	// Canonical values: auto | always | off.
	ResponsesEncryptedReasoningMode *string `json:"responsesEncryptedReasoningMode"`
	// Responses WebSocket transport support for compatible Responses-pool channels.
	ResponsesWebSocketEnabled *bool `json:"responsesWebSocketEnabled"`
	// Rotate API keys across Responses WebSocket connections.
	ResponsesWebSocketKeyRotation *bool `json:"responsesWebSocketKeyRotation"`
	// Continue-thinking (Codex reasoning-truncation fold) toggle.
	ContinueThinkingEnabled *bool `json:"continueThinkingEnabled"`
	// Model degrade detection. Replaces the whole setting when present.
	DegradeCheck       *DegradeCheck `json:"degradeCheck"`
	QuotaType          *string       `json:"quotaType"`
	QuotaLimit         *float64      `json:"quotaLimit"`
	QuotaResetAt       *time.Time    `json:"quotaResetAt"`
	QuotaResetInterval *int          `json:"quotaResetInterval"`
	QuotaResetUnit     *string       `json:"quotaResetUnit"`
	QuotaModels        []string      `json:"quotaModels"`
	QuotaResetMode     *string       `json:"quotaResetMode"`
	// Per-channel rate limiting
	RateLimitRpm *int  `json:"rateLimitRpm"`
	QueueEnabled *bool `json:"queueEnabled"`
	QueueTimeout *int  `json:"queueTimeout"`
	// Per-channel concurrency limit
	MaxConcurrent           *int  `json:"maxConcurrent"`
	ConcurrencyQueueEnabled *bool `json:"concurrencyQueueEnabled"`
	ConcurrencyQueueTimeout *int  `json:"concurrencyQueueTimeout"`
	// Composite channel mappings
	CompositeMappings []CompositeMapping `json:"compositeMappings"`
	// Per-channel API key load balancing strategy (overrides global setting)
	KeyLoadBalance *string `json:"keyLoadBalance"`
	// Content filter
	ContentFilter *ContentFilter `json:"contentFilter"`
}

type DebugLogConfig struct {
	ShowResponseModelToUsers bool     `json:"showResponseModelToUsers"`
	Enabled                  bool     `json:"enabled"`
	RetentionHours           int      `json:"retentionHours"`
	FullRetentionHours       int      `json:"fullRetentionHours"`
	HeaderRetentionHours     int      `json:"headerRetentionHours"`
	HeaderRetentionForever   bool     `json:"headerRetentionForever"`
	MaxBodySize              int      `json:"maxBodySize"`
	ArchiveUserIDs           []string `json:"archiveUserIds,omitempty"`
	ArchiveAPIKeyIDs         []int64  `json:"archiveApiKeyIds,omitempty"`
}

// ErrInvalidDebugLogConfig indicates a validation error in debug log settings.
var ErrInvalidDebugLogConfig = errors.New("invalid debug log config")

// DebugLogConfigPatch represents a partial atomic update to DebugLogConfig.
type DebugLogConfigPatch struct {
	ShowResponseModelToUsers *bool     `json:"showResponseModelToUsers"`
	Enabled                  *bool     `json:"enabled"`
	RetentionHours           *int      `json:"retentionHours"`
	FullRetentionHours       *int      `json:"fullRetentionHours"`
	HeaderRetentionHours     *int      `json:"headerRetentionHours"`
	HeaderRetentionForever   *bool     `json:"headerRetentionForever"`
	MaxBodySize              *int      `json:"maxBodySize"`
	ArchiveUserIDs           *[]string `json:"archiveUserIds"`
	ArchiveAPIKeyIDs         *[]int64  `json:"archiveApiKeyIds"`
}

func (d *DebugLogConfig) GetRetentionHours() int {
	if d.RetentionHours <= 0 {
		return 24
	}
	return d.RetentionHours
}

func (d *DebugLogConfig) GetFullRetentionHours() int {
	if d.FullRetentionHours <= 0 {
		// Fallback to legacy RetentionHours for backward compatibility
		if d.RetentionHours > 0 {
			return d.RetentionHours
		}
		return 24
	}
	return d.FullRetentionHours
}

func (d *DebugLogConfig) GetHeaderRetentionHours() int {
	if d.HeaderRetentionForever {
		return 0
	}
	if d.HeaderRetentionHours <= 0 {
		return 168 // 7 days
	}
	return d.HeaderRetentionHours
}

func (d *DebugLogConfig) GetMaxBodySize() int {
	if d.MaxBodySize <= 0 {
		return 1048576 // 1MB
	}
	return d.MaxBodySize
}

const (
	ActionRetry       = "retry"
	ActionFailover    = "failover"
	ActionSuspend     = "suspend"
	ActionReturnError = "none"
)

const (
	ActionFailoverImmediate = "failover_immediate"
	ActionFailoverThreshold = "failover_threshold"
	ActionRetryWait         = "retry_wait"
	ActionSuspendChannel    = "suspend_channel"
)

type ActionStep struct {
	Action      string `json:"action"`
	WaitSeconds int    `json:"waitSeconds,omitempty"`
	MaxAttempts int    `json:"maxAttempts,omitempty"`
}

type FailoverRule struct {
	ErrorCodes  string       `json:"errorCodes"`
	ActionChain []ActionStep `json:"actionChain,omitempty"`

	Action      string `json:"action,omitempty"`
	Threshold   int    `json:"threshold,omitempty"`
	WaitSeconds int    `json:"waitSeconds,omitempty"`
}

type FailoverConfig struct {
	Enabled bool           `json:"enabled"`
	Rules   []FailoverRule `json:"rules"`

	// ModelMismatchCooldownSeconds is how long a composite rule routes around a channel
	// that answered with a model the rule does not accept. It is stored beside the failover
	// settings because that is where an admin looks for it, but it is not a rule in Rules
	// above: a substitution arrives as a 200 and has no error code to match, and retrying
	// the same channel after a short wait — what those rules do — is exactly wrong for a
	// condition that lasts minutes to hours. Zero disables the cooldown.
	ModelMismatchCooldownSeconds int `json:"modelMismatchCooldownSeconds,omitempty"`

	GenericResourceWaitSeconds  int `json:"genericResourceWaitSeconds,omitempty"`
	ModelCooldownExtraSeconds   int `json:"modelCooldownExtraSeconds,omitempty"`
	ModelCooldownMaxWaitSeconds int `json:"modelCooldownMaxWaitSeconds,omitempty"`
}

func GetDefaultFailoverRules() []FailoverRule {
	return []FailoverRule{
		{ErrorCodes: "429:QUOTA_EXHAUSTED", ActionChain: []ActionStep{{Action: ActionSuspend}}},
		{ErrorCodes: "403:CREDIT_EXHAUSTED", ActionChain: []ActionStep{{Action: ActionSuspend}}},
		{ErrorCodes: "429:model_cooldown", ActionChain: []ActionStep{
			{Action: ActionRetry, WaitSeconds: 0, MaxAttempts: 99},
			{Action: ActionFailover},
		}},
		{ErrorCodes: "429:RESOURCE_EXHAUSTED", ActionChain: []ActionStep{
			{Action: ActionRetry, WaitSeconds: 20, MaxAttempts: 99},
			{Action: ActionFailover},
		}},
		{ErrorCodes: "429", ActionChain: []ActionStep{
			{Action: ActionRetry, WaitSeconds: 5, MaxAttempts: 3},
			{Action: ActionFailover},
		}},
		{ErrorCodes: "401,403", ActionChain: []ActionStep{{Action: ActionFailover}}},
		{ErrorCodes: "500,502,503,504", ActionChain: []ActionStep{
			{Action: ActionRetry, WaitSeconds: 5, MaxAttempts: 2},
			{Action: ActionFailover},
		}},
	}
}

func MigrateRule(rule FailoverRule) FailoverRule {
	if len(rule.ActionChain) > 0 {
		return rule
	}

	if rule.Action == "" {
		return rule
	}

	switch rule.Action {
	case ActionSuspendChannel:
		rule.ActionChain = []ActionStep{{Action: ActionSuspend}}

	case ActionFailoverImmediate:
		rule.ActionChain = []ActionStep{{Action: ActionFailover}}

	case ActionFailoverThreshold:
		threshold := rule.Threshold
		if threshold <= 0 {
			threshold = 1
		}
		rule.ActionChain = []ActionStep{
			{Action: ActionRetry, WaitSeconds: 0, MaxAttempts: threshold},
			{Action: ActionFailover},
		}

	case ActionRetryWait:
		rule.ActionChain = []ActionStep{
			{Action: ActionRetry, WaitSeconds: rule.WaitSeconds, MaxAttempts: 99},
			{Action: ActionFailover},
		}

	default:
		// Unknown legacy action type, default to immediate failover
		rule.ActionChain = []ActionStep{{Action: ActionFailover}}
	}

	rule.Action = ""
	rule.Threshold = 0
	rule.WaitSeconds = 0

	return rule
}

func MigrateRules(rules []FailoverRule) ([]FailoverRule, bool) {
	migrated := make([]FailoverRule, len(rules))
	needsMigration := false

	for i, rule := range rules {
		if rule.Action != "" && len(rule.ActionChain) == 0 {
			needsMigration = true
		}
		migrated[i] = MigrateRule(rule)
	}

	return migrated, needsMigration
}

// NormalizeDangerousOthersFailoverRules rewrites dangerous catch-all rules:
// errorCodes="others" with action "failover" will be converted to "none" (return error).
// Returns normalized rules and number of changed rules.
func NormalizeDangerousOthersFailoverRules(rules []FailoverRule) ([]FailoverRule, int) {
	if len(rules) == 0 {
		return rules, 0
	}

	normalized := make([]FailoverRule, len(rules))
	copy(normalized, rules)

	changedRules := 0
	for i := range normalized {
		if strings.ToLower(strings.TrimSpace(normalized[i].ErrorCodes)) != "others" {
			continue
		}

		// Legacy rules may still use Action; migrate first for consistent normalization.
		if len(normalized[i].ActionChain) == 0 && normalized[i].Action != "" {
			normalized[i] = MigrateRule(normalized[i])
		}

		ruleChanged := false
		for j := range normalized[i].ActionChain {
			if normalized[i].ActionChain[j].Action == ActionFailover {
				normalized[i].ActionChain[j].Action = ActionReturnError
				ruleChanged = true
			}
		}
		if ruleChanged {
			changedRules++
		}
	}

	return normalized, changedRules
}

type Config struct {
	Upstream        []UpstreamConfig `json:"upstream"`
	CurrentUpstream int              `json:"currentUpstream,omitempty"`
	LoadBalance     string           `json:"loadBalance"` // round-robin, random, failover

	ResponsesUpstream        []UpstreamConfig `json:"responsesUpstream"`
	CurrentResponsesUpstream int              `json:"currentResponsesUpstream,omitempty"`
	ResponsesLoadBalance     string           `json:"responsesLoadBalance"`

	GeminiUpstream    []UpstreamConfig `json:"geminiUpstream"`
	GeminiLoadBalance string           `json:"geminiLoadBalance"`

	ChatUpstream    []UpstreamConfig `json:"chatUpstream"`
	ChatLoadBalance string           `json:"chatLoadBalance"`

	DebugLog DebugLogConfig `json:"debugLog,omitempty"`

	Failover FailoverConfig `json:"failover,omitempty"`

	UserAgent UserAgentConfig `json:"userAgent,omitempty"`

	OutboundHeaderPolicy utils.OutboundHeaderPolicy `json:"outboundHeaderPolicy,omitempty"`

	// Legacy global Responses WebSocket setting. New configs use per-channel flags.
	ResponsesWebSocket ResponsesWebSocketConfig `json:"responsesWebSocket,omitempty"`
}

type FailedKey struct {
	Timestamp    time.Time
	FailureCount int
}

type ConfigManager struct {
	mu                    sync.RWMutex
	config                Config
	configFile            string
	requestCount          int
	responsesRequestCount int
	// Per-channel round-robin counters for Responses WebSocket dials. Kept separate
	// from responsesRequestCount so interleaved HTTP traffic cannot advance the
	// sequence between two concurrent dials and land them on the same key, and
	// keyed per channel so dials to other channels cannot do the same.
	responsesWSKeyCounters map[string]*int
	watcher                *fsnotify.Watcher
	watcherDone            chan struct{} // closed when the watcher goroutine has returned
	failedKeysCache        map[string]*FailedKey
	keyRecoveryTime        time.Duration
	maxFailureCount        int
	dbStorage              *DBConfigStorage // Database storage adapter (nil if using JSON-only mode)
	disableFileWatcher     bool             // Disable file watcher when using database polling
	revision               int64            // Monotonic local revision for config responses and polling
}

func (cm *ConfigManager) ensureUniqueChannelNameLocked(name string, channelType string, excludeIndex int) error {
	candidate := strings.ToLower(strings.TrimSpace(name))
	if candidate == "" {
		return fmt.Errorf("channel name is required")
	}

	// Only check within the same channel type — seed restore and migration
	// already scope name lookups by type, so cross-type uniqueness is unnecessary.
	var upstreams []UpstreamConfig
	switch channelType {
	case "messages":
		upstreams = cm.config.Upstream
	case "responses":
		upstreams = cm.config.ResponsesUpstream
	case "gemini":
		upstreams = cm.config.GeminiUpstream
	case "chat":
		upstreams = cm.config.ChatUpstream
	default:
		return fmt.Errorf("unknown channel type: %s", channelType)
	}

	for i := range upstreams {
		if i == excludeIndex {
			continue
		}
		other := strings.ToLower(strings.TrimSpace(upstreams[i].Name))
		if other != "" && other == candidate {
			return fmt.Errorf("duplicate channel name: %s", name)
		}
	}
	return nil
}

const (
	maxBackups      = 10
	keyRecoveryTime = 5 * time.Minute
	maxFailureCount = 3
)

func NewConfigManager(configFile string) (*ConfigManager, error) {
	cm := &ConfigManager{
		configFile:      configFile,
		failedKeysCache: make(map[string]*FailedKey),
		keyRecoveryTime: keyRecoveryTime,
		maxFailureCount: maxFailureCount,
	}

	if err := cm.loadConfig(); err != nil {
		return nil, err
	}

	if !cm.disableFileWatcher {
		if err := cm.startWatcher(); err != nil {
			log.Printf("text: %v", err)
		}
	} else {
		log.Printf("📁 File watcher disabled (using database polling)")
	}

	go cm.cleanupExpiredFailures()

	return cm, nil
}

func (cm *ConfigManager) loadConfig() error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if _, err := os.Stat(cm.configFile); os.IsNotExist(err) {
		defaultConfig := Config{
			Upstream:                 []UpstreamConfig{},
			CurrentUpstream:          0,
			LoadBalance:              "failover",
			ResponsesUpstream:        []UpstreamConfig{},
			CurrentResponsesUpstream: 0,
			ResponsesLoadBalance:     "failover",
			GeminiUpstream:           []UpstreamConfig{},
			GeminiLoadBalance:        "failover",
			ChatUpstream:             []UpstreamConfig{},
			ChatLoadBalance:          "failover",
			UserAgent:                GetDefaultUserAgentConfig(),
			OutboundHeaderPolicy:     utils.DefaultOutboundHeaderPolicy(),
		}

		if err := os.MkdirAll(filepath.Dir(cm.configFile), 0755); err != nil {
			return err
		}

		return cm.saveConfigLocked(defaultConfig)
	}

	data, err := os.ReadFile(cm.configFile)
	if err != nil {
		return err
	}

	// Readers retain shallow snapshots, so never decode into their shared channel slices.
	loaded := cloneConfig(cm.config)
	if err := json.Unmarshal(data, &loaded); err != nil {
		return err
	}
	cm.config = loaded
	normalizeConfigCodexServiceTierOverrides(&cm.config)

	if cm.config.LoadBalance == "" {
		cm.config.LoadBalance = "failover"
	}
	if cm.config.ResponsesLoadBalance == "" {
		cm.config.ResponsesLoadBalance = cm.config.LoadBalance
	}

	needMigrationUpstream := false
	needMigrationResponses := false

	if len(cm.config.Upstream) > 0 {
		hasStatusField := false
		for _, up := range cm.config.Upstream {
			if up.Status != "" {
				hasStatusField = true
				break
			}
		}
		if !hasStatusField {
			needMigrationUpstream = true
		}
	}

	if len(cm.config.ResponsesUpstream) > 0 {
		hasStatusField := false
		for _, up := range cm.config.ResponsesUpstream {
			if up.Status != "" {
				hasStatusField = true
				break
			}
		}
		if !hasStatusField {
			needMigrationResponses = true
		}
	}

	if needMigrationUpstream || needMigrationResponses {
		log.Printf("Migrating channel status fields...")

		if needMigrationUpstream && len(cm.config.Upstream) > 0 {
			currentIdx := cm.config.CurrentUpstream
			if currentIdx < 0 || currentIdx >= len(cm.config.Upstream) {
				currentIdx = 0
			}
			for i := range cm.config.Upstream {
				if i == currentIdx {
					cm.config.Upstream[i].Status = "active"
				} else {
					cm.config.Upstream[i].Status = "disabled"
				}
			}
			log.Printf("Messages channel [%d] %s set active; %d channels set disabled",
				currentIdx, cm.config.Upstream[currentIdx].Name, len(cm.config.Upstream)-1)
		}

		if needMigrationResponses && len(cm.config.ResponsesUpstream) > 0 {
			currentIdx := cm.config.CurrentResponsesUpstream
			if currentIdx < 0 || currentIdx >= len(cm.config.ResponsesUpstream) {
				currentIdx = 0
			}
			for i := range cm.config.ResponsesUpstream {
				if i == currentIdx {
					cm.config.ResponsesUpstream[i].Status = "active"
				} else {
					cm.config.ResponsesUpstream[i].Status = "disabled"
				}
			}
			log.Printf("Responses channel [%d] %s set active; %d channels set disabled",
				currentIdx, cm.config.ResponsesUpstream[currentIdx].Name, len(cm.config.ResponsesUpstream)-1)
		}

		if err := cm.saveConfigLocked(cm.config); err != nil {
			log.Printf("Failed to save migrated channel status: %v", err)
			return err
		}
		log.Printf("Channel status migration complete")
	}

	if len(cm.config.Failover.Rules) > 0 {
		migratedRules, needsRuleMigration := MigrateRules(cm.config.Failover.Rules)
		normalizedRules, normalizedRuleCount := NormalizeDangerousOthersFailoverRules(migratedRules)
		if needsRuleMigration || normalizedRuleCount > 0 {
			if needsRuleMigration {
				log.Printf("Migrating failover rules...")
			}
			if normalizedRuleCount > 0 {
				log.Printf("⚠️ Normalized %d failover rules from 'others + failover' to 'others + return_error'", normalizedRuleCount)
			}
			cm.config.Failover.Rules = normalizedRules
			if err := cm.saveConfigLocked(cm.config); err != nil {
				log.Printf("Failed to save migrated failover rules: %v", err)
				return err
			}
			if needsRuleMigration {
				log.Printf("Failover rule migration complete: %d rules", len(migratedRules))
			}
		}
	}

	userAgentChanged := normalizeUserAgentConfig(&cm.config.UserAgent)
	outboundHeaderPolicyChanged := normalizeOutboundHeaderPolicyConfig(&cm.config.OutboundHeaderPolicy)
	responsesWebSocketChanged := migrateConfigResponsesWebSocket(&cm.config)
	if userAgentChanged || outboundHeaderPolicyChanged || responsesWebSocketChanged {
		log.Printf("Normalizing user-agent, outbound header, or websocket config...")
		if err := cm.saveConfigLocked(cm.config); err != nil {
			log.Printf("Failed to save normalized config: %v", err)
			return err
		}
	}

	needSave := cm.validateChannelKeys()
	if needSave {
		if err := cm.saveConfigLocked(cm.config); err != nil {
			log.Printf("Failed to save validated channel keys: %v", err)
			return err
		}
	}

	cm.warnInsecureChannels()

	idMigrationNeeded := false
	for i := range cm.config.Upstream {
		cm.config.Upstream[i].Index = i
		if cm.config.Upstream[i].ID == "" {
			cm.config.Upstream[i].ID = generateChannelID()
			idMigrationNeeded = true
			log.Printf("Generated ID for Messages channel [%d] %s: %s", i, cm.config.Upstream[i].Name, cm.config.Upstream[i].ID)
		}
	}
	for i := range cm.config.ResponsesUpstream {
		cm.config.ResponsesUpstream[i].Index = i
		if cm.config.ResponsesUpstream[i].ID == "" {
			cm.config.ResponsesUpstream[i].ID = generateChannelID()
			idMigrationNeeded = true
			log.Printf("Generated ID for Responses channel [%d] %s: %s", i, cm.config.ResponsesUpstream[i].Name, cm.config.ResponsesUpstream[i].ID)
		}
	}
	for i := range cm.config.GeminiUpstream {
		cm.config.GeminiUpstream[i].Index = i
		if cm.config.GeminiUpstream[i].ID == "" {
			cm.config.GeminiUpstream[i].ID = generateChannelID()
			idMigrationNeeded = true
			log.Printf("Generated ID for Gemini channel [%d] %s: %s", i, cm.config.GeminiUpstream[i].Name, cm.config.GeminiUpstream[i].ID)
		}
	}
	for i := range cm.config.ChatUpstream {
		cm.config.ChatUpstream[i].Index = i
		if cm.config.ChatUpstream[i].ID == "" {
			cm.config.ChatUpstream[i].ID = generateChannelID()
			idMigrationNeeded = true
			log.Printf("Generated ID for Chat channel [%d] %s: %s", i, cm.config.ChatUpstream[i].Name, cm.config.ChatUpstream[i].ID)
		}
	}
	if idMigrationNeeded {
		if err := cm.saveConfigLocked(cm.config); err != nil {
			log.Printf("Failed to save ID migration: %v", err)
			return err
		}
		log.Printf("Channel ID migration completed")
	}

	return nil
}

func (cm *ConfigManager) validateChannelKeys() bool {
	modified := false

	for i := range cm.config.Upstream {
		upstream := &cm.config.Upstream[i]
		status := upstream.Status
		if status == "" {
			status = "active"
		}

		// Composite channels don't need API keys (they route to other channels)
		if IsCompositeChannel(upstream) {
			continue
		}

		if status == "active" && len(upstream.APIKeys) == 0 {
			upstream.Status = "suspended"
			modified = true
			log.Printf("⚠️ [Config] Messages channel [%d] %s has no API key; suspending", i, upstream.Name)
		}
	}

	for i := range cm.config.ResponsesUpstream {
		upstream := &cm.config.ResponsesUpstream[i]
		status := upstream.Status
		if status == "" {
			status = "active"
		}

		// Composite channels don't need API keys (they route to other channels)
		if IsCompositeChannel(upstream) {
			continue
		}

		if upstream.ServiceType == "openai-oauth" {
			if status == "active" && (upstream.OAuthTokens == nil || upstream.OAuthTokens.AccessToken == "") {
				upstream.Status = "suspended"
				modified = true
				log.Printf("⚠️ [Config] Responses channel [%d] %s (openai-oauth) has no OAuth tokens; suspending", i, upstream.Name)
			}
			continue
		}

		if status == "active" && len(upstream.APIKeys) == 0 {
			upstream.Status = "suspended"
			modified = true
			log.Printf("⚠️ [Config] Responses channel [%d] %s has no API key; suspending", i, upstream.Name)
		}
	}

	for i := range cm.config.GeminiUpstream {
		upstream := &cm.config.GeminiUpstream[i]
		status := upstream.Status
		if status == "" {
			status = "active"
		}

		if status == "active" && len(upstream.APIKeys) == 0 {
			upstream.Status = "suspended"
			modified = true
			log.Printf("⚠️ [Config] Gemini channel [%d] %s has no API key; suspending", i, upstream.Name)
		}
	}

	for i := range cm.config.ChatUpstream {
		upstream := &cm.config.ChatUpstream[i]
		status := upstream.Status
		if status == "" {
			status = "active"
		}

		if status == "active" && len(upstream.APIKeys) == 0 {
			upstream.Status = "suspended"
			modified = true
			log.Printf("⚠️ [Config] Chat channel [%d] %s has no API key; suspending", i, upstream.Name)
		}
	}

	return modified
}

func (cm *ConfigManager) warnInsecureChannels() {
	for i, upstream := range cm.config.Upstream {
		if upstream.InsecureSkipVerify {
			log.Printf("⚠️ [Warning] Messages channel [%d] %s has insecureSkipVerify enabled; TLS verification is disabled",
				i, upstream.Name)
		}
	}

	for i, upstream := range cm.config.ResponsesUpstream {
		if upstream.InsecureSkipVerify {
			log.Printf("⚠️ [Warning] Responses channel [%d] %s has insecureSkipVerify enabled; TLS verification is disabled",
				i, upstream.Name)
		}
	}

	for i, upstream := range cm.config.GeminiUpstream {
		if upstream.InsecureSkipVerify {
			log.Printf("⚠️ [Warning] Gemini channel [%d] %s has insecureSkipVerify enabled; TLS verification is disabled",
				i, upstream.Name)
		}
	}

	for i, upstream := range cm.config.ChatUpstream {
		if upstream.InsecureSkipVerify {
			log.Printf("⚠️ [Warning] Chat channel [%d] %s has insecureSkipVerify enabled; TLS verification is disabled",
				i, upstream.Name)
		}
	}
}

func cloneConfig(config Config) Config {
	data, err := json.Marshal(config)
	if err != nil {
		return config
	}

	var cloned Config
	if err := json.Unmarshal(data, &cloned); err != nil {
		return config
	}
	reindexConfig(&cloned)
	return cloned
}

func reindexConfig(config *Config) {
	for i := range config.Upstream {
		config.Upstream[i].Index = i
	}
	for i := range config.ResponsesUpstream {
		config.ResponsesUpstream[i].Index = i
	}
	for i := range config.GeminiUpstream {
		config.GeminiUpstream[i].Index = i
	}
	for i := range config.ChatUpstream {
		config.ChatUpstream[i].Index = i
	}
}

func (cm *ConfigManager) saveConfigLocked(config Config) error {
	normalizeConfigCodexServiceTierOverrides(&config)
	migrateConfigResponsesWebSocket(&config)

	// When using database storage, skip JSON file operations
	// Database is the source of truth in multi-instance deployments
	if cm.dbStorage != nil {
		// Ensure all channels have IDs before saving to prevent
		// duplicate ID generation in concurrent writes
		ensureMissingChannelIDs(&config)

		// Write to database synchronously to guarantee ordering and
		// return persistence errors to callers.
		start := time.Now()
		revision, err := cm.dbStorage.SaveConfigToDBWithExpectedRevision(&config, cm.revision)
		if err != nil {
			if IsStaleConfigWrite(err) {
				if durableConfig, durableRevision, loadErr := cm.dbStorage.LoadConfigFromDBWithRevision(); loadErr == nil {
					cm.config = *durableConfig
					cm.revision = durableRevision
					cm.dbStorage.storeLastVersion(durableRevision)
				} else {
					log.Printf("⚠️ Failed to reload durable config after stale write: %v", loadErr)
				}
			}
			return err
		}
		elapsed := time.Since(start)
		if elapsed > 100*time.Millisecond {
			log.Printf("⏱️ Database sync took %v", elapsed)
		}
		cm.config = config
		cm.revision = revision
		return nil
	}

	// JSON-only mode: backup, write to file
	cm.backupConfig()

	config.CurrentUpstream = 0
	config.CurrentResponsesUpstream = 0

	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}

	// Write to JSON file
	if err := os.WriteFile(cm.configFile, data, 0644); err != nil {
		return err
	}
	cm.config = config
	cm.revision++
	return nil
}

func (cm *ConfigManager) checkExpectedRevisionLocked(expectedRevision *int64) error {
	if expectedRevision == nil {
		return nil
	}
	if cm.revision != *expectedRevision {
		return fmt.Errorf("%w: expected revision %d, current revision %d", ErrStaleConfigWrite, *expectedRevision, cm.revision)
	}
	return nil
}

// RefreshFromDBIfNewer reloads the durable database config when it is newer than
// this manager's local snapshot. It returns true when a reload occurred.
func (cm *ConfigManager) RefreshFromDBIfNewer() (bool, error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if cm.dbStorage == nil {
		return false, nil
	}

	durableConfig, durableRevision, err := cm.dbStorage.LoadConfigFromDBWithRevision()
	if err != nil {
		return false, err
	}
	if durableRevision <= cm.revision {
		return false, nil
	}

	reindexConfig(durableConfig)
	cm.config = *durableConfig
	cm.revision = durableRevision
	cm.dbStorage.storeLastVersion(durableRevision)
	return true, nil
}

// RefreshFromDBIfRevisionAhead refreshes the local snapshot when the caller has
// observed a newer config revision than this manager has polled yet.
func (cm *ConfigManager) RefreshFromDBIfRevisionAhead(expectedRevision int64) (bool, error) {
	_, localRevision := cm.GetConfigWithRevision()
	if expectedRevision <= localRevision {
		return false, nil
	}
	return cm.RefreshFromDBIfNewer()
}

func (cm *ConfigManager) SaveConfig() error {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	return cm.saveConfigLocked(cm.config)
}

// SetDBStorage sets the database storage adapter for write-through caching
func (cm *ConfigManager) SetDBStorage(dbStorage *DBConfigStorage) {
	cm.mu.Lock()
	defer cm.mu.Unlock()
	cm.dbStorage = dbStorage
	if config, revision, err := dbStorage.LoadConfigFromDBWithRevision(); err == nil {
		cm.config = *config
		cm.revision = revision
		dbStorage.storeLastVersion(revision)
	} else {
		log.Printf("⚠️ Failed to initialize config from database: %v", err)
	}
	// Disable file watcher when using database storage (polling handles sync)
	cm.disableFileWatcher = true
	// Close existing watcher if it's running
	if cm.watcher != nil {
		cm.watcher.Close()
		cm.watcher = nil
		log.Printf("📁 File watcher stopped (switched to database polling)")
	}
}

func (cm *ConfigManager) ReloadConfig() error {
	return cm.loadConfig()
}

func (cm *ConfigManager) RestoreConfig(config Config) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	// Backup current config before restoring
	cm.backupConfig()

	// Save the restored config
	return cm.saveConfigLocked(config)
}

func (cm *ConfigManager) backupConfig() {
	if _, err := os.Stat(cm.configFile); os.IsNotExist(err) {
		return
	}

	backupDir := filepath.Join(filepath.Dir(cm.configFile), "backups")
	if err := os.MkdirAll(backupDir, 0755); err != nil {
		log.Printf("text: %v", err)
		return
	}

	data, err := os.ReadFile(cm.configFile)
	if err != nil {
		log.Printf("text: %v", err)
		return
	}

	timestamp := time.Now().Format("2006-01-02T15-04-05")
	backupFile := filepath.Join(backupDir, fmt.Sprintf("config-%s.json", timestamp))
	if err := os.WriteFile(backupFile, data, 0644); err != nil {
		log.Printf("text: %v", err)
		return
	}

	cm.cleanupOldBackups(backupDir)
}

func (cm *ConfigManager) cleanupOldBackups(backupDir string) {
	entries, err := os.ReadDir(backupDir)
	if err != nil {
		return
	}

	if len(entries) <= maxBackups {
		return
	}

	for i := 0; i < len(entries)-maxBackups; i++ {
		os.Remove(filepath.Join(backupDir, entries[i].Name()))
	}
}

func (cm *ConfigManager) startWatcher() error {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}

	cm.watcher = watcher
	done := make(chan struct{})
	cm.watcherDone = done

	go func() {
		defer close(done)
		for {
			select {
			case event, ok := <-watcher.Events:
				if !ok {
					return
				}
				if event.Op&fsnotify.Write == fsnotify.Write {
					log.Printf("Config file changed, reloading...")
					if err := cm.loadConfig(); err != nil {
						log.Printf("text: %v", err)
					} else {
						log.Printf("text")
					}
				}
			case err, ok := <-watcher.Errors:
				if !ok {
					return
				}
				log.Printf("text: %v", err)
			}
		}
	}()

	return watcher.Add(cm.configFile)
}

func (cm *ConfigManager) GetConfig() Config {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	cfg := cm.config
	cfg.DebugLog = cloneDebugLogConfig(cfg.DebugLog)
	return cfg
}

// ConcurrencyLimit reports a channel's current concurrency limit, looked up by pool
// ("messages", "responses", "gemini" or "chat") and stable channel ID. exists is false once
// the channel has been deleted. The concurrency limiter uses this to follow config changes
// for requests already holding or waiting for a slot.
func (cm *ConfigManager) ConcurrencyLimit(pool, channelID string) (limit int, exists bool) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	var channels []UpstreamConfig
	switch pool {
	case "messages":
		channels = cm.config.Upstream
	case "responses":
		channels = cm.config.ResponsesUpstream
	case "gemini":
		channels = cm.config.GeminiUpstream
	case "chat":
		channels = cm.config.ChatUpstream
	}
	for i := range channels {
		if channels[i].ID == channelID {
			return channels[i].MaxConcurrent, true
		}
	}
	return 0, false
}

// GetConfigWithRevision returns the current config with the local monotonic revision.
func (cm *ConfigManager) GetConfigWithRevision() (Config, int64) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	cfg := cm.config
	cfg.DebugLog = cloneDebugLogConfig(cfg.DebugLog)
	return cfg, cm.revision
}

func (cm *ConfigManager) GetCurrentUpstream() (*UpstreamConfig, error) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	if len(cm.config.Upstream) == 0 {
		return nil, fmt.Errorf("no upstream channels configured")
	}

	for i := range cm.config.Upstream {
		status := cm.config.Upstream[i].Status
		if status == "" || status == "active" {
			upstream := cm.config.Upstream[i]
			return &upstream, nil
		}
	}

	upstream := cm.config.Upstream[0]
	return &upstream, nil
}

func (cm *ConfigManager) GetNextAPIKey(upstream *UpstreamConfig, failedKeys map[string]bool) (string, error) {
	// Use per-channel key load balance setting if set, otherwise fall back to global
	strategy := upstream.KeyLoadBalance
	if strategy == "" {
		strategy = cm.GetConfig().LoadBalance
	}
	return cm.getNextAPIKeyWithStrategy(upstream, failedKeys, strategy, &cm.requestCount)
}

func (cm *ConfigManager) GetNextResponsesAPIKey(upstream *UpstreamConfig, failedKeys map[string]bool) (string, error) {
	// Use per-channel key load balance setting if set, otherwise fall back to global
	strategy := upstream.KeyLoadBalance
	if strategy == "" {
		strategy = cm.GetConfig().ResponsesLoadBalance
	}
	return cm.getNextAPIKeyWithStrategy(upstream, failedKeys, strategy, &cm.responsesRequestCount)
}

// GetNextResponsesWebSocketAPIKey selects the key for a Responses WebSocket dial.
//
// When the channel opts into key rotation it forces round-robin over a counter
// private to that channel, so that a burst of near-simultaneous dials draws distinct
// keys. Upstreams that cap in-flight responses per key otherwise drop every dial but
// one. Channels that have not opted in behave exactly as before.
//
// This is deliberately not free-slot selection: nothing here tracks which key is
// currently busy, so it reduces collisions rather than eliminating them.
func (cm *ConfigManager) GetNextResponsesWebSocketAPIKey(upstream *UpstreamConfig, failedKeys map[string]bool) (string, error) {
	if upstream == nil || !upstream.ResponsesWebSocketKeyRotation {
		return cm.GetNextResponsesAPIKey(upstream, failedKeys)
	}
	return cm.getNextAPIKeyWithStrategy(upstream, failedKeys, "round-robin", cm.responsesWSKeyCounter(upstream))
}

// responsesWSKeyCounter returns the rotation counter for a channel, creating it on
// first use. Channels are keyed by stable ID where available so that reordering the
// channel list does not reset or alias a counter.
func (cm *ConfigManager) responsesWSKeyCounter(upstream *UpstreamConfig) *int {
	key := strings.TrimSpace(upstream.ID)
	if key == "" {
		key = fmt.Sprintf("idx:%d:%s", upstream.Index, strings.TrimSpace(upstream.Name))
	}

	// The map stores pointers because getNextAPIKeyWithStrategy mutates the counter
	// through one, and a map element is not addressable.
	cm.mu.Lock()
	defer cm.mu.Unlock()
	if cm.responsesWSKeyCounters == nil {
		cm.responsesWSKeyCounters = make(map[string]*int)
	}
	if counter, ok := cm.responsesWSKeyCounters[key]; ok {
		return counter
	}
	counter := new(int)
	cm.responsesWSKeyCounters[key] = counter
	return counter
}

func (cm *ConfigManager) getNextAPIKeyWithStrategy(upstream *UpstreamConfig, failedKeys map[string]bool, strategy string, requestCounter *int) (string, error) {
	if len(upstream.APIKeys) == 0 {
		return "", fmt.Errorf("upstream %s has no available API keys", upstream.Name)
	}

	availableKeys := []string{}
	for _, key := range upstream.APIKeys {
		if !failedKeys[key] && !cm.isKeyFailed(key) {
			availableKeys = append(availableKeys, key)
		}
	}

	if len(availableKeys) == 0 {
		allFailedKeys := []string{}
		for _, key := range upstream.APIKeys {
			if failedKeys[key] || cm.isKeyFailed(key) {
				allFailedKeys = append(allFailedKeys, key)
			}
		}

		if len(allFailedKeys) == len(upstream.APIKeys) {
			var oldestFailedKey string
			oldestTime := time.Now()

			cm.mu.RLock()
			for _, key := range upstream.APIKeys {
				if !failedKeys[key] {
					if failure, exists := cm.failedKeysCache[key]; exists {
						if failure.Timestamp.Before(oldestTime) {
							oldestTime = failure.Timestamp
							oldestFailedKey = key
						}
					}
				}
			}
			cm.mu.RUnlock()

			if oldestFailedKey != "" {
				log.Printf("⚠️ text,text: %s", maskAPIKey(oldestFailedKey))
				return oldestFailedKey, nil
			}
		}

		return "", fmt.Errorf("all API keys for upstream %s are temporarily unavailable", upstream.Name)
	}

	switch strategy {
	case "round-robin":
		cm.mu.Lock()
		*requestCounter++
		index := (*requestCounter - 1) % len(availableKeys)
		selectedKey := availableKeys[index]
		cm.mu.Unlock()
		log.Printf("text %s (%d/%d)", maskAPIKey(selectedKey), index+1, len(availableKeys))
		return selectedKey, nil

	case "random":
		index := rand.Intn(len(availableKeys))
		selectedKey := availableKeys[index]
		log.Printf("text %s (%d/%d)", maskAPIKey(selectedKey), index+1, len(availableKeys))
		return selectedKey, nil

	case "failover":
		fallthrough
	default:
		selectedKey := availableKeys[0]
		keyIndex := 0
		for i, key := range upstream.APIKeys {
			if key == selectedKey {
				keyIndex = i + 1
				break
			}
		}
		log.Printf("text %s (%d/%d)", maskAPIKey(selectedKey), keyIndex, len(upstream.APIKeys))
		return selectedKey, nil
	}
}

func (cm *ConfigManager) MarkKeyAsFailed(apiKey string) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if failure, exists := cm.failedKeysCache[apiKey]; exists {
		failure.FailureCount++
		failure.Timestamp = time.Now()
	} else {
		cm.failedKeysCache[apiKey] = &FailedKey{
			Timestamp:    time.Now(),
			FailureCount: 1,
		}
	}

	failure := cm.failedKeysCache[apiKey]
	recoveryTime := cm.keyRecoveryTime
	if failure.FailureCount > cm.maxFailureCount {
		recoveryTime = cm.keyRecoveryTime * 2
	}

	log.Printf("API key failed: %s (failure count: %d, recovery time: %v)",
		maskAPIKey(apiKey), failure.FailureCount, recoveryTime)
}

func (cm *ConfigManager) isKeyFailed(apiKey string) bool {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	failure, exists := cm.failedKeysCache[apiKey]
	if !exists {
		return false
	}

	recoveryTime := cm.keyRecoveryTime
	if failure.FailureCount > cm.maxFailureCount {
		recoveryTime = cm.keyRecoveryTime * 2
	}

	return time.Since(failure.Timestamp) < recoveryTime
}

func (cm *ConfigManager) cleanupExpiredFailures() {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	for range ticker.C {
		cm.mu.Lock()
		now := time.Now()
		for key, failure := range cm.failedKeysCache {
			recoveryTime := cm.keyRecoveryTime
			if failure.FailureCount > cm.maxFailureCount {
				recoveryTime = cm.keyRecoveryTime * 2
			}

			if now.Sub(failure.Timestamp) > recoveryTime {
				delete(cm.failedKeysCache, key)
				log.Printf("API key %s recovered", maskAPIKey(key))
			}
		}
		cm.mu.Unlock()
	}
}

func (cm *ConfigManager) clearFailedKeysForUpstream(upstream *UpstreamConfig) {
	for _, key := range upstream.APIKeys {
		if _, exists := cm.failedKeysCache[key]; exists {
			delete(cm.failedKeysCache, key)
			log.Printf("Removed failed-key cache entry for channel %s: %s", upstream.Name, maskAPIKey(key))
		}
	}
}

// ValidateCompositeChannel validates a messages composite channel configuration.
// messagesUpstreams and responsesUpstreams are used for cross-pool target validation.
func ValidateCompositeChannel(upstream *UpstreamConfig, messagesUpstreams []UpstreamConfig, responsesUpstreams []UpstreamConfig) error {
	if !IsCompositeChannel(upstream) {
		return nil // Not a composite channel, no validation needed
	}

	// Composite channels must have exactly 3 mappings (haiku, sonnet, opus)
	if len(upstream.CompositeMappings) != 3 {
		return fmt.Errorf("composite channel must have exactly 3 mappings (haiku, sonnet, opus), got %d", len(upstream.CompositeMappings))
	}

	// Composite channel invariants: should not have APIKeys or BaseURL
	if len(upstream.APIKeys) > 0 {
		return fmt.Errorf("composite channel should not have API keys (it routes to other channels)")
	}
	if upstream.BaseURL != "" {
		return fmt.Errorf("composite channel should not have baseUrl (it routes to other channels)")
	}

	// Required patterns
	requiredPatterns := map[string]bool{"haiku": false, "sonnet": false, "opus": false}

	// Messages-pool service types that can receive /v1/messages traffic
	messagesCompatibleTypes := map[string]bool{
		"claude":      true,
		"openai_chat": true,
		"openai":      true,
		"gemini":      true,
		"openaiold":   true,
		"responses":   true,
	}
	// Responses-pool target types allowed for messages composite bridging
	responsesCompatibleTypes := map[string]bool{
		"responses":    true,
		"openai-oauth": true,
	}

	validateTarget := func(target CompositeTargetRef, context string) (*UpstreamConfig, error) {
		pool := NormalizeCompositeTargetPool(target.Pool)
		channelID := strings.TrimSpace(target.ChannelID)
		if channelID == "" {
			return nil, fmt.Errorf("%s: channel ID is empty", context)
		}

		var upstreams []UpstreamConfig
		var allowedTypes map[string]bool
		switch pool {
		case CompositeTargetPoolResponses:
			upstreams = responsesUpstreams
			allowedTypes = responsesCompatibleTypes
		default:
			upstreams = messagesUpstreams
			allowedTypes = messagesCompatibleTypes
		}

		for idx := range upstreams {
			if upstreams[idx].ID == channelID {
				targetUpstream := &upstreams[idx]
				if !allowedTypes[targetUpstream.ServiceType] {
					return nil, fmt.Errorf("%s: channel '%s' in pool '%s' has incompatible type '%s'", context, targetUpstream.Name, pool, targetUpstream.ServiceType)
				}
				if IsCompositeChannel(targetUpstream) {
					return nil, fmt.Errorf("%s: channel '%s' cannot be another composite channel", context, targetUpstream.Name)
				}
				return targetUpstream, nil
			}
		}
		return nil, fmt.Errorf("%s: channel ID '%s' not found in pool '%s'", context, channelID, pool)
	}

	// Validate each mapping
	for i := range upstream.CompositeMappings {
		mapping := &upstream.CompositeMappings[i]

		// Normalize pattern: trim whitespace
		mapping.Pattern = strings.TrimSpace(mapping.Pattern)
		mapping.TargetModel = strings.TrimSpace(mapping.TargetModel)

		// Explicit match types belong to Responses composites only; Messages
		// composites keep their historical implicit "contains" matching.
		if NormalizeCompositeMatchType(mapping.MatchType) != "" {
			return fmt.Errorf("mapping %d: matchType is not supported for Messages composite channels", i)
		}

		// Pattern must be one of the required patterns (no wildcard)
		if mapping.Pattern == "" {
			return fmt.Errorf("mapping %d: pattern cannot be empty", i)
		}
		if mapping.Pattern == "*" {
			return fmt.Errorf("mapping %d: wildcard (*) pattern is not allowed; all 3 models must be explicitly mapped", i)
		}
		if _, isRequired := requiredPatterns[mapping.Pattern]; !isRequired {
			return fmt.Errorf("mapping %d: pattern '%s' is not valid; must be one of: haiku, sonnet, opus", i, mapping.Pattern)
		}
		if requiredPatterns[mapping.Pattern] {
			return fmt.Errorf("mapping %d: duplicate pattern '%s'", i, mapping.Pattern)
		}
		requiredPatterns[mapping.Pattern] = true

		if mapping.TargetPool != "" && !IsValidCompositeTargetPool(mapping.TargetPool) {
			return fmt.Errorf("mapping %d (pattern '%s'): invalid targetPool '%s'", i, mapping.Pattern, mapping.TargetPool)
		}
		for j, target := range mapping.FailoverTargets {
			if target.Pool != "" && !IsValidCompositeTargetPool(target.Pool) {
				return fmt.Errorf("mapping %d (pattern '%s') failoverTargets[%d]: invalid pool '%s'", i, mapping.Pattern, j, target.Pool)
			}
		}

		// Legacy primary migration: index -> ID in messages pool
		if strings.TrimSpace(mapping.TargetChannelID) == "" && mapping.TargetChannel >= 0 && mapping.TargetChannel < len(messagesUpstreams) {
			target := &messagesUpstreams[mapping.TargetChannel]
			if target.ID != "" {
				mapping.TargetChannelID = target.ID
				mapping.TargetPool = CompositeTargetPoolMessages
				log.Printf("Auto-migrated composite mapping %d: index %d -> ID %s", i, mapping.TargetChannel, target.ID)
			} else {
				return fmt.Errorf("mapping %d: target channel at index %d has no ID", i, mapping.TargetChannel)
			}
		}

		normalizeCompositeMappingTargets(mapping)

		primary := getCompositePrimaryTargetRef(mapping)
		if _, err := validateTarget(primary, fmt.Sprintf("mapping %d (pattern '%s')", i, mapping.Pattern)); err != nil {
			return err
		}

		failoverTargets := getCompositeFailoverTargetRefs(mapping)
		if len(failoverTargets) == 0 {
			return fmt.Errorf("mapping %d (pattern '%s'): failover chain must have at least 1 channel", i, mapping.Pattern)
		}
		for j, failoverTarget := range failoverTargets {
			if _, err := validateTarget(failoverTarget, fmt.Sprintf("mapping %d (pattern '%s') failover[%d]", i, mapping.Pattern, j)); err != nil {
				return err
			}
		}
	}

	// Ensure all required patterns are present
	for pattern, found := range requiredPatterns {
		if !found {
			return fmt.Errorf("missing required pattern '%s'; all 3 models (haiku, sonnet, opus) must be mapped", pattern)
		}
	}

	return nil
}

func (cm *ConfigManager) AddUpstream(upstream UpstreamConfig) error {
	return cm.addUpstream(upstream, nil)
}

func (cm *ConfigManager) AddUpstreamWithExpectedRevision(upstream UpstreamConfig, expectedRevision int64) error {
	return cm.addUpstream(upstream, &expectedRevision)
}

func (cm *ConfigManager) addUpstream(upstream UpstreamConfig, expectedRevision *int64) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if err := cm.checkExpectedRevisionLocked(expectedRevision); err != nil {
		return err
	}

	config := cloneConfig(cm.config)

	upstream.Name = strings.TrimSpace(upstream.Name)
	if upstream.Name == "" {
		return fmt.Errorf("channel name is required")
	}
	if err := cm.ensureUniqueChannelNameLocked(upstream.Name, "messages", -1); err != nil {
		return err
	}

	if err := ensureNewChannelID(config, &upstream); err != nil {
		return err
	}

	// Validate composite channel before adding
	if IsCompositeChannel(&upstream) {
		if err := ValidateCompositeChannel(&upstream, cm.config.Upstream, cm.config.ResponsesUpstream); err != nil {
			return fmt.Errorf("invalid composite channel: %w", err)
		}
	}

	if upstream.Status == "" {
		upstream.Status = "active"
	}

	// Set the Index to the new position
	upstream.Index = len(config.Upstream)

	config.Upstream = append(config.Upstream, upstream)

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("text: %s (ID: %s)", upstream.Name, upstream.ID)
	return nil
}

func (cm *ConfigManager) UpdateUpstream(index int, updates UpstreamUpdate) (shouldResetMetrics bool, err error) {
	return cm.updateUpstream(index, updates, nil)
}

func (cm *ConfigManager) UpdateUpstreamWithExpectedRevision(index int, updates UpstreamUpdate, expectedRevision int64) (shouldResetMetrics bool, err error) {
	return cm.updateUpstream(index, updates, &expectedRevision)
}

func (cm *ConfigManager) updateUpstream(index int, updates UpstreamUpdate, expectedRevision *int64) (shouldResetMetrics bool, err error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if err := cm.checkExpectedRevisionLocked(expectedRevision); err != nil {
		return false, err
	}

	if index < 0 || index >= len(cm.config.Upstream) {
		return false, fmt.Errorf("invalid upstream index: %d", index)
	}

	config := cloneConfig(cm.config)
	upstream := &config.Upstream[index]

	if updates.Name != nil {
		name := strings.TrimSpace(*updates.Name)
		if name == "" {
			return false, fmt.Errorf("channel name is required")
		}
		if err := cm.ensureUniqueChannelNameLocked(name, "messages", index); err != nil {
			return false, err
		}
		upstream.Name = name
	}
	if updates.BaseURL != nil {
		upstream.BaseURL = *updates.BaseURL
	}
	if updates.ServiceType != nil {
		upstream.ServiceType = *updates.ServiceType
	}
	if updates.Description != nil {
		upstream.Description = *updates.Description
	}
	if updates.Website != nil {
		upstream.Website = *updates.Website
	}
	if updates.APIKeys != nil {
		if len(upstream.APIKeys) == 1 && len(updates.APIKeys) == 1 &&
			upstream.APIKeys[0] != updates.APIKeys[0] {
			shouldResetMetrics = true
			if upstream.Status == "suspended" {
				upstream.Status = "active"
				log.Printf("Channel [%d] %s status restored after API key update", index, upstream.Name)
			}
		}
		upstream.APIKeys = updates.APIKeys
	}
	if updates.ModelMapping != nil {
		upstream.ModelMapping = updates.ModelMapping
	}
	if updates.StreamUsageUnsupported != nil {
		upstream.StreamUsageUnsupported = *updates.StreamUsageUnsupported
	}
	if updates.InsecureSkipVerify != nil {
		upstream.InsecureSkipVerify = *updates.InsecureSkipVerify
	}
	if updates.Priority != nil {
		upstream.Priority = *updates.Priority
	}
	if updates.Status != nil {
		upstream.Status = *updates.Status
	}
	if updates.PromotionUntil != nil {
		upstream.PromotionUntil = updates.PromotionUntil
	}
	if updates.ResponseHeaderTimeoutSecs != nil {
		upstream.ResponseHeaderTimeoutSecs = *updates.ResponseHeaderTimeoutSecs
	}
	if updates.PriceMultipliers != nil {
		upstream.PriceMultipliers = updates.PriceMultipliers
	}
	if updates.CodexPriorityStandardBilling != nil {
		upstream.CodexPriorityStandardBilling = *updates.CodexPriorityStandardBilling
	}
	if updates.CodexServiceTierOverride != nil {
		upstream.CodexServiceTierOverride = strings.TrimSpace(*updates.CodexServiceTierOverride)
	}
	if updates.ResponsesEncryptedReasoningMode != nil {
		upstream.ResponsesEncryptedReasoningMode = strings.TrimSpace(*updates.ResponsesEncryptedReasoningMode)
	}
	if updates.QuotaType != nil {
		upstream.QuotaType = *updates.QuotaType
		if *updates.QuotaType == "" {
			upstream.QuotaLimit = 0
			upstream.QuotaResetAt = nil
			upstream.QuotaResetInterval = 0
			upstream.QuotaResetUnit = ""
			upstream.QuotaModels = nil
			upstream.QuotaResetMode = ""
		}
	}
	if updates.QuotaLimit != nil {
		upstream.QuotaLimit = *updates.QuotaLimit
	}
	if updates.QuotaResetAt != nil {
		upstream.QuotaResetAt = updates.QuotaResetAt
	}
	if updates.QuotaResetInterval != nil {
		upstream.QuotaResetInterval = *updates.QuotaResetInterval
	}
	if updates.QuotaResetUnit != nil {
		upstream.QuotaResetUnit = *updates.QuotaResetUnit
	}
	if updates.QuotaModels != nil {
		upstream.QuotaModels = updates.QuotaModels
	}
	if updates.QuotaResetMode != nil {
		upstream.QuotaResetMode = *updates.QuotaResetMode
	}
	// Per-channel rate limiting
	if updates.RateLimitRpm != nil {
		upstream.RateLimitRpm = *updates.RateLimitRpm
	}
	if updates.QueueEnabled != nil {
		upstream.QueueEnabled = *updates.QueueEnabled
	}
	if updates.QueueTimeout != nil {
		upstream.QueueTimeout = *updates.QueueTimeout
	}
	if updates.MaxConcurrent != nil {
		upstream.MaxConcurrent = *updates.MaxConcurrent
	}
	if updates.ConcurrencyQueueEnabled != nil {
		upstream.ConcurrencyQueueEnabled = *updates.ConcurrencyQueueEnabled
	}
	if updates.ConcurrencyQueueTimeout != nil {
		upstream.ConcurrencyQueueTimeout = *updates.ConcurrencyQueueTimeout
	}
	// Per-channel API key load balancing strategy
	if updates.KeyLoadBalance != nil {
		upstream.KeyLoadBalance = *updates.KeyLoadBalance
	}
	// Content filter
	if updates.ContentFilter != nil {
		upstream.ContentFilter = updates.ContentFilter
	}
	// Composite channel mappings
	if updates.CompositeMappings != nil {
		upstream.CompositeMappings = updates.CompositeMappings
	}

	// Validate composite channel after applying all updates
	if IsCompositeChannel(upstream) {
		if err := ValidateCompositeChannel(upstream, config.Upstream, config.ResponsesUpstream); err != nil {
			return false, fmt.Errorf("invalid composite channel: %w", err)
		}
	}

	normalizeUpstreamResponsesWebSocket("messages", upstream)

	if err := cm.saveConfigLocked(config); err != nil {
		return false, err
	}

	log.Printf("Updated Messages channel: [%d] %s", index, config.Upstream[index].Name)
	return shouldResetMetrics, nil
}

func (cm *ConfigManager) RemoveUpstream(index int) (*UpstreamConfig, error) {
	return cm.removeUpstream(index, nil)
}

func (cm *ConfigManager) RemoveUpstreamWithExpectedRevision(index int, expectedRevision int64) (*UpstreamConfig, error) {
	return cm.removeUpstream(index, &expectedRevision)
}

func (cm *ConfigManager) removeUpstream(index int, expectedRevision *int64) (*UpstreamConfig, error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if err := cm.checkExpectedRevisionLocked(expectedRevision); err != nil {
		return nil, err
	}

	if index < 0 || index >= len(cm.config.Upstream) {
		return nil, fmt.Errorf("invalid upstream index: %d", index)
	}

	config := cloneConfig(cm.config)
	removed := config.Upstream[index]

	// Update composite mappings that reference this channel
	updateCompositeMappingsOnDeleteInConfig(&config, removed.ID, index, CompositeTargetPoolMessages)

	config.Upstream = append(config.Upstream[:index], config.Upstream[index+1:]...)

	// Reindex remaining upstreams
	reindexConfig(&config)

	if err := cm.saveConfigLocked(config); err != nil {
		return nil, err
	}

	cm.clearFailedKeysForUpstream(&removed)

	log.Printf("Removed Messages channel: %s (ID: %s)", removed.Name, removed.ID)
	return &removed, nil
}

// updateCompositeMappingsOnDelete removes or updates messages composite mappings when a target channel is deleted.
func (cm *ConfigManager) updateCompositeMappingsOnDelete(deletedID string, deletedIndex int, deletedPool string) {
	updateCompositeMappingsOnDeleteInConfig(&cm.config, deletedID, deletedIndex, deletedPool)
}

func updateCompositeMappingsOnDeleteInConfig(config *Config, deletedID string, deletedIndex int, deletedPool string) {
	normalizedDeletedPool := NormalizeCompositeTargetPool(deletedPool)
	// Messages composites may hold legacy index-based targets; Responses composites
	// are ID-only, so their legacy index handling is skipped.
	pruneCompositeMappingsOnDelete(config.Upstream, deletedID, deletedIndex, normalizedDeletedPool, true)
	pruneCompositeMappingsOnDelete(config.ResponsesUpstream, deletedID, deletedIndex, normalizedDeletedPool, false)
}

func pruneCompositeMappingsOnDelete(upstreams []UpstreamConfig, deletedID string, deletedIndex int, normalizedDeletedPool string, allowLegacyIndex bool) {
	for i := range upstreams {
		upstream := &upstreams[i]
		if !IsCompositeChannel(upstream) || len(upstream.CompositeMappings) == 0 {
			continue
		}

		// Filter out mappings that reference the deleted channel
		validMappings := make([]CompositeMapping, 0, len(upstream.CompositeMappings))
		channelChanged := false
		for _, mapping := range upstream.CompositeMappings {
			normalizeCompositeMappingTargets(&mapping)

			// Check if this mapping references the deleted channel
			referencesDeleted := false
			primary := getCompositePrimaryTargetRef(&mapping)
			if primary.Pool == normalizedDeletedPool && primary.ChannelID == deletedID {
				referencesDeleted = true
			} else if allowLegacyIndex && normalizedDeletedPool == CompositeTargetPoolMessages && mapping.TargetChannelID == "" && mapping.TargetChannel == deletedIndex {
				// Legacy index-based primary reference (messages-only)
				referencesDeleted = true
			}

			if referencesDeleted {
				channelChanged = true
				log.Printf("⚠️ Removed composite mapping '%s' from channel '%s' (target channel deleted)",
					mapping.Pattern, upstream.Name)
				continue
			}

			// For legacy index-based mappings, update indices > deleted
			if allowLegacyIndex && normalizedDeletedPool == CompositeTargetPoolMessages && mapping.TargetChannelID == "" && mapping.TargetChannel > deletedIndex {
				mapping.TargetChannel--
				channelChanged = true
			}

			failovers := getCompositeFailoverTargetRefs(&mapping)
			filteredFailovers := make([]CompositeTargetRef, 0, len(failovers))
			removedFromFailover := false
			for _, failover := range failovers {
				if failover.Pool == normalizedDeletedPool && failover.ChannelID == deletedID {
					removedFromFailover = true
					continue
				}
				filteredFailovers = append(filteredFailovers, failover)
			}
			if removedFromFailover {
				channelChanged = true
				log.Printf("⚠️ Removed deleted target from composite failover chain '%s' in channel '%s'",
					mapping.Pattern, upstream.Name)
			}
			mapping.FailoverTargets = filteredFailovers
			legacyChain := make([]string, 0, len(filteredFailovers))
			for _, target := range filteredFailovers {
				legacyChain = append(legacyChain, target.ChannelID)
			}
			mapping.FailoverChain = legacyChain

			validMappings = append(validMappings, mapping)
		}

		if channelChanged || len(validMappings) != len(upstream.CompositeMappings) {
			upstream.CompositeMappings = validMappings
			if len(validMappings) == 0 {
				log.Printf("⚠️ Composite channel '%s' has no remaining mappings after deletion", upstream.Name)
			}
		}
	}
}

func (cm *ConfigManager) AddAPIKey(index int, apiKey string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if index < 0 || index >= len(cm.config.Upstream) {
		return fmt.Errorf("invalid upstream index: %d", index)
	}

	for _, key := range cm.config.Upstream[index].APIKeys {
		if key == apiKey {
			return fmt.Errorf("API key already exists")
		}
	}

	config := cloneConfig(cm.config)
	config.Upstream[index].APIKeys = append(config.Upstream[index].APIKeys, apiKey)

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Added API key to Messages channel [%d] %s", index, config.Upstream[index].Name)
	return nil
}

func (cm *ConfigManager) RemoveAPIKey(index int, apiKey string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if index < 0 || index >= len(cm.config.Upstream) {
		return fmt.Errorf("invalid upstream index: %d", index)
	}

	config := cloneConfig(cm.config)

	keys := config.Upstream[index].APIKeys
	found := false
	for i, key := range keys {
		if key == apiKey {
			config.Upstream[index].APIKeys = append(keys[:i], keys[i+1:]...)
			found = true
			break
		}
	}

	if !found {
		return fmt.Errorf("API key not found")
	}

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Removed API key from Messages channel [%d] %s", index, config.Upstream[index].Name)
	return nil
}

func (cm *ConfigManager) SetLoadBalance(strategy string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if err := validateLoadBalanceStrategy(strategy); err != nil {
		return err
	}

	config := cloneConfig(cm.config)
	config.LoadBalance = strategy

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Messages load balance strategy set to: %s", strategy)
	return nil
}

func (cm *ConfigManager) SetResponsesLoadBalance(strategy string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if err := validateLoadBalanceStrategy(strategy); err != nil {
		return err
	}

	config := cloneConfig(cm.config)
	config.ResponsesLoadBalance = strategy

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Responses load balance strategy set to: %s", strategy)
	return nil
}

func (cm *ConfigManager) SetGeminiLoadBalance(strategy string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if err := validateLoadBalanceStrategy(strategy); err != nil {
		return err
	}

	config := cloneConfig(cm.config)
	config.GeminiLoadBalance = strategy

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Gemini load balance strategy set to: %s", strategy)
	return nil
}

func validateLoadBalanceStrategy(strategy string) error {
	if strategy != "round-robin" && strategy != "random" && strategy != "failover" {
		return fmt.Errorf("invalid load balancing strategy: %s", strategy)
	}
	return nil
}

func (cm *ConfigManager) DeprioritizeAPIKey(apiKey string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	config := cloneConfig(cm.config)

	for upstreamIdx := range config.Upstream {
		upstream := &config.Upstream[upstreamIdx]
		index := -1
		for i, key := range upstream.APIKeys {
			if key == apiKey {
				index = i
				break
			}
		}

		if index != -1 && index != len(upstream.APIKeys)-1 {
			upstream.APIKeys = append(upstream.APIKeys[:index], upstream.APIKeys[index+1:]...)
			upstream.APIKeys = append(upstream.APIKeys, apiKey)
			if err := cm.saveConfigLocked(config); err != nil {
				return err
			}
			log.Printf("Moved API key to lower priority: %s (channel: %s)", maskAPIKey(apiKey), upstream.Name)
			return nil
		}
	}

	for upstreamIdx := range config.ResponsesUpstream {
		upstream := &config.ResponsesUpstream[upstreamIdx]
		index := -1
		for i, key := range upstream.APIKeys {
			if key == apiKey {
				index = i
				break
			}
		}

		if index != -1 && index != len(upstream.APIKeys)-1 {
			upstream.APIKeys = append(upstream.APIKeys[:index], upstream.APIKeys[index+1:]...)
			upstream.APIKeys = append(upstream.APIKeys, apiKey)
			if err := cm.saveConfigLocked(config); err != nil {
				return err
			}
			log.Printf("Moved API key to lower priority: %s (Responses channel: %s)", maskAPIKey(apiKey), upstream.Name)
			return nil
		}
	}

	return nil
}

func (cm *ConfigManager) MoveAPIKeyToTop(upstreamIndex int, apiKey string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if upstreamIndex < 0 || upstreamIndex >= len(cm.config.Upstream) {
		return fmt.Errorf("invalid upstream index: %d", upstreamIndex)
	}

	upstream := &cm.config.Upstream[upstreamIndex]
	index := -1
	for i, key := range upstream.APIKeys {
		if key == apiKey {
			index = i
			break
		}
	}

	if index <= 0 {
		return nil
	}

	config := cloneConfig(cm.config)
	upstream = &config.Upstream[upstreamIndex]

	upstream.APIKeys = append([]string{apiKey}, append(upstream.APIKeys[:index], upstream.APIKeys[index+1:]...)...)
	return cm.saveConfigLocked(config)
}

func (cm *ConfigManager) MoveAPIKeyToBottom(upstreamIndex int, apiKey string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if upstreamIndex < 0 || upstreamIndex >= len(cm.config.Upstream) {
		return fmt.Errorf("invalid upstream index: %d", upstreamIndex)
	}

	upstream := &cm.config.Upstream[upstreamIndex]
	index := -1
	for i, key := range upstream.APIKeys {
		if key == apiKey {
			index = i
			break
		}
	}

	if index == -1 || index == len(upstream.APIKeys)-1 {
		return nil
	}

	config := cloneConfig(cm.config)
	upstream = &config.Upstream[upstreamIndex]

	upstream.APIKeys = append(upstream.APIKeys[:index], upstream.APIKeys[index+1:]...)
	upstream.APIKeys = append(upstream.APIKeys, apiKey)
	return cm.saveConfigLocked(config)
}

func (cm *ConfigManager) MoveResponsesAPIKeyToTop(upstreamIndex int, apiKey string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if upstreamIndex < 0 || upstreamIndex >= len(cm.config.ResponsesUpstream) {
		return fmt.Errorf("invalid upstream index: %d", upstreamIndex)
	}

	upstream := &cm.config.ResponsesUpstream[upstreamIndex]
	index := -1
	for i, key := range upstream.APIKeys {
		if key == apiKey {
			index = i
			break
		}
	}

	if index <= 0 {
		return nil
	}

	config := cloneConfig(cm.config)
	upstream = &config.ResponsesUpstream[upstreamIndex]

	upstream.APIKeys = append([]string{apiKey}, append(upstream.APIKeys[:index], upstream.APIKeys[index+1:]...)...)
	return cm.saveConfigLocked(config)
}

func (cm *ConfigManager) MoveResponsesAPIKeyToBottom(upstreamIndex int, apiKey string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if upstreamIndex < 0 || upstreamIndex >= len(cm.config.ResponsesUpstream) {
		return fmt.Errorf("invalid upstream index: %d", upstreamIndex)
	}

	upstream := &cm.config.ResponsesUpstream[upstreamIndex]
	index := -1
	for i, key := range upstream.APIKeys {
		if key == apiKey {
			index = i
			break
		}
	}

	if index == -1 || index == len(upstream.APIKeys)-1 {
		return nil
	}

	config := cloneConfig(cm.config)
	upstream = &config.ResponsesUpstream[upstreamIndex]

	upstream.APIKeys = append(upstream.APIKeys[:index], upstream.APIKeys[index+1:]...)
	upstream.APIKeys = append(upstream.APIKeys, apiKey)
	return cm.saveConfigLocked(config)
}

func (cm *ConfigManager) RemoveAPIKeyByIndex(upstreamIndex int, keyIndex int) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if upstreamIndex < 0 || upstreamIndex >= len(cm.config.Upstream) {
		return fmt.Errorf("invalid upstream index: %d", upstreamIndex)
	}

	keys := cm.config.Upstream[upstreamIndex].APIKeys
	if keyIndex < 0 || keyIndex >= len(keys) {
		return fmt.Errorf("invalid key index: %d", keyIndex)
	}

	config := cloneConfig(cm.config)
	config.Upstream[upstreamIndex].APIKeys = append(config.Upstream[upstreamIndex].APIKeys[:keyIndex], config.Upstream[upstreamIndex].APIKeys[keyIndex+1:]...)

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Removed API key index %d from Messages channel [%d] %s", keyIndex, upstreamIndex, config.Upstream[upstreamIndex].Name)
	return nil
}

func (cm *ConfigManager) MoveAPIKeyToTopByIndex(upstreamIndex int, keyIndex int) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if upstreamIndex < 0 || upstreamIndex >= len(cm.config.Upstream) {
		return fmt.Errorf("invalid upstream index: %d", upstreamIndex)
	}

	if keyIndex < 0 || keyIndex >= len(cm.config.Upstream[upstreamIndex].APIKeys) {
		return fmt.Errorf("invalid key index: %d", keyIndex)
	}

	if keyIndex == 0 {
		return nil
	}

	config := cloneConfig(cm.config)
	upstream := &config.Upstream[upstreamIndex]
	key := upstream.APIKeys[keyIndex]
	upstream.APIKeys = append([]string{key}, append(upstream.APIKeys[:keyIndex], upstream.APIKeys[keyIndex+1:]...)...)
	return cm.saveConfigLocked(config)
}

func (cm *ConfigManager) MoveAPIKeyToBottomByIndex(upstreamIndex int, keyIndex int) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if upstreamIndex < 0 || upstreamIndex >= len(cm.config.Upstream) {
		return fmt.Errorf("invalid upstream index: %d", upstreamIndex)
	}

	if keyIndex < 0 || keyIndex >= len(cm.config.Upstream[upstreamIndex].APIKeys) {
		return fmt.Errorf("invalid key index: %d", keyIndex)
	}

	if keyIndex == len(cm.config.Upstream[upstreamIndex].APIKeys)-1 {
		return nil
	}

	config := cloneConfig(cm.config)
	upstream := &config.Upstream[upstreamIndex]
	key := upstream.APIKeys[keyIndex]
	upstream.APIKeys = append(upstream.APIKeys[:keyIndex], upstream.APIKeys[keyIndex+1:]...)
	upstream.APIKeys = append(upstream.APIKeys, key)
	return cm.saveConfigLocked(config)
}

func (cm *ConfigManager) RemoveResponsesAPIKeyByIndex(upstreamIndex int, keyIndex int) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if upstreamIndex < 0 || upstreamIndex >= len(cm.config.ResponsesUpstream) {
		return fmt.Errorf("invalid upstream index: %d", upstreamIndex)
	}

	keys := cm.config.ResponsesUpstream[upstreamIndex].APIKeys
	if keyIndex < 0 || keyIndex >= len(keys) {
		return fmt.Errorf("invalid key index: %d", keyIndex)
	}

	config := cloneConfig(cm.config)
	config.ResponsesUpstream[upstreamIndex].APIKeys = append(config.ResponsesUpstream[upstreamIndex].APIKeys[:keyIndex], config.ResponsesUpstream[upstreamIndex].APIKeys[keyIndex+1:]...)

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Removed API key index %d from Responses channel [%d] %s", keyIndex, upstreamIndex, config.ResponsesUpstream[upstreamIndex].Name)
	return nil
}

func (cm *ConfigManager) MoveResponsesAPIKeyToTopByIndex(upstreamIndex int, keyIndex int) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if upstreamIndex < 0 || upstreamIndex >= len(cm.config.ResponsesUpstream) {
		return fmt.Errorf("invalid upstream index: %d", upstreamIndex)
	}

	if keyIndex < 0 || keyIndex >= len(cm.config.ResponsesUpstream[upstreamIndex].APIKeys) {
		return fmt.Errorf("invalid key index: %d", keyIndex)
	}

	if keyIndex == 0 {
		return nil
	}

	config := cloneConfig(cm.config)
	upstream := &config.ResponsesUpstream[upstreamIndex]
	key := upstream.APIKeys[keyIndex]
	upstream.APIKeys = append([]string{key}, append(upstream.APIKeys[:keyIndex], upstream.APIKeys[keyIndex+1:]...)...)
	return cm.saveConfigLocked(config)
}

func (cm *ConfigManager) MoveResponsesAPIKeyToBottomByIndex(upstreamIndex int, keyIndex int) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if upstreamIndex < 0 || upstreamIndex >= len(cm.config.ResponsesUpstream) {
		return fmt.Errorf("invalid upstream index: %d", upstreamIndex)
	}

	if keyIndex < 0 || keyIndex >= len(cm.config.ResponsesUpstream[upstreamIndex].APIKeys) {
		return fmt.Errorf("invalid key index: %d", keyIndex)
	}

	if keyIndex == len(cm.config.ResponsesUpstream[upstreamIndex].APIKeys)-1 {
		return nil
	}

	config := cloneConfig(cm.config)
	upstream := &config.ResponsesUpstream[upstreamIndex]
	key := upstream.APIKeys[keyIndex]
	upstream.APIKeys = append(upstream.APIKeys[:keyIndex], upstream.APIKeys[keyIndex+1:]...)
	upstream.APIKeys = append(upstream.APIKeys, key)
	return cm.saveConfigLocked(config)
}

func RedirectModel(model string, upstream *UpstreamConfig) string {
	if upstream.ModelMapping == nil || len(upstream.ModelMapping) == 0 {
		return model
	}

	trimmedModel := strings.TrimSpace(model)
	if trimmedModel == "" {
		return model
	}

	baseModel, suffix, hasSuffix := utils.SplitModelSuffix(trimmedModel)
	suffix = strings.TrimSpace(suffix)

	// If the mapping is explicitly defined for the full input model (including suffix),
	// return it as-is (do not auto-propagate suffix).
	if mapped, ok := upstream.ModelMapping[trimmedModel]; ok {
		return mapped
	}

	// If the request model has a suffix, prefer exact mapping on the base model next.
	if hasSuffix {
		if mapped, ok := upstream.ModelMapping[baseModel]; ok {
			// Preserve suffix unless the mapped target already has one (allows explicit override).
			if suffix != "" {
				if _, _, targetHasSuffix := utils.SplitModelSuffix(mapped); !targetHasSuffix {
					return utils.ApplyModelSuffix(mapped, suffix)
				}
			}
			return mapped
		}
	}

	type mapping struct {
		source string
		target string
	}
	mappings := make([]mapping, 0, len(upstream.ModelMapping))
	for source, target := range upstream.ModelMapping {
		mappings = append(mappings, mapping{source, target})
	}
	sort.Slice(mappings, func(i, j int) bool {
		return len(mappings[i].source) > len(mappings[j].source)
	})

	matchText := trimmedModel
	if hasSuffix {
		matchText = baseModel
	}

	for _, m := range mappings {
		// Try matching against base model first (when suffix exists), but also allow
		// matches against the full original string for maximum compatibility.
		matched := strings.Contains(matchText, m.source) || strings.Contains(m.source, matchText)
		if !matched && hasSuffix {
			matched = strings.Contains(trimmedModel, m.source) || strings.Contains(m.source, trimmedModel)
		}
		if matched {
			if hasSuffix && suffix != "" {
				// Preserve suffix unless the mapped target already has one (allows explicit override).
				if _, _, targetHasSuffix := utils.SplitModelSuffix(m.target); !targetHasSuffix {
					return utils.ApplyModelSuffix(m.target, suffix)
				}
			}
			return m.target
		}
	}

	return model
}

func maskAPIKey(key string) string {
	if key == "" {
		return ""
	}

	length := len(key)
	if length <= 10 {
		if length <= 5 {
			return "***"
		}
		return key[:3] + "***" + key[length-2:]
	}

	return key[:8] + "***" + key[length-5:]
}

// Close stops the file watcher and waits for a reload in progress, which may still write files.
func (cm *ConfigManager) Close() error {
	if cm.watcher != nil {
		err := cm.watcher.Close()
		<-cm.watcherDone
		return err
	}
	return nil
}

func (cm *ConfigManager) GetCurrentResponsesUpstream() (*UpstreamConfig, error) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	if len(cm.config.ResponsesUpstream) == 0 {
		return nil, fmt.Errorf("no Responses channels configured")
	}

	for i := range cm.config.ResponsesUpstream {
		status := cm.config.ResponsesUpstream[i].Status
		if status == "" || status == "active" {
			upstream := cm.config.ResponsesUpstream[i]
			return &upstream, nil
		}
	}

	upstream := cm.config.ResponsesUpstream[0]
	return &upstream, nil
}

func (cm *ConfigManager) AddResponsesUpstream(upstream UpstreamConfig) error {
	return cm.addResponsesUpstream(upstream, nil)
}

func (cm *ConfigManager) AddResponsesUpstreamWithExpectedRevision(upstream UpstreamConfig, expectedRevision int64) error {
	return cm.addResponsesUpstream(upstream, &expectedRevision)
}

func (cm *ConfigManager) addResponsesUpstream(upstream UpstreamConfig, expectedRevision *int64) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if err := cm.checkExpectedRevisionLocked(expectedRevision); err != nil {
		return err
	}

	upstream.Name = strings.TrimSpace(upstream.Name)
	if upstream.Name == "" {
		return fmt.Errorf("channel name is required")
	}
	if err := cm.ensureUniqueChannelNameLocked(upstream.Name, "responses", -1); err != nil {
		return err
	}

	if err := ensureNewChannelID(cm.config, &upstream); err != nil {
		return err
	}

	// Validate composite channel before adding
	if IsCompositeChannel(&upstream) {
		if err := ValidateResponsesCompositeChannel(&upstream, cm.config.ResponsesUpstream); err != nil {
			return fmt.Errorf("invalid composite channel: %w", err)
		}
	}

	if upstream.Status == "" {
		upstream.Status = "active"
	}

	// Default OAuth channels to websocket enabled
	if strings.EqualFold(strings.TrimSpace(upstream.ServiceType), "openai-oauth") {
		upstream.ResponsesWebSocketEnabled = true
	}

	if err := validateDegradeCheck(&upstream); err != nil {
		return err
	}

	config := cloneConfig(cm.config)

	// Set the Index to the new position
	upstream.Index = len(config.ResponsesUpstream)

	config.ResponsesUpstream = append(config.ResponsesUpstream, upstream)

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Added Responses channel: %s (ID: %s)", upstream.Name, upstream.ID)
	return nil
}

func (cm *ConfigManager) UpdateResponsesUpstream(index int, updates UpstreamUpdate) (shouldResetMetrics bool, err error) {
	return cm.updateResponsesUpstream(index, updates, nil)
}

func (cm *ConfigManager) UpdateResponsesUpstreamWithExpectedRevision(index int, updates UpstreamUpdate, expectedRevision int64) (shouldResetMetrics bool, err error) {
	return cm.updateResponsesUpstream(index, updates, &expectedRevision)
}

func (cm *ConfigManager) updateResponsesUpstream(index int, updates UpstreamUpdate, expectedRevision *int64) (shouldResetMetrics bool, err error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if err := cm.checkExpectedRevisionLocked(expectedRevision); err != nil {
		return false, err
	}

	if index < 0 || index >= len(cm.config.ResponsesUpstream) {
		return false, fmt.Errorf("invalid Responses upstream index: %d", index)
	}

	config := cloneConfig(cm.config)
	upstream := &config.ResponsesUpstream[index]

	if updates.Name != nil {
		name := strings.TrimSpace(*updates.Name)
		if name == "" {
			return false, fmt.Errorf("channel name is required")
		}
		if err := cm.ensureUniqueChannelNameLocked(name, "responses", index); err != nil {
			return false, err
		}
		upstream.Name = name
	}
	if updates.BaseURL != nil {
		upstream.BaseURL = *updates.BaseURL
	}
	if updates.ServiceType != nil {
		upstream.ServiceType = *updates.ServiceType
	}
	if updates.Description != nil {
		upstream.Description = *updates.Description
	}
	if updates.Website != nil {
		upstream.Website = *updates.Website
	}
	if updates.APIKeys != nil {
		if len(upstream.APIKeys) == 1 && len(updates.APIKeys) == 1 &&
			upstream.APIKeys[0] != updates.APIKeys[0] {
			shouldResetMetrics = true
			if upstream.Status == "suspended" {
				upstream.Status = "active"
				log.Printf("Responses channel [%d] %s status restored after API key update", index, upstream.Name)
			}
		}
		upstream.APIKeys = updates.APIKeys
	}
	if updates.ModelMapping != nil {
		upstream.ModelMapping = updates.ModelMapping
	}
	if updates.StreamUsageUnsupported != nil {
		upstream.StreamUsageUnsupported = *updates.StreamUsageUnsupported
	}
	if updates.InsecureSkipVerify != nil {
		upstream.InsecureSkipVerify = *updates.InsecureSkipVerify
	}
	if updates.Priority != nil {
		upstream.Priority = *updates.Priority
	}
	if updates.Status != nil {
		upstream.Status = *updates.Status
	}
	if updates.PromotionUntil != nil {
		upstream.PromotionUntil = updates.PromotionUntil
	}
	if updates.ResponseHeaderTimeoutSecs != nil {
		upstream.ResponseHeaderTimeoutSecs = *updates.ResponseHeaderTimeoutSecs
	}
	if updates.PriceMultipliers != nil {
		upstream.PriceMultipliers = updates.PriceMultipliers
	}
	if updates.OAuthTokens != nil {
		// OAuth tokens updated - auto-activate if suspended
		upstream.OAuthTokens = updates.OAuthTokens
		if upstream.Status == "suspended" && upstream.OAuthTokens.AccessToken != "" {
			upstream.Status = "active"
			shouldResetMetrics = true
			log.Printf("Responses channel [%d] %s status restored after OAuth token update", index, upstream.Name)
		}
	}
	if updates.CodexPriorityStandardBilling != nil {
		upstream.CodexPriorityStandardBilling = *updates.CodexPriorityStandardBilling
	}
	if updates.CodexServiceTierOverride != nil {
		upstream.CodexServiceTierOverride = strings.TrimSpace(*updates.CodexServiceTierOverride)
	}
	if updates.ResponsesEncryptedReasoningMode != nil {
		upstream.ResponsesEncryptedReasoningMode = strings.TrimSpace(*updates.ResponsesEncryptedReasoningMode)
	}
	if updates.ResponsesWebSocketEnabled != nil {
		upstream.ResponsesWebSocketEnabled = *updates.ResponsesWebSocketEnabled
	}
	if updates.ResponsesWebSocketKeyRotation != nil {
		upstream.ResponsesWebSocketKeyRotation = *updates.ResponsesWebSocketKeyRotation
	}
	if updates.ContinueThinkingEnabled != nil {
		upstream.ContinueThinkingEnabled = *updates.ContinueThinkingEnabled
	}
	if updates.DegradeCheck != nil {
		upstream.DegradeCheck = updates.DegradeCheck
	}
	if err := validateDegradeCheck(upstream); err != nil {
		return false, err
	}
	if updates.QuotaType != nil {
		upstream.QuotaType = *updates.QuotaType
		if *updates.QuotaType == "" {
			upstream.QuotaLimit = 0
			upstream.QuotaResetAt = nil
			upstream.QuotaResetInterval = 0
			upstream.QuotaResetUnit = ""
			upstream.QuotaModels = nil
			upstream.QuotaResetMode = ""
		}
	}
	if updates.QuotaLimit != nil {
		upstream.QuotaLimit = *updates.QuotaLimit
	}
	if updates.QuotaResetAt != nil {
		upstream.QuotaResetAt = updates.QuotaResetAt
	}
	if updates.QuotaResetInterval != nil {
		upstream.QuotaResetInterval = *updates.QuotaResetInterval
	}
	if updates.QuotaResetUnit != nil {
		upstream.QuotaResetUnit = *updates.QuotaResetUnit
	}
	if updates.QuotaModels != nil {
		upstream.QuotaModels = updates.QuotaModels
	}
	if updates.QuotaResetMode != nil {
		upstream.QuotaResetMode = *updates.QuotaResetMode
	}
	// Per-channel rate limiting
	if updates.RateLimitRpm != nil {
		upstream.RateLimitRpm = *updates.RateLimitRpm
	}
	if updates.QueueEnabled != nil {
		upstream.QueueEnabled = *updates.QueueEnabled
	}
	if updates.QueueTimeout != nil {
		upstream.QueueTimeout = *updates.QueueTimeout
	}
	if updates.MaxConcurrent != nil {
		upstream.MaxConcurrent = *updates.MaxConcurrent
	}
	if updates.ConcurrencyQueueEnabled != nil {
		upstream.ConcurrencyQueueEnabled = *updates.ConcurrencyQueueEnabled
	}
	if updates.ConcurrencyQueueTimeout != nil {
		upstream.ConcurrencyQueueTimeout = *updates.ConcurrencyQueueTimeout
	}
	// Per-channel API key load balancing strategy
	if updates.KeyLoadBalance != nil {
		upstream.KeyLoadBalance = *updates.KeyLoadBalance
	}
	// Composite channel routing rules
	if updates.CompositeMappings != nil {
		upstream.CompositeMappings = updates.CompositeMappings
	}

	// Validate composite channel after applying all updates
	if IsCompositeChannel(upstream) {
		if err := ValidateResponsesCompositeChannel(upstream, config.ResponsesUpstream); err != nil {
			return false, fmt.Errorf("invalid composite channel: %w", err)
		}
	}

	if err := cm.saveConfigLocked(config); err != nil {
		return false, err
	}

	log.Printf("Updated Responses channel: [%d] %s", index, config.ResponsesUpstream[index].Name)
	return shouldResetMetrics, nil
}

// UpdateChannelQuotaResetAt updates the quotaResetAt for a channel (internal use for rolling mode)
func (cm *ConfigManager) UpdateChannelQuotaResetAt(index int, isResponses bool, newTime time.Time) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if isResponses {
		if index < 0 || index >= len(cm.config.ResponsesUpstream) {
			return fmt.Errorf("invalid responses channel index: %d", index)
		}
		config := cloneConfig(cm.config)
		config.ResponsesUpstream[index].QuotaResetAt = &newTime
		if err := cm.saveConfigLocked(config); err != nil {
			return err
		}
		log.Printf("🔄 Rolling mode: Updated quotaResetAt for Responses channel [%d] to %s", index, newTime.Format(time.RFC3339))
		return nil
	} else {
		if index < 0 || index >= len(cm.config.Upstream) {
			return fmt.Errorf("invalid channel index: %d", index)
		}
		config := cloneConfig(cm.config)
		config.Upstream[index].QuotaResetAt = &newTime
		if err := cm.saveConfigLocked(config); err != nil {
			return err
		}
		log.Printf("🔄 Rolling mode: Updated quotaResetAt for Messages channel [%d] to %s", index, newTime.Format(time.RFC3339))
		return nil
	}
}

// UpdateGeminiChannelQuotaResetAt updates the quotaResetAt for a Gemini channel (internal use for rolling mode)
func (cm *ConfigManager) UpdateGeminiChannelQuotaResetAt(index int, newTime time.Time) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if index < 0 || index >= len(cm.config.GeminiUpstream) {
		return fmt.Errorf("invalid gemini channel index: %d", index)
	}
	config := cloneConfig(cm.config)
	config.GeminiUpstream[index].QuotaResetAt = &newTime

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("🔄 Rolling mode: Updated quotaResetAt for Gemini channel [%d] to %s", index, newTime.Format(time.RFC3339))
	return nil
}

func (cm *ConfigManager) RemoveResponsesUpstream(index int) (*UpstreamConfig, error) {
	return cm.removeResponsesUpstream(index, nil)
}

func (cm *ConfigManager) RemoveResponsesUpstreamWithExpectedRevision(index int, expectedRevision int64) (*UpstreamConfig, error) {
	return cm.removeResponsesUpstream(index, &expectedRevision)
}

func (cm *ConfigManager) removeResponsesUpstream(index int, expectedRevision *int64) (*UpstreamConfig, error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if err := cm.checkExpectedRevisionLocked(expectedRevision); err != nil {
		return nil, err
	}

	if index < 0 || index >= len(cm.config.ResponsesUpstream) {
		return nil, fmt.Errorf("invalid Responses upstream index: %d", index)
	}

	config := cloneConfig(cm.config)
	removed := config.ResponsesUpstream[index]

	// Update messages composite mappings that reference this responses channel
	updateCompositeMappingsOnDeleteInConfig(&config, removed.ID, index, CompositeTargetPoolResponses)

	config.ResponsesUpstream = append(config.ResponsesUpstream[:index], config.ResponsesUpstream[index+1:]...)

	// Reindex remaining upstreams
	reindexConfig(&config)

	if err := cm.saveConfigLocked(config); err != nil {
		return nil, err
	}

	cm.clearFailedKeysForUpstream(&removed)

	log.Printf("Removed Responses channel: %s", removed.Name)
	return &removed, nil
}

func (cm *ConfigManager) AddResponsesAPIKey(index int, apiKey string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if index < 0 || index >= len(cm.config.ResponsesUpstream) {
		return fmt.Errorf("invalid upstream index: %d", index)
	}

	for _, key := range cm.config.ResponsesUpstream[index].APIKeys {
		if key == apiKey {
			return fmt.Errorf("API key already exists")
		}
	}

	config := cloneConfig(cm.config)
	config.ResponsesUpstream[index].APIKeys = append(config.ResponsesUpstream[index].APIKeys, apiKey)

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Added API key to Responses channel [%d] %s", index, config.ResponsesUpstream[index].Name)
	return nil
}

func (cm *ConfigManager) RemoveResponsesAPIKey(index int, apiKey string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if index < 0 || index >= len(cm.config.ResponsesUpstream) {
		return fmt.Errorf("invalid upstream index: %d", index)
	}

	config := cloneConfig(cm.config)
	keys := config.ResponsesUpstream[index].APIKeys
	found := false
	for i, key := range keys {
		if key == apiKey {
			config.ResponsesUpstream[index].APIKeys = append(keys[:i], keys[i+1:]...)
			found = true
			break
		}
	}

	if !found {
		return fmt.Errorf("API key not found")
	}

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Removed API key from Responses channel [%d] %s", index, config.ResponsesUpstream[index].Name)
	return nil
}

func (cm *ConfigManager) UpdateResponsesOAuthTokens(index int, tokens *OAuthTokens) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if index < 0 || index >= len(cm.config.ResponsesUpstream) {
		return fmt.Errorf("invalid Responses upstream index: %d", index)
	}

	config := cloneConfig(cm.config)
	upstream := &config.ResponsesUpstream[index]
	upstream.OAuthTokens = tokens

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Updated OAuth tokens for Responses channel [%d] %s", index, upstream.Name)
	return nil
}

func (cm *ConfigManager) UpdateResponsesOAuthTokensByName(name string, tokens *OAuthTokens) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	for i, upstream := range cm.config.ResponsesUpstream {
		if upstream.Name == name {
			config := cloneConfig(cm.config)
			config.ResponsesUpstream[i].OAuthTokens = tokens

			if err := cm.saveConfigLocked(config); err != nil {
				return err
			}

			log.Printf("Updated OAuth tokens for Responses channel %s", name)
			return nil
		}
	}

	return fmt.Errorf("no Responses channel named %s found", name)
}

func (cm *ConfigManager) ReorderUpstreams(order []int) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if len(order) == 0 {
		return fmt.Errorf("order list cannot be empty")
	}

	seen := make(map[int]bool)
	for _, idx := range order {
		if idx < 0 || idx >= len(cm.config.Upstream) {
			return fmt.Errorf("invalid channel index: %d", idx)
		}
		if seen[idx] {
			return fmt.Errorf("duplicate channel index: %d", idx)
		}
		seen[idx] = true
	}

	config := cloneConfig(cm.config)
	for i, idx := range order {
		config.Upstream[idx].Priority = i + 1
	}

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Reordered Messages channels (%d channels)", len(order))
	return nil
}

func (cm *ConfigManager) ReorderResponsesUpstreams(order []int) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if len(order) == 0 {
		return fmt.Errorf("order list cannot be empty")
	}

	seen := make(map[int]bool)
	for _, idx := range order {
		if idx < 0 || idx >= len(cm.config.ResponsesUpstream) {
			return fmt.Errorf("invalid channel index: %d", idx)
		}
		if seen[idx] {
			return fmt.Errorf("duplicate channel index: %d", idx)
		}
		seen[idx] = true
	}

	config := cloneConfig(cm.config)
	for i, idx := range order {
		config.ResponsesUpstream[idx].Priority = i + 1
	}

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Reordered Responses channels (%d channels)", len(order))
	return nil
}

func (cm *ConfigManager) SetChannelStatus(index int, status string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if index < 0 || index >= len(cm.config.Upstream) {
		return fmt.Errorf("invalid upstream index: %d", index)
	}

	status = strings.ToLower(status)
	if status != "active" && status != "suspended" && status != "disabled" {
		return fmt.Errorf("invalid status: %s (allowed: active, suspended, disabled)", status)
	}

	config := cloneConfig(cm.config)
	config.Upstream[index].Status = status

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Messages channel [%d] %s status set to: %s", index, config.Upstream[index].Name, status)
	return nil
}

func (cm *ConfigManager) SetResponsesChannelStatus(index int, status string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if index < 0 || index >= len(cm.config.ResponsesUpstream) {
		return fmt.Errorf("invalid upstream index: %d", index)
	}

	status = strings.ToLower(status)
	if status != "active" && status != "suspended" && status != "disabled" {
		return fmt.Errorf("invalid status: %s (allowed: active, suspended, disabled)", status)
	}

	config := cloneConfig(cm.config)
	config.ResponsesUpstream[index].Status = status

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Responses channel [%d] %s status set to: %s", index, config.ResponsesUpstream[index].Name, status)
	return nil
}

func GetChannelStatus(upstream *UpstreamConfig) string {
	if upstream.Status == "" {
		return "active"
	}
	return upstream.Status
}

func GetChannelPriority(upstream *UpstreamConfig, index int) int {
	if upstream.Priority == 0 {
		return index
	}
	return upstream.Priority
}

func (cm *ConfigManager) SetChannelPromotion(index int, duration time.Duration) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if index < 0 || index >= len(cm.config.Upstream) {
		return fmt.Errorf("invalid upstream index: %d", index)
	}

	config := cloneConfig(cm.config)

	if duration <= 0 {
		config.Upstream[index].PromotionUntil = nil
		if err := cm.saveConfigLocked(config); err != nil {
			return err
		}
		log.Printf("Cleared promotion for Messages channel [%d] %s", index, config.Upstream[index].Name)
	} else {
		for i := range config.Upstream {
			if i != index && config.Upstream[i].PromotionUntil != nil {
				config.Upstream[i].PromotionUntil = nil
			}
		}
		promotionEnd := time.Now().Add(duration)
		config.Upstream[index].PromotionUntil = &promotionEnd
		if err := cm.saveConfigLocked(config); err != nil {
			return err
		}
		log.Printf("🎉 Promoted Messages channel [%d] %s until: %s", index, config.Upstream[index].Name, promotionEnd.Format(time.RFC3339))
	}

	return nil
}

func (cm *ConfigManager) SetResponsesChannelPromotion(index int, duration time.Duration) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if index < 0 || index >= len(cm.config.ResponsesUpstream) {
		return fmt.Errorf("invalid Responses upstream index: %d", index)
	}

	config := cloneConfig(cm.config)

	if duration <= 0 {
		config.ResponsesUpstream[index].PromotionUntil = nil
		if err := cm.saveConfigLocked(config); err != nil {
			return err
		}
		log.Printf("Cleared promotion for Responses channel [%d] %s", index, config.ResponsesUpstream[index].Name)
	} else {
		for i := range config.ResponsesUpstream {
			if i != index && config.ResponsesUpstream[i].PromotionUntil != nil {
				config.ResponsesUpstream[i].PromotionUntil = nil
			}
		}
		promotionEnd := time.Now().Add(duration)
		config.ResponsesUpstream[index].PromotionUntil = &promotionEnd
		if err := cm.saveConfigLocked(config); err != nil {
			return err
		}
		log.Printf("🎉 Promoted Responses channel [%d] %s until: %s", index, config.ResponsesUpstream[index].Name, promotionEnd.Format(time.RFC3339))
	}

	return nil
}

func IsChannelInPromotion(upstream *UpstreamConfig) bool {
	if upstream.PromotionUntil == nil {
		return false
	}
	return time.Now().Before(*upstream.PromotionUntil)
}

// IsCompositeChannel checks if the channel is a composite channel
func IsCompositeChannel(upstream *UpstreamConfig) bool {
	return upstream.ServiceType == "composite"
}

func NormalizeCompositeTargetPool(pool string) string {
	switch strings.ToLower(strings.TrimSpace(pool)) {
	case CompositeTargetPoolResponses:
		return CompositeTargetPoolResponses
	default:
		return CompositeTargetPoolMessages
	}
}

func IsValidCompositeTargetPool(pool string) bool {
	normalized := strings.ToLower(strings.TrimSpace(pool))
	return normalized == CompositeTargetPoolMessages || normalized == CompositeTargetPoolResponses
}

func normalizeCompositeTargetRef(target CompositeTargetRef, defaultPool string) CompositeTargetRef {
	pool := NormalizeCompositeTargetPool(target.Pool)
	if strings.TrimSpace(target.Pool) == "" {
		pool = NormalizeCompositeTargetPool(defaultPool)
	}
	return CompositeTargetRef{
		Pool:      pool,
		ChannelID: strings.TrimSpace(target.ChannelID),
	}
}

func getCompositePrimaryTargetRef(mapping *CompositeMapping) CompositeTargetRef {
	if mapping == nil {
		return CompositeTargetRef{
			Pool: CompositeTargetPoolMessages,
		}
	}
	return normalizeCompositeTargetRef(CompositeTargetRef{
		Pool:      mapping.TargetPool,
		ChannelID: mapping.TargetChannelID,
	}, CompositeTargetPoolMessages)
}

// GetCompositePrimaryTargetRef returns the normalized primary target for a composite mapping.
func GetCompositePrimaryTargetRef(mapping *CompositeMapping) CompositeTargetRef {
	return getCompositePrimaryTargetRef(mapping)
}

func getCompositeFailoverTargetRefs(mapping *CompositeMapping) []CompositeTargetRef {
	if mapping == nil {
		return nil
	}
	primary := getCompositePrimaryTargetRef(mapping)
	if len(mapping.FailoverTargets) > 0 {
		refs := make([]CompositeTargetRef, 0, len(mapping.FailoverTargets))
		for _, target := range mapping.FailoverTargets {
			normalized := normalizeCompositeTargetRef(target, primary.Pool)
			if normalized.ChannelID == "" {
				continue
			}
			refs = append(refs, normalized)
		}
		return refs
	}
	if len(mapping.FailoverChain) == 0 {
		return nil
	}
	refs := make([]CompositeTargetRef, 0, len(mapping.FailoverChain))
	for _, channelID := range mapping.FailoverChain {
		normalized := normalizeCompositeTargetRef(CompositeTargetRef{
			Pool:      primary.Pool,
			ChannelID: channelID,
		}, primary.Pool)
		if normalized.ChannelID == "" {
			continue
		}
		refs = append(refs, normalized)
	}
	return refs
}

// GetCompositeFailoverTargetRefs returns normalized failover targets for a composite mapping.
func GetCompositeFailoverTargetRefs(mapping *CompositeMapping) []CompositeTargetRef {
	return getCompositeFailoverTargetRefs(mapping)
}

func normalizeCompositeMappingTargets(mapping *CompositeMapping) {
	if mapping == nil {
		return
	}

	primary := getCompositePrimaryTargetRef(mapping)
	mapping.TargetPool = primary.Pool
	mapping.TargetChannelID = primary.ChannelID

	failoverRefs := getCompositeFailoverTargetRefs(mapping)
	mapping.FailoverTargets = failoverRefs

	legacyChain := make([]string, 0, len(failoverRefs))
	for _, target := range failoverRefs {
		legacyChain = append(legacyChain, target.ChannelID)
	}
	mapping.FailoverChain = legacyChain
}

type ResolvedCompositeMapping struct {
	TargetPool      string
	TargetChannelID string
	TargetIndex     int
	TargetModel     string
}

// ResolveCompositeMappingWithPools resolves a composite mapping across messages/responses pools.
// Resolution order: exact match > contains match (longest pattern first) > wildcard "*".
func ResolveCompositeMappingWithPools(
	upstream *UpstreamConfig,
	model string,
	messagesUpstreams []UpstreamConfig,
	responsesUpstreams []UpstreamConfig,
) (ResolvedCompositeMapping, bool) {
	if upstream == nil || !IsCompositeChannel(upstream) || len(upstream.CompositeMappings) == 0 {
		return ResolvedCompositeMapping{}, false
	}

	resolve := func(mapping *CompositeMapping) (ResolvedCompositeMapping, bool) {
		if mapping == nil {
			return ResolvedCompositeMapping{}, false
		}
		mappingCopy := *mapping
		normalizeCompositeMappingTargets(&mappingCopy)
		target := getCompositePrimaryTargetRef(&mappingCopy)
		if target.ChannelID == "" && mapping.TargetChannel >= 0 && mapping.TargetChannel < len(messagesUpstreams) {
			target = CompositeTargetRef{
				Pool:      CompositeTargetPoolMessages,
				ChannelID: strings.TrimSpace(messagesUpstreams[mapping.TargetChannel].ID),
			}
		}
		idx := resolveTargetIndexByRef(target, messagesUpstreams, responsesUpstreams)
		if idx < 0 && target.ChannelID == "" && mapping.TargetChannel >= 0 && mapping.TargetChannel < len(messagesUpstreams) {
			idx = mapping.TargetChannel
			target = CompositeTargetRef{
				Pool:      CompositeTargetPoolMessages,
				ChannelID: strings.TrimSpace(messagesUpstreams[idx].ID),
			}
		}
		if idx < 0 {
			return ResolvedCompositeMapping{}, false
		}

		targetModel := model
		if mappingCopy.TargetModel != "" {
			targetModel = mappingCopy.TargetModel
		}

		return ResolvedCompositeMapping{
			TargetPool:      target.Pool,
			TargetChannelID: target.ChannelID,
			TargetIndex:     idx,
			TargetModel:     targetModel,
		}, true
	}

	var wildcardMapping *CompositeMapping
	var containsMatches []*CompositeMapping
	for i := range upstream.CompositeMappings {
		mapping := &upstream.CompositeMappings[i]
		if mapping.Pattern == "*" {
			wildcardMapping = mapping
			continue
		}
		if mapping.Pattern == model {
			return resolve(mapping)
		}
		if strings.Contains(model, mapping.Pattern) {
			containsMatches = append(containsMatches, mapping)
		}
	}

	if len(containsMatches) > 0 {
		sort.Slice(containsMatches, func(i, j int) bool {
			return len(containsMatches[i].Pattern) > len(containsMatches[j].Pattern)
		})
		return resolve(containsMatches[0])
	}

	if wildcardMapping != nil {
		return resolve(wildcardMapping)
	}

	return ResolvedCompositeMapping{}, false
}

// ResolveCompositeMapping is backward-compatible single-pool resolution helper.
// For compatibility, the provided upstream list is treated as both pool lookups.
func ResolveCompositeMapping(upstream *UpstreamConfig, model string, upstreams []UpstreamConfig) (string, int, string, bool) {
	resolved, found := ResolveCompositeMappingWithPools(upstream, model, upstreams, upstreams)
	if !found {
		return "", -1, "", false
	}
	return resolved.TargetChannelID, resolved.TargetIndex, resolved.TargetModel, true
}

func resolveTargetIndexByRef(target CompositeTargetRef, messagesUpstreams []UpstreamConfig, responsesUpstreams []UpstreamConfig) int {
	pool := NormalizeCompositeTargetPool(target.Pool)
	channelID := strings.TrimSpace(target.ChannelID)
	if channelID == "" {
		return -1
	}

	var upstreams []UpstreamConfig
	switch pool {
	case CompositeTargetPoolResponses:
		upstreams = responsesUpstreams
	default:
		upstreams = messagesUpstreams
	}

	for i := range upstreams {
		if upstreams[i].ID == channelID {
			return i
		}
	}
	return -1
}

// resolveTargetIndex finds the index of the primary target channel by ID or legacy index.
// Returns -1 if not found (bounds-safe).
func resolveTargetIndex(mapping *CompositeMapping, upstreams []UpstreamConfig) int {
	if mapping == nil {
		return -1
	}
	mappingCopy := *mapping
	normalizeCompositeMappingTargets(&mappingCopy)
	primary := getCompositePrimaryTargetRef(&mappingCopy)
	return resolveTargetIndexByRef(primary, upstreams, upstreams)
}

func (cm *ConfigManager) GetPromotedChannel() (int, bool) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	for i, upstream := range cm.config.Upstream {
		if IsChannelInPromotion(&upstream) && GetChannelStatus(&upstream) == "active" {
			return i, true
		}
	}
	return -1, false
}

func (cm *ConfigManager) GetPromotedResponsesChannel() (int, bool) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	for i, upstream := range cm.config.ResponsesUpstream {
		if IsChannelInPromotion(&upstream) && GetChannelStatus(&upstream) == "active" {
			return i, true
		}
	}
	return -1, false
}

func cloneDebugLogConfig(cfg DebugLogConfig) DebugLogConfig {
	if cfg.ArchiveUserIDs != nil {
		cloned := make([]string, len(cfg.ArchiveUserIDs))
		copy(cloned, cfg.ArchiveUserIDs)
		cfg.ArchiveUserIDs = cloned
	}
	if cfg.ArchiveAPIKeyIDs != nil {
		cloned := make([]int64, len(cfg.ArchiveAPIKeyIDs))
		copy(cloned, cfg.ArchiveAPIKeyIDs)
		cfg.ArchiveAPIKeyIDs = cloned
	}
	return cfg
}

func normalizeArchiveUserIDs(ids []string) ([]string, error) {
	seen := make(map[string]struct{}, len(ids))
	result := make([]string, 0, len(ids))
	for _, raw := range ids {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			return nil, fmt.Errorf("%w: archiveUserIds cannot contain empty user IDs", ErrInvalidDebugLogConfig)
		}
		if _, exists := seen[trimmed]; exists {
			continue
		}
		seen[trimmed] = struct{}{}
		result = append(result, trimmed)
	}
	return result, nil
}

func normalizeArchiveAPIKeyIDs(ids []int64) ([]int64, error) {
	seen := make(map[int64]struct{}, len(ids))
	result := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id < 0 {
			return nil, fmt.Errorf("%w: archiveApiKeyIds must be >= 0, got %d", ErrInvalidDebugLogConfig, id)
		}
		if _, exists := seen[id]; exists {
			continue
		}
		seen[id] = struct{}{}
		result = append(result, id)
	}
	return result, nil
}

func (cm *ConfigManager) GetDebugLogConfig() DebugLogConfig {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return cloneDebugLogConfig(cm.config.DebugLog)
}

func (cm *ConfigManager) GetDebugLogConfigWithRevision() (DebugLogConfig, int64) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return cloneDebugLogConfig(cm.config.DebugLog), cm.revision
}

func normalizeOutboundHeaderPolicyConfig(cfg *utils.OutboundHeaderPolicy) bool {
	if cfg == nil {
		return false
	}

	changed := false
	if !cfg.Initialized {
		*cfg = utils.DefaultOutboundHeaderPolicy()
		return true
	}

	rules := make([]string, 0, len(cfg.StripRules))
	seen := make(map[string]struct{}, len(cfg.StripRules))
	for _, rule := range cfg.StripRules {
		trimmed := strings.TrimSpace(rule)
		if trimmed == "" {
			if rule != trimmed {
				changed = true
			}
			continue
		}
		key := strings.ToLower(trimmed)
		if _, exists := seen[key]; exists {
			changed = true
			continue
		}
		seen[key] = struct{}{}
		rules = append(rules, trimmed)
		if trimmed != rule {
			changed = true
		}
	}
	if len(rules) != len(cfg.StripRules) {
		changed = true
	}
	cfg.StripRules = rules
	return changed
}

func normalizeResponsesWebSocketConfig(cfg *ResponsesWebSocketConfig) bool {
	if cfg == nil {
		return false
	}
	// Bool zero value is the desired default (disabled). Keep this helper for
	// symmetry with other global config blocks and future validation.
	return false
}

func (cm *ConfigManager) UpdateDebugLogConfig(config DebugLogConfig) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	candidate := cloneConfig(cm.config)
	candidate.DebugLog = cloneDebugLogConfig(config)
	return cm.saveConfigLocked(candidate)
}

// UpdateDebugLogConfigPatch atomically applies a partial DebugLogConfig update with optimistic revision check.
func (cm *ConfigManager) UpdateDebugLogConfigPatch(patch DebugLogConfigPatch, expectedRevision *int64) (DebugLogConfig, int64, error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if err := cm.checkExpectedRevisionLocked(expectedRevision); err != nil {
		return DebugLogConfig{}, 0, err
	}

	candidate := cloneConfig(cm.config)
	next := cloneDebugLogConfig(candidate.DebugLog)

	if patch.ShowResponseModelToUsers != nil {
		next.ShowResponseModelToUsers = *patch.ShowResponseModelToUsers
	}
	if patch.Enabled != nil {
		next.Enabled = *patch.Enabled
	}
	if patch.RetentionHours != nil {
		next.RetentionHours = *patch.RetentionHours
	}
	if patch.FullRetentionHours != nil {
		next.FullRetentionHours = *patch.FullRetentionHours
	}
	if patch.HeaderRetentionHours != nil {
		next.HeaderRetentionHours = *patch.HeaderRetentionHours
		if patch.HeaderRetentionForever == nil {
			next.HeaderRetentionForever = *patch.HeaderRetentionHours == 0
		}
	}
	if patch.HeaderRetentionForever != nil {
		next.HeaderRetentionForever = *patch.HeaderRetentionForever
		if *patch.HeaderRetentionForever && patch.HeaderRetentionHours == nil {
			next.HeaderRetentionHours = 0
		}
	}
	if patch.MaxBodySize != nil {
		next.MaxBodySize = *patch.MaxBodySize
	}
	if patch.ArchiveUserIDs != nil {
		normalized, err := normalizeArchiveUserIDs(*patch.ArchiveUserIDs)
		if err != nil {
			return DebugLogConfig{}, 0, err
		}
		next.ArchiveUserIDs = normalized
	}
	if patch.ArchiveAPIKeyIDs != nil {
		normalized, err := normalizeArchiveAPIKeyIDs(*patch.ArchiveAPIKeyIDs)
		if err != nil {
			return DebugLogConfig{}, 0, err
		}
		next.ArchiveAPIKeyIDs = normalized
	}

	candidate.DebugLog = next
	if err := cm.saveConfigLocked(candidate); err != nil {
		return DebugLogConfig{}, 0, err
	}
	return cloneDebugLogConfig(cm.config.DebugLog), cm.revision, nil
}

func (cm *ConfigManager) GetOutboundHeaderPolicy() utils.OutboundHeaderPolicy {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return cm.config.OutboundHeaderPolicy
}

func (cm *ConfigManager) UpdateOutboundHeaderPolicy(policy utils.OutboundHeaderPolicy) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	policy.Initialized = true
	normalizeOutboundHeaderPolicyConfig(&policy)
	cm.config.OutboundHeaderPolicy = policy
	return cm.saveConfigLocked(cm.config)
}

func (cm *ConfigManager) GetResponsesWebSocketConfig() ResponsesWebSocketConfig {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return cm.config.ResponsesWebSocket
}

func (cm *ConfigManager) UpdateResponsesWebSocketConfig(config ResponsesWebSocketConfig) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	normalizeResponsesWebSocketConfig(&config)
	cm.config.ResponsesWebSocket = config
	return cm.saveConfigLocked(cm.config)
}

func (cm *ConfigManager) GetFailoverConfig() FailoverConfig {
	cm.mu.RLock()
	defer cm.mu.RUnlock()
	return cm.config.Failover
}

func (cm *ConfigManager) UpdateFailoverConfig(config FailoverConfig) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	normalizedRules, normalizedRuleCount := NormalizeDangerousOthersFailoverRules(config.Rules)
	if normalizedRuleCount > 0 {
		log.Printf("⚠️ Normalized %d failover rules from 'others + failover' to 'others + return_error'", normalizedRuleCount)
	}
	config.Rules = normalizedRules

	cm.config.Failover = config
	return cm.saveConfigLocked(cm.config)
}

// ==================== Gemini Upstream Methods ====================

func (cm *ConfigManager) GetCurrentGeminiUpstream() (*UpstreamConfig, error) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	if len(cm.config.GeminiUpstream) == 0 {
		return nil, fmt.Errorf("no Gemini channels configured")
	}

	for i := range cm.config.GeminiUpstream {
		status := cm.config.GeminiUpstream[i].Status
		if status == "" || status == "active" {
			upstream := cm.config.GeminiUpstream[i]
			return &upstream, nil
		}
	}

	upstream := cm.config.GeminiUpstream[0]
	return &upstream, nil
}

func (cm *ConfigManager) GetGeminiUpstreams() []UpstreamConfig {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	// Return a copy to prevent concurrent modification
	result := make([]UpstreamConfig, len(cm.config.GeminiUpstream))
	copy(result, cm.config.GeminiUpstream)
	return result
}

func (cm *ConfigManager) AddGeminiUpstream(upstream UpstreamConfig) error {
	return cm.addGeminiUpstream(upstream, nil)
}

func (cm *ConfigManager) AddGeminiUpstreamWithExpectedRevision(upstream UpstreamConfig, expectedRevision int64) error {
	return cm.addGeminiUpstream(upstream, &expectedRevision)
}

func (cm *ConfigManager) addGeminiUpstream(upstream UpstreamConfig, expectedRevision *int64) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if err := cm.checkExpectedRevisionLocked(expectedRevision); err != nil {
		return err
	}

	upstream.Name = strings.TrimSpace(upstream.Name)
	if upstream.Name == "" {
		return fmt.Errorf("channel name is required")
	}
	if err := cm.ensureUniqueChannelNameLocked(upstream.Name, "gemini", -1); err != nil {
		return err
	}

	if err := ensureNewChannelID(cm.config, &upstream); err != nil {
		return err
	}

	if upstream.Status == "" {
		upstream.Status = "active"
	}

	config := cloneConfig(cm.config)

	// Set the Index to the new position
	upstream.Index = len(config.GeminiUpstream)

	config.GeminiUpstream = append(config.GeminiUpstream, upstream)

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Added Gemini channel: %s (ID: %s)", upstream.Name, upstream.ID)
	return nil
}

func (cm *ConfigManager) UpdateGeminiUpstream(index int, updates UpstreamUpdate) (shouldResetMetrics bool, err error) {
	return cm.updateGeminiUpstream(index, updates, nil)
}

func (cm *ConfigManager) UpdateGeminiUpstreamWithExpectedRevision(index int, updates UpstreamUpdate, expectedRevision int64) (shouldResetMetrics bool, err error) {
	return cm.updateGeminiUpstream(index, updates, &expectedRevision)
}

func (cm *ConfigManager) updateGeminiUpstream(index int, updates UpstreamUpdate, expectedRevision *int64) (shouldResetMetrics bool, err error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if err := cm.checkExpectedRevisionLocked(expectedRevision); err != nil {
		return false, err
	}

	if index < 0 || index >= len(cm.config.GeminiUpstream) {
		return false, fmt.Errorf("invalid Gemini upstream index: %d", index)
	}

	config := cloneConfig(cm.config)
	upstream := &config.GeminiUpstream[index]

	if updates.Name != nil {
		name := strings.TrimSpace(*updates.Name)
		if name == "" {
			return false, fmt.Errorf("channel name is required")
		}
		if err := cm.ensureUniqueChannelNameLocked(name, "gemini", index); err != nil {
			return false, err
		}
		upstream.Name = name
	}
	if updates.BaseURL != nil {
		upstream.BaseURL = *updates.BaseURL
	}
	if updates.ServiceType != nil {
		upstream.ServiceType = *updates.ServiceType
	}
	if updates.Description != nil {
		upstream.Description = *updates.Description
	}
	if updates.Website != nil {
		upstream.Website = *updates.Website
	}
	if updates.APIKeys != nil {
		if len(upstream.APIKeys) == 1 && len(updates.APIKeys) == 1 &&
			upstream.APIKeys[0] != updates.APIKeys[0] {
			shouldResetMetrics = true
			if upstream.Status == "suspended" {
				upstream.Status = "active"
				log.Printf("Gemini channel [%d] %s status restored after API key update", index, upstream.Name)
			}
		}
		upstream.APIKeys = updates.APIKeys
	}
	if updates.ModelMapping != nil {
		upstream.ModelMapping = updates.ModelMapping
	}
	if updates.StreamUsageUnsupported != nil {
		upstream.StreamUsageUnsupported = *updates.StreamUsageUnsupported
	}
	if updates.InsecureSkipVerify != nil {
		upstream.InsecureSkipVerify = *updates.InsecureSkipVerify
	}
	if updates.Priority != nil {
		upstream.Priority = *updates.Priority
	}
	if updates.Status != nil {
		upstream.Status = *updates.Status
	}
	if updates.PromotionUntil != nil {
		upstream.PromotionUntil = updates.PromotionUntil
	}
	if updates.ResponseHeaderTimeoutSecs != nil {
		upstream.ResponseHeaderTimeoutSecs = *updates.ResponseHeaderTimeoutSecs
	}
	if updates.PriceMultipliers != nil {
		upstream.PriceMultipliers = updates.PriceMultipliers
	}
	if updates.CodexPriorityStandardBilling != nil {
		upstream.CodexPriorityStandardBilling = *updates.CodexPriorityStandardBilling
	}
	if updates.CodexServiceTierOverride != nil {
		upstream.CodexServiceTierOverride = strings.TrimSpace(*updates.CodexServiceTierOverride)
	}
	if updates.ResponsesEncryptedReasoningMode != nil {
		upstream.ResponsesEncryptedReasoningMode = strings.TrimSpace(*updates.ResponsesEncryptedReasoningMode)
	}
	if updates.QuotaType != nil {
		upstream.QuotaType = *updates.QuotaType
		if *updates.QuotaType == "" {
			upstream.QuotaLimit = 0
			upstream.QuotaResetAt = nil
			upstream.QuotaResetInterval = 0
			upstream.QuotaResetUnit = ""
			upstream.QuotaModels = nil
			upstream.QuotaResetMode = ""
		}
	}
	if updates.QuotaLimit != nil {
		upstream.QuotaLimit = *updates.QuotaLimit
	}
	if updates.QuotaResetAt != nil {
		upstream.QuotaResetAt = updates.QuotaResetAt
	}
	if updates.QuotaResetInterval != nil {
		upstream.QuotaResetInterval = *updates.QuotaResetInterval
	}
	if updates.QuotaResetUnit != nil {
		upstream.QuotaResetUnit = *updates.QuotaResetUnit
	}
	if updates.QuotaModels != nil {
		upstream.QuotaModels = updates.QuotaModels
	}
	if updates.QuotaResetMode != nil {
		upstream.QuotaResetMode = *updates.QuotaResetMode
	}
	// Per-channel rate limiting
	if updates.RateLimitRpm != nil {
		upstream.RateLimitRpm = *updates.RateLimitRpm
	}
	if updates.QueueEnabled != nil {
		upstream.QueueEnabled = *updates.QueueEnabled
	}
	if updates.QueueTimeout != nil {
		upstream.QueueTimeout = *updates.QueueTimeout
	}
	if updates.MaxConcurrent != nil {
		upstream.MaxConcurrent = *updates.MaxConcurrent
	}
	if updates.ConcurrencyQueueEnabled != nil {
		upstream.ConcurrencyQueueEnabled = *updates.ConcurrencyQueueEnabled
	}
	if updates.ConcurrencyQueueTimeout != nil {
		upstream.ConcurrencyQueueTimeout = *updates.ConcurrencyQueueTimeout
	}
	// Per-channel API key load balancing strategy
	if updates.KeyLoadBalance != nil {
		upstream.KeyLoadBalance = *updates.KeyLoadBalance
	}

	if err := cm.saveConfigLocked(config); err != nil {
		return false, err
	}

	log.Printf("Updated Gemini channel: [%d] %s", index, config.GeminiUpstream[index].Name)
	return shouldResetMetrics, nil
}

func (cm *ConfigManager) RemoveGeminiUpstream(index int) (*UpstreamConfig, error) {
	return cm.removeGeminiUpstream(index, nil)
}

func (cm *ConfigManager) RemoveGeminiUpstreamWithExpectedRevision(index int, expectedRevision int64) (*UpstreamConfig, error) {
	return cm.removeGeminiUpstream(index, &expectedRevision)
}

func (cm *ConfigManager) removeGeminiUpstream(index int, expectedRevision *int64) (*UpstreamConfig, error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if err := cm.checkExpectedRevisionLocked(expectedRevision); err != nil {
		return nil, err
	}

	if index < 0 || index >= len(cm.config.GeminiUpstream) {
		return nil, fmt.Errorf("invalid Gemini upstream index: %d", index)
	}

	config := cloneConfig(cm.config)
	removed := config.GeminiUpstream[index]
	config.GeminiUpstream = append(config.GeminiUpstream[:index], config.GeminiUpstream[index+1:]...)

	// Reindex remaining upstreams
	reindexConfig(&config)

	if err := cm.saveConfigLocked(config); err != nil {
		return nil, err
	}

	cm.clearFailedKeysForUpstream(&removed)

	log.Printf("Removed Gemini channel: %s", removed.Name)
	return &removed, nil
}

func (cm *ConfigManager) AddGeminiAPIKey(index int, apiKey string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if index < 0 || index >= len(cm.config.GeminiUpstream) {
		return fmt.Errorf("invalid upstream index: %d", index)
	}

	for _, key := range cm.config.GeminiUpstream[index].APIKeys {
		if key == apiKey {
			return fmt.Errorf("API key already exists")
		}
	}

	config := cloneConfig(cm.config)
	config.GeminiUpstream[index].APIKeys = append(config.GeminiUpstream[index].APIKeys, apiKey)

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Added API key to Gemini channel [%d] %s", index, config.GeminiUpstream[index].Name)
	return nil
}

func (cm *ConfigManager) RemoveGeminiAPIKey(index int, apiKey string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if index < 0 || index >= len(cm.config.GeminiUpstream) {
		return fmt.Errorf("invalid upstream index: %d", index)
	}

	config := cloneConfig(cm.config)
	keys := config.GeminiUpstream[index].APIKeys
	found := false
	for i, key := range keys {
		if key == apiKey {
			config.GeminiUpstream[index].APIKeys = append(keys[:i], keys[i+1:]...)
			found = true
			break
		}
	}

	if !found {
		return fmt.Errorf("API key not found")
	}

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Removed API key from Gemini channel [%d] %s", index, config.GeminiUpstream[index].Name)
	return nil
}

func (cm *ConfigManager) SetGeminiChannelStatus(index int, status string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if index < 0 || index >= len(cm.config.GeminiUpstream) {
		return fmt.Errorf("invalid Gemini channel index: %d", index)
	}

	config := cloneConfig(cm.config)
	config.GeminiUpstream[index].Status = status

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Gemini channel [%d] %s status set to: %s", index, config.GeminiUpstream[index].Name, status)
	return nil
}

func (cm *ConfigManager) ReorderGeminiUpstreams(order []int) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if len(order) == 0 {
		return fmt.Errorf("order list cannot be empty")
	}

	// Validate order indices
	seen := make(map[int]bool)
	for _, idx := range order {
		if idx < 0 || idx >= len(cm.config.GeminiUpstream) {
			return fmt.Errorf("invalid channel index: %d", idx)
		}
		if seen[idx] {
			return fmt.Errorf("duplicate channel index: %d", idx)
		}
		seen[idx] = true
	}

	// Priority is what scheduling reads (GetChannelPriority) and what the
	// database persists, so record the new order there instead of moving the
	// slice: a partial list is allowed, because the UI only sends the channels
	// it displays.
	config := cloneConfig(cm.config)
	for i, idx := range order {
		config.GeminiUpstream[idx].Priority = i + 1
	}

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Reordered Gemini channels (%d channels)", len(order))
	return nil
}

func (cm *ConfigManager) GetNextGeminiAPIKey(upstream *UpstreamConfig, failedKeys map[string]bool) (string, error) {
	// Use per-channel key load balance setting if set, otherwise fall back to global Gemini setting
	strategy := upstream.KeyLoadBalance
	if strategy == "" {
		strategy = cm.GetConfig().GeminiLoadBalance
	}
	if strategy == "" {
		strategy = "failover" // Default
	}
	return cm.getNextAPIKeyWithStrategy(upstream, failedKeys, strategy, &cm.requestCount)
}

// ==================== Chat Upstream Methods ====================

func (cm *ConfigManager) GetCurrentChatUpstream() (*UpstreamConfig, error) {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	if len(cm.config.ChatUpstream) == 0 {
		return nil, fmt.Errorf("no Chat channels configured")
	}

	for i := range cm.config.ChatUpstream {
		status := cm.config.ChatUpstream[i].Status
		if status == "" || status == "active" {
			upstream := cm.config.ChatUpstream[i]
			return &upstream, nil
		}
	}

	upstream := cm.config.ChatUpstream[0]
	return &upstream, nil
}

func (cm *ConfigManager) GetChatUpstreams() []UpstreamConfig {
	cm.mu.RLock()
	defer cm.mu.RUnlock()

	// Return a copy to prevent concurrent modification
	result := make([]UpstreamConfig, len(cm.config.ChatUpstream))
	copy(result, cm.config.ChatUpstream)
	return result
}

func (cm *ConfigManager) AddChatUpstream(upstream UpstreamConfig) error {
	return cm.addChatUpstream(upstream, nil)
}

func (cm *ConfigManager) AddChatUpstreamWithExpectedRevision(upstream UpstreamConfig, expectedRevision int64) error {
	return cm.addChatUpstream(upstream, &expectedRevision)
}

func (cm *ConfigManager) addChatUpstream(upstream UpstreamConfig, expectedRevision *int64) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if err := cm.checkExpectedRevisionLocked(expectedRevision); err != nil {
		return err
	}

	upstream.Name = strings.TrimSpace(upstream.Name)
	if upstream.Name == "" {
		return fmt.Errorf("channel name is required")
	}
	if err := cm.ensureUniqueChannelNameLocked(upstream.Name, "chat", -1); err != nil {
		return err
	}

	if err := ensureNewChannelID(cm.config, &upstream); err != nil {
		return err
	}

	if upstream.Status == "" {
		upstream.Status = "active"
	}

	config := cloneConfig(cm.config)

	// Set the Index to the new position
	upstream.Index = len(config.ChatUpstream)

	config.ChatUpstream = append(config.ChatUpstream, upstream)

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Added Chat channel: %s (ID: %s)", upstream.Name, upstream.ID)
	return nil
}

func (cm *ConfigManager) UpdateChatUpstream(index int, updates UpstreamUpdate) (shouldResetMetrics bool, err error) {
	return cm.updateChatUpstream(index, updates, nil)
}

func (cm *ConfigManager) UpdateChatUpstreamWithExpectedRevision(index int, updates UpstreamUpdate, expectedRevision int64) (shouldResetMetrics bool, err error) {
	return cm.updateChatUpstream(index, updates, &expectedRevision)
}

func (cm *ConfigManager) updateChatUpstream(index int, updates UpstreamUpdate, expectedRevision *int64) (shouldResetMetrics bool, err error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if err := cm.checkExpectedRevisionLocked(expectedRevision); err != nil {
		return false, err
	}

	if index < 0 || index >= len(cm.config.ChatUpstream) {
		return false, fmt.Errorf("invalid Chat upstream index: %d", index)
	}

	config := cloneConfig(cm.config)
	upstream := &config.ChatUpstream[index]

	if updates.Name != nil {
		name := strings.TrimSpace(*updates.Name)
		if name == "" {
			return false, fmt.Errorf("channel name is required")
		}
		if err := cm.ensureUniqueChannelNameLocked(name, "chat", index); err != nil {
			return false, err
		}
		upstream.Name = name
	}
	if updates.BaseURL != nil {
		upstream.BaseURL = *updates.BaseURL
	}
	if updates.ServiceType != nil {
		upstream.ServiceType = *updates.ServiceType
	}
	if updates.Description != nil {
		upstream.Description = *updates.Description
	}
	if updates.Website != nil {
		upstream.Website = *updates.Website
	}
	if updates.APIKeys != nil {
		if len(upstream.APIKeys) == 1 && len(updates.APIKeys) == 1 &&
			upstream.APIKeys[0] != updates.APIKeys[0] {
			shouldResetMetrics = true
			if upstream.Status == "suspended" {
				upstream.Status = "active"
				log.Printf("Chat channel [%d] %s status restored after API key update", index, upstream.Name)
			}
		}
		upstream.APIKeys = updates.APIKeys
	}
	if updates.ModelMapping != nil {
		upstream.ModelMapping = updates.ModelMapping
	}
	if updates.StreamUsageUnsupported != nil {
		upstream.StreamUsageUnsupported = *updates.StreamUsageUnsupported
	}
	if updates.InsecureSkipVerify != nil {
		upstream.InsecureSkipVerify = *updates.InsecureSkipVerify
	}
	if updates.Priority != nil {
		upstream.Priority = *updates.Priority
	}
	if updates.Status != nil {
		upstream.Status = *updates.Status
	}
	if updates.PromotionUntil != nil {
		upstream.PromotionUntil = updates.PromotionUntil
	}
	if updates.ResponseHeaderTimeoutSecs != nil {
		upstream.ResponseHeaderTimeoutSecs = *updates.ResponseHeaderTimeoutSecs
	}
	if updates.PriceMultipliers != nil {
		upstream.PriceMultipliers = updates.PriceMultipliers
	}
	if updates.CodexPriorityStandardBilling != nil {
		upstream.CodexPriorityStandardBilling = *updates.CodexPriorityStandardBilling
	}
	if updates.CodexServiceTierOverride != nil {
		upstream.CodexServiceTierOverride = strings.TrimSpace(*updates.CodexServiceTierOverride)
	}
	if updates.ResponsesEncryptedReasoningMode != nil {
		upstream.ResponsesEncryptedReasoningMode = strings.TrimSpace(*updates.ResponsesEncryptedReasoningMode)
	}
	if updates.QuotaType != nil {
		upstream.QuotaType = *updates.QuotaType
		if *updates.QuotaType == "" {
			upstream.QuotaLimit = 0
			upstream.QuotaResetAt = nil
			upstream.QuotaResetInterval = 0
			upstream.QuotaResetUnit = ""
			upstream.QuotaModels = nil
			upstream.QuotaResetMode = ""
		}
	}
	if updates.QuotaLimit != nil {
		upstream.QuotaLimit = *updates.QuotaLimit
	}
	if updates.QuotaResetAt != nil {
		upstream.QuotaResetAt = updates.QuotaResetAt
	}
	if updates.QuotaResetInterval != nil {
		upstream.QuotaResetInterval = *updates.QuotaResetInterval
	}
	if updates.QuotaResetUnit != nil {
		upstream.QuotaResetUnit = *updates.QuotaResetUnit
	}
	if updates.QuotaModels != nil {
		upstream.QuotaModels = updates.QuotaModels
	}
	if updates.QuotaResetMode != nil {
		upstream.QuotaResetMode = *updates.QuotaResetMode
	}
	// Per-channel rate limiting
	if updates.RateLimitRpm != nil {
		upstream.RateLimitRpm = *updates.RateLimitRpm
	}
	if updates.QueueEnabled != nil {
		upstream.QueueEnabled = *updates.QueueEnabled
	}
	if updates.QueueTimeout != nil {
		upstream.QueueTimeout = *updates.QueueTimeout
	}
	if updates.MaxConcurrent != nil {
		upstream.MaxConcurrent = *updates.MaxConcurrent
	}
	if updates.ConcurrencyQueueEnabled != nil {
		upstream.ConcurrencyQueueEnabled = *updates.ConcurrencyQueueEnabled
	}
	if updates.ConcurrencyQueueTimeout != nil {
		upstream.ConcurrencyQueueTimeout = *updates.ConcurrencyQueueTimeout
	}
	// Per-channel API key load balancing strategy
	if updates.KeyLoadBalance != nil {
		upstream.KeyLoadBalance = *updates.KeyLoadBalance
	}

	if err := cm.saveConfigLocked(config); err != nil {
		return false, err
	}

	log.Printf("Updated Chat channel: [%d] %s", index, config.ChatUpstream[index].Name)
	return shouldResetMetrics, nil
}

func (cm *ConfigManager) RemoveChatUpstream(index int) (*UpstreamConfig, error) {
	return cm.removeChatUpstream(index, nil)
}

func (cm *ConfigManager) RemoveChatUpstreamWithExpectedRevision(index int, expectedRevision int64) (*UpstreamConfig, error) {
	return cm.removeChatUpstream(index, &expectedRevision)
}

func (cm *ConfigManager) removeChatUpstream(index int, expectedRevision *int64) (*UpstreamConfig, error) {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if err := cm.checkExpectedRevisionLocked(expectedRevision); err != nil {
		return nil, err
	}

	if index < 0 || index >= len(cm.config.ChatUpstream) {
		return nil, fmt.Errorf("invalid Chat upstream index: %d", index)
	}

	config := cloneConfig(cm.config)
	removed := config.ChatUpstream[index]
	config.ChatUpstream = append(config.ChatUpstream[:index], config.ChatUpstream[index+1:]...)

	// Reindex remaining upstreams
	reindexConfig(&config)

	if err := cm.saveConfigLocked(config); err != nil {
		return nil, err
	}

	cm.clearFailedKeysForUpstream(&removed)

	log.Printf("Removed Chat channel: %s", removed.Name)
	return &removed, nil
}

func (cm *ConfigManager) AddChatAPIKey(index int, apiKey string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if index < 0 || index >= len(cm.config.ChatUpstream) {
		return fmt.Errorf("invalid upstream index: %d", index)
	}

	for _, key := range cm.config.ChatUpstream[index].APIKeys {
		if key == apiKey {
			return fmt.Errorf("API key already exists")
		}
	}

	config := cloneConfig(cm.config)
	config.ChatUpstream[index].APIKeys = append(config.ChatUpstream[index].APIKeys, apiKey)

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Added API key to Chat channel [%d] %s", index, config.ChatUpstream[index].Name)
	return nil
}

func (cm *ConfigManager) RemoveChatAPIKey(index int, apiKey string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if index < 0 || index >= len(cm.config.ChatUpstream) {
		return fmt.Errorf("invalid upstream index: %d", index)
	}

	config := cloneConfig(cm.config)
	keys := config.ChatUpstream[index].APIKeys
	found := false
	for i, key := range keys {
		if key == apiKey {
			config.ChatUpstream[index].APIKeys = append(keys[:i], keys[i+1:]...)
			found = true
			break
		}
	}

	if !found {
		return fmt.Errorf("API key not found")
	}

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Removed API key from Chat channel [%d] %s", index, config.ChatUpstream[index].Name)
	return nil
}

func (cm *ConfigManager) SetChatChannelStatus(index int, status string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if index < 0 || index >= len(cm.config.ChatUpstream) {
		return fmt.Errorf("invalid Chat channel index: %d", index)
	}

	config := cloneConfig(cm.config)
	config.ChatUpstream[index].Status = status

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Chat channel [%d] %s status set to: %s", index, config.ChatUpstream[index].Name, status)
	return nil
}

func (cm *ConfigManager) ReorderChatUpstreams(order []int) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if len(order) == 0 {
		return fmt.Errorf("order list cannot be empty")
	}

	// Validate order indices
	seen := make(map[int]bool)
	for _, idx := range order {
		if idx < 0 || idx >= len(cm.config.ChatUpstream) {
			return fmt.Errorf("invalid channel index: %d", idx)
		}
		if seen[idx] {
			return fmt.Errorf("duplicate channel index: %d", idx)
		}
		seen[idx] = true
	}

	// Priority is what scheduling reads (GetChannelPriority) and what the
	// database persists, so record the new order there instead of moving the
	// slice: a partial list is allowed, because the UI only sends the channels
	// it displays.
	config := cloneConfig(cm.config)
	for i, idx := range order {
		config.ChatUpstream[idx].Priority = i + 1
	}

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("Reordered Chat channels (%d channels)", len(order))
	return nil
}

func (cm *ConfigManager) GetNextChatAPIKey(upstream *UpstreamConfig, failedKeys map[string]bool) (string, error) {
	// Use per-channel key load balance setting if set, otherwise fall back to global Chat setting
	strategy := upstream.KeyLoadBalance
	if strategy == "" {
		strategy = cm.GetConfig().ChatLoadBalance
	}
	if strategy == "" {
		strategy = "failover" // Default
	}
	return cm.getNextAPIKeyWithStrategy(upstream, failedKeys, strategy, &cm.requestCount)
}

func (cm *ConfigManager) SetChatLoadBalance(strategy string) error {
	cm.mu.Lock()
	defer cm.mu.Unlock()

	if err := validateLoadBalanceStrategy(strategy); err != nil {
		return err
	}

	config := cloneConfig(cm.config)
	config.ChatLoadBalance = strategy

	if err := cm.saveConfigLocked(config); err != nil {
		return err
	}

	log.Printf("text Chat text: %s", strategy)
	return nil
}

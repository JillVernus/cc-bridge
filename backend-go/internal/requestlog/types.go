package requestlog

import (
	"fmt"
	"time"
)

// Request status constants
const (
	StatusPending   = "pending"    // Request received, waiting for response
	StatusCompleted = "completed"  // Request succeeded (2xx response)
	StatusError     = "error"      // Request failed (final failure, no more retries)
	StatusTimeout   = "timeout"    // Request timed out (stale pending)
	StatusFailover  = "failover"   // Request failed, switching to next channel
	StatusRetryWait = "retry_wait" // Request hit 429, waiting to retry (audit record)
)

// Failover action constants for formatting
const (
	FailoverActionSuspended  = "suspended"
	FailoverActionRetryWait  = "retry_wait"
	FailoverActionThreshold  = "threshold"
	FailoverActionFailover   = "failover"
	FailoverActionAuthFailed = "auth_failed"
	FailoverActionReturnErr  = "return_error"
)

const (
	// ForwardProxyChannelUID is the stable identifier a forward-proxied row carries in place of a
	// channel ID. The forward proxy writes it; the aggregates below read it. It lives here because
	// forwardproxy imports this package and not the other way round.
	ForwardProxyChannelUID = "subscription:forward-proxy"
	// ForwardProxyChannelName and ForwardProxyChannelNameLegacy are bare placeholder labels for
	// forward-proxied traffic without subscription identity; grouping falls back to domain/provider.
	ForwardProxyChannelName       = "Forward Proxied"
	ForwardProxyChannelNameLegacy = "Subscription (Forward Proxy)"
)

// Legacy Devin logs already carry the workspace-free principal in client_id.
const subscriptionAccountGroupExpr = `CASE
		WHEN channel_uid = '` + ForwardProxyChannelUID + `' AND provider = 'codeium'
			AND SUBSTR(subscription_account_key, 1, 6) = 'devin:' AND COALESCE(client_id, '') != ''
		THEN 'devin:' || client_id
		ELSE subscription_account_key
	END`

// providerGroupExpr keeps subscription identity stable across label and plan changes,
// while falling back from placeholder forward-proxy channel names to the intercepted host/provider.
const providerGroupExpr = `CASE
		WHEN channel_uid = '` + ForwardProxyChannelUID + `' AND COALESCE(subscription_account_key, '') != '' THEN (` + subscriptionAccountGroupExpr + `)
		WHEN channel_uid = '` + ForwardProxyChannelUID + `' AND TRIM(COALESCE(channel_name, '')) NOT IN ('', '` + ForwardProxyChannelName + `', '` + ForwardProxyChannelNameLegacy + `') THEN TRIM(channel_name)
		WHEN channel_uid = '` + ForwardProxyChannelUID + `' OR ((channel_uid IS NULL OR TRIM(channel_uid) = '') AND channel_id = 0 AND TRIM(COALESCE(channel_name, '')) IN ('` + ForwardProxyChannelName + `', '` + ForwardProxyChannelNameLegacy + `')) THEN COALESCE(NULLIF(TRIM(domain), ''), NULLIF(NULLIF(NULLIF(TRIM(provider_name), ''), '` + ForwardProxyChannelName + `'), '` + ForwardProxyChannelNameLegacy + `'), provider)
		ELSE COALESCE(provider_name, provider)
	END`

// FormatFailoverInfo creates a formatted failover info string
// Format: "429:QUOTA_EXHAUSTED > suspended > Failover to channel 2"
func FormatFailoverInfo(httpStatus int, subtype string, action string, details string) string {
	// Build error pattern
	errorPattern := fmt.Sprintf("%d", httpStatus)
	if subtype != "" {
		errorPattern = fmt.Sprintf("%d:%s", httpStatus, subtype)
	}

	// Build result string
	if details != "" {
		return fmt.Sprintf("%s > %s > %s", errorPattern, action, details)
	}
	return fmt.Sprintf("%s > %s", errorPattern, action)
}

// RequestLog represents a single API request/response record
type RequestLog struct {
	ID                       string     `json:"id"`
	Status                   string     `json:"status"` // pending, completed, error, timeout, failover (see StatusXxx constants)
	InitialTime              time.Time  `json:"initialTime"`
	FirstTokenTime           *time.Time `json:"firstTokenTime,omitempty"`
	FirstTokenDurationMs     int64      `json:"firstTokenDurationMs"`
	CompleteTime             time.Time  `json:"completeTime"`
	DurationMs               int64      `json:"durationMs"`
	Type                     string     `json:"type"`         // claude, openai, gemini (service type)
	ProviderName             string     `json:"providerName"` // actual provider/channel name
	Model                    string     `json:"model"`
	ResponseModel            string     `json:"responseModel"`
	ReasoningEffort          string     `json:"reasoningEffort,omitempty"` // Codex reasoning effort (low/medium/high/xhigh/max/ultra/persistent)
	ServiceTier              string     `json:"serviceTier,omitempty"`     // OpenAI service tier; "priority" also represents Claude fast mode
	ServiceTierOverridden    bool       `json:"serviceTierOverridden,omitempty"`
	OriginalXInitiator       string     `json:"originalXInitiator,omitempty"`
	EffectiveXInitiator      string     `json:"effectiveXInitiator,omitempty"`
	InputTokens              int        `json:"inputTokens"`
	OutputTokens             int        `json:"outputTokens"`
	CacheCreationInputTokens int        `json:"cacheCreationInputTokens"`
	CacheReadInputTokens     int        `json:"cacheReadInputTokens"`
	TotalTokens              int        `json:"totalTokens"`
	Price                    float64    `json:"price"`
	InputCost                float64    `json:"inputCost"`
	OutputCost               float64    `json:"outputCost"`
	CacheCreationCost        float64    `json:"cacheCreationCost"`
	CacheReadCost            float64    `json:"cacheReadCost"`
	PricedByTargetModel      bool       `json:"pricedByTargetModel,omitempty"` // True when cost was calculated using the target (redirected) model's pricing
	HTTPStatus               int        `json:"httpStatus"`
	Stream                   bool       `json:"stream"`
	Transport                string     `json:"transport,omitempty"` // http, sse, ws
	ChannelID                int        `json:"channelId"`
	ChannelUID               string     `json:"channelUid,omitempty"`
	SubscriptionAccountKey   string     `json:"subscriptionAccountKey,omitempty"`
	ChannelName              string     `json:"channelName,omitempty"`
	Endpoint                 string     `json:"endpoint"`            // /v1/messages or /v1/responses
	Domain                   string     `json:"domain,omitempty"`    // Request domain (forward-proxy intercepted host)
	ClientID                 string     `json:"clientId,omitempty"`  // Client/machine identifier
	SessionID                string     `json:"sessionId,omitempty"` // Claude Code conversation session ID
	APIKeyID                 *int64     `json:"apiKeyId"`            // API key ID for tracking (nil = not set, 0 = master key)
	Error                    string     `json:"error,omitempty"`
	UpstreamError            string     `json:"upstreamError,omitempty"`
	FailoverInfo             string     `json:"failoverInfo,omitempty"`    // Failover handling info: "429:QUOTA_EXHAUSTED > suspended > Failover to channel 2"
	DegradeCheck             string     `json:"degradeCheck,omitempty"`    // Model degrade detection: see the Degrade constants; empty = not used
	UpstreamAccount          string     `json:"upstreamAccount,omitempty"` // Account the upstream says served the request (safety_identifier)
	UpstreamSession          string     `json:"upstreamSession,omitempty"` // Session the request was sent in, which degrade detection may have replaced
	HasDebugData             bool       `json:"hasDebugData"`              // Whether debug data (headers/body) is available
	HasArchivedDebug         bool       `json:"hasArchivedDebug,omitempty"`
	CreatedAt                time.Time  `json:"createdAt"`
}

// UsageData represents normalized usage data across all providers
type UsageData struct {
	InputTokens              int `json:"inputTokens"`
	OutputTokens             int `json:"outputTokens"`
	CacheCreationInputTokens int `json:"cacheCreationInputTokens"`
	CacheReadInputTokens     int `json:"cacheReadInputTokens"`
	TotalTokens              int `json:"totalTokens"`
}

// RequestLogFilter represents filter options for querying request logs
type RequestLogFilter struct {
	Provider   string     `json:"provider,omitempty"`
	Channel    string     `json:"channel,omitempty"`
	Model      string     `json:"model,omitempty"`
	HTTPStatus int        `json:"httpStatus,omitempty"`
	Endpoint   string     `json:"endpoint,omitempty"`
	ClientID   string     `json:"clientId,omitempty"`
	SessionID  string     `json:"sessionId,omitempty"`
	Search     string     `json:"search,omitempty"` // text in the model, channel, client, session or error, or the HTTP status
	View       string     `json:"view,omitempty"`   // one of the LogView constants; the answer then has a count for each of them
	From       *time.Time `json:"from,omitempty"`
	To         *time.Time `json:"to,omitempty"`
	Limit      int        `json:"limit,omitempty"`
	Offset     int        `json:"offset,omitempty"`

	APIKeyIDs         []int64 `json:"-"`
	IncludeMaster     bool    `json:"-"`
	ShowResponseModel bool    `json:"-"`
	RedactChannel     bool    `json:"-"`
}

type AccessScope struct {
	Role   string
	UserID string
	Mode   string // own, admin, all
}

// RequestLogStats represents aggregated statistics
type RequestLogStats struct {
	TotalRequests     int64                    `json:"totalRequests"`
	TotalSuccess      int64                    `json:"totalSuccess"`
	TotalFailure      int64                    `json:"totalFailure"`
	TotalTokens       UsageData                `json:"totalTokens"`
	TotalCost         float64                  `json:"totalCost"`
	AvgLatencyMs      float64                  `json:"avgLatencyMs"`
	AvgTPS            float64                  `json:"avgTps"`
	AvgTPSSampleCount int64                    `json:"avgTpsSampleCount"`
	P95LatencyMs      int64                    `json:"p95LatencyMs"`
	ByProvider        map[string]ProviderStats `json:"byProvider"`
	ByModel           map[string]ModelStats    `json:"byModel"`
	ByClient          map[string]GroupStats    `json:"byClient"`
	BySession         map[string]GroupStats    `json:"bySession"`
	ByAPIKey          map[string]GroupStats    `json:"byApiKey"`
	TimeRange         TimeRange                `json:"timeRange"`
}

// GroupStats represents statistics for a generic group (user, session, etc.)
type GroupStats struct {
	Count                    int64   `json:"count"`
	Success                  int64   `json:"success"`
	Failure                  int64   `json:"failure"`
	InputTokens              int     `json:"inputTokens"`
	OutputTokens             int     `json:"outputTokens"`
	CacheCreationInputTokens int     `json:"cacheCreationInputTokens"`
	CacheReadInputTokens     int     `json:"cacheReadInputTokens"`
	Cost                     float64 `json:"cost"`
	AvgLatencyMs             float64 `json:"avgLatencyMs"`
	AvgTPS                   float64 `json:"avgTps"`
	AvgTPSSampleCount        int64   `json:"avgTpsSampleCount"`
}

// ProviderStats represents statistics for a single provider
type ProviderStats struct {
	Count                    int64   `json:"count"`
	Success                  int64   `json:"success"`
	Failure                  int64   `json:"failure"`
	InputTokens              int     `json:"inputTokens"`
	OutputTokens             int     `json:"outputTokens"`
	CacheCreationInputTokens int     `json:"cacheCreationInputTokens"`
	CacheReadInputTokens     int     `json:"cacheReadInputTokens"`
	Cost                     float64 `json:"cost"`
	AvgLatencyMs             float64 `json:"avgLatencyMs"`
	AvgTPS                   float64 `json:"avgTps"`
	AvgTPSSampleCount        int64   `json:"avgTpsSampleCount"`
}

// ModelStats represents statistics for a single model
type ModelStats struct {
	Count                    int64   `json:"count"`
	Success                  int64   `json:"success"`
	Failure                  int64   `json:"failure"`
	InputTokens              int     `json:"inputTokens"`
	OutputTokens             int     `json:"outputTokens"`
	CacheCreationInputTokens int     `json:"cacheCreationInputTokens"`
	CacheReadInputTokens     int     `json:"cacheReadInputTokens"`
	Cost                     float64 `json:"cost"`
	AvgLatencyMs             float64 `json:"avgLatencyMs"`
	AvgTPS                   float64 `json:"avgTps"`
	AvgTPSSampleCount        int64   `json:"avgTpsSampleCount"`
}

// TimeRange represents a time range for statistics
type TimeRange struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// DailyStatsDataPoint represents aggregated stats for a single day
type DailyStatsDataPoint struct {
	Date                     string  `json:"date"` // YYYY-MM-DD
	Requests                 int64   `json:"requests"`
	Success                  int64   `json:"success"`
	Failure                  int64   `json:"failure"`
	InputTokens              int64   `json:"inputTokens"`
	OutputTokens             int64   `json:"outputTokens"`
	CacheCreationInputTokens int64   `json:"cacheCreationInputTokens"`
	CacheReadInputTokens     int64   `json:"cacheReadInputTokens"`
	Cost                     float64 `json:"cost"`
	AvgDurationMs            float64 `json:"avgDurationMs"`
	AvgTPS                   float64 `json:"avgTps"`
	AvgTPSSampleCount        int64   `json:"avgTpsSampleCount"`
}

// DailyStatsResponse is the response for the daily stats endpoint
type DailyStatsResponse struct {
	DataPoints []DailyStatsDataPoint `json:"dataPoints"`
}

// RequestLogListResponse represents the API response for listing request logs
type RequestLogListResponse struct {
	Requests []RequestLog   `json:"requests"`
	Total    int64          `json:"total"`
	HasMore  bool           `json:"hasMore"`
	Views    *LogViewCounts `json:"views,omitempty"` // only when a view was asked for
}

// Views of the request log.
const (
	LogViewAll      = "all"
	LogViewProblems = "problems" // failed, also when another attempt succeeded
	LogViewSlow     = "slow"     // see slowRequestCondition
)

// LogViewCounts is how many requests each view has under the same other filters.
type LogViewCounts struct {
	All      int64 `json:"all"`
	Problems int64 `json:"problems"`
	Slow     int64 `json:"slow"`
}

// ChannelRecentCall is a compact call outcome used for channel metrics restore.
type ChannelRecentCall struct {
	Endpoint    string    `json:"endpoint"`
	ChannelID   int       `json:"channelId"`
	ChannelUID  string    `json:"channelUid,omitempty"`
	Success     bool      `json:"success"`
	HTTPStatus  int       `json:"httpStatus"`
	Model       string    `json:"model,omitempty"`
	ChannelName string    `json:"channelName,omitempty"`
	Timestamp   time.Time `json:"timestamp"`
}

// ActiveSession represents an active session with aggregated statistics
type ActiveSession struct {
	SessionID                string    `json:"sessionId"`
	Type                     string    `json:"type"` // claude, openai, codex, responses
	FirstRequestTime         time.Time `json:"firstRequestTime"`
	LastRequestTime          time.Time `json:"lastRequestTime"`
	Count                    int64     `json:"count"`
	InputTokens              int       `json:"inputTokens"`
	OutputTokens             int       `json:"outputTokens"`
	CacheCreationInputTokens int       `json:"cacheCreationInputTokens"`
	CacheReadInputTokens     int       `json:"cacheReadInputTokens"`
	Cost                     float64   `json:"cost"`
}

// StatsHistoryDataPoint represents a single data point in time-series stats
type StatsHistoryDataPoint struct {
	Timestamp                time.Time `json:"timestamp"`
	Requests                 int64     `json:"requests"`
	Success                  int64     `json:"success"`
	Failure                  int64     `json:"failure"`
	AvgDurationMs            float64   `json:"avgDurationMs"`
	P50DurationMs            int64     `json:"p50DurationMs"`
	P95DurationMs            int64     `json:"p95DurationMs"`
	InputTokens              int64     `json:"inputTokens"`
	OutputTokens             int64     `json:"outputTokens"`
	CacheCreationInputTokens int64     `json:"cacheCreationInputTokens"`
	CacheReadInputTokens     int64     `json:"cacheReadInputTokens"`
	Cost                     float64   `json:"cost"`
}

// StatsHistorySummary represents aggregated summary for the time range
type StatsHistorySummary struct {
	TotalRequests            int64   `json:"totalRequests"`
	TotalSuccess             int64   `json:"totalSuccess"`
	TotalFailure             int64   `json:"totalFailure"`
	TotalInputTokens         int64   `json:"totalInputTokens"`
	TotalOutputTokens        int64   `json:"totalOutputTokens"`
	TotalCacheCreationTokens int64   `json:"totalCacheCreationTokens"`
	TotalCacheReadTokens     int64   `json:"totalCacheReadTokens"`
	TotalCost                float64 `json:"totalCost"`
	AvgSuccessRate           float64 `json:"avgSuccessRate"`
	AvgDurationMs            float64 `json:"avgDurationMs"`
	P50DurationMs            int64   `json:"p50DurationMs"`
	P95DurationMs            int64   `json:"p95DurationMs"`
	Duration                 string  `json:"duration"`
}

// StatsHistoryResponse represents the response for stats history API
type StatsHistoryResponse struct {
	DataPoints []StatsHistoryDataPoint `json:"dataPoints"`
	Summary    StatsHistorySummary     `json:"summary"`
}

// ChannelStatsHistoryResponse represents per-channel stats history
type ChannelStatsHistoryResponse struct {
	ChannelID   int                     `json:"channelId"`
	ChannelName string                  `json:"channelName"`
	DataPoints  []StatsHistoryDataPoint `json:"dataPoints"`
	Summary     StatsHistorySummary     `json:"summary"`
}

// ProviderStatsHistorySeries represents time-series statistics for a provider/channel name.
type ProviderStatsHistorySeries struct {
	Provider     string                  `json:"provider"`
	BaselineCost float64                 `json:"baselineCost"`
	DataPoints   []StatsHistoryDataPoint `json:"dataPoints"`
	Summary      StatsHistorySummary     `json:"summary"`
}

// ProviderStatsHistoryResponse represents time-series statistics grouped by provider/channel name.
type ProviderStatsHistoryResponse struct {
	Providers []ProviderStatsHistorySeries `json:"providers"`
	Summary   StatsHistorySummary          `json:"summary"`
}

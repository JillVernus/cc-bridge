import type { OAuthTokens } from './oauth'

export type ChannelStatus = 'active' | 'suspended' | 'disabled'

export interface TimeWindowStats {
  requestCount: number
  successCount: number
  failureCount: number
  successRate: number
}

export interface RecentCallStat {
  success: boolean
  statusCode?: number
  timestamp?: string
  model?: string
  channelName?: string
  routedChannelName?: string
}

export interface ChannelMetrics {
  channelIndex: number
  channelId?: string
  requestCount: number
  successCount: number
  failureCount: number
  successRate: number // 0-100
  errorRate: number // 0-100
  consecutiveFailures: number
  latency: number // ms
  lastSuccessAt?: string
  lastFailureAt?: string
  timeWindows?: {
    '15m': TimeWindowStats
    '1h': TimeWindowStats
    '6h': TimeWindowStats
    '24h': TimeWindowStats
  }
  recentCalls?: RecentCallStat[]
}

// Composite channel model mapping
export type CompositeTargetPool = 'messages' | 'responses'

export interface CompositeTargetRef {
  pool?: CompositeTargetPool // Default: messages
  channelId: string
}

// Explicit match types for Responses composite rules. Messages composites leave the
// match type unset and keep their historical "contains" matching.
export type CompositeMatchType = 'exact' | 'prefix' | 'fallback'

export interface CompositeMapping {
  pattern: string // Model pattern: "haiku", "sonnet", "opus" (mandatory, no wildcard)
  matchType?: CompositeMatchType // Responses composites only
  targetChannelId: string // Primary target channel ID
  targetPool?: CompositeTargetPool // Primary target pool (default: messages)
  failoverChain?: string[] // Legacy shape, superseded by failoverTargets
  failoverTargets?: CompositeTargetRef[] // Ordered backups tried after the primary (pool-aware)
  targetModel?: string // Optional model name override
  // Model-name prefixes this rule accepts from the upstream. Empty disables the check.
  // A response outside the list is treated as a failure and falls over to the backups.
  acceptedResponseModels?: string[]
}

// Admin-only preview of Responses composite routing for a test model.
export interface CompositeRoutingPreviewTarget {
  channelId: string
  // Pool the target lives in. Legacy composites may bridge into the Messages pool.
  pool: CompositeTargetPool
  found: boolean
  index?: number
  name?: string
  serviceType?: string
  status?: string
}

export interface CompositeRoutingPreview {
  matched: boolean
  model: string
  message?: string
  rejected?: boolean
  // matchType is '' for legacy records, which behave as "contains".
  rule?: { matchType: CompositeMatchType | ''; pattern: string } | null
  resolvedModel?: string
  // A rule routes to exactly one channel; null when nothing matched.
  target?: CompositeRoutingPreviewTarget | null
}

export interface ContentFilter {
  enabled: boolean // Whether content filtering is active
  rules?: ContentFilterRule[] // New format: per-keyword status code rules (first match wins)
  keywords?: string[] // Legacy format: keywords to match in response text (case-insensitive substring)
  statusCode?: number // Legacy format: shared HTTP status code for keywords (default 429)
}

export interface ContentFilterRule {
  keyword: string
  statusCode?: number
}

export interface DegradeCheckRule {
  model: string
}

export interface DegradeCheck {
  enabled: boolean
  rules: DegradeCheckRule[]
  checkMinutes?: number // Age of the last check at which a request waits for a new one
  searchLimit?: number // New sessions to try when no checked one is known
}

// An existing key as the server shows it. The index is its position, which changes when keys are moved or removed.
export interface MaskedKey {
  index: number
  masked: string
}

export interface Channel {
  id?: string // Unique channel ID (for composite mapping references)
  name: string
  serviceType: 'openai' | 'openai_chat' | 'openaiold' | 'gemini' | 'claude' | 'responses' | 'openai-oauth' | 'composite'
  baseUrl: string
  apiKeys?: string[] // Only present when creating/updating, not in GET responses
  importFromResponsesChannelId?: string // Messages channel only: copy baseUrl+apiKeys from Responses channel
  apiKeyCount?: number // Number of API keys (returned by GET)
  maskedKeys?: MaskedKey[] // Masked keys for display/deletion
  description?: string
  website?: string
  insecureSkipVerify?: boolean
  responseHeaderTimeout?: number
  modelMapping?: Record<string, string>
  latency?: number
  status?: ChannelStatus | 'healthy' | 'error' | 'unknown'
  index: number
  pinned?: boolean
  priority?: number
  metrics?: ChannelMetrics
  suspendReason?: string
  promotionUntil?: string // Tried before the others until then
  priceMultipliers?: Record<string, TokenPriceMultipliers>
  // OAuth tokens for openai-oauth service type
  oauthTokens?: OAuthTokens
  // Codex Responses service_tier override policy for eligible channels
  codexPriorityStandardBilling?: boolean
  codexServiceTierOverride?: 'off' | 'force_fast' | 'force_ultrafast' | 'force_default'
  // Encrypted reasoning include policy for native Responses-pool channels
  responsesEncryptedReasoningMode?: 'auto' | 'always' | 'off'
  // Responses WebSocket transport support for compatible Responses-pool channels
  streamUsageUnsupported?: boolean // Upstream rejects stream_options.include_usage; streams are billed by estimate
  responsesWebSocketEnabled?: boolean
  // Rotate API keys across Responses WebSocket connections (WebSocket dial site only)
  responsesWebSocketKeyRotation?: boolean
  // Continue-thinking fold for Codex reasoning-truncation on native Responses-pool channels
  continueThinkingEnabled?: boolean
  // Model degrade detection on API-key Responses channels
  degradeCheck?: DegradeCheck
  quotaType?: 'requests' | 'credit' | ''
  quotaLimit?: number
  quotaResetAt?: string
  quotaResetInterval?: number
  quotaResetUnit?: 'hours' | 'days' | 'weeks' | 'months'
  quotaModels?: string[]
  quotaResetMode?: 'fixed' | 'rolling'
  // Per-channel rate limiting (upstream protection)
  rateLimitRpm?: number // Requests per minute (0 = disabled)
  queueEnabled?: boolean // Enable queue mode instead of reject
  queueTimeout?: number // Max seconds to wait in queue (default 60)
  // Per-channel concurrency limit (upstreams that cap in-flight requests)
  maxConcurrent?: number // Max in-flight requests (0 = unlimited)
  concurrencyQueueEnabled?: boolean // Wait for a free slot instead of failing over
  concurrencyQueueTimeout?: number // Max seconds to wait for a slot (default 300)
  // Per-channel API key load balancing strategy (overrides global setting)
  keyLoadBalance?: '' | 'round-robin' | 'random' | 'failover'
  // Content filter: detect errors returned as HTTP 200 with error text in body
  contentFilter?: ContentFilter
  // Composite channel mappings
  compositeMappings?: CompositeMapping[] // Model-to-channel mappings for composite channels
}

export interface ChannelUsageStatus {
  quotaType: '' | 'requests' | 'credit'
  limit: number
  used: number
  remaining: number
  remainingPercent: number
  lastResetAt?: string
  nextResetAt?: string
}

export interface ChannelsResponse {
  channels: Channel[]
  current: number
  loadBalance: string
  etag?: string // The revision of this list
}

export interface ChannelIdentity {
  id?: string
  index: number
}

export interface ChannelMutationResponse {
  success?: boolean
  message?: string
  id?: string
  index?: number
}

export interface ChannelMutationOptions {
  ifMatch?: string
}

export type ChannelPool = 'messages' | 'responses' | 'gemini' | 'chat'

// The server supports the order of keys, promotion and resuming only for these pools ...
export type FullChannelPool = 'messages' | 'responses'

// ... and keeps the quota usage only for these.
export type QuotaChannelPool = Exclude<ChannelPool, 'chat'>

export type ChannelRef = number | string | ChannelIdentity

export interface ChannelConcurrencyEntry {
  pool: 'messages' | 'responses' | 'gemini' | 'chat'
  channelId: string
  name: string
  limit: number
  inFlight: number
  queued: number
  queueEnabled: boolean
}

export interface CheckedSessionsChannel {
  channelId: string
  name: string
  checkMinutes: number
  searching: boolean
  sessions: CheckedSession[]
}

// Times are seconds from the moment of the response.
export interface CheckedSession {
  session: string
  account: string
  model: string
  conversations: number // using it in the last minutes; 0 makes it a spare
  usedBy: { apiKeyId: number; conversations: number }[] // whose they are
  checking: boolean
  checkedAgo: number
  nextCheckIn: number // 0: the next request waits for a check
  expiresIn: number // forgotten then, unless a check passes before
}

export interface TokenPriceMultipliers {
  inputMultiplier?: number
  outputMultiplier?: number
  cacheCreationMultiplier?: number
  cacheReadMultiplier?: number
}

// One channel/model pair currently routed around after a substituted model.
// A pause that a failover rule started. The status of the channel stays "active".
export interface ChannelSuspension {
  channelId: number // its index
  channelType: ChannelPool
  suspendedAt: string
  suspendedUntil: string
  reason: string
}

export interface ModelCooldownEntry {
  channelId: string
  model: string
  until: string
  remainingSeconds: number
}

export interface BackupInfo {
  filename: string
  createdAt: string
  size: number
}

export interface BackupListResponse {
  backups: BackupInfo[]
}

export interface BackupCreateResponse {
  message: string
  filename: string
  createdAt: string
  size: number
}

export interface BackupRestoreResponse {
  message: string
  filename: string
  restoredAt: string
}

// Rate Limit Configuration Types
export interface EndpointRateLimit {
  enabled: boolean
  requestsPerMinute: number
}

export interface AuthFailureThreshold {
  failures: number
  blockMinutes: number
}

export interface AuthFailureConfig {
  enabled: boolean
  thresholds: AuthFailureThreshold[]
}

export interface RateLimitConfig {
  api: EndpointRateLimit
  portal: EndpointRateLimit
  authFailure: AuthFailureConfig
}

// Debug Log Configuration Types
export interface DebugLogConfig {
  showResponseModelToUsers?: boolean
  enabled: boolean
  retentionHours: number // legacy, for backward compatibility
  fullRetentionHours: number // headers + bodies retention
  headerRetentionHours: number // headers-only retention
  headerRetentionForever?: boolean // true when headers should never expire automatically
  maxBodySize: number
  revision?: number
  archiveUserIds?: string[]
  archiveApiKeyIds?: number[]
  // Read-only archive worker status and Primary pending inventory
  archiveConfigured?: boolean
  archiveConnected?: boolean
  archiveSchemaReady?: boolean
  archiveLastSuccessAt?: string | null
  archiveLastErrorCategory?: string
  archivePendingCount?: number | null
  archiveOldestPendingAt?: string | null
  archiveInventoryError?: string
}

export interface DebugLogConfigUpdate {
  showResponseModelToUsers?: boolean
  enabled?: boolean
  retentionHours?: number
  fullRetentionHours?: number
  headerRetentionHours?: number
  headerRetentionForever?: boolean
  maxBodySize?: number
  archiveUserIds?: string[]
  archiveApiKeyIds?: number[]
  expectedRevision?: number
}

export interface UserAgentEndpointConfig {
  latest: string
  lastCapturedAt?: string
}

export interface UserAgentConfig {
  messages: UserAgentEndpointConfig
  responses: UserAgentEndpointConfig
}

export interface OutboundHeaderPolicyConfig {
  enabled: boolean
  stripRules: string[]
}

// Failover Configuration Types
// New action types for action chain
export type FailoverActionType = 'retry' | 'failover' | 'suspend' | 'none'

// Legacy action types (deprecated, for backward compatibility display only)
export type LegacyFailoverAction = 'failover_immediate' | 'failover_threshold' | 'retry_wait' | 'suspend_channel'

// Single step in the action chain
export interface ActionStep {
  action: FailoverActionType // Action type: "retry", "failover", "suspend", "none"
  waitSeconds?: number // Wait seconds before retry (0 = auto-detect from response body, only for retry)
  maxAttempts?: number // Max retry attempts (only for retry, 99 = indefinite)
}

export interface FailoverRule {
  errorCodes: string // Error code pattern: "401,403" or "429:QUOTA_EXHAUSTED" or "others"
  actionChain?: ActionStep[] // Action chain (new format)
  // Legacy fields (deprecated, used for migration detection only)
  action?: LegacyFailoverAction // [Deprecated] Legacy action type
  threshold?: number // [Deprecated] For failover_threshold: consecutive errors before failover
  waitSeconds?: number // [Deprecated] For retry_wait: seconds to wait
}

export interface FailoverConfig {
  enabled: boolean
  rules: FailoverRule[]
  // How long a composite rule routes around a channel that answered with a model the rule
  // does not accept. 0 disables the cooldown, leaving every request free to re-probe.
  modelMismatchCooldownSeconds?: number
  // 429 smart handling config (Claude API only)
  genericResourceWaitSeconds?: number
  modelCooldownExtraSeconds?: number
  modelCooldownMaxWaitSeconds?: number
}

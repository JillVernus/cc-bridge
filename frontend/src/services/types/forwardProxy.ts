import type { CodexQuotaInfo } from './oauth'

// Forward Proxy Configuration
export type XInitiatorOverrideMode = 'fixed_window' | 'relative_countdown' | 'windowed_quota' | 'windowed_cost'

export interface XInitiatorOverrideConfig {
  enabled: boolean
  mode: XInitiatorOverrideMode
  durationSeconds: number
  overrideTimes: number
  totalCost: number
}

export interface XInitiatorOverrideDomainStatus {
  domain: string
  displayName: string
  expiresAt: string
  remainingSeconds: number
  remainingOverrides?: number
  totalOverrides?: number
  accumulatedCost?: number
  budgetCost?: number
}

export interface XInitiatorOverrideRuntimeStatus {
  enabled: boolean
  mode: XInitiatorOverrideMode
  activeDomains: number
  nearestExpiryAt?: string
  nearestRemainingSeconds: number
  domains?: XInitiatorOverrideDomainStatus[]
}

export interface ForwardProxyConfig {
  // False when FORWARD_PROXY_ENABLED=false: there is no proxy to configure, so nothing here can
  // be switched on from the UI. Distinct from forwardingEnabled, which the UI does control.
  available: boolean
  // enabled is interception only — with it off the proxy still relays everything.
  enabled: boolean
  // forwardingEnabled is the master switch: off closes the listener, so nothing can connect.
  forwardingEnabled: boolean
  discoveryEnabled: boolean
  interceptDomains: string[]
  domainAliases: Record<string, string>
  // Human labels for ChatGPT account IDs seen on forward-proxied traffic. The access token
  // carries no name or email, so these are operator-assigned.
  codexAccountAliases: Record<string, string>
  claudeAccountAliases?: Record<string, string>
  xInitiatorOverride: XInitiatorOverrideConfig
  xInitiatorOverrideRuntime: XInitiatorOverrideRuntimeStatus
  running: boolean
  port: number
}

export interface ForwardProxyDiscoveryEntry {
  host: string
  port: string
  transport: string
  intercepted: boolean
  lastCaptured: boolean
  seenCount: number
  firstSeenAt: string
  lastSeenAt: string
  lastMethod?: string
  lastPath?: string
  lastRequestHeaders?: Record<string, string>
  lastRequestHeadersRaw?: Record<string, string>
}

export interface ForwardProxyDiscoveryResponse {
  entries: ForwardProxyDiscoveryEntry[]
  discoveryEnabled: boolean
  running: boolean
}

// Subscription usage observed on forward-proxied Codex traffic. Unlike an OAuth channel there
// is nothing to poll: the numbers only exist because a relayed request carried them.
export interface ForwardProxyCodexUsageAccount {
  accountId: string
  maskedAccountId: string
  // Resolved from config on read, so a rename shows up without waiting for new traffic.
  alias?: string
  // From the intercepted token's profile claim; the email arrives already masked.
  maskedEmail?: string
  name?: string
  planType?: string
  userId?: string
  domain?: string
  source?: 'websocket' | 'headers'
  quota?: CodexQuotaInfo
  updatedAt: string
}

// One Anthropic organization's observed windows. Claude Code authenticates with an opaque
// bearer rather than a JWT, so unlike a ChatGPT account there is no plan, name or email here —
// the organization and workspace the response names are the whole identity.
export interface ForwardProxyClaudeUsageAccount {
  organizationId: string
  maskedOrganizationId: string
  workspaceId?: string
  domain?: string
  // The same two-window shape as Codex: Anthropic's 5h window is the primary, its 7d the secondary.
  quota?: CodexQuotaInfo
  updatedAt: string
}

export interface ForwardProxyCodexUsageResponse {
  accounts: ForwardProxyCodexUsageAccount[]
  claudeAccounts?: ForwardProxyClaudeUsageAccount[]
  hiddenAccounts?: Record<string, string>
  aliases?: Record<string, string>
  running: boolean
}

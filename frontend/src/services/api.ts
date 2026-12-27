const getApiBase = () => {
  if (import.meta.env.PROD) {
    return '/api'
  }

  const backendUrl = import.meta.env.VITE_BACKEND_URL
  const apiBasePath = import.meta.env.VITE_API_BASE_PATH || '/api'

  if (backendUrl) {
    return `${backendUrl}${apiBasePath}`
  }

  return '/api'
}

const API_BASE = getApiBase()

export interface LogStreamURLInput {
  apiBase: string
  locationProtocol: string
  locationHost: string
  scope?: PortalDataScope
}

export type PortalDataScope = 'admin' | 'all'

export const buildLogStreamURL = ({ apiBase, locationProtocol, locationHost, scope }: LogStreamURLInput): string => {
  const base = apiBase.replace(/\/+$/, '')
  const origin = `${locationProtocol}//${locationHost}`
  const url = /^https?:\/\//i.test(base) ? new URL(`${base}/logs/stream`) : new URL(`${base}/logs/stream`, origin)
  if (scope) {
    url.searchParams.set('scope', scope)
  }
  return url.toString()
}

export class ApiError extends Error {
  status: number
  payload: unknown

  constructor(message: string, status: number, payload: unknown) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.payload = payload
  }
}

if (import.meta.env.DEV) {
  console.log('🔗 API Configuration:', {
    API_BASE,
    BACKEND_URL: import.meta.env.VITE_BACKEND_URL,
    IS_DEV: import.meta.env.DEV,
    IS_PROD: import.meta.env.PROD
  })
}

export type ChannelStatus = 'active' | 'suspended' | 'disabled'

export interface CurrentUser {
  id: string
  username: string
  role: 'admin' | 'user'
  status: 'active' | 'disabled'
  allowedEndpoints?: string[]
  allowedModels?: string[]
  billingCompanyName?: string
  billingAddress?: string
  billingAttn?: string
  creditBalance?: number
  creditUnlimited?: boolean
}

export type PortalUser = CurrentUser

export interface CreatePortalUserRequest {
  username: string
  password: string
  role: CurrentUser['role']
}

export interface UpdateUserPermissionsRequest {
  allowedEndpoints?: string[]
  allowedModels?: string[]
}

export interface UpdateUserBillingProfileRequest {
  companyName: string
  address: string
  attn: string
}

export interface UserListResponse {
  users: PortalUser[]
}

export interface CreditTransaction {
  id: string
  userId: string
  username?: string
  type: 'grant' | 'debit'
  amount: number
  balanceBefore: number
  balanceAfter: number
  actorUserId?: string
  actorUsername?: string
  sourceRequestLogId?: string
  remark?: string
  model?: string
  inputTokens: number
  outputTokens: number
  cacheCreationInputTokens: number
  cacheReadInputTokens: number
  inputCost: number
  outputCost: number
  cacheCreationCost: number
  cacheReadCost: number
  pricedByTargetModel?: boolean
  requestTime?: string
  createdAt: string
}

export interface CreditSummary {
  account: {
    userId: string
    balance?: number
    unlimited?: boolean
  }
  transactions: CreditTransaction[]
  total?: number
  hasMore?: boolean
}

export interface CreditTransactionListResponse {
  transactions: CreditTransaction[]
  total?: number
  hasMore?: boolean
}

export interface GrantCreditRequest {
  amount: number
  remark: string
}

export interface GrantCreditResponse {
  account: CreditSummary['account']
  transaction: CreditTransaction
}

export interface CreditTransactionFilter {
  userId?: string
  type?: 'grant' | 'debit'
  limit?: number
  offset?: number
}

export interface InvoiceRecord {
  invoiceNumber: string
  userId: string
  username?: string
  creditQuantity?: string
  creditAmount: string
  currency?: string
  currencyPerCredit?: string
  issuedAt: string
}

export interface InvoiceListResponse {
  invoices: InvoiceRecord[]
  currency?: string
  currencyPerCredit?: string
  allowUserSelfIssue?: boolean
}

export interface IssueInvoiceResponse {
  invoice: InvoiceRecord
}

export type InvoiceAssetKind = 'logo' | 'stamp' | 'qr'
export type InvoicePaymentMethod = 'bank' | 'online'

export interface InvoiceProviderSettings {
  companyName: string
  currency: string
  currencyPerCredit: string
  allowUserSelfIssue: boolean
  paymentMethod: InvoicePaymentMethod
  bankName: string
  bankCode: string
  branchCode: string
  accountNumber: string
  accountHolder: string
  onlinePaymentUrl: string
  onlinePaymentMessage: string
  hasLogo: boolean
  hasStamp: boolean
  hasQr: boolean
}

export type UpdateInvoiceProviderSettingsRequest = Omit<InvoiceProviderSettings, 'hasLogo' | 'hasStamp' | 'hasQr'>

interface AuthResponse {
  user: CurrentUser
  csrfToken: string
}

export type AuthInvalidationReason = 'unauthorized' | 'csrf'
export type AuthInvalidatedListener = (reason: AuthInvalidationReason) => void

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

// OAuth tokens for OpenAI OAuth channels (Codex)
export interface OAuthTokens {
  access_token: string
  account_id: string
  id_token?: string
  refresh_token: string
  last_refresh?: string
}

// OAuth status for Codex channels (derived from tokens, no secrets exposed)
export interface CodexOAuthStatus {
  account_id?: string
  masked_account_id?: string
  email?: string
  plan_type?: string
  subscription_active_start?: string
  subscription_active_until?: string
  subscription_last_checked?: string
  token_expires_at?: string
  last_refresh?: string
}

// Named Codex limit family from response headers such as X-Codex-Bengalfox-*
export interface CodexQuotaLimitInfo {
  limit_id: string
  limit_name?: string
  primary_used_percent: number
  primary_window_minutes?: number
  primary_reset_at?: string
  primary_reset_after_seconds?: number
  secondary_used_percent: number
  secondary_window_minutes?: number
  secondary_reset_at?: string
  secondary_reset_after_seconds?: number
  primary_over_secondary_limit_percent?: number
}

export interface CodexRateLimitResetCredit {
  id?: string
  title?: string
  granted_at?: string
  created_at?: string
  expires_at?: string
}

export interface CodexRateLimitResetCreditsInfo {
  available_count: number
  total_earned_count?: number
  granted_at?: string
  created_at?: string
  expires_at?: string
  credits?: CodexRateLimitResetCredit[]
}

// Codex-specific quota information from response headers
export interface CodexQuotaInfo {
  plan_type?: string
  active_limit?: string
  // Primary window (short-term, e.g., 5 hours)
  primary_used_percent: number
  primary_window_minutes?: number
  primary_reset_at?: string
  // Secondary window (long-term, e.g., 7 days)
  secondary_used_percent: number
  secondary_window_minutes?: number
  secondary_reset_at?: string
  // Over limit indicator
  primary_over_secondary_limit_percent?: number
  // Credits info
  credits_has_credits?: boolean
  credits_unlimited?: boolean
  credits_balance?: string
  detailed_limits?: CodexQuotaLimitInfo[]
  rate_limit_reset_credits?: CodexRateLimitResetCreditsInfo
  updated_at?: string
}

// Rate limit information from OpenAI response headers
export interface RateLimitInfo {
  limit_requests?: number
  remaining_requests?: number
  reset_requests?: string
  limit_tokens?: number
  remaining_tokens?: number
  reset_tokens?: string
  updated_at?: string
}

// Quota status for a channel
export interface QuotaInfo {
  codex_quota?: CodexQuotaInfo
  rate_limit?: RateLimitInfo
  is_exceeded?: boolean
  exceeded_at?: string
  recover_at?: string
  exceeded_reason?: string
}

export interface OAuthStatusResponse {
  channelId: number
  channelName: string
  serviceType: string
  configured: boolean
  message?: string
  status?: CodexOAuthStatus
  tokenStatus?: 'valid' | 'expiring_soon' | 'expired'
  tokenExpiresIn?: number
  quota?: QuotaInfo
}

export interface OAuthResetCreditResponse extends OAuthStatusResponse {
  reset?: {
    outcome: 'reset' | 'already_redeemed' | 'nothing_to_reset' | 'no_credit' | string
    windows_reset?: number
    idempotency_key?: string
  }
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

export interface Channel {
  id?: string // Unique channel ID (for composite mapping references)
  name: string
  serviceType: 'openai' | 'openai_chat' | 'openaiold' | 'gemini' | 'claude' | 'responses' | 'openai-oauth' | 'composite'
  baseUrl: string
  apiKeys?: string[] // Only present when creating/updating, not in GET responses
  importFromResponsesChannelId?: string // Messages channel only: copy baseUrl+apiKeys from Responses channel
  apiKeyCount?: number // Number of API keys (returned by GET)
  maskedKeys?: Array<{ index: number; masked: string }> // Masked keys for display/deletion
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

type ChannelRef = number | string | ChannelIdentity

const channelRefPath = (channel: ChannelRef, suffix = ''): string => {
  if (typeof channel === 'number') {
    return `${channel}${suffix}`
  }

  if (typeof channel === 'string') {
    const encodedId = encodeURIComponent(channel)
    return `${encodedId}${suffix}?channelId=${encodedId}`
  }

  if (channel.id) {
    const encodedId = encodeURIComponent(channel.id)
    return `${channel.index}${suffix}?channelId=${encodedId}`
  }

  return `${channel.index}${suffix}`
}

const mutationHeaders = (options?: ChannelMutationOptions): HeadersInit | undefined =>
  options?.ifMatch ? { 'If-Match': options.ifMatch } : undefined

export interface PingResult {
  success: boolean
  latency: number
  status: string
  error?: string
}

const asFiniteNumber = (value: unknown, fallback = 0): number => {
  return typeof value === 'number' && Number.isFinite(value) ? value : fallback
}

const normalizeChannelMetricsEntry = (entry: Record<string, unknown>): ChannelMetrics => {
  const failureRate = asFiniteNumber(entry.failureRate)

  return {
    channelIndex: asFiniteNumber(entry.channelIndex, asFiniteNumber(entry.index)),
    channelId: typeof entry.channelId === 'string' && entry.channelId.trim() ? entry.channelId.trim() : undefined,
    requestCount: asFiniteNumber(entry.requestCount),
    successCount: asFiniteNumber(entry.successCount),
    failureCount: asFiniteNumber(entry.failureCount),
    successRate: asFiniteNumber(entry.successRate, Math.max(0, 100 - failureRate * 100)),
    errorRate: asFiniteNumber(entry.errorRate, failureRate * 100),
    consecutiveFailures: asFiniteNumber(entry.consecutiveFailures),
    latency: asFiniteNumber(entry.latency),
    lastSuccessAt: typeof entry.lastSuccessAt === 'string' ? entry.lastSuccessAt : undefined,
    lastFailureAt: typeof entry.lastFailureAt === 'string' ? entry.lastFailureAt : undefined,
    timeWindows: entry.timeWindows as ChannelMetrics['timeWindows'],
    recentCalls: Array.isArray(entry.recentCalls) ? (entry.recentCalls as RecentCallStat[]) : []
  }
}

const normalizeChannelMetricsResponse = (payload: unknown): ChannelMetrics[] => {
  if (Array.isArray(payload)) {
    return payload.map(item => normalizeChannelMetricsEntry((item ?? {}) as Record<string, unknown>))
  }

  if (
    payload &&
    typeof payload === 'object' &&
    'channels' in payload &&
    Array.isArray((payload as { channels?: unknown }).channels)
  ) {
    return (payload as { channels: unknown[] }).channels.map(item =>
      normalizeChannelMetricsEntry((item ?? {}) as Record<string, unknown>)
    )
  }

  return []
}

class ApiService {
  private apiKey: string | null = null
  private csrfToken: string | null = null
  private currentUser: CurrentUser | null = null
  private authInvalidatedListeners = new Set<AuthInvalidatedListener>()
  private channelConfigEtags: Partial<Record<ChannelPool, string>> = {}

  setApiKey(key: string | null) {
    this.apiKey = key
  }

  getApiKey(): string | null {
    return this.apiKey
  }

  private clearPortalAuth() {
    this.csrfToken = null
    this.currentUser = null
  }

  clearAuth() {
    this.clearPortalAuth()
    this.apiKey = null
  }

  getCurrentUser(): CurrentUser | null {
    return this.currentUser
  }

  onAuthInvalidated(listener: AuthInvalidatedListener): () => void {
    this.authInvalidatedListeners.add(listener)
    return () => {
      this.authInvalidatedListeners.delete(listener)
    }
  }

  private notifyAuthInvalidated(reason: AuthInvalidationReason) {
    this.clearPortalAuth()
    this.authInvalidatedListeners.forEach(listener => listener(reason))
  }

  private authInvalidationReason(status: number, payload: unknown): AuthInvalidationReason | null {
    if (status === 401) return 'unauthorized'
    if (status !== 403) return null

    if (!payload || typeof payload !== 'object') return null
    const fields = payload as { error?: unknown; message?: unknown }
    const message = [fields.error, fields.message]
      .filter(value => typeof value === 'string')
      .join(' ')
      .toLowerCase()

    return message.includes('csrf') ? 'csrf' : null
  }

  private async responseErrorPayload(response: Response): Promise<Record<string, unknown>> {
    return response.json().catch(() => ({ error: response.statusText || 'Request failed' }))
  }

  private storeAuthResponse(data: AuthResponse): CurrentUser {
    this.currentUser = data.user
    this.csrfToken = data.csrfToken || null
    return data.user
  }

  getChannelMutationOptions(pool: ChannelPool): ChannelMutationOptions | undefined {
    const ifMatch = this.channelConfigEtags[pool]
    return ifMatch ? { ifMatch } : undefined
  }

  private channelConfigEtagRevision(etag?: string): number | undefined {
    if (!etag) return undefined

    const revision = Number.parseInt(etag.trim().replace(/^W\//, '').replace(/"/g, ''), 10)
    return Number.isFinite(revision) ? revision : undefined
  }

  private cacheChannelConfigEtag(pool: ChannelPool, etag: string) {
    const nextRevision = this.channelConfigEtagRevision(etag)
    if (nextRevision === undefined) return

    const currentRevision = this.channelConfigEtagRevision(this.channelConfigEtags[pool])
    if (currentRevision !== undefined && nextRevision <= currentRevision) return

    this.channelConfigEtags[pool] = etag
  }

  private channelMutationOptions(
    pool: ChannelPool,
    options?: ChannelMutationOptions
  ): ChannelMutationOptions | undefined {
    return options ?? this.getChannelMutationOptions(pool)
  }

  private isMutatingRequest(method?: string) {
    const normalized = (method || 'GET').toUpperCase()
    return normalized !== 'GET' && normalized !== 'HEAD' && normalized !== 'OPTIONS'
  }

  private async request(url: string, options: RequestInit = {}, channelPool?: ChannelPool): Promise<any> {
    const isFormData = typeof FormData !== 'undefined' && options.body instanceof FormData
    const headers: Record<string, string> = {
      ...(isFormData ? {} : { 'Content-Type': 'application/json' }),
      ...(options.headers as Record<string, string>)
    }

    if (this.apiKey) {
      headers['x-api-key'] = this.apiKey
    }

    if (this.csrfToken && this.isMutatingRequest(options.method) && !headers['X-CSRF-Token']) {
      headers['X-CSRF-Token'] = this.csrfToken
    }

    const response = await fetch(`${API_BASE}${url}`, {
      ...options,
      headers,
      credentials: 'include'
    })

    if (!response.ok) {
      const error = await this.responseErrorPayload(response)

      const authReason = this.authInvalidationReason(response.status, error)
      if (authReason) {
        this.notifyAuthInvalidated(authReason)
      }

      throw new ApiError(String(error.error || error.message || 'Request failed'), response.status, error)
    }

    const etag = response.headers.get('ETag')
    if (channelPool && etag) {
      this.cacheChannelConfigEtag(channelPool, etag)
    }

    return response.json()
  }

  async login(username: string, password: string): Promise<CurrentUser> {
    const data = await this.request('/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password })
    })
    return this.storeAuthResponse(data)
  }

  async logout(): Promise<void> {
    try {
      await this.request('/auth/logout', { method: 'POST' })
    } finally {
      this.clearPortalAuth()
    }
  }

  async getMe(): Promise<CurrentUser> {
    const data = await this.request('/auth/me')
    return this.storeAuthResponse(data)
  }

  async changePassword(oldPassword: string, newPassword: string): Promise<void> {
    await this.request('/auth/change-password', {
      method: 'POST',
      body: JSON.stringify({ oldPassword, newPassword })
    })
    this.clearPortalAuth()
  }

  async listUsers(): Promise<PortalUser[]> {
    const data: UserListResponse = await this.request('/users')
    return data.users || []
  }

  async createUser(req: CreatePortalUserRequest): Promise<PortalUser> {
    const data = await this.request('/users', {
      method: 'POST',
      body: JSON.stringify(req)
    })
    return data.user
  }

  async disableUser(id: string): Promise<PortalUser> {
    const data = await this.request(`/users/${encodeURIComponent(id)}/disable`, {
      method: 'POST'
    })
    return data.user
  }

  async enableUser(id: string): Promise<PortalUser> {
    const data = await this.request(`/users/${encodeURIComponent(id)}/enable`, {
      method: 'POST'
    })
    return data.user
  }

  async setUserRole(id: string, role: CurrentUser['role']): Promise<PortalUser> {
    const data = await this.request(`/users/${encodeURIComponent(id)}/role`, {
      method: 'PUT',
      body: JSON.stringify({ role })
    })
    return data.user
  }

  async setUserPermissions(id: string, req: UpdateUserPermissionsRequest): Promise<PortalUser> {
    const data = await this.request(`/users/${encodeURIComponent(id)}/permissions`, {
      method: 'PUT',
      body: JSON.stringify(req)
    })
    return data.user
  }

  async setUserBillingProfile(id: string, req: UpdateUserBillingProfileRequest): Promise<PortalUser> {
    const data = await this.request(`/users/${encodeURIComponent(id)}/billing`, {
      method: 'PUT',
      body: JSON.stringify(req)
    })
    return data.user
  }

  async resetUserPassword(id: string, password: string): Promise<PortalUser> {
    const data = await this.request(`/users/${encodeURIComponent(id)}/reset-password`, {
      method: 'POST',
      body: JSON.stringify({ password })
    })
    return data.user
  }

  async revokeUserSessions(id: string): Promise<void> {
    await this.request(`/users/${encodeURIComponent(id)}/revoke-sessions`, {
      method: 'POST'
    })
  }

  async getCreditSummary(): Promise<CreditSummary> {
    return this.request('/credits/me')
  }

  async listCreditTransactions(filter?: CreditTransactionFilter): Promise<CreditTransactionListResponse> {
    const params = new URLSearchParams()
    if (filter?.userId) params.set('userId', filter.userId)
    if (filter?.type) params.set('type', filter.type)
    if (filter?.limit !== undefined) params.set('limit', String(filter.limit))
    if (filter?.offset !== undefined) params.set('offset', String(filter.offset))
    const query = params.toString() ? `?${params.toString()}` : ''
    return this.request(`/credits/transactions${query}`)
  }

  async grantUserCredit(userId: string, req: GrantCreditRequest): Promise<GrantCreditResponse> {
    return this.request(`/users/${encodeURIComponent(userId)}/credits`, {
      method: 'POST',
      body: JSON.stringify(req)
    })
  }

  async listInvoices(): Promise<InvoiceListResponse> {
    return this.request('/invoices')
  }

  async issueInvoice(creditAmount: string, userId?: string): Promise<IssueInvoiceResponse> {
    const payload: { creditAmount: string; userId?: string } = { creditAmount }
    if (userId) {
      payload.userId = userId
    }
    return this.request('/invoices', {
      method: 'POST',
      body: JSON.stringify(payload)
    })
  }

  invoicePrintURL(invoiceNumber: string): string {
    return `${API_BASE}/invoices/${encodeURIComponent(invoiceNumber)}`
  }

  invoiceAssetURL(kind: InvoiceAssetKind, cacheBuster?: number): string {
    const base = `${API_BASE}/invoice/settings/assets/${encodeURIComponent(kind)}`
    return cacheBuster ? `${base}?v=${cacheBuster}` : base
  }

  async getInvoiceSettings(): Promise<InvoiceProviderSettings> {
    return this.request('/invoice/settings')
  }

  async updateInvoiceSettings(req: UpdateInvoiceProviderSettingsRequest): Promise<InvoiceProviderSettings> {
    return this.request('/invoice/settings', {
      method: 'PUT',
      body: JSON.stringify(req)
    })
  }

  async uploadInvoiceAsset(kind: InvoiceAssetKind, file: File): Promise<InvoiceProviderSettings> {
    const formData = new FormData()
    formData.append('file', file)
    return this.request(`/invoice/settings/assets/${encodeURIComponent(kind)}`, {
      method: 'POST',
      body: formData
    })
  }

  async deleteInvoiceAsset(kind: InvoiceAssetKind): Promise<InvoiceProviderSettings> {
    return this.request(`/invoice/settings/assets/${encodeURIComponent(kind)}`, {
      method: 'DELETE'
    })
  }

  async getChannels(): Promise<ChannelsResponse> {
    return this.request('/channels', {}, 'messages')
  }

  async addChannel(
    channel: Omit<Channel, 'index' | 'latency' | 'status'>,
    options?: ChannelMutationOptions
  ): Promise<ChannelMutationResponse> {
    return this.request(
      '/channels',
      {
        method: 'POST',
        headers: mutationHeaders(this.channelMutationOptions('messages', options)),
        body: JSON.stringify(channel)
      },
      'messages'
    )
  }

  async updateChannel(
    channelRef: ChannelRef,
    channel: Partial<Channel>,
    options?: ChannelMutationOptions
  ): Promise<ChannelMutationResponse> {
    return this.request(
      `/channels/${channelRefPath(channelRef)}`,
      {
        method: 'PUT',
        headers: mutationHeaders(this.channelMutationOptions('messages', options)),
        body: JSON.stringify(channel)
      },
      'messages'
    )
  }

  async deleteChannel(channelRef: ChannelRef, options?: ChannelMutationOptions): Promise<ChannelMutationResponse> {
    return this.request(
      `/channels/${channelRefPath(channelRef)}`,
      {
        method: 'DELETE',
        headers: mutationHeaders(this.channelMutationOptions('messages', options))
      },
      'messages'
    )
  }

  async addApiKey(channelId: number, apiKey: string): Promise<void> {
    await this.request(`/channels/${channelId}/keys`, {
      method: 'POST',
      body: JSON.stringify({ apiKey })
    })
  }

  async removeApiKey(channelId: number, apiKey: string): Promise<void> {
    // Deprecated: Use removeApiKeyByIndex instead
    await this.request(`/channels/${channelId}/keys/${encodeURIComponent(apiKey)}`, {
      method: 'DELETE'
    })
  }

  async removeApiKeyByIndex(channelId: number, keyIndex: number): Promise<void> {
    await this.request(`/channels/${channelId}/keys/index/${keyIndex}`, {
      method: 'DELETE'
    })
  }

  async pingChannel(id: number): Promise<PingResult> {
    return this.request(`/ping/${id}`)
  }

  async pingAllChannels(): Promise<Array<{ id: number; name: string; latency: number; status: string }>> {
    return this.request('/ping')
  }

  // Fetch models from upstream provider
  async fetchUpstreamModels(
    channelId: ChannelRef
  ): Promise<{ success: boolean; models?: Array<{ id: string; object?: string; owned_by?: string }>; error?: string }> {
    return this.request(`/channels/${channelRefPath(channelId, '/models')}`)
  }

  // Fetch models from Responses upstream provider
  async fetchResponsesUpstreamModels(
    channelId: ChannelRef
  ): Promise<{ success: boolean; models?: Array<{ id: string; object?: string; owned_by?: string }>; error?: string }> {
    return this.request(`/responses/channels/${channelRefPath(channelId, '/models')}`)
  }

  // Fetch models from Gemini upstream provider
  async fetchGeminiUpstreamModels(
    channelId: ChannelRef
  ): Promise<{ success: boolean; models?: Array<{ id: string; object?: string; owned_by?: string }>; error?: string }> {
    return this.request(`/gemini/channels/${channelRefPath(channelId, '/models')}`)
  }

  // Fetch models from Chat upstream provider
  async fetchChatUpstreamModels(
    channelId: ChannelRef
  ): Promise<{ success: boolean; models?: Array<{ id: string; object?: string; owned_by?: string }>; error?: string }> {
    return this.request(`/chat/channels/${channelRefPath(channelId, '/models')}`)
  }

  async updateLoadBalance(strategy: string): Promise<void> {
    await this.request('/loadbalance', {
      method: 'PUT',
      body: JSON.stringify({ strategy })
    })
  }

  async updateResponsesLoadBalance(strategy: string): Promise<void> {
    await this.request('/responses/loadbalance', {
      method: 'PUT',
      body: JSON.stringify({ strategy })
    })
  }

  async updateGeminiLoadBalance(strategy: string): Promise<void> {
    await this.request('/gemini/loadbalance', {
      method: 'PUT',
      body: JSON.stringify({ strategy })
    })
  }

  async getResponsesChannels(): Promise<ChannelsResponse> {
    return this.request('/responses/channels', {}, 'responses')
  }

  async addResponsesChannel(
    channel: Omit<Channel, 'index' | 'latency' | 'status'>,
    options?: ChannelMutationOptions
  ): Promise<ChannelMutationResponse> {
    return this.request(
      '/responses/channels',
      {
        method: 'POST',
        headers: mutationHeaders(this.channelMutationOptions('responses', options)),
        body: JSON.stringify(channel)
      },
      'responses'
    )
  }

  async updateResponsesChannel(
    channelRef: ChannelRef,
    channel: Partial<Channel>,
    options?: ChannelMutationOptions
  ): Promise<ChannelMutationResponse> {
    return this.request(
      `/responses/channels/${channelRefPath(channelRef)}`,
      {
        method: 'PUT',
        headers: mutationHeaders(this.channelMutationOptions('responses', options)),
        body: JSON.stringify(channel)
      },
      'responses'
    )
  }

  async deleteResponsesChannel(
    channelRef: ChannelRef,
    options?: ChannelMutationOptions
  ): Promise<ChannelMutationResponse> {
    return this.request(
      `/responses/channels/${channelRefPath(channelRef)}`,
      {
        method: 'DELETE',
        headers: mutationHeaders(this.channelMutationOptions('responses', options))
      },
      'responses'
    )
  }

  // Admin-only: previews which rule and channel chain a model would use.
  async testResponsesCompositeMapping(channelIndex: number, model: string): Promise<CompositeRoutingPreview> {
    return this.request(
      `/responses/channels/${channelIndex}/test-mapping?model=${encodeURIComponent(model)}`,
      {},
      'responses'
    )
  }

  async addResponsesApiKey(channelId: number, apiKey: string): Promise<void> {
    await this.request(`/responses/channels/${channelId}/keys`, {
      method: 'POST',
      body: JSON.stringify({ apiKey })
    })
  }

  async removeResponsesApiKey(channelId: number, apiKey: string): Promise<void> {
    // Deprecated: Use removeResponsesApiKeyByIndex instead
    await this.request(`/responses/channels/${channelId}/keys/${encodeURIComponent(apiKey)}`, {
      method: 'DELETE'
    })
  }

  async removeResponsesApiKeyByIndex(channelId: number, keyIndex: number): Promise<void> {
    await this.request(`/responses/channels/${channelId}/keys/index/${keyIndex}`, {
      method: 'DELETE'
    })
  }

  async moveApiKeyToTop(channelId: number, apiKey: string): Promise<void> {
    // Deprecated: Use moveApiKeyToTopByIndex instead
    await this.request(`/channels/${channelId}/keys/${encodeURIComponent(apiKey)}/top`, {
      method: 'POST'
    })
  }

  async moveApiKeyToTopByIndex(channelId: number, keyIndex: number): Promise<void> {
    await this.request(`/channels/${channelId}/keys/index/${keyIndex}/top`, {
      method: 'POST'
    })
  }

  async moveApiKeyToBottom(channelId: number, apiKey: string): Promise<void> {
    // Deprecated: Use moveApiKeyToBottomByIndex instead
    await this.request(`/channels/${channelId}/keys/${encodeURIComponent(apiKey)}/bottom`, {
      method: 'POST'
    })
  }

  async moveApiKeyToBottomByIndex(channelId: number, keyIndex: number): Promise<void> {
    await this.request(`/channels/${channelId}/keys/index/${keyIndex}/bottom`, {
      method: 'POST'
    })
  }

  async moveResponsesApiKeyToTop(channelId: number, apiKey: string): Promise<void> {
    // Deprecated: Use moveResponsesApiKeyToTopByIndex instead
    await this.request(`/responses/channels/${channelId}/keys/${encodeURIComponent(apiKey)}/top`, {
      method: 'POST'
    })
  }

  async moveResponsesApiKeyToTopByIndex(channelId: number, keyIndex: number): Promise<void> {
    await this.request(`/responses/channels/${channelId}/keys/index/${keyIndex}/top`, {
      method: 'POST'
    })
  }

  async moveResponsesApiKeyToBottom(channelId: number, apiKey: string): Promise<void> {
    // Deprecated: Use moveResponsesApiKeyToBottomByIndex instead
    await this.request(`/responses/channels/${channelId}/keys/${encodeURIComponent(apiKey)}/bottom`, {
      method: 'POST'
    })
  }

  async moveResponsesApiKeyToBottomByIndex(channelId: number, keyIndex: number): Promise<void> {
    await this.request(`/responses/channels/${channelId}/keys/index/${keyIndex}/bottom`, {
      method: 'POST'
    })
  }

  async reorderChannels(order: number[]): Promise<void> {
    await this.request(
      '/channels/reorder',
      {
        method: 'POST',
        headers: mutationHeaders(this.channelMutationOptions('messages')),
        body: JSON.stringify({ order })
      },
      'messages'
    )
  }

  async setChannelStatus(channelId: number, status: ChannelStatus): Promise<void> {
    await this.request(`/channels/${channelId}/status`, {
      method: 'PATCH',
      body: JSON.stringify({ status })
    })
  }

  async resumeChannel(channelId: number): Promise<void> {
    await this.request(`/channels/${channelId}/resume`, {
      method: 'POST'
    })
  }

  async getChannelMetrics(): Promise<ChannelMetrics[]> {
    return normalizeChannelMetricsResponse(await this.request('/channels/metrics'))
  }

  async getSchedulerStats(type?: 'messages' | 'responses' | 'gemini' | 'chat'): Promise<{
    multiChannelMode: boolean
    activeChannelCount: number
    traceAffinityCount: number
    traceAffinityTTL: string
    failureThreshold: number
    windowSize: number
    modelCooldowns?: ModelCooldownEntry[]
    modelMismatchCooldownSeconds?: number
  }> {
    let query = ''
    if (type === 'responses') query = '?type=responses'
    else if (type === 'gemini') query = '?type=gemini'
    else if (type === 'chat') query = '?type=chat'
    return this.request(`/channels/scheduler/stats${query}`)
  }

  // Live slot usage of every channel with a concurrency limit, across all pools (admin only)
  async getChannelConcurrency(): Promise<{ channels: ChannelConcurrencyEntry[] }> {
    return this.request('/channels/concurrency')
  }

  // Upstream sessions that passed a model degrade check, for channels with detection (admin only)
  async getCheckedSessions(): Promise<{ channels: CheckedSessionsChannel[] }> {
    return this.request('/responses/checked-sessions')
  }

  // Resumes channels held back by a substituted-model cooldown. No channel clears every
  // one; a model requires the channel it belongs to.
  async clearModelCooldown(channelId?: string, model?: string): Promise<{ cleared: number }> {
    const params = new URLSearchParams()
    if (channelId) params.set('channelId', channelId)
    if (model) params.set('model', model)
    const query = params.toString()
    return this.request(`/channels/scheduler/model-cooldowns${query ? `?${query}` : ''}`, { method: 'DELETE' })
  }

  async reorderResponsesChannels(order: number[]): Promise<void> {
    await this.request(
      '/responses/channels/reorder',
      {
        method: 'POST',
        headers: mutationHeaders(this.channelMutationOptions('responses')),
        body: JSON.stringify({ order })
      },
      'responses'
    )
  }

  async setResponsesChannelStatus(channelId: number, status: ChannelStatus): Promise<void> {
    await this.request(`/responses/channels/${channelId}/status`, {
      method: 'PATCH',
      body: JSON.stringify({ status })
    })
  }

  async resumeResponsesChannel(channelId: number): Promise<void> {
    await this.request(`/responses/channels/${channelId}/resume`, {
      method: 'POST'
    })
  }

  async getResponsesChannelMetrics(): Promise<ChannelMetrics[]> {
    return normalizeChannelMetricsResponse(await this.request('/responses/channels/metrics'))
  }

  async getResponsesChannelOAuthStatus(channelId: number): Promise<OAuthStatusResponse> {
    return this.request(`/responses/channels/${channelId}/oauth/status`)
  }

  async getResponsesChannelOAuthStatusByStableId(channelId: string): Promise<OAuthStatusResponse> {
    return this.request(`/responses/channels/by-id/${encodeURIComponent(channelId)}/oauth/status`)
  }

  async refreshResponsesChannelOAuthQuota(channelId: number): Promise<OAuthStatusResponse> {
    return this.request(`/responses/channels/${channelId}/oauth/quota/refresh`, {
      method: 'POST'
    })
  }

  async refreshResponsesChannelOAuthQuotaByStableId(channelId: string): Promise<OAuthStatusResponse> {
    return this.request(`/responses/channels/by-id/${encodeURIComponent(channelId)}/oauth/quota/refresh`, {
      method: 'POST'
    })
  }

  async resetResponsesChannelOAuthQuotaCredit(channelId: number): Promise<OAuthResetCreditResponse> {
    return this.request(`/responses/channels/${channelId}/oauth/quota/reset-credit`, {
      method: 'POST'
    })
  }

  async resetResponsesChannelOAuthQuotaCreditByStableId(channelId: string): Promise<OAuthResetCreditResponse> {
    return this.request(`/responses/channels/by-id/${encodeURIComponent(channelId)}/oauth/quota/reset-credit`, {
      method: 'POST'
    })
  }

  async setChannelPromotion(channelId: number, durationSeconds: number): Promise<void> {
    await this.request(
      `/channels/${channelId}/promotion`,
      {
        method: 'POST',
        headers: mutationHeaders(this.channelMutationOptions('messages')),
        body: JSON.stringify({ duration: durationSeconds })
      },
      'messages'
    )
  }

  async setResponsesChannelPromotion(channelId: number, durationSeconds: number): Promise<void> {
    await this.request(
      `/responses/channels/${channelId}/promotion`,
      {
        method: 'POST',
        headers: mutationHeaders(this.channelMutationOptions('responses')),
        body: JSON.stringify({ duration: durationSeconds })
      },
      'responses'
    )
  }

  async getGeminiChannels(): Promise<ChannelsResponse> {
    return this.request('/gemini/channels', {}, 'gemini')
  }

  async addGeminiChannel(
    channel: Omit<Channel, 'index' | 'latency' | 'status'>,
    options?: ChannelMutationOptions
  ): Promise<ChannelMutationResponse> {
    return this.request(
      '/gemini/channels',
      {
        method: 'POST',
        headers: mutationHeaders(this.channelMutationOptions('gemini', options)),
        body: JSON.stringify(channel)
      },
      'gemini'
    )
  }

  async updateGeminiChannel(
    channelRef: ChannelRef,
    channel: Partial<Channel>,
    options?: ChannelMutationOptions
  ): Promise<ChannelMutationResponse> {
    return this.request(
      `/gemini/channels/${channelRefPath(channelRef)}`,
      {
        method: 'PUT',
        headers: mutationHeaders(this.channelMutationOptions('gemini', options)),
        body: JSON.stringify(channel)
      },
      'gemini'
    )
  }

  async deleteGeminiChannel(
    channelRef: ChannelRef,
    options?: ChannelMutationOptions
  ): Promise<ChannelMutationResponse> {
    return this.request(
      `/gemini/channels/${channelRefPath(channelRef)}`,
      {
        method: 'DELETE',
        headers: mutationHeaders(this.channelMutationOptions('gemini', options))
      },
      'gemini'
    )
  }

  async addGeminiApiKey(channelId: number, apiKey: string): Promise<void> {
    await this.request(`/gemini/channels/${channelId}/keys`, {
      method: 'POST',
      body: JSON.stringify({ apiKey })
    })
  }

  async removeGeminiApiKeyByIndex(channelId: number, keyIndex: number): Promise<void> {
    await this.request(`/gemini/channels/${channelId}/keys/index/${keyIndex}`, {
      method: 'DELETE'
    })
  }

  async reorderGeminiChannels(order: number[]): Promise<void> {
    await this.request(
      '/gemini/channels/reorder',
      {
        method: 'POST',
        headers: mutationHeaders(this.channelMutationOptions('gemini')),
        body: JSON.stringify({ order })
      },
      'gemini'
    )
  }

  async setGeminiChannelStatus(channelId: number, status: ChannelStatus): Promise<void> {
    await this.request(`/gemini/channels/${channelId}/status`, {
      method: 'PATCH',
      body: JSON.stringify({ status })
    })
  }

  async getGeminiChannelMetrics(): Promise<ChannelMetrics[]> {
    return normalizeChannelMetricsResponse(await this.request('/gemini/channels/metrics'))
  }

  async getChatChannels(): Promise<ChannelsResponse> {
    return this.request('/chat/channels', {}, 'chat')
  }

  async addChatChannel(
    channel: Omit<Channel, 'index' | 'latency' | 'status'>,
    options?: ChannelMutationOptions
  ): Promise<ChannelMutationResponse> {
    return this.request(
      '/chat/channels',
      {
        method: 'POST',
        headers: mutationHeaders(this.channelMutationOptions('chat', options)),
        body: JSON.stringify(channel)
      },
      'chat'
    )
  }

  async updateChatChannel(
    channelRef: ChannelRef,
    channel: Partial<Channel>,
    options?: ChannelMutationOptions
  ): Promise<ChannelMutationResponse> {
    return this.request(
      `/chat/channels/${channelRefPath(channelRef)}`,
      {
        method: 'PUT',
        headers: mutationHeaders(this.channelMutationOptions('chat', options)),
        body: JSON.stringify(channel)
      },
      'chat'
    )
  }

  async deleteChatChannel(channelRef: ChannelRef, options?: ChannelMutationOptions): Promise<ChannelMutationResponse> {
    return this.request(
      `/chat/channels/${channelRefPath(channelRef)}`,
      {
        method: 'DELETE',
        headers: mutationHeaders(this.channelMutationOptions('chat', options))
      },
      'chat'
    )
  }

  async addChatApiKey(channelId: number, apiKey: string): Promise<void> {
    await this.request(`/chat/channels/${channelId}/keys`, {
      method: 'POST',
      body: JSON.stringify({ apiKey })
    })
  }

  async removeChatApiKeyByIndex(channelId: number, keyIndex: number): Promise<void> {
    await this.request(`/chat/channels/${channelId}/keys/index/${keyIndex}`, {
      method: 'DELETE'
    })
  }

  async reorderChatChannels(order: number[]): Promise<void> {
    await this.request(
      '/chat/channels/reorder',
      {
        method: 'POST',
        headers: mutationHeaders(this.channelMutationOptions('chat')),
        body: JSON.stringify({ order })
      },
      'chat'
    )
  }

  async setChatChannelStatus(channelId: number, status: ChannelStatus): Promise<void> {
    await this.request(`/chat/channels/${channelId}/status`, {
      method: 'PATCH',
      body: JSON.stringify({ status })
    })
  }

  async getChatChannelMetrics(): Promise<ChannelMetrics[]> {
    return normalizeChannelMetricsResponse(await this.request('/chat/channels/metrics'))
  }

  async updateChatLoadBalance(strategy: string): Promise<void> {
    await this.request('/chat/loadbalance', {
      method: 'PUT',
      body: JSON.stringify({ strategy })
    })
  }

  async getRequestLogs(filter?: RequestLogFilter): Promise<RequestLogListResponse> {
    const params = new URLSearchParams()
    if (filter?.provider) params.set('provider', filter.provider)
    if (filter?.channel) params.set('channel', filter.channel)
    if (filter?.model) params.set('model', filter.model)
    if (filter?.endpoint) params.set('endpoint', filter.endpoint)
    if (filter?.clientId) params.set('clientId', filter.clientId)
    if (filter?.sessionId) params.set('sessionId', filter.sessionId)
    if (filter?.httpStatus) params.set('httpStatus', String(filter.httpStatus))
    if (filter?.limit) params.set('limit', String(filter.limit))
    if (filter?.offset) params.set('offset', String(filter.offset))
    if (filter?.from) params.set('from', filter.from)
    if (filter?.to) params.set('to', filter.to)
    if (filter?.scope && this.currentUser?.role === 'admin') params.set('scope', filter.scope)
    const query = params.toString() ? `?${params.toString()}` : ''
    return this.request(`/logs${query}`)
  }

  async getRequestLogStats(filter?: {
    from?: string
    to?: string
    clientId?: string
    sessionId?: string
    scope?: PortalDataScope
  }): Promise<RequestLogStats> {
    const params = new URLSearchParams()
    if (filter?.from) params.set('from', filter.from)
    if (filter?.to) params.set('to', filter.to)
    if (filter?.clientId) params.set('clientId', filter.clientId)
    if (filter?.sessionId) params.set('sessionId', filter.sessionId)
    if (filter?.scope && this.currentUser?.role === 'admin') params.set('scope', filter.scope)
    const query = params.toString() ? `?${params.toString()}` : ''
    return this.request(`/logs/stats${query}`)
  }

  async getActiveSessions(threshold?: string, scope?: PortalDataScope): Promise<ActiveSession[]> {
    const params = new URLSearchParams()
    if (threshold) params.set('threshold', threshold)
    if (scope && this.currentUser?.role === 'admin') params.set('scope', scope)
    const query = params.toString() ? `?${params.toString()}` : ''
    return this.request(`/logs/sessions/active${query}`)
  }

  async clearRequestLogs(): Promise<{ message: string }> {
    return this.request('/logs', { method: 'DELETE' })
  }

  async cleanupRequestLogs(days: number): Promise<{ message: string; deletedCount: number; retentionDays: number }> {
    return this.request(`/logs/cleanup?days=${days}`, { method: 'POST' })
  }

  async getUserAliases(): Promise<Record<string, string>> {
    return this.request('/aliases')
  }

  async setUserAlias(userId: string, alias: string): Promise<{ message: string }> {
    return this.request(`/aliases/${encodeURIComponent(userId)}`, {
      method: 'PUT',
      body: JSON.stringify({ alias })
    })
  }

  async deleteUserAlias(userId: string): Promise<{ message: string }> {
    return this.request(`/aliases/${encodeURIComponent(userId)}`, {
      method: 'DELETE'
    })
  }

  async importUserAliases(aliases: Record<string, string>): Promise<{ message: string; imported: number }> {
    return this.request('/aliases/import', {
      method: 'POST',
      body: JSON.stringify(aliases)
    })
  }

  // Readable by any portal session, unlike the admin-only /pricing routes.
  async getModelCatalog(): Promise<ModelCatalogResponse> {
    return this.request('/models/catalog')
  }

  async getPricing(): Promise<PricingConfig> {
    return this.request('/pricing')
  }

  async refreshPricing(): Promise<{ added: number; updated: number; skipped: number; config: PricingConfig }> {
    return this.request('/pricing/refresh', { method: 'POST' })
  }

  async setPricingModelPolicy(priceByRequestModel: boolean): Promise<{ message: string }> {
    return this.request('/pricing/model-policy', {
      method: 'PUT',
      body: JSON.stringify({ priceByRequestModel })
    })
  }

  async setBaseRateOnly(model: string, baseRateOnly: boolean): Promise<{ message: string }> {
    return this.request('/pricing/base-rate-only', {
      method: 'PUT',
      body: JSON.stringify({ model, baseRateOnly })
    })
  }

  async updatePricing(config: PricingConfig): Promise<{ message: string; config: PricingConfig }> {
    return this.request('/pricing', {
      method: 'PUT',
      body: JSON.stringify(config)
    })
  }

  async setModelPricing(
    model: string,
    pricing: ModelPricing
  ): Promise<{ message: string; model: string; pricing: ModelPricing }> {
    return this.request(`/pricing/models`, {
      method: 'PUT',
      body: JSON.stringify({ model, ...pricing })
    })
  }

  async deleteModelPricing(model: string): Promise<{ message: string; model: string }> {
    return this.request(`/pricing/models`, {
      method: 'DELETE',
      body: JSON.stringify({ model })
    })
  }

  async resetPricingToDefault(): Promise<{ message: string; config: PricingConfig }> {
    return this.request('/pricing/reset', {
      method: 'POST'
    })
  }

  async getModelAliases(): Promise<AliasesConfig> {
    return this.request('/model-aliases')
  }

  async updateModelAliases(config: AliasesConfig): Promise<{ message: string; config: AliasesConfig }> {
    return this.request('/model-aliases', {
      method: 'PUT',
      body: JSON.stringify(config)
    })
  }

  async resetModelAliasesToDefault(): Promise<{ message: string; config: AliasesConfig }> {
    return this.request('/model-aliases/reset', {
      method: 'POST'
    })
  }

  async getRateLimitConfig(): Promise<RateLimitConfig> {
    return this.request('/ratelimit')
  }

  async updateRateLimitConfig(config: RateLimitConfig): Promise<{ message: string; config: RateLimitConfig }> {
    return this.request('/ratelimit', {
      method: 'PUT',
      body: JSON.stringify(config)
    })
  }

  async resetRateLimitConfig(): Promise<{ message: string; config: RateLimitConfig }> {
    return this.request('/ratelimit/reset', {
      method: 'POST'
    })
  }

  async getDebugLogConfig(): Promise<DebugLogConfig> {
    return this.request('/config/debug-log')
  }

  async updateDebugLogConfig(config: DebugLogConfigUpdate): Promise<DebugLogConfig> {
    return this.request('/config/debug-log', {
      method: 'PUT',
      body: JSON.stringify(config)
    })
  }

  async getUserAgentConfig(): Promise<UserAgentConfig> {
    return this.request('/config/user-agent')
  }

  async updateUserAgentConfig(config: Partial<UserAgentConfig>): Promise<UserAgentConfig> {
    return this.request('/config/user-agent', {
      method: 'PUT',
      body: JSON.stringify(config)
    })
  }

  // ============== Outbound Header Policy API ==============

  async getOutboundHeaderPolicyConfig(): Promise<OutboundHeaderPolicyConfig> {
    return this.request('/config/outbound-header-policy')
  }

  async updateOutboundHeaderPolicyConfig(
    config: Partial<OutboundHeaderPolicyConfig>
  ): Promise<OutboundHeaderPolicyConfig> {
    return this.request('/config/outbound-header-policy', {
      method: 'PUT',
      body: JSON.stringify(config)
    })
  }

  async getDebugLog(requestId: string): Promise<DebugLogEntry> {
    return this.request(`/logs/${encodeURIComponent(requestId)}/debug`)
  }

  async purgeDebugLogs(): Promise<{ message: string; deleted: number }> {
    return this.request('/logs/debug', { method: 'DELETE' })
  }

  async purgeDebugLogHeaders(): Promise<{ message: string; headersCleared: number; deleted: number }> {
    return this.request('/logs/debug/headers', { method: 'DELETE' })
  }

  async getDebugLogStats(): Promise<{ count: number }> {
    return this.request('/logs/debug/stats')
  }

  async getFailoverConfig(): Promise<FailoverConfig> {
    return this.request('/config/failover')
  }

  async updateFailoverConfig(config: Partial<FailoverConfig>): Promise<FailoverConfig> {
    return this.request('/config/failover', {
      method: 'PUT',
      body: JSON.stringify(config)
    })
  }

  async resetFailoverConfig(): Promise<FailoverConfig> {
    return this.request('/config/failover/reset', { method: 'POST' })
  }

  async createBackup(): Promise<BackupCreateResponse> {
    return this.request('/config/backup', {
      method: 'POST'
    })
  }

  async listBackups(): Promise<BackupListResponse> {
    return this.request('/config/backups')
  }

  async restoreBackup(filename: string): Promise<BackupRestoreResponse> {
    return this.request(`/config/restore/${encodeURIComponent(filename)}`, {
      method: 'POST'
    })
  }

  async deleteBackup(filename: string): Promise<{ message: string; filename: string }> {
    return this.request(`/config/backups/${encodeURIComponent(filename)}`, {
      method: 'DELETE'
    })
  }

  async getVersion(): Promise<{ version: string; buildTime: string; gitCommit: string }> {
    try {
      const data = await this.request('/health/details')
      return data.version || { version: 'unknown', buildTime: 'unknown', gitCommit: 'unknown' }
    } catch {
      return { version: 'unknown', buildTime: 'unknown', gitCommit: 'unknown' }
    }
  }

  async getAPIKeys(filter?: { status?: string; limit?: number; offset?: number }): Promise<APIKeyListResponse> {
    const params = new URLSearchParams()
    if (filter?.status) params.set('status', filter.status)
    if (filter?.limit) params.set('limit', String(filter.limit))
    if (filter?.offset) params.set('offset', String(filter.offset))
    const query = params.toString() ? `?${params.toString()}` : ''
    return this.request(`/keys${query}`)
  }

  async createAPIKey(req: CreateAPIKeyRequest): Promise<CreateAPIKeyResponse> {
    return this.request('/keys', {
      method: 'POST',
      body: JSON.stringify(req)
    })
  }

  async getAPIKey(id: number): Promise<APIKey> {
    return this.request(`/keys/${id}`)
  }

  async updateAPIKey(id: number, req: UpdateAPIKeyRequest): Promise<APIKey> {
    return this.request(`/keys/${id}`, {
      method: 'PUT',
      body: JSON.stringify(req)
    })
  }

  async deleteAPIKey(id: number): Promise<{ message: string }> {
    return this.request(`/keys/${id}`, {
      method: 'DELETE'
    })
  }

  async rotateAPIKey(id: number): Promise<CreateAPIKeyResponse> {
    return this.request(`/keys/${id}/rotate`, {
      method: 'POST'
    })
  }

  async enableAPIKey(id: number): Promise<{ message: string }> {
    return this.request(`/keys/${id}/enable`, {
      method: 'POST'
    })
  }

  async disableAPIKey(id: number): Promise<{ message: string }> {
    return this.request(`/keys/${id}/disable`, {
      method: 'POST'
    })
  }

  async revokeAPIKey(id: number): Promise<{ message: string }> {
    return this.request(`/keys/${id}/revoke`, {
      method: 'POST'
    })
  }

  // ============== Stats History API (for Charts) ==============

  // Get the URL for SSE log stream (used by useLogStream composable)
  getLogStreamURL(scope?: PortalDataScope): string {
    const streamScope = this.currentUser?.role === 'admin' ? scope || 'all' : undefined
    return buildLogStreamURL({
      apiBase: API_BASE,
      locationProtocol: window.location.protocol === 'https:' ? 'https:' : 'http:',
      locationHost: window.location.host,
      scope: streamScope
    })
  }

  async getReportStats(from: string, to: string, endpoint?: string, scope?: PortalDataScope): Promise<RequestLogStats> {
    const params = new URLSearchParams()
    params.set('from', from)
    params.set('to', to)
    if (endpoint) params.set('endpoint', endpoint)
    if (scope && this.currentUser?.role === 'admin') params.set('scope', scope)
    return this.request(`/logs/stats?${params.toString()}`)
  }

  async getReportDailyStats(
    from: string,
    to: string,
    endpoint?: string,
    scope?: PortalDataScope
  ): Promise<DailyStatsResponse> {
    const params = new URLSearchParams()
    params.set('from', from)
    params.set('to', to)
    if (endpoint) params.set('endpoint', endpoint)
    if (scope && this.currentUser?.role === 'admin') params.set('scope', scope)
    return this.request(`/logs/stats/daily?${params.toString()}`)
  }

  async getStatsHistory(
    duration: Duration = '1h',
    endpoint?: string,
    from?: string,
    to?: string,
    scope?: PortalDataScope
  ): Promise<StatsHistoryResponse> {
    const params = new URLSearchParams()
    params.set('duration', duration)
    if (endpoint) params.set('endpoint', endpoint)
    if (from) params.set('from', from)
    if (to) params.set('to', to)
    if (scope && this.currentUser?.role === 'admin') params.set('scope', scope)
    return this.request(`/logs/stats/history?${params.toString()}`)
  }

  async getProviderStatsHistory(
    duration: Duration = '1h',
    endpoint?: string,
    from?: string,
    to?: string,
    scope?: PortalDataScope
  ): Promise<ProviderStatsHistoryResponse> {
    const params = new URLSearchParams()
    params.set('duration', duration)
    if (endpoint) params.set('endpoint', endpoint)
    if (from) params.set('from', from)
    if (to) params.set('to', to)
    if (scope && this.currentUser?.role === 'admin') params.set('scope', scope)
    return this.request(`/logs/providers/stats/history?${params.toString()}`)
  }

  async getChannelStatsHistory(
    channelId: number,
    duration: Duration = '1h',
    endpoint?: string
  ): Promise<ChannelStatsHistoryResponse> {
    const params = new URLSearchParams()
    params.set('duration', duration)
    if (endpoint) params.set('endpoint', endpoint)
    return this.request(`/logs/channels/${channelId}/stats/history?${params.toString()}`)
  }

  async getAllChannelUsageQuotas(): Promise<Record<number, ChannelUsageStatus>> {
    return this.request('/channels/usage')
  }

  async getChannelUsageQuota(channelId: number): Promise<ChannelUsageStatus> {
    return this.request(`/channels/${channelId}/usage`)
  }

  async resetChannelUsageQuota(channelId: number): Promise<{ success: boolean; usage: ChannelUsageStatus }> {
    return this.request(`/channels/${channelId}/usage/reset`, {
      method: 'POST'
    })
  }

  async getAllResponsesChannelUsageQuotas(): Promise<Record<number, ChannelUsageStatus>> {
    return this.request('/responses/channels/usage')
  }

  async getResponsesChannelUsageQuota(channelId: number): Promise<ChannelUsageStatus> {
    return this.request(`/responses/channels/${channelId}/usage`)
  }

  async resetResponsesChannelUsageQuota(channelId: number): Promise<{ success: boolean; usage: ChannelUsageStatus }> {
    return this.request(`/responses/channels/${channelId}/usage/reset`, {
      method: 'POST'
    })
  }

  async getAllGeminiChannelUsageQuotas(): Promise<Record<number, ChannelUsageStatus>> {
    return this.request('/gemini/channels/usage')
  }

  async getGeminiChannelUsageQuota(channelId: number): Promise<ChannelUsageStatus> {
    return this.request(`/gemini/channels/${channelId}/usage`)
  }

  async resetGeminiChannelUsageQuota(channelId: number): Promise<{ success: boolean; usage: ChannelUsageStatus }> {
    return this.request(`/gemini/channels/${channelId}/usage/reset`, {
      method: 'POST'
    })
  }

  // ============== Forward Proxy API ==============

  // Get forward proxy configuration
  async getForwardProxyConfig(): Promise<ForwardProxyConfig> {
    return this.request('/forward-proxy/config')
  }

  // Update forward proxy configuration
  async updateForwardProxyConfig(config: Partial<ForwardProxyConfig>): Promise<ForwardProxyConfig> {
    return this.request('/forward-proxy/config', {
      method: 'PUT',
      body: JSON.stringify(config)
    })
  }

  // Download CA certificate (returns blob URL for download)
  async downloadForwardProxyCACert(): Promise<Blob> {
    const baseUrl = API_BASE
    const headers: Record<string, string> = { Accept: 'application/x-pem-file' }
    if (this.apiKey) {
      headers['x-api-key'] = this.apiKey
    }
    const response = await fetch(`${baseUrl}/forward-proxy/ca-cert`, { headers, credentials: 'include' })
    if (!response.ok) {
      const error = await this.responseErrorPayload(response)
      const authReason = this.authInvalidationReason(response.status, error)
      if (authReason) {
        this.notifyAuthInvalidated(authReason)
      }
      throw new ApiError(
        String(error.message || error.error || `Failed to download CA certificate: ${response.statusText}`),
        response.status,
        error
      )
    }
    return response.blob()
  }

  async getForwardProxyDiscovery(): Promise<ForwardProxyDiscoveryResponse> {
    return this.request('/forward-proxy/discovery')
  }

  async clearForwardProxyDiscovery(): Promise<ForwardProxyDiscoveryResponse> {
    return this.request('/forward-proxy/discovery', {
      method: 'DELETE'
    })
  }

  async getForwardProxyCodexUsage(): Promise<ForwardProxyCodexUsageResponse> {
    return this.request('/forward-proxy/codex-usage')
  }

  async setForwardProxySubscriptionAlias(
    provider: 'codex' | 'claude',
    accountId: string,
    alias: string
  ): Promise<{ aliases: Record<string, string> }> {
    return this.request('/forward-proxy/subscription-accounts/alias', {
      method: 'PUT',
      body: JSON.stringify({ provider, accountId, alias })
    })
  }

  async hideForwardProxySubscriptionAccount(
    provider: 'codex' | 'claude',
    accountId: string
  ): Promise<{ hiddenAccounts: Record<string, string> }> {
    return this.request('/forward-proxy/subscription-quota/hide', {
      method: 'POST',
      body: JSON.stringify({ provider, accountId })
    })
  }
}

export interface RequestLog {
  id: string
  status: 'pending' | 'completed' | 'error' | 'timeout'
  initialTime: string
  firstTokenTime?: string
  firstTokenDurationMs?: number
  completeTime: string
  durationMs: number
  type: string
  providerName: string
  model: string
  responseModel?: string
  reasoningEffort?: string // Codex reasoning effort (low/medium/high/xhigh/max/ultra/persistent)
  serviceTier?: string // Effective Responses service tier after proxy rewrite
  serviceTierOverridden?: boolean // Whether the proxy rewrote service_tier
  originalXInitiator?: string
  effectiveXInitiator?: string
  inputTokens: number
  outputTokens: number
  cacheCreationInputTokens: number
  cacheReadInputTokens: number
  totalTokens: number
  price: number
  inputCost?: number
  outputCost?: number
  cacheCreationCost?: number
  cacheReadCost?: number
  pricedByTargetModel?: boolean // True when cost was calculated using the target (redirected) model's pricing
  httpStatus: number
  stream: boolean
  transport?: string
  channelId: number
  subscriptionAccountKey?: string
  channelUid?: string
  channelName: string
  endpoint: string
  domain?: string
  clientId?: string
  sessionId?: string
  apiKeyId?: number // API key ID for tracking
  error?: string
  upstreamError?: string
  degradeCheck?: string // Model degrade detection: pass, fail, inconclusive, routed or blocked; older rows also have others
  upstreamAccount?: string // Upstream account that served a checked request (admins only)
  upstreamSession?: string // Session a checked request was sent in; differs from sessionId after a switch (admins only)
  failoverInfo?: string // Failover handling info (e.g., "429:QUOTA_EXHAUSTED > suspended > next channel")
  hasDebugData?: boolean // Whether debug data (headers/body) is available
  hasArchivedDebug?: boolean // Whether debug payload has been moved to Archive PostgreSQL
  createdAt: string
}

export interface RequestLogFilter {
  provider?: string
  channel?: string
  model?: string
  httpStatus?: number
  endpoint?: string
  clientId?: string
  sessionId?: string
  from?: string
  to?: string
  limit?: number
  offset?: number
  scope?: PortalDataScope
}

export interface RequestLogListResponse {
  requests: RequestLog[]
  total: number
  hasMore: boolean
}

export interface GroupStats {
  count: number
  success: number
  failure: number
  inputTokens: number
  outputTokens: number
  cacheCreationInputTokens: number
  cacheReadInputTokens: number
  cost: number
  avgLatencyMs: number
  avgTps: number
  avgTpsSampleCount: number
}

export interface RequestLogStats {
  totalRequests: number
  totalSuccess: number
  totalFailure: number
  totalTokens: {
    inputTokens: number
    outputTokens: number
    cacheCreationInputTokens: number
    cacheReadInputTokens: number
    totalTokens: number
  }
  totalCost: number
  avgLatencyMs: number
  avgTps: number
  avgTpsSampleCount: number
  p95LatencyMs: number
  byProvider: Record<string, GroupStats>
  byModel: Record<string, GroupStats>
  byClient: Record<string, GroupStats>
  bySession: Record<string, GroupStats>
  byApiKey: Record<string, GroupStats>
  timeRange: { from: string; to: string }
}

// Daily stats types for report
export interface DailyStatsDataPoint {
  date: string // YYYY-MM-DD
  requests: number
  success: number
  failure: number
  inputTokens: number
  outputTokens: number
  cacheCreationInputTokens: number
  cacheReadInputTokens: number
  cost: number
  avgDurationMs: number
  avgTps: number
  avgTpsSampleCount: number
}

export interface DailyStatsResponse {
  dataPoints: DailyStatsDataPoint[]
}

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
  checking: boolean
  checkedAgo: number
  nextCheckIn: number // 0: the next request waits for a check
  expiresIn: number // forgotten then, unless a check passes before
}

export interface PriorityPricing {
  inputPrice?: number | null
  outputPrice?: number | null
  cacheCreationPrice?: number | null
  cacheReadPrice?: number | null
  longContextTiers?: ContextPriceTier[]
}

export interface ModelPricing {
  priority?: PriorityPricing
  ultrafast?: PriorityPricing
  inputPrice: number
  outputPrice: number
  cacheCreationPrice?: number | null
  cacheReadPrice?: number | null
  description?: string
  exportToModels?: boolean
  longContextTiers?: ContextPriceTier[]
  baseRateOnly?: boolean
}

export interface ContextPriceTier {
  aboveInputTokens: number
  inputPrice?: number
  outputPrice?: number
  cacheCreationPrice?: number
  cacheReadPrice?: number
}

export interface PricingConfig {
  priceByRequestModel?: boolean
  models: Record<string, ModelPricing>
  currency: string
  source?: string
  refreshedAt?: string
}

// One row of the read-only catalog. The effective* prices are what billing
// applies: for a model with no configured cache price they are the derived
// fallbacks, flagged by the *Derived booleans.
export interface ModelCatalogEntry {
  priority?: PriorityPricing
  ultrafast?: PriorityPricing
  id: string
  description?: string
  inputPrice: number
  outputPrice: number
  cacheCreationPrice: number | null
  cacheReadPrice: number | null
  effectiveCacheCreationPrice: number
  effectiveCacheReadPrice: number
  cacheCreationDerived: boolean
  cacheReadDerived: boolean
  exportedToModelsAPI: boolean
  longContextTiers?: ContextPriceTier[]
  baseRateOnly?: boolean
}

// No currency: prices are credits, and one credit is worth one dollar.
export interface ModelCatalogResponse {
  models: ModelCatalogEntry[]
}

export interface ModelAlias {
  value: string
  description?: string
}

export interface AliasesConfig {
  messagesModels: ModelAlias[]
  responsesModels: ModelAlias[]
  geminiModels: ModelAlias[]
}

export interface TokenPriceMultipliers {
  inputMultiplier?: number
  outputMultiplier?: number
  cacheCreationMultiplier?: number
  cacheReadMultiplier?: number
}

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

// Debug Log Entry
export interface DebugLogEntry {
  requestId: string
  requestMethod?: string
  requestPath?: string
  requestHeaders?: Record<string, string>
  requestHeadersRaw?: Record<string, string>
  requestRemovedHeaders?: Record<string, string>
  requestModifiedHeaders?: Record<string, string>
  requestBody: string
  requestBodySize?: number
  responseStatus?: number
  responseHeaders?: Record<string, string>
  responseHeadersRaw?: Record<string, string>
  responseBody: string
  responseBodySize?: number
  createdAt?: string
}

export interface ActiveSession {
  sessionId: string
  type: string // claude, openai, codex, responses
  firstRequestTime: string
  lastRequestTime: string
  count: number
  inputTokens: number
  outputTokens: number
  cacheCreationInputTokens: number
  cacheReadInputTokens: number
  cost: number
}

export type APIKeyStatus = 'active' | 'disabled' | 'revoked'

export interface ModelAssignment {
  pool: 'messages' | 'responses' | 'gemini' | 'chat'
  model: string
  channelId: string
}

export interface APIKey {
  id: number
  name: string
  keyPrefix: string
  description: string
  status: APIKeyStatus
  isAdmin: boolean
  rateLimitRpm: number // Requests per minute (0 = use global)
  ownerUserId?: string
  ownerUsername?: string
  createdAt: string
  updatedAt: string
  lastUsedAt?: string
  // Permission fields (nil/empty = unrestricted)
  allowedEndpoints?: string[] // ["messages"], ["responses"], ["gemini"], ["messages_current_channel"], or any combination
  allowedChannelsMsg?: string[] // stable channel IDs for /v1/messages
  allowedChannelsResp?: string[] // stable channel IDs for /v1/responses
  allowedChannelsGemini?: string[] // stable channel IDs for /v1/gemini (GeminiUpstream)
  allowedChannelsChat?: string[] // stable channel IDs for /v1/chat/completions (ChatUpstream)
  allowedModels?: string[] // glob patterns: ["claude-sonnet-*"]
  modelAssignments?: ModelAssignment[]
}

export interface CreateAPIKeyRequest {
  name: string
  description?: string
  isAdmin: boolean
  rateLimitRpm?: number
  ownerUserId?: string
  // Permission fields (nil/empty = unrestricted)
  allowedEndpoints?: string[]
  allowedChannelsMsg?: string[]
  allowedChannelsResp?: string[]
  allowedChannelsGemini?: string[]
  allowedChannelsChat?: string[]
  allowedModels?: string[]

  modelAssignments?: ModelAssignment[]
}

export interface CreateAPIKeyResponse extends APIKey {
  key: string // Full key, only returned once on creation
}

export interface UpdateAPIKeyRequest {
  name?: string
  description?: string
  rateLimitRpm?: number
  // Permission fields (nil = no change, empty array = clear/unrestrict)
  allowedEndpoints?: string[]
  allowedChannelsMsg?: string[]
  allowedChannelsResp?: string[]
  allowedChannelsGemini?: string[]
  allowedChannelsChat?: string[]
  allowedModels?: string[]

  modelAssignments?: ModelAssignment[]
}

export interface APIKeyListResponse {
  keys: APIKey[]
  total: number
  hasMore: boolean
}

// ============== Stats History Types (for Charts) ==============

export type Duration = '1h' | '6h' | '24h' | 'today' | 'period'

export interface StatsHistoryDataPoint {
  timestamp: string
  requests: number
  success: number
  failure: number
  avgDurationMs: number
  p50DurationMs: number
  p95DurationMs: number
  inputTokens: number
  outputTokens: number
  cacheCreationInputTokens: number
  cacheReadInputTokens: number
  cost: number
}

export interface StatsHistorySummary {
  totalRequests: number
  totalSuccess: number
  totalFailure: number
  totalInputTokens: number
  totalOutputTokens: number
  totalCacheCreationTokens: number
  totalCacheReadTokens: number
  totalCost: number
  avgSuccessRate: number
  avgDurationMs: number
  p50DurationMs: number
  p95DurationMs: number
  duration: string
}

export interface StatsHistoryResponse {
  dataPoints: StatsHistoryDataPoint[]
  summary: StatsHistorySummary
}

export interface ChannelStatsHistoryResponse {
  channelId: number
  channelName: string
  dataPoints: StatsHistoryDataPoint[]
  summary: StatsHistorySummary
}

export interface ProviderStatsHistorySeries {
  provider: string
  baselineCost: number
  dataPoints: StatsHistoryDataPoint[]
  summary: StatsHistorySummary
}

export interface ProviderStatsHistoryResponse {
  providers: ProviderStatsHistorySeries[]
  summary: StatsHistorySummary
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

// One channel/model pair currently routed around after a substituted model.
export interface ModelCooldownEntry {
  channelId: string
  model: string
  until: string
  remainingSeconds: number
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

export const api = new ApiService()
export default api

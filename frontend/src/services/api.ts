import type {
  AuthInvalidatedListener,
  AuthInvalidationReason,
  AuthResponse,
  CreatePortalUserRequest,
  CurrentUser,
  PortalDataScope,
  PortalUser,
  UpdateUserBillingProfileRequest,
  UpdateUserPermissionsRequest,
  UserListResponse
} from './types/account'
import type {
  APIKey,
  APIKeyListResponse,
  CreateAPIKeyRequest,
  CreateAPIKeyResponse,
  UpdateAPIKeyRequest
} from './types/apiKeys'
import type {
  CreditSummary,
  CreditTransactionFilter,
  CreditTransactionListResponse,
  GrantCreditRequest,
  GrantCreditResponse,
  InvoiceAssetKind,
  InvoiceListResponse,
  InvoiceProviderSettings,
  IssueInvoiceResponse,
  UpdateInvoiceProviderSettingsRequest
} from './types/billing'
import type {
  Channel,
  ChannelConcurrencyEntry,
  ChannelMetrics,
  ChannelMutationOptions,
  ChannelMutationResponse,
  ChannelPool,
  ChannelRef,
  ChannelStatus,
  ChannelUsageStatus,
  ChannelsResponse,
  CheckedSessionsChannel,
  CompositeRoutingPreview,
  FullChannelPool,
  ChannelSuspension,
  ModelCooldownEntry,
  QuotaChannelPool,
  RecentCallStat
} from './types/channels'
import type {
  ForwardProxyCodexUsageResponse,
  ForwardProxyConfig,
  ForwardProxyDiscoveryResponse
} from './types/forwardProxy'
import type {
  ChannelStatsHistoryResponse,
  DailyStatsResponse,
  DebugLogEntry,
  Duration,
  ProviderStatsHistoryResponse,
  RequestLogFilter,
  RequestLogListResponse,
  RequestLogStats,
  StatsHistoryResponse
} from './types/logs'
import type { AliasesConfig, ModelCatalogResponse, ModelPricing, PricingConfig } from './types/models'
import type { OAuthResetCreditResponse, OAuthStatusResponse } from './types/oauth'
import type {
  BackupCreateResponse,
  BackupListResponse,
  BackupRestoreResponse,
  DebugLogConfig,
  DebugLogConfigUpdate,
  FailoverConfig,
  OutboundHeaderPolicyConfig,
  RateLimitConfig,
  UserAgentConfig
} from './types/settings'

export type * from './types/account'
export type * from './types/apiKeys'
export type * from './types/billing'
export type * from './types/channels'
export type * from './types/forwardProxy'
export type * from './types/logs'
export type * from './types/models'
export type * from './types/oauth'
export type * from './types/settings'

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

export const isChannelPool = (value: string): value is ChannelPool => Object.keys(POOL_PATHS).includes(value)

export const isFullChannelPool = (pool: ChannelPool): pool is FullChannelPool =>
  pool === 'messages' || pool === 'responses'

const POOL_PATHS: Record<ChannelPool, string> = {
  messages: '',
  responses: '/responses',
  gemini: '/gemini',
  chat: '/chat'
}

const channelsPath = (pool: ChannelPool): string => `${POOL_PATHS[pool]}/channels`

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
  private csrfToken: string | null = null
  private currentUser: CurrentUser | null = null
  private authInvalidatedListeners = new Set<AuthInvalidatedListener>()
  private channelConfigEtags: Partial<Record<ChannelPool, string>> = {}

  private clearPortalAuth() {
    this.csrfToken = null
    this.currentUser = null
  }

  clearAuth() {
    this.clearPortalAuth()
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

  private getChannelMutationOptions(pool: ChannelPool): ChannelMutationOptions | undefined {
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

  private isMutatingRequest(method?: string) {
    const normalized = (method || 'GET').toUpperCase()
    return normalized !== 'GET' && normalized !== 'HEAD' && normalized !== 'OPTIONS'
  }

  private async request(url: string, options: RequestInit = {}, channelPool?: ChannelPool): Promise<any> {
    return (await this.send(url, options, channelPool)).json()
  }

  private async send(url: string, options: RequestInit = {}, channelPool?: ChannelPool): Promise<Response> {
    const isFormData = typeof FormData !== 'undefined' && options.body instanceof FormData
    const headers: Record<string, string> = {
      ...(isFormData ? {} : { 'Content-Type': 'application/json' }),
      ...(options.headers as Record<string, string>)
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

    return response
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

  // ============== Channels, per pool ==============

  async getChannels(pool: ChannelPool): Promise<ChannelsResponse> {
    const response = await this.send(channelsPath(pool), {}, pool)
    return { ...(await response.json()), etag: response.headers.get('ETag') ?? undefined }
  }

  async addChannel(
    pool: ChannelPool,
    channel: Omit<Channel, 'index' | 'latency' | 'status'>
  ): Promise<ChannelMutationResponse> {
    return this.changeChannelConfig(pool, '', 'POST', channel)
  }

  // With `etag` the server refuses the change unless that is the current revision, even if a newer one is known here.
  async updateChannel(
    pool: ChannelPool,
    channelRef: ChannelRef,
    channel: Partial<Channel>,
    etag?: string
  ): Promise<ChannelMutationResponse> {
    return this.changeChannelConfig(pool, `/${channelRefPath(channelRef)}`, 'PUT', channel, etag)
  }

  async deleteChannel(pool: ChannelPool, channelRef: ChannelRef): Promise<ChannelMutationResponse> {
    return this.changeChannelConfig(pool, `/${channelRefPath(channelRef)}`, 'DELETE')
  }

  async reorderChannels(pool: ChannelPool, order: number[]): Promise<void> {
    await this.changeChannelConfig(pool, '/reorder', 'POST', { order })
  }

  async setChannelPromotion(pool: FullChannelPool, channelId: number, durationSeconds: number): Promise<void> {
    await this.changeChannelConfig(pool, `/${channelId}/promotion`, 'POST', { duration: durationSeconds })
  }

  // A change that the server refuses with 409 when the channels changed since they were loaded.
  private changeChannelConfig(pool: ChannelPool, path: string, method: string, body?: unknown, etag?: string) {
    return this.request(
      `${channelsPath(pool)}${path}`,
      {
        method,
        headers: mutationHeaders(etag ? { ifMatch: etag } : this.getChannelMutationOptions(pool)),
        ...(body === undefined ? {} : { body: JSON.stringify(body) })
      },
      pool
    )
  }

  async setChannelStatus(pool: ChannelPool, channelId: number, status: ChannelStatus): Promise<void> {
    await this.request(`${channelsPath(pool)}/${channelId}/status`, {
      method: 'PATCH',
      body: JSON.stringify({ status })
    })
  }

  async resumeChannel(pool: FullChannelPool, channelId: number): Promise<void> {
    await this.request(`${channelsPath(pool)}/${channelId}/resume`, { method: 'POST' })
  }

  async updateLoadBalance(pool: ChannelPool, strategy: string): Promise<void> {
    await this.request(`${POOL_PATHS[pool]}/loadbalance`, {
      method: 'PUT',
      body: JSON.stringify({ strategy })
    })
  }

  async addApiKey(pool: ChannelPool, channelId: number, apiKey: string): Promise<void> {
    await this.request(`${channelsPath(pool)}/${channelId}/keys`, {
      method: 'POST',
      body: JSON.stringify({ apiKey })
    })
  }

  async removeApiKey(pool: ChannelPool, channelId: number, keyIndex: number): Promise<void> {
    await this.request(`${channelsPath(pool)}/${channelId}/keys/index/${keyIndex}`, { method: 'DELETE' })
  }

  async moveApiKey(
    pool: FullChannelPool,
    channelId: number,
    keyIndex: number,
    position: 'top' | 'bottom'
  ): Promise<void> {
    await this.request(`${channelsPath(pool)}/${channelId}/keys/index/${keyIndex}/${position}`, { method: 'POST' })
  }

  // The models the upstream of a channel offers
  async fetchUpstreamModels(
    pool: ChannelPool,
    channelRef: ChannelRef
  ): Promise<{ success: boolean; models?: Array<{ id: string; object?: string; owned_by?: string }>; error?: string }> {
    return this.request(`${channelsPath(pool)}/${channelRefPath(channelRef, '/models')}`)
  }

  async getChannelMetrics(pool: ChannelPool): Promise<ChannelMetrics[]> {
    return normalizeChannelMetricsResponse(await this.request(`${channelsPath(pool)}/metrics`))
  }

  async getAllChannelUsageQuotas(pool: QuotaChannelPool): Promise<Record<number, ChannelUsageStatus>> {
    return this.request(`${channelsPath(pool)}/usage`)
  }

  async resetChannelUsageQuota(
    pool: QuotaChannelPool,
    channelId: number
  ): Promise<{ success: boolean; usage: ChannelUsageStatus }> {
    return this.request(`${channelsPath(pool)}/${channelId}/usage/reset`, { method: 'POST' })
  }

  // Admin-only: previews which rule and channel chain a model would use.
  async testResponsesCompositeMapping(channelIndex: number, model: string): Promise<CompositeRoutingPreview> {
    return this.request(
      `/responses/channels/${channelIndex}/test-mapping?model=${encodeURIComponent(model)}`,
      {},
      'responses'
    )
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

  // Channels of every pool that a failover rule paused for a while (admin only)
  async getChannelSuspensions(): Promise<{ suspensions: ChannelSuspension[] }> {
    return this.request('/channels/suspensions')
  }

  async clearChannelSuspension(pool: ChannelPool, index: number): Promise<{ cleared: boolean }> {
    return this.request(`/channels/suspensions?type=${pool}&index=${index}`, { method: 'DELETE' })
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

  async getRequestLogs(filter?: RequestLogFilter): Promise<RequestLogListResponse> {
    const params = new URLSearchParams()
    if (filter?.provider) params.set('provider', filter.provider)
    if (filter?.channel) params.set('channel', filter.channel)
    if (filter?.model) params.set('model', filter.model)
    if (filter?.endpoint) params.set('endpoint', filter.endpoint)
    if (filter?.clientId) params.set('clientId', filter.clientId)
    if (filter?.sessionId) params.set('sessionId', filter.sessionId)
    if (filter?.search) params.set('search', filter.search)
    if (filter?.view) params.set('view', filter.view)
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

export const api = new ApiService()
export default api

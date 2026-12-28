import type { PortalDataScope } from './account'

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

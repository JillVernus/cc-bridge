import type { GroupStats, RequestLog, RequestLogStats } from '../services/api'
import { resolveProviderGroupKey } from './channelDisplay'

export type SummaryGroupBy = 'model' | 'provider' | 'client' | 'session' | 'apiKey'
export type SummaryGroups = Record<string, GroupStats>
export type SummarySortColumn =
  'name' | 'requests' | 'input' | 'output' | 'avgTps' | 'cacheCreation' | 'cacheHit' | 'cacheHitRate' | 'cost'
export type SortDirection = 'asc' | 'desc'
export type ChangedGroups = Record<SummaryGroupBy, Set<string>>

export const UNKNOWN_GROUP = '<unknown>'

const GROUP_FIELDS = {
  model: 'byModel',
  provider: 'byProvider',
  client: 'byClient',
  session: 'bySession',
  apiKey: 'byApiKey'
} as const
const GROUP_KINDS = Object.keys(GROUP_FIELDS) as SummaryGroupBy[]
export const mapGroupKinds = <T>(valueOf: (kind: SummaryGroupBy) => T) =>
  Object.fromEntries(GROUP_KINDS.map(kind => [kind, valueOf(kind)])) as Record<SummaryGroupBy, T>

const EMPTY_GROUP: GroupStats = {
  count: 0,
  success: 0,
  failure: 0,
  inputTokens: 0,
  outputTokens: 0,
  cacheCreationInputTokens: 0,
  cacheReadInputTokens: 0,
  cost: 0,
  avgLatencyMs: 0,
  avgTps: 0,
  avgTpsSampleCount: 0
}

type TokenCounts = Pick<GroupStats, 'inputTokens' | 'cacheReadInputTokens' | 'cacheCreationInputTokens'>

export const groupsOf = (stats: RequestLogStats | null, groupBy: SummaryGroupBy): SummaryGroups =>
  stats?.[GROUP_FIELDS[groupBy]] ?? {}

// Percentage of the input that was read from the cache. Creation counts as input: creating it often means that it
// expires too early or that the prompts have no stable prefix.
export const cacheHitRate = (data: TokenCounts): number => {
  const total = data.inputTokens + data.cacheReadInputTokens + data.cacheCreationInputTokens
  return total === 0 ? 0 : Math.round((data.cacheReadInputTokens / total) * 100)
}

const SORT_VALUES: Record<Exclude<SummarySortColumn, 'name'>, (data: GroupStats) => number> = {
  requests: data => data.count,
  input: data => data.inputTokens,
  output: data => data.outputTokens,
  avgTps: data => data.avgTps,
  cacheCreation: data => data.cacheCreationInputTokens,
  cacheHit: data => data.cacheReadInputTokens,
  cacheHitRate,
  cost: data => data.cost
}

export const sortGroups = (
  groups: SummaryGroups,
  column: SummarySortColumn,
  direction: SortDirection
): [string, GroupStats][] => {
  const sign = direction === 'asc' ? 1 : -1
  return Object.entries(groups).sort(([keyA, a], [keyB, b]) => {
    const difference = column === 'name' ? keyA.localeCompare(keyB) : SORT_VALUES[column](a) - SORT_VALUES[column](b)
    return sign * difference
  })
}

export const totalOfGroups = (groups: SummaryGroups): GroupStats => {
  const total = { ...EMPTY_GROUP }
  let weightedTps = 0
  for (const data of Object.values(groups)) {
    total.count += data.count
    total.inputTokens += data.inputTokens
    total.outputTokens += data.outputTokens
    total.cacheCreationInputTokens += data.cacheCreationInputTokens
    total.cacheReadInputTokens += data.cacheReadInputTokens
    total.cost += data.cost
    total.avgTpsSampleCount += data.avgTpsSampleCount
    weightedTps += data.avgTps * data.avgTpsSampleCount
  }
  if (total.avgTpsSampleCount > 0) total.avgTps = weightedTps / total.avgTpsSampleCount
  return total
}

const tokenSum = (data: GroupStats) =>
  data.inputTokens + data.outputTokens + data.cacheCreationInputTokens + data.cacheReadInputTokens

export const changedGroups = (before: RequestLogStats | null, after: RequestLogStats): ChangedGroups =>
  mapGroupKinds(kind => {
    const old = groupsOf(before, kind)
    const changed = Object.entries(groupsOf(after, kind)).filter(([name, data]) => {
      const previous = old[name]
      return (
        !previous ||
        previous.count !== data.count ||
        previous.cost !== data.cost ||
        tokenSum(previous) !== tokenSum(data)
      )
    })
    return new Set(changed.map(([name]) => name))
  })

const addToGroup = (group: GroupStats | undefined, request: RequestLog): GroupStats => {
  const next = { ...(group ?? EMPTY_GROUP) }
  next.count++
  next.inputTokens += request.inputTokens
  next.outputTokens += request.outputTokens
  next.cacheCreationInputTokens += request.cacheCreationInputTokens
  next.cacheReadInputTokens += request.cacheReadInputTokens
  next.cost += request.price
  if (request.outputTokens > 0 && request.durationMs > 0) {
    const tps = request.outputTokens / (request.durationMs / 1000)
    next.avgTps = (next.avgTps * next.avgTpsSampleCount + tps) / (next.avgTpsSampleCount + 1)
    next.avgTpsSampleCount++
  }
  return next
}

// The groups a request counts for. They have to match the groups of the backend.
// The backend leaves out attempts that were given up for another one, and requests that are still running.
export const countsInStats = ({ status }: Pick<RequestLog, 'status'>) => status === 'completed' || status === 'error'

const apiKeyGroup = (id?: number | null) => {
  if (id === undefined || id === null) return UNKNOWN_GROUP
  return id === 0 ? 'master' : String(id)
}

// The same names as in the statistics of the backend.
const requestGroups = (request: RequestLog): Record<SummaryGroupBy, string> => ({
  model: request.model || request.responseModel || 'unknown',
  provider: resolveProviderGroupKey(request),
  client: request.clientId?.trim() || UNKNOWN_GROUP,
  session: request.sessionId?.trim() || UNKNOWN_GROUP,
  apiKey: apiKeyGroup(request.apiKeyId)
})

// The statistics with one more finished request, until the backend sends its own.
export const addRequestToStats = (stats: RequestLogStats, request: RequestLog): RequestLogStats => {
  const next: RequestLogStats = {
    ...stats,
    totalRequests: stats.totalRequests + 1,
    totalSuccess: stats.totalSuccess + (request.status === 'completed' ? 1 : 0),
    totalFailure: stats.totalFailure + (request.status === 'error' ? 1 : 0),
    totalCost: stats.totalCost + request.price,
    totalTokens: {
      inputTokens: stats.totalTokens.inputTokens + request.inputTokens,
      outputTokens: stats.totalTokens.outputTokens + request.outputTokens,
      cacheCreationInputTokens: stats.totalTokens.cacheCreationInputTokens + request.cacheCreationInputTokens,
      cacheReadInputTokens: stats.totalTokens.cacheReadInputTokens + request.cacheReadInputTokens,
      totalTokens: stats.totalTokens.totalTokens + request.totalTokens
    }
  }
  for (const [kind, name] of Object.entries(requestGroups(request)) as [SummaryGroupBy, string][]) {
    const groups = groupsOf(stats, kind)
    next[GROUP_FIELDS[kind]] = { ...groups, [name]: addToGroup(groups[name], request) }
  }
  return next
}

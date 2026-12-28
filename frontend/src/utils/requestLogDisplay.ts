// How the values of a request are shown in the log.
import i18n from '../plugins/i18n'
import type { RequestLog } from '../services/api'
import { displaySubscriptionAccount, getForwardProxyDomainAlias } from '../composables/useSubscriptionAccounts'
import { isForwardProxyLogItem, resolveRequestLogChannelDisplayName } from './channelDisplay'
import { stripModelEffortSuffix } from './requestLogModel'
import { formatPeriodTime } from './trafficBars'
import { UNKNOWN_GROUP, type SummaryGroupBy } from './requestLogSummary'
import {
  calculateRequestLogStreamingDurationMs,
  calculateRequestLogTps,
  formatRequestLogDurationCompact,
  formatRequestLogTps
} from './requestLogTps'

const { t } = i18n.global

export interface LogMark {
  icon: string
  color: string
  label: string
}

// Names given to IDs. The API key with ID 0 is the master key.
export interface LogNames {
  clients: Record<string, string>
  apiKeys: Record<string, string>
}

export const formatLogTime = (time: string) =>
  formatPeriodTime(Date.parse(time), { hour: '2-digit', minute: '2-digit', second: '2-digit' })

export const formatTimings = (item: RequestLog) => ({
  firstToken: item.firstTokenTime ? formatRequestLogDurationCompact(item.firstTokenDurationMs ?? 0) : '-',
  duration: formatRequestLogDurationCompact(item.durationMs),
  streaming: formatRequestLogDurationCompact(calculateRequestLogStreamingDurationMs(item)),
  tps: formatRequestLogTps(calculateRequestLogTps(item))
})

// Padded, so that the values of a tooltip line up.
export const formatPaddedDuration = (ms: number) =>
  `${String(ms).slice(0, 7).padStart(7, '\u00A0')}\u00A0ms\u00A0\u00A0`

export const formatRequestPrice = (price: number | undefined) => `$${(price || 0).toFixed(6)}`
export const formatTotalPrice = (price: number) => `$${(price || 0).toFixed(2)}`

export const durationClass = (ms: number) => {
  if (ms <= 5000) return 'duration-success'
  return ms <= 15000 ? 'duration-warning' : 'duration-error'
}

export const shortenId = (value?: string) => {
  if (!value) return '—'
  const id = value.trim()
  return id.length <= 8 ? id : `${id.slice(0, 4)}...${id.slice(-4)}`
}
export const plainUserId = (userId?: string) => (userId ?? '').trim().replace(/^user_/, '')
export const shortenUserId = (userId?: string) => shortenId(plainUserId(userId))

// The name of one group of the summary.
export const groupName = (groupBy: SummaryGroupBy, id: string, { clients, apiKeys }: LogNames) => {
  if (id === UNKNOWN_GROUP) return id
  switch (groupBy) {
    case 'provider':
      return getForwardProxyDomainAlias(id) || displaySubscriptionAccount(id)
    case 'client':
      return clients[id] || shortenUserId(id)
    case 'session':
      return shortenId(id)
    case 'apiKey':
      return apiKeys[id] || id
    default:
      return id
  }
}

const STATUS_COLORS: Record<string, string> = {
  pending: 'warning',
  completed: 'success',
  error: 'error',
  timeout: 'grey',
  failover: 'orange'
}
export const statusColor = (status: string) => STATUS_COLORS[status] ?? 'grey'
export const statusLabel = (item: RequestLog) =>
  item.httpStatus || (item.status in STATUS_COLORS ? t(`requestLog.${item.status}`) : item.status)

// The same rules as in the backend, see LogViewProblems and slowRequestCondition.
export const isProblem = ({ status }: RequestLog) => ['error', 'timeout', 'failover', 'retry_wait'].includes(status)
export const isSlowStart = (item: RequestLog) => item.status !== 'pending' && (item.firstTokenDurationMs ?? 0) > 5000
export const isSlowInTotal = (item: RequestLog) => item.status !== 'pending' && item.durationMs > 30000
export const isSlow = (item: RequestLog) => isSlowStart(item) || isSlowInTotal(item)

// The model that answered, if it is another one than requested.
export const hasModelMapping = (item: RequestLog) => !!item.responseModel && item.responseModel !== item.model
export const displayModel = (item: RequestLog) =>
  stripModelEffortSuffix(item, hasModelMapping(item) ? item.responseModel! : item.model || '')

const EFFORTS = ['low', 'medium', 'high', 'xhigh', 'max', 'ultra', 'persistent']
export const effortLabel = (effort: string) => effort.trim().toLowerCase()
export const effortClass = (effort: string) =>
  EFFORTS.includes(effortLabel(effort)) ? `effort-${effortLabel(effort)}` : 'effort-neutral'

export const isAccelerated = (item: RequestLog) => ['priority', 'fast', 'ultrafast'].includes(item.serviceTier ?? '')
export const speedLabel = (item: RequestLog) =>
  item.serviceTier === 'ultrafast' ? 'Ultrafast' : t('requestLog.fastMode')
export const tierOverrideLabel = (item: RequestLog) =>
  t(item.serviceTier ? 'requestLog.serviceTierOverridden' : 'requestLog.priorityDisabledByProxy')

export const isForwardProxied = (item: RequestLog) => isForwardProxyLogItem(item)

export const xInitiatorMark = (item: RequestLog): LogMark | null => {
  const isValue = (value: string | undefined, expected: string) => value?.trim().toLowerCase() === expected
  if (!isForwardProxied(item) || !isValue(item.originalXInitiator, 'user')) return null
  return isValue(item.effectiveXInitiator, 'agent')
    ? { icon: 'mdi-account-switch-outline', color: 'warning', label: 'user → agent' }
    : { icon: 'mdi-account-outline', color: 'primary', label: 'user' }
}

export const channelDisplayName = (item: RequestLog) =>
  resolveRequestLogChannelDisplayName(item, {
    isForwardProxy: isForwardProxied(item),
    displaySubscriptionAccount,
    getDomainAlias: getForwardProxyDomainAlias
  })
export const legacyProviderName = (item: RequestLog) => {
  const name = item.providerName?.trim()
  return isForwardProxied(item) && name && name !== item.channelName?.trim() ? name : ''
}

const OPENAI_TYPES = ['openai', 'openaiold', 'openai_chat', 'openai-oauth', 'codex', 'responses']
export const providerIcon = (type: string) => {
  if (OPENAI_TYPES.includes(type)) return 'custom:codex'
  if (type === 'claude' || type === 'gemini') return `custom:${type}`
  return type === 'codeium' ? 'mdi-robot-outline' : ''
}

export const transportMark = (item: RequestLog): LogMark | null => {
  switch (item.transport?.trim().toLowerCase()) {
    case 'ws':
    case 'websocket':
      return { icon: 'mdi-lan-connect', color: 'info', label: t('requestLog.transportWebSocket') }
    case 'sse':
      return { icon: 'mdi-broadcast', color: 'success', label: t('requestLog.transportSSE') }
    case 'connect':
      return { icon: 'mdi-connection', color: 'grey', label: t('requestLog.transportConnect') }
    case 'http':
    case 'https':
      return { icon: 'mdi-web', color: 'grey', label: t('requestLog.transportHTTP') }
    default:
      return null
  }
}

export const continueThinkingMark = (item: RequestLog): LogMark | null => {
  const match = item.failoverInfo?.trim().match(/^continue_thinking (hold|folded_return) round (\d*)/)
  if (!match) return null
  const [, role, round] = match
  return role === 'hold'
    ? { icon: 'mdi-pause-circle-outline', color: 'warning', label: t('requestLog.continueThinkingHeld', { round }) }
    : { icon: 'mdi-call-merge', color: 'success', label: t('requestLog.continueThinkingFoldedReturn', { round }) }
}

// Results written by the backend. wrong:<answer>, none and skipped are from versions up to v1.5.168.
export const degradeCheckMark = (item: RequestLog): LogMark | null => {
  const result = item.degradeCheck
  if (!result) return null
  if (result === 'pass') return { icon: 'mdi-shield-check', color: 'success', label: t('requestLog.degradePass') }
  // No icon: every request of a channel with detection has this, and it would look like a check.
  if (result === 'routed') return { icon: '', color: '', label: t('requestLog.degradeRouted') }
  const failed = (label: string) => ({ icon: 'mdi-shield-alert', color: 'error', label })
  if (result === 'fail') return failed(t('requestLog.degradeFail'))
  if (result === 'blocked') return failed(t('requestLog.degradeBlocked'))
  if (result === 'none') return failed(t('requestLog.degradeNoAnswer'))
  if (result.startsWith('wrong:')) {
    return failed(t('requestLog.degradeWrong', { answer: result.slice('wrong:'.length) }))
  }
  const label = t(result === 'skipped' ? 'requestLog.degradeSkipped' : 'requestLog.degradeInconclusive')
  return { icon: 'mdi-shield-outline', color: 'grey', label }
}

export const hasCostBreakdown = (item: RequestLog) =>
  [item.inputCost, item.outputCost, item.cacheCreationCost, item.cacheReadCost].some(cost => (cost ?? 0) > 0)

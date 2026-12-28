import { computed, nextTick, onMounted, ref, shallowRef, watch, type Ref, type UnwrapNestedRefs } from 'vue'
import { api, type PortalDataScope, type RequestLog, type RequestLogStats } from '../services/api'
import { resolveProviderGroupKey, isForwardProxyLogItem } from '../utils/channelDisplay'
import { createdLogRow, updatedLogRow } from '../utils/requestLogEvents'
import { addRequestToStats, changedGroups, countsInStats, mapGroupKinds } from '../utils/requestLogSummary'
import { matchesChannelFilter } from '../utils/subscriptionAccounts'
import type { LogCreatedPayload, LogDebugDataPayload, LogUpdatedPayload, SubscriptionQuotaPayload } from './useLogStream'
import { useLogUpdates } from './useLogUpdates'
import { captureSubscriptionMetadata, receiveForwardProxyConfig } from './useSubscriptionAccounts'

const PAGE_SIZE = 50
const FLASH_MS = 1000

interface UseRequestLogsOptions {
  scope: Ref<PortalDataScope | undefined> // undefined for users who only see their own requests
  range: Ref<{ from: string; to: string }>
  showsNow: Ref<boolean> // whether requests that start now belong to the range
  refreshQuota: () => Promise<void>
  onSubscriptionQuota: (payload: SubscriptionQuotaPayload) => void
  onLogEvent: (kind: 'created' | 'updated', payload: LogCreatedPayload | LogUpdatedPayload) => void
  beforeRowInsert: () => (() => void) | undefined // what it returns runs when the new row is on screen
}

// Marks things that just changed. Every mark lasts equally long, also when others are added in between.
const useFlash = () => {
  const marked = shallowRef(new Set<string>())
  const timers = new Map<string, ReturnType<typeof setTimeout>>()
  const flash = (ids: Iterable<string>) => {
    for (const id of ids) {
      clearTimeout(timers.get(id))
      const end = () => {
        timers.delete(id)
        marked.value = new Set(timers.keys())
      }
      timers.set(id, setTimeout(end, FLASH_MS))
    }
    marked.value = new Set(timers.keys())
  }
  return [marked, flash] as const
}

// The request log: one page of rows and the statistics of the period, kept up to date.
export const useRequestLogs = ({
  scope,
  range,
  showsNow,
  refreshQuota,
  onSubscriptionQuota,
  onLogEvent,
  beforeRowInsert
}: UseRequestLogsOptions) => {
  const logs = ref<RequestLog[]>([])
  const stats = shallowRef<RequestLogStats | null>(null)
  const loading = ref(false)
  const total = ref(0)
  const hasMore = ref(false)
  const offset = ref(0)
  const channelFilter = ref<string | null>(null)
  const [newIds, flashNew] = useFlash()
  const [updatedIds, flashUpdated] = useFlash()
  const groupFlashes = mapGroupKinds(useFlash)
  const updatedGroups = computed(() => mapGroupKinds(kind => groupFlashes[kind][0].value))
  let openedViews = 0

  // Answers for a page, filter or scope that is no longer shown are dropped.
  const trackView = () => {
    const [view, openScope] = [openedViews, scope.value]
    return () => view === openedViews && openScope === scope.value
  }

  const loadForwardProxyConfig = async () => {
    if (!scope.value) return null
    const revision = captureSubscriptionMetadata()
    try {
      return { config: await api.getForwardProxyConfig(), revision }
    } catch {
      return null
    }
  }
  const loadStats = async () => {
    const [nextStats, proxy] = await Promise.all([
      api.getRequestLogStats({ ...range.value, scope: scope.value }),
      loadForwardProxyConfig()
    ])
    return { nextStats, proxy }
  }
  const loadPage = async () => {
    const channel = channelFilter.value ?? undefined
    const [page, answer] = await Promise.all([
      api.getRequestLogs({ limit: PAGE_SIZE, offset: offset.value, ...range.value, scope: scope.value, channel }),
      loadStats(),
      refreshQuota()
    ])
    return { page, ...answer }
  }

  const applyStats = ({ nextStats, proxy }: Awaited<ReturnType<typeof loadStats>>) => {
    stats.value = nextStats
    if (proxy) receiveForwardProxyConfig(proxy.config, proxy.revision)
  }
  const applyPage = ({ page, ...answer }: Awaited<ReturnType<typeof loadPage>>) => {
    logs.value = page.requests || []
    total.value = page.total
    hasMore.value = page.hasMore
    applyStats(answer)
  }

  const flashChangedGroups = (nextStats: RequestLogStats) => {
    const changed = changedGroups(stats.value, nextStats)
    mapGroupKinds(kind => groupFlashes[kind][1](changed[kind]))
  }
  const flashChangedRows = (rows: RequestLog[]) => {
    const shown = new Map(logs.value.map(row => [row.id, row]))
    const added = rows.filter(row => !shown.has(row.id))
    const changed = rows.filter(row => shown.has(row.id) && shown.get(row.id)?.status !== row.status)
    flashNew(added.map(row => row.id))
    flashUpdated(changed.map(row => row.id))
  }

  const refresh = async () => {
    const isCurrent = trackView()
    loading.value = true
    try {
      const answer = await loadPage()
      if (isCurrent()) applyPage(answer)
    } catch (error) {
      if (isCurrent()) console.error('Failed to load logs:', error)
    } finally {
      if (isCurrent()) loading.value = false
    }
  }

  // Without a loading indicator. While live, the events already marked what changed.
  const sync = async () => {
    const isCurrent = trackView()
    try {
      const answer = await loadPage()
      if (!isCurrent()) return
      if (!updates.isLive.value) {
        flashChangedRows(answer.page.requests || [])
        flashChangedGroups(answer.nextStats)
      }
      applyPage(answer)
    } catch (error) {
      console.error('Failed to refresh logs:', error)
    }
  }
  const syncStats = async () => {
    const isCurrent = trackView()
    try {
      const answer = await loadStats()
      if (!isCurrent()) return
      flashChangedGroups(answer.nextStats)
      applyStats(answer)
    } catch (error) {
      console.warn('Failed to refresh stats:', error)
    }
  }

  // Later pages and past periods stay as they were loaded. Only the rows on them change.
  const takesNewRows = () => showsNow.value && offset.value === 0

  const onLogCreated = (payload: LogCreatedPayload) => {
    onLogEvent('created', payload)
    const row = createdLogRow(payload)
    if (!takesNewRows() || !matchesChannelFilter(row, channelFilter.value)) return
    if (logs.value.some(log => log.id === row.id)) return
    total.value++
    hasMore.value = total.value > PAGE_SIZE
    const afterInsert = beforeRowInsert()
    logs.value = [row, ...logs.value.slice(0, PAGE_SIZE - 1)]
    if (afterInsert) nextTick(afterInsert)
    flashNew([row.id])
  }

  const replaceRow = (row: RequestLog) => {
    logs.value = logs.value.map(log => (log.id === row.id ? row : log))
  }

  const onLogUpdated = (payload: LogUpdatedPayload) => {
    onLogEvent('updated', payload)
    const before = logs.value.find(log => log.id === payload.id)
    if (!before) {
      // Claude's organization arrives after creation, so a row can match the filter only now.
      if (takesNewRows() && channelFilter.value && matchesChannelFilter(payload, channelFilter.value)) refresh()
      return
    }
    const row = updatedLogRow(before, payload)
    replaceRow(row)
    flashUpdated([row.id])
    if (!countsInStats(before) && countsInStats(row) && stats.value) {
      const nextStats = addRequestToStats(stats.value, row)
      flashChangedGroups(nextStats)
      stats.value = nextStats
    }
  }

  const onLogDebugData = ({ id, hasDebugData }: LogDebugDataPayload) => {
    const row = logs.value.find(log => log.id === id)
    if (row) replaceRow({ ...row, hasDebugData })
  }

  const openPage = (newOffset: number) => {
    openedViews++
    offset.value = newOffset
    return refresh()
  }

  onMounted(refresh)
  watch(scope, current => {
    if (!current) channelFilter.value = null // only admins see channels
    openPage(0)
  })

  const updates = useLogUpdates({
    scope,
    sync,
    syncStats,
    onLogCreated,
    onLogUpdated,
    onLogDebugData,
    onSubscriptionQuota
  })

  // The names the channel filter can match.
  const channels = computed(() => {
    const names = Object.keys(stats.value?.byProvider ?? {})
    for (const row of logs.value) {
      if (row.subscriptionAccountKey) names.push(row.subscriptionAccountKey)
      else if (isForwardProxyLogItem(row)) names.push(resolveProviderGroupKey(row))
      else names.push(row.channelName ?? '', row.providerName ?? '')
    }
    const known = new Set(names.map(name => name.trim()).filter(name => name && name !== '<unknown>' && name !== '—'))
    return [...known].sort((a, b) => a.localeCompare(b))
  })

  return {
    ...updates,
    logs,
    stats,
    loading,
    total,
    offset,
    pageSize: PAGE_SIZE,
    hasMore,
    newIds,
    updatedIds,
    updatedGroups,
    channelFilter,
    channels,
    refresh,
    openFirstPage: () => openPage(0),
    previousPage: () => {
      if (offset.value > 0) openPage(Math.max(0, offset.value - PAGE_SIZE))
    },
    nextPage: () => {
      if (hasMore.value) openPage(offset.value + PAGE_SIZE)
    },
    filterByChannel: (channel: string | null) => {
      channelFilter.value = channel
      openPage(0)
    }
  }
}

export type RequestLogs = UnwrapNestedRefs<ReturnType<typeof useRequestLogs>>

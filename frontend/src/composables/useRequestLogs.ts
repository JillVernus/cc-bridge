import {
  computed,
  nextTick,
  onMounted,
  onUnmounted,
  readonly,
  ref,
  shallowRef,
  watch,
  type Ref,
  type UnwrapNestedRefs
} from 'vue'
import {
  api,
  type LogView,
  type PortalDataScope,
  type RequestLog,
  type RequestLogListResponse,
  type RequestLogStats
} from '../services/api'
import { resolveProviderGroupKey, isForwardProxyLogItem } from '../utils/channelDisplay'
import { isProblem, isSlow } from '../utils/requestLogDisplay'
import { createdLogRow, updatedLogRow } from '../utils/requestLogEvents'
import { addRequestToStats, changedGroups, countsInStats, mapGroupKinds } from '../utils/requestLogSummary'
import { matchesChannelFilter } from '../utils/subscriptionAccounts'
import type {
  LogCreatedPayload,
  LogDebugDataPayload,
  LogUpdatedPayload,
  SubscriptionQuotaPayload
} from './useLogStream'
import { useLogUpdates } from './useLogUpdates'
import { captureSubscriptionMetadata, receiveForwardProxyConfig } from './useSubscriptionAccounts'

const PAGE_SIZE = 50
const FLASH_MS = 1000
const RELOAD_DELAY_MS = 1000

// Requests that live events reported as finished since the page was opened.
export interface FinishedRequests {
  requests: number
  failed: number
}

export interface LogFilters {
  channel: string | null
  model: string | null
  search: string
  view: LogView | undefined // undefined does not count the requests of each view
}

interface UseRequestLogsOptions {
  scope: Ref<PortalDataScope | undefined> // undefined for users who only see their own requests
  range: Ref<{ from: string; to: string }>
  showsNow: Ref<boolean> // whether requests that start now belong to the range
  refreshQuota: () => Promise<void>
  onSubscriptionQuota: (payload: SubscriptionQuotaPayload) => void
  onLogEvent: (kind: 'created' | 'updated', payload: LogCreatedPayload | LogUpdatedPayload) => void
  beforeRowInsert?: () => (() => void) | undefined // what it returns runs when the new row is on screen
  withViews?: boolean
  isReading?: Ref<boolean> // new rows wait while this is true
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
  beforeRowInsert,
  withViews = false,
  isReading
}: UseRequestLogsOptions) => {
  const logs = ref<RequestLog[]>([])
  const stats = shallowRef<RequestLogStats | null>(null)
  const loading = ref(false)
  const total = ref(0)
  const hasMore = ref(false)
  const offset = ref(0)
  const waitingRows = ref<RequestLog[]>([]) // newer than the shown ones, see isReading
  const noFilters = (): LogFilters => ({
    channel: null,
    model: null,
    search: '',
    view: withViews ? 'all' : undefined
  })
  const filters = ref(noFilters())
  const hasFailed = ref(false) // to load what is asked for, so the shown rows are not it
  const finished = ref<FinishedRequests>({ requests: 0, failed: 0 })
  const viewCounts = ref<Record<LogView, number> | null>(null)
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
  const loadRows = () => {
    const { channel, model, search, view } = filters.value
    return api.getRequestLogs({
      limit: PAGE_SIZE,
      offset: offset.value,
      ...range.value,
      scope: scope.value,
      channel: channel ?? undefined,
      model: model ?? undefined,
      search: search || undefined,
      view
    })
  }
  const loadPage = async () => {
    const [page, answer] = await Promise.all([loadRows(), loadStats(), refreshQuota()])
    return { page, ...answer }
  }

  // What the live events did to rows while an answer was on its way. The answer may be older than that.
  type RowChanges = Map<string, 'created' | 'updated'>
  const answersOnTheirWay = new Set<RowChanges>()
  const noteChange = (id: string, change: 'created' | 'updated') => {
    for (const changes of answersOnTheirWay) if (changes.get(id) !== 'created') changes.set(id, change)
  }
  const loadAndApply = async <T>(load: () => Promise<T>, apply: (answer: T, changes: RowChanges) => void) => {
    const isCurrent = trackView()
    const changes: RowChanges = new Map()
    answersOnTheirWay.add(changes)
    try {
      const answer = await load()
      if (isCurrent()) apply(answer, changes)
    } finally {
      answersOnTheirWay.delete(changes)
    }
  }

  // Later pages and past periods stay as they were loaded. Only the rows on them change.
  const takesNewRows = () => showsNow.value && offset.value === 0

  const applyStats = ({ nextStats, proxy }: Awaited<ReturnType<typeof loadStats>>) => {
    stats.value = nextStats
    if (proxy) receiveForwardProxyConfig(proxy.config, proxy.revision)
  }
  const applyRows = (page: RequestLogListResponse, changes: RowChanges, mayWait: boolean) => {
    const local = [...waitingRows.value, ...logs.value]
    const answered = page.requests || []
    const missing = local.filter(
      ({ id }) => changes.get(id) === 'created' && takesNewRows() && !answered.some(row => row.id === id)
    )
    const rows = [
      ...missing,
      ...answered.map(row => (changes.has(row.id) && local.find(({ id }) => id === row.id)) || row)
    ]
    total.value = page.total + missing.length
    hasMore.value = page.hasMore || rows.length > PAGE_SIZE
    viewCounts.value = page.views ?? null
    const isOutdated = hasFailed.value // the shown rows belong to what was asked before
    hasFailed.value = false

    if (mayWait && !isOutdated && isReading?.value && takesNewRows() && logs.value.length > 0) {
      const firstShown = rows.findIndex(row => logs.value.some(({ id }) => id === row.id))
      waitingRows.value = firstShown < 0 ? rows : rows.slice(0, firstShown)
      logs.value = logs.value.map(row => rows.find(({ id }) => id === row.id) ?? row)
    } else {
      waitingRows.value = []
      logs.value = rows.slice(0, PAGE_SIZE)
    }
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
      await loadAndApply(loadPage, ({ page, ...answer }, changes) => {
        applyRows(page, changes, false)
        applyStats(answer)
      })
    } catch (error) {
      if (!isCurrent()) return
      console.error('Failed to load logs:', error)
      hasFailed.value = true
    } finally {
      if (isCurrent()) loading.value = false
    }
  }

  // Without a loading indicator. While live, the events already marked what changed.
  const sync = async () => {
    try {
      await loadAndApply(loadPage, ({ page, ...answer }, changes) => {
        if (!updates.isLive.value) {
          flashChangedRows(page.requests || [])
          flashChangedGroups(answer.nextStats)
        }
        applyRows(page, changes, true)
        applyStats(answer)
      })
    } catch (error) {
      console.error('Failed to refresh logs:', error)
    }
  }
  const syncRows = async () => {
    try {
      await loadAndApply(loadRows, (page, changes) => applyRows(page, changes, true))
    } catch (error) {
      console.error('Failed to refresh logs:', error)
    }
  }
  // For events whose effect on the list only the server can tell. At most one request per second.
  let reloadTimer: ReturnType<typeof setTimeout> | undefined
  const syncRowsSoon = () => {
    reloadTimer ??= setTimeout(() => {
      reloadTimer = undefined
      if (document.visibilityState !== 'hidden') syncRows()
    }, RELOAD_DELAY_MS)
  }
  onUnmounted(() => clearTimeout(reloadTimer))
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

  const serverFinds = () => !!filters.value.search || (filters.value.view ?? 'all') !== 'all'
  const matchesChannel = (row: LogCreatedPayload | LogUpdatedPayload | RequestLog) =>
    matchesChannelFilter(row, filters.value.channel)

  const onLogCreated = (payload: LogCreatedPayload) => {
    onLogEvent('created', payload)
    const row = createdLogRow(payload)
    if (!takesNewRows()) return
    if (serverFinds()) {
      syncRowsSoon()
      return
    }
    if (!matchesChannel(row) || (filters.value.model && row.model !== filters.value.model)) return
    if ([...waitingRows.value, ...logs.value].some(log => log.id === row.id)) return
    noteChange(row.id, 'created')
    total.value++
    if (viewCounts.value) viewCounts.value = { ...viewCounts.value, all: viewCounts.value.all + 1 }
    hasMore.value = total.value > PAGE_SIZE
    if (isReading?.value) {
      waitingRows.value = [row, ...waitingRows.value]
      return
    }
    const afterInsert = beforeRowInsert?.()
    logs.value = [row, ...logs.value.slice(0, PAGE_SIZE - 1)]
    if (afterInsert) nextTick(afterInsert)
    flashNew([row.id])
  }
  const showWaitingRows = () => {
    if (waitingRows.value.length === 0) return
    flashNew(waitingRows.value.map(row => row.id))
    logs.value = [...waitingRows.value, ...logs.value].slice(0, PAGE_SIZE)
    waitingRows.value = []
  }
  if (isReading) {
    watch(isReading, reading => {
      if (!reading) showWaitingRows()
    })
  }

  const replaceRow = (row: RequestLog) => {
    for (const rows of [logs, waitingRows]) {
      if (rows.value.some(log => log.id === row.id)) rows.value = rows.value.map(log => (log.id === row.id ? row : log))
    }
  }

  const onLogUpdated = (payload: LogUpdatedPayload) => {
    onLogEvent('updated', payload)
    const before = [...logs.value, ...waitingRows.value].find(log => log.id === payload.id)
    if (!before) {
      if (!takesNewRows()) return
      if (serverFinds()) syncRowsSoon()
      // Claude's organization arrives after creation, so a row can match the filter only now.
      else if (filters.value.channel && matchesChannel(payload)) syncRows()
      return
    }
    const row = updatedLogRow(before, payload)
    noteChange(row.id, 'updated')
    replaceRow(row)
    flashUpdated([row.id])
    if (!countsInStats(before) && countsInStats(row) && stats.value) {
      const { requests, failed } = finished.value
      finished.value = { requests: requests + 1, failed: failed + (row.status === 'error' ? 1 : 0) }
      const nextStats = addRequestToStats(stats.value, row)
      flashChangedGroups(nextStats)
      stats.value = nextStats
    }
    const movedAway = !matchesChannel(row)
    const isCounted = withViews && row.status !== before.status && (isProblem(row) || isSlow(row))
    if (takesNewRows() && (movedAway || isCounted)) syncRowsSoon()
  }

  const onLogDebugData = ({ id, hasDebugData }: LogDebugDataPayload) => {
    const row = [...logs.value, ...waitingRows.value].find(log => log.id === id)
    if (row) replaceRow({ ...row, hasDebugData })
  }

  // The page after the shown rows. Those are further down when newer ones wait above them.
  const nextOffset = computed(() => offset.value + waitingRows.value.length + PAGE_SIZE)
  const hasNextPage = computed(
    () => hasMore.value && (waitingRows.value.length === 0 || nextOffset.value < total.value)
  )
  const openPage = (newOffset: number) => {
    openedViews++
    offset.value = newOffset
    return refresh()
  }

  const setFilters = (changed: Partial<LogFilters>) => {
    filters.value = { ...filters.value, ...changed }
    openPage(0)
  }

  onMounted(refresh)
  watch(scope, current => {
    if (!current) filters.value.channel = null // only admins see channels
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
    hasMore: hasNextPage,
    hasFailed,
    newIds,
    updatedIds,
    updatedGroups,
    filters: readonly(filters),
    setFilters,
    clearFilters: () => setFilters(noFilters()),
    viewCounts,
    finished,
    waitingRows,
    showWaitingRows,
    channelFilter: computed(() => filters.value.channel),
    channels,
    refresh,
    openFirstPage: () => openPage(0),
    previousPage: () => {
      if (offset.value > 0) openPage(Math.max(0, offset.value - PAGE_SIZE))
    },
    nextPage: () => {
      if (hasNextPage.value) openPage(nextOffset.value)
    },
    filterByChannel: (channel: string | null) => setFilters({ channel })
  }
}

export type RequestLogs = UnwrapNestedRefs<ReturnType<typeof useRequestLogs>>

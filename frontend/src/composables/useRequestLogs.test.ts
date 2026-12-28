import { afterEach, beforeEach, describe, expect, jest, spyOn, test } from 'bun:test'
import { nextTick, ref, type App } from 'vue'
import { FakeEventSource, installBrowser, mountComposable } from '../../test/browser'
import { api, type GroupStats, type PortalDataScope, type RequestLog, type RequestLogStats } from '../services/api'
import { forwardProxyConfig } from './useSubscriptionAccounts'
import { useRequestLogs } from './useRequestLogs'

let browser: ReturnType<typeof installBrowser>
let app: App | null = null
let spies: Array<{ mockRestore: () => void }>

beforeEach(() => {
  browser = installBrowser()
  spies = []
})
afterEach(() => {
  app?.unmount()
  app = null
  spies.forEach(spy => spy.mockRestore())
  browser.restore()
})

const log = (id: string, extra: Partial<RequestLog> = {}) =>
  ({
    id,
    status: 'completed',
    model: 'm',
    providerName: 'Relay',
    channelName: 'Relay',
    channelId: 1,
    type: 'responses',
    clientId: 'client',
    sessionId: 'session',
    apiKeyId: 3,
    inputTokens: 0,
    outputTokens: 0,
    cacheCreationInputTokens: 0,
    cacheReadInputTokens: 0,
    totalTokens: 0,
    price: 0,
    durationMs: 0,
    initialTime: '2026-12-28T01:00:00Z',
    ...extra
  }) as RequestLog
const group = (count: number): GroupStats => ({
  count,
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
})
const statsWith = (extra: Partial<RequestLogStats> = {}) =>
  ({
    totalRequests: 0,
    totalCost: 0,
    totalTokens: {
      inputTokens: 0,
      outputTokens: 0,
      cacheCreationInputTokens: 0,
      cacheReadInputTokens: 0,
      totalTokens: 0
    },
    byModel: {},
    byProvider: {},
    byClient: {},
    bySession: {},
    byApiKey: {},
    ...extra
  }) as RequestLogStats
const names = (rows: RequestLog[]) => rows.map(row => row.id).join(' ')
const settle = async () => {
  for (let i = 0; i < 20; i++) await Promise.resolve()
  await nextTick()
}

const setup = async (
  rows: RequestLog[] = [log('a'), log('b')],
  role: PortalDataScope | null = 'all',
  withViews = false
) => {
  const server = {
    rows,
    stats: statsWith(),
    hasMore: false,
    views: withViews ? { all: 9, problems: 2, slow: 1 } : undefined
  }
  const requests: Record<string, unknown>[] = []
  spies.push(
    spyOn(api, 'getRequestLogs').mockImplementation(async filter => {
      requests.push({ ...filter })
      return { requests: server.rows, total: server.rows.length, hasMore: server.hasMore, views: server.views }
    }),
    spyOn(api, 'getRequestLogStats').mockImplementation(async () => server.stats),
    spyOn(api, 'getForwardProxyConfig').mockImplementation(
      async () => ({ enabled: true }) as Awaited<ReturnType<typeof api.getForwardProxyConfig>>
    )
  )
  const scope = ref<PortalDataScope | undefined>(role ?? undefined)
  const range = ref({ from: 'F', to: 'T' })
  const showsNow = ref(true)
  const isReading = ref(false)
  const events: string[] = []
  const [page, mounted] = mountComposable(() =>
    useRequestLogs({
      scope,
      range,
      showsNow,
      withViews,
      isReading,
      refreshQuota: async () => {
        events.push('quota')
      },
      onSubscriptionQuota: () => events.push('quota event'),
      onLogEvent: (kind, payload) => events.push(`${kind} ${payload.id}`),
      beforeRowInsert: () => {
        events.push('before insert')
        return () => events.push('after insert')
      }
    })
  )
  app = mounted
  await settle()
  const live = async () => {
    FakeEventSource.current.onopen?.()
    await settle()
  }
  return { page, server, requests, scope, range, showsNow, isReading, events, live }
}
const emit = (type: string, data: unknown) => FakeEventSource.current.emit(type, data)

describe('useRequestLogs', () => {
  test('loads the first page with statistics, proxy settings and quota', async () => {
    const { page, requests, events } = await setup()
    expect(names(page.logs.value)).toBe('a b')
    expect(page.total.value).toBe(2)
    expect(page.loading.value).toBe(false)
    expect(requests).toEqual([{ limit: 50, offset: 0, from: 'F', to: 'T', scope: 'all', channel: undefined }])
    expect(events).toEqual(['quota'])
    expect(forwardProxyConfig.value).toMatchObject({ enabled: true })
  })

  test('asks for no scope and no proxy settings when the user is not an admin', async () => {
    const { requests } = await setup([], null)
    expect(requests[0].scope).toBeUndefined()
    expect(api.getForwardProxyConfig).not.toHaveBeenCalled()
  })

  test('pages, and starts at the first page after a filter or another scope', async () => {
    const { page, server, requests, scope } = await setup()
    const offsets = () => requests.map(request => request.offset)
    page.previousPage()
    page.nextPage()
    expect(offsets()).toEqual([0])
    server.hasMore = true
    await page.refresh()
    page.nextPage()
    await settle()
    page.previousPage()
    await settle()
    page.nextPage()
    await settle()
    expect(offsets()).toEqual([0, 0, 50, 0, 50])

    page.filterByChannel('Relay')
    await settle()
    expect(requests[requests.length - 1]).toMatchObject({ offset: 0, channel: 'Relay' })
    page.nextPage()
    await settle()
    scope.value = 'admin'
    await settle()
    expect(requests[requests.length - 1]).toMatchObject({ offset: 0, scope: 'admin' })
  })

  test('drops an answer for a scope that is no longer selected', async () => {
    const { page, scope } = await setup()
    const slow = Promise.withResolvers<Awaited<ReturnType<typeof api.getRequestLogs>>>()
    spyOn(api, 'getRequestLogs').mockImplementationOnce(() => slow.promise)
    page.refresh()
    scope.value = 'admin'
    await settle()
    slow.resolve({ requests: [log('late')], total: 1, hasMore: false })
    await settle()
    expect(names(page.logs.value)).toBe('a b')
    expect(page.loading.value).toBe(false)
  })

  test('drops an answer for a page or filter that is no longer shown', async () => {
    const { page } = await setup()
    const slow = Promise.withResolvers<Awaited<ReturnType<typeof api.getRequestLogs>>>()
    spyOn(api, 'getRequestLogs').mockImplementationOnce(() => slow.promise)
    page.filterByChannel('Relay')
    page.filterByChannel(null)
    await settle()
    slow.resolve({ requests: [log('late')], total: 1, hasMore: false })
    await settle()
    expect(names(page.logs.value)).toBe('a b')
    expect(page.loading.value).toBe(false)
  })

  test('keeps the rows and stops loading when a request fails', async () => {
    const { page } = await setup()
    spyOn(api, 'getRequestLogs').mockImplementationOnce(async () => {
      throw new Error('offline')
    })
    await page.refresh()
    expect(page.loading.value).toBe(false)
    expect(names(page.logs.value)).toBe('a b')
  })

  test('adds a new request on top once, and drops the last row of a full page', async () => {
    const { page, events } = await setup(Array.from({ length: 50 }, (_, i) => log(`r${i}`)))
    events.length = 0
    emit('log:created', log('new', { status: 'pending' }))
    emit('log:created', log('new', { status: 'pending' }))
    expect(page.logs.value).toHaveLength(50)
    expect(page.logs.value[0].id).toBe('new')
    expect(page.logs.value[49].id).toBe('r48')
    expect(page.total.value).toBe(51)
    expect(page.newIds.value).toEqual(new Set(['new']))
    await settle()
    expect(events).toEqual(['created new', 'before insert', 'created new', 'after insert'])
  })

  test('offers the next page once a new request does not fit', async () => {
    const { page } = await setup(Array.from({ length: 49 }, (_, i) => log(`r${i}`)))
    emit('log:created', log('new1'))
    expect(page.hasMore.value).toBe(false)
    emit('log:created', log('new2'))
    expect(page.hasMore.value).toBe(true)
  })

  test('adds new requests only to the first page of the current period', async () => {
    const { page, server, showsNow } = await setup()
    server.hasMore = true
    await page.refresh()
    page.nextPage()
    await settle()
    emit('log:created', log('new1'))
    expect(names(page.logs.value)).toBe('a b')
    expect(page.total.value).toBe(2)

    page.openFirstPage()
    await settle()
    showsNow.value = false
    emit('log:created', log('new2'))
    expect(names(page.logs.value)).toBe('a b')
    expect(page.total.value).toBe(2)
  })

  test('adds only requests that match the channel filter, and reloads when one matches later', async () => {
    const { page, requests } = await setup()
    page.filterByChannel('Relay')
    await settle()
    emit('log:created', log('other', { providerName: 'Else', channelName: 'Else' }))
    expect(names(page.logs.value)).toBe('a b')
    const before = requests.length
    emit('log:updated', log('other', { providerName: 'Else', channelName: 'Else' }))
    expect(requests).toHaveLength(before)
    emit('log:updated', log('other'))
    await settle()
    expect(requests).toHaveLength(before + 1)
  })

  test('does not reload a later page or a past period for requests that belong elsewhere', async () => {
    const { page, server, requests, showsNow } = await setup()
    server.hasMore = true
    page.filterByChannel('Relay')
    await settle()
    page.nextPage()
    await settle()
    const before = requests.length
    emit('log:updated', log('new1'))
    emit('log:updated', log('a', { price: 1 }))
    expect(page.logs.value[0].price).toBe(1)
    expect(requests).toHaveLength(before)

    page.openFirstPage()
    await settle()
    showsNow.value = false
    emit('log:updated', log('new2'))
    expect(requests).toHaveLength(before + 1)
  })

  test('keeps the channel filter when it syncs', async () => {
    const { page, requests, live } = await setup()
    page.filterByChannel('Relay')
    await settle()
    await live()
    expect(requests).toHaveLength(3)
    expect(requests[2].channel).toBe('Relay')
  })

  test('counts a request in the statistics when it finishes, not again after that', async () => {
    const { page, server } = await setup([log('a', { status: 'pending' }), log('b')])
    server.stats = statsWith({ byModel: { m: group(4) } })
    await page.refresh()
    const finished = log('a', { price: 0.5, inputTokens: 10, outputTokens: 30, durationMs: 2000 })
    emit('log:updated', finished)
    expect(page.logs.value[0]).toMatchObject({ status: 'completed', price: 0.5 })
    expect(page.updatedIds.value).toEqual(new Set(['a']))
    expect(page.stats.value?.byModel.m).toMatchObject({ count: 5, cost: 0.5, inputTokens: 10, avgTps: 15 })
    expect(page.stats.value?.byProvider).toHaveProperty('Relay')
    expect(page.stats.value).toMatchObject({ totalRequests: 1, totalCost: 0.5 })
    expect(page.updatedGroups.value.model).toEqual(new Set(['m']))
    emit('log:updated', finished)
    expect(page.stats.value?.byModel.m.count).toBe(5)
  })

  test('does not count an attempt that was given up for another channel', async () => {
    const { page } = await setup([log('a', { status: 'pending' })])
    emit('log:updated', log('a', { status: 'failover' }))
    expect(page.logs.value[0].status).toBe('failover')
    expect(page.stats.value?.byModel).toEqual({})
  })

  test('marks changed rows and groups while polling, but not when it only syncs a live page', async () => {
    const { page, server, live } = await setup([log('a', { status: 'pending' })])
    server.rows = [log('n'), log('a')]
    server.stats = statsWith({ byModel: { m: group(1) } })
    await live()
    expect(names(page.logs.value)).toBe('n a')
    expect(page.newIds.value.size + page.updatedIds.value.size + page.updatedGroups.value.model.size).toBe(0)

    page.toggleStream()
    page.setPollingInterval(0.01)
    server.rows = [log('n2'), log('n', { status: 'error' }), log('a')]
    server.stats = statsWith({ byModel: { m: group(1), x: group(1) } })
    await Bun.sleep(15)
    page.togglePolling()
    await settle()
    expect(page.newIds.value).toEqual(new Set(['n2']))
    expect(page.updatedIds.value).toEqual(new Set(['n']))
    expect(page.updatedGroups.value.model).toEqual(new Set(['x']))
    expect(page.loading.value).toBe(false)
  })

  test('marks every change equally long', async () => {
    const { page } = await setup()
    jest.useFakeTimers()
    emit('log:updated', log('a', { price: 1 }))
    jest.advanceTimersByTime(600)
    emit('log:updated', log('b', { price: 1 }))
    expect(page.updatedIds.value).toEqual(new Set(['a', 'b']))
    jest.advanceTimersByTime(600)
    expect(page.updatedIds.value).toEqual(new Set(['b']))
    jest.advanceTimersByTime(600)
    expect(page.updatedIds.value.size).toBe(0)
    jest.useRealTimers()
  })

  test('shows when debug data of a row arrives, and passes on quota events', async () => {
    const { page, events } = await setup()
    emit('log:debugdata', { id: 'b', hasDebugData: true })
    expect(page.logs.value.map(row => row.hasDebugData)).toEqual([undefined, true])
    emit('subscription:quota', { provider: 'codex', accounts: [] })
    expect(events).toContain('quota event')
  })

  test('offers every channel of the period and of the shown rows as a filter', async () => {
    const { page, server } = await setup()
    server.stats = statsWith({ byProvider: { Zeta: group(1), '<unknown>': group(1) } })
    server.rows = [
      log('a', { providerName: ' Alpha ', channelName: 'Beta' }),
      log('b', { subscriptionAccountKey: 'codex:1', channelName: 'ChatGPT' }),
      log('c', { channelUid: 'subscription:forward-proxy', channelName: 'Forward Proxied', domain: 'x.example' }),
      log('d', { providerName: '—', channelName: '' })
    ]
    await page.refresh()
    expect(page.channels.value).toEqual(['Alpha', 'Beta', 'codex:1', 'x.example', 'Zeta'])
  })

  test('keeps what live events changed while an answer was on its way', async () => {
    const { page } = await setup([log('a', { status: 'pending' }), log('b')])
    const slow = Promise.withResolvers<Awaited<ReturnType<typeof api.getRequestLogs>>>()
    spyOn(api, 'getRequestLogs').mockImplementationOnce(() => slow.promise)
    page.refresh()
    emit('log:created', log('new', { status: 'pending' }))
    emit('log:updated', log('a', { price: 1 }))
    slow.resolve({ requests: [log('a', { status: 'pending' }), log('b')], total: 2, hasMore: false })
    await settle()
    expect(names(page.logs.value)).toBe('new a b')
    expect(page.logs.value[1]).toMatchObject({ status: 'completed', price: 1 })
    expect(page.total.value).toBe(3)
    await page.refresh()
    expect(names(page.logs.value)).toBe('a b')
  })

  test('lets new rows wait while the list is being read', async () => {
    const { page, isReading, server } = await setup()
    isReading.value = true
    emit('log:created', log('c', { status: 'pending' }))
    emit('log:updated', log('c', { price: 1 }))
    expect(names(page.logs.value)).toBe('a b')
    expect(page.waitingRows.value[0]).toMatchObject({ id: 'c', status: 'completed', price: 1 })
    expect(page.total.value).toBe(3)

    server.rows = [log('d'), log('c'), log('a', { price: 2 })]
    page.toggleStream()
    page.setPollingInterval(0.01)
    await Bun.sleep(15)
    page.togglePolling()
    await settle()
    expect(names(page.waitingRows.value)).toBe('d c')
    expect(names(page.logs.value)).toBe('a b')
    expect(page.logs.value[0].price).toBe(2)

    isReading.value = false
    await settle()
    expect(names(page.logs.value)).toBe('d c a b')
    expect(page.waitingRows.value).toEqual([])
  })

  test('shows another list at once, also while reading', async () => {
    const { page, isReading, server } = await setup()
    isReading.value = true
    emit('log:created', log('c'))
    server.rows = [log('x')]
    page.setFilters({ model: 'm' })
    await settle()
    expect(names(page.logs.value)).toBe('x')
    expect(page.waitingRows.value).toEqual([])
  })

  test('says when the asked rows could not be loaded, until they are', async () => {
    const error = spyOn(console, 'error').mockImplementation(() => {})
    spies.push(error)
    const { page } = await setup()
    const works = (api.getRequestLogs as unknown as ReturnType<typeof spyOn>).getMockImplementation()
    spyOn(api, 'getRequestLogs').mockImplementation(async () => Promise.reject(new Error('No')))
    page.setFilters({ channel: 'B' })
    await settle()
    expect([page.hasFailed.value, page.loading.value]).toEqual([true, false])
    spyOn(api, 'getRequestLogs').mockImplementation(works as never)
    await page.refresh()
    expect(page.hasFailed.value).toBe(false)
  })

  test('the next page starts after the shown rows, also when newer ones wait above them', async () => {
    const rows = Array.from({ length: 50 }, (_, index) => log(`r${index}`))
    const { page, server, isReading, requests } = await setup(rows)
    server.hasMore = true
    await page.refresh()
    page.total.value = 100
    isReading.value = true
    emit('log:created', log('new-1'))
    emit('log:created', log('new-2'))
    page.nextPage()
    await settle()
    expect(requests.at(-1)?.offset).toBe(52)
  })

  test('sends the filters, and clears them', async () => {
    const { page, requests } = await setup(undefined, 'all', true)
    page.setFilters({ search: 'x', model: 'm', view: 'slow' })
    await settle()
    expect(requests[1]).toMatchObject({ search: 'x', model: 'm', view: 'slow', offset: 0 })
    expect(page.viewCounts.value).toEqual({ all: 9, problems: 2, slow: 1 })
    page.clearFilters()
    await settle()
    expect(requests[2]).toMatchObject({ search: undefined, model: undefined, view: 'all' })
  })

  test('leaves out new requests for another model', async () => {
    const { page } = await setup()
    page.setFilters({ model: 'm' })
    await settle()
    emit('log:created', log('c', { model: 'other' }))
    emit('log:created', log('d'))
    expect(names(page.logs.value)).toBe('d a b')
  })

  test('asks the server which requests belong to a search or view, once per second', async () => {
    const { page, requests } = await setup(undefined, 'all', true)
    page.setFilters({ view: 'problems' })
    await settle()
    jest.useFakeTimers()
    emit('log:created', log('c'))
    emit('log:updated', log('c', { status: 'error' }))
    expect(names(page.logs.value)).toBe('a b')
    expect(requests).toHaveLength(2)
    jest.advanceTimersByTime(1000)
    expect(requests).toHaveLength(3)
    jest.useRealTimers()
  })

  test('asks for new counts when a request turns out to be a problem or slow', async () => {
    const { requests } = await setup([log('a', { status: 'pending' }), log('b', { status: 'pending' })], 'all', true)
    jest.useFakeTimers()
    emit('log:updated', log('a'))
    jest.advanceTimersByTime(1000)
    expect(requests).toHaveLength(1)
    emit('log:updated', log('b', { durationMs: 30001 }))
    jest.advanceTimersByTime(1000)
    expect(requests).toHaveLength(2)
    jest.useRealTimers()
  })

  test('asks again when a request moved to a channel that is not shown', async () => {
    const { page, requests } = await setup([log('a', { status: 'pending' })])
    page.filterByChannel('Relay')
    await settle()
    jest.useFakeTimers()
    emit('log:updated', log('a', { channelName: 'Else', providerName: 'Else' }))
    jest.advanceTimersByTime(1000)
    expect(requests).toHaveLength(3)
    jest.useRealTimers()
  })
})

import { afterEach, beforeEach, expect, mock, test } from 'bun:test'
import { nextTick, reactive, ref, type Component } from 'vue'
import { installBrowser } from '../../../test/browser'
import { showPage } from '../../../test/page'
import { useLogColumns } from '../../composables/useLogColumns'
import type { RequestLog } from '../../services/api'
import LogCards from './LogCards.vue'
import LogTable from './LogTable.vue'

const request = (id: string, changes: Partial<RequestLog> = {}) =>
  ({
    id,
    status: 'completed',
    httpStatus: 200,
    type: 'responses',
    model: 'gpt-6-astra',
    channelName: 'Relay A',
    initialTime: '2026-12-28T03:00:00Z',
    clientId: 'user_0123456789',
    sessionId: '0199-aaaa-cccc',
    apiKeyId: 1,
    durationMs: 8000,
    inputTokens: 1234,
    outputTokens: 567,
    cacheCreationInputTokens: 0,
    cacheReadInputTokens: 0,
    price: 0.5,
    ...changes
  }) as RequestLog

let browser: ReturnType<typeof installBrowser>
beforeEach(() => (browser = installBrowser()))
afterEach(() => browser.restore())

const show = async (component: Component, logs: RequestLog[], { isAdmin = true, ...props } = {}) => {
  const requests = reactive({
    logs,
    loading: false,
    total: 120,
    offset: 50,
    pageSize: 50,
    hasMore: true,
    newIds: new Set<string>(),
    updatedIds: new Set<string>(),
    channelFilter: null as string | null,
    channels: ['Relay A', 'Relay B'],
    previousPage: mock(() => {}),
    nextPage: mock(() => {}),
    filterByChannel: mock((_channel: string | null) => {})
  })
  const opened: string[] = []
  const edited: string[] = []
  const page = await showPage(component, {
    requests,
    isAdmin,
    onOpen: (item: RequestLog) => opened.push(item.id),
    ...(component === LogTable && {
      columns: reactive(useLogColumns({ showChannel: ref(isAdmin), viewportWidth: ref(1440) })),
      names: { clients: {}, apiKeys: { 0: 'master', 1: 'Main key' } },
      canOpen: true,
      onEditAlias: (userId: string) => edited.push(userId)
    }),
    ...props
  })
  return { page, requests, opened, edited }
}

for (const [name, component] of [
  ['table', LogTable],
  ['cards', LogCards]
] as const) {
  test(`${name}: shows the page and turns it`, async () => {
    const { page, requests } = await show(component, [request('a')])
    expect(page.text).toContain('51 - 100 / 120')
    await page.find('v-btn', 'Prev').click()
    await page.find('v-btn', 'Next').click()
    expect([requests.previousPage, requests.nextPage].map(turn => turn.mock.calls.length)).toEqual([1, 1])
    requests.offset = 100
    requests.hasMore = false
    await nextTick()
    expect(page.text).toContain('101 - 120 / 120')
    expect(page.find('v-btn', 'Next').props.disabled).toBe(true)
  })
}

test('a click on a row opens the request, a click on its client edits the alias', async () => {
  const { page, opened, edited } = await show(LogTable, [request('a'), request('b')])
  const row = page.all('tr.clickable-row')[1]
  await row.click()
  expect(opened).toEqual(['b'])
  await row.find('.id-cell').click()
  expect([opened, edited]).toEqual([['b'], ['user_0123456789']])
})

test('without permission to open requests the rows are not clickable', async () => {
  const { page, opened } = await show(LogTable, [request('a')], { isAdmin: false, canOpen: false })
  expect(page.has('tr.clickable-row')).toBe(false)
  await page.all('tr').at(-1)!.click()
  expect(opened).toEqual([])
})

test('new, changed and check requests stand out', async () => {
  const { page, requests } = await show(LogTable, [
    request('a'),
    request('b'),
    request('c', { clientId: 'cc-bridge', failoverInfo: 'session search 1' })
  ])
  requests.newIds = new Set(['a'])
  requests.updatedIds = new Set(['a', 'b'])
  await nextTick()
  const rows = page.all('tr').slice(1)
  expect(rows.map(row => row.props.class)).toEqual([
    'row-enter clickable-row',
    'row-flash clickable-row',
    'clickable-row session-check-row'
  ])
})

test('the channel filter is in the header of the channel column, for admins', async () => {
  const { page, requests } = await show(LogTable, [request('a')])
  const header = page.find('th', 'Channel')
  const filter = header.find('v-autocomplete')
  expect(filter.props.items).toEqual([
    { label: 'All Channels', value: null },
    { label: 'Relay A', value: 'Relay A' },
    { label: 'Relay B', value: 'Relay B' }
  ])
  await filter.emit('update:modelValue', 'Relay B')
  expect(requests.filterByChannel).toHaveBeenCalledWith('Relay B')
  expect(header.text).toContain('mdi-filter-outline')
  requests.channelFilter = 'Relay B'
  await nextTick()
  expect(header.find('v-btn').props.color).toBe('primary')

  const user = await show(LogTable, [request('a')], { isAdmin: false })
  expect(user.page.has('v-autocomplete')).toBe(false)
  expect(user.page.text).not.toContain('Relay A')
})

test('shows the name of the API key, and marks the master key', async () => {
  const requests = [request('a'), request('b', { apiKeyId: 0 }), request('c', { apiKeyId: 99 })]
  const { page } = await show(LogTable, requests)
  const keys = page.all('td.apiKeyId')
  expect(keys.map(key => key.text)).toEqual(['Main key ID: 1', 'master Master Key (from .env)', '—'])
  expect(keys[1].find('v-chip').props.color).toBe('warning')
})

test('cards show what the table shows', async () => {
  const { page, opened } = await show(LogCards, [
    request('a', { reasoningEffort: 'high', hasDebugData: true }),
    request('b', { status: 'pending' }),
    request('c', { clientId: 'cc-bridge' })
  ])
  const [first, running, check] = page.all('v-card')
  expect(first.props['aria-label']).toBe('Request log: completed status, gpt-6-astra model, Relay A channel')
  expect(first.find('.reasoning-effort-badge').text).toBe('high')
  for (const part of ['200', 'mdi-bug-outline', 'Relay A', 'user_0123456789', '0199-aaaa-cccc', '$0.500000']) {
    expect(first.text).toContain(part)
  }
  expect(first.text).toMatch(/F: - \| D: 8\.00s \| S: .* In: 1\.2K \| Out: 567/)
  expect(first.text).toMatch(/Cache: 0 .*Hit: 0/)
  expect(running.has('.skeleton-bar')).toBe(true)
  expect(check.find('v-chip', 'Check').props.color).toBe('info')
  await first.click()
  expect(opened).toEqual(['a'])
})

test('cards tell only admins the channel, and say when there are none', async () => {
  const user = await show(LogCards, [request('a')], { isAdmin: false })
  expect(user.page.text).not.toContain('Relay A')
  expect(user.page.find('v-card').props['aria-label']).not.toContain('channel')
  expect((await show(LogCards, [])).page.text).toContain('No ')
})

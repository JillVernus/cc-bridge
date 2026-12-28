import { afterEach, beforeEach, expect, setSystemTime, test } from 'bun:test'
import { fakeApi, settle } from '../../test/api'
import { installBrowser } from '../../test/browser'
import { showPage, type PageNode } from '../../test/page'
import type { GroupStats } from '../services/api'
import { sortRows, toCsv } from './report/breakdown'
import ReportPage from './ReportPage.vue'

const group = (extra: Partial<GroupStats> = {}): GroupStats => ({
  count: 10,
  success: 9,
  failure: 1,
  inputTokens: 1000,
  outputTokens: 500,
  cacheCreationInputTokens: 0,
  cacheReadInputTokens: 3000,
  cost: 1,
  avgLatencyMs: 2000,
  avgTps: 50,
  avgTpsSampleCount: 10,
  ...extra
})

let browser: ReturnType<typeof installBrowser>
let server: ReturnType<typeof fakeApi>
let page: Awaited<ReturnType<typeof showPage>>
beforeEach(async () => {
  setSystemTime(new Date('2026-12-27T17:00:00Z')) // the 28th in Singapore
  browser = installBrowser()
  server = fakeApi(
    {
      getReportStats: {
        totalRequests: 20,
        totalSuccess: 19,
        totalFailure: 1,
        totalCost: 4,
        totalTokens: { ...group(), totalTokens: 0 },
        avgLatencyMs: 2000,
        p95LatencyMs: 9000,
        avgTps: 50,
        byProvider: { 'Relay A': group(), 'Relay B': group({ cost: 3, count: 4 }) },
        byModel: { 'gpt-6': group() },
        byApiKey: { '7': group(), master: group() },
        byClient: { 'client-1': group() }
      },
      getReportDailyStats: { dataPoints: [{ date: '2026-12-27', requests: 20, failure: 1, cost: 4 }] },
      getAPIKeys: { keys: [{ id: 7, name: 'Laptop' }] },
      getUserAliases: { 'client-1': 'Office' },
      getForwardProxyConfig: {},
      getForwardProxyCodexUsage: { accounts: [] }
    },
    ['getReportStats', 'getReportDailyStats']
  )
  page = await showPage(ReportPage)
  await settle()
})
afterEach(() => {
  page.close()
  server.restore()
  browser.restore()
  setSystemTime()
})

const click = async (node: PageNode) => {
  await node.click()
  await settle()
}
const names = () => page.all('td.name').map(({ text }) => text)

test('starts with the last seven days in Singapore, days without requests included', () => {
  const range = ['2026-12-22T00:00:00+08:00', '2026-12-28T23:59:59.999+08:00']
  expect(server.calls).toEqual([
    ['getReportStats', ...range, null, 'all'],
    ['getReportDailyStats', ...range, null, 'all']
  ])

  expect(page.all('.charts')[0].all('section')).toHaveLength(4)
  const labels = page
    .all('.charts')[0]
    .all('section')[0]
    .all('.bar')
    .map(({ props }) => props['aria-label'])

  expect(labels).toHaveLength(7)
  expect(labels.slice(4)).toEqual(['Dec 26: $0.00', 'Dec 27: $4.00', 'Dec 28: $0.00'])
})

test('the period moves on at midnight', async () => {
  setSystemTime(new Date('2026-12-28T16:01:00Z'))
  await click(page.all('button').find(({ props }) => props['aria-label'] === 'Refresh')!)
  expect(server.calls.at(-1)!.slice(1, 3)).toEqual(['2026-12-23T00:00:00+08:00', '2026-12-29T23:59:59.999+08:00'])
})

test('one day has no bars per day', async () => {
  await page.find('select').emit('update:modelValue', 'yesterday')
  await settle()
  expect(server.calls.at(-1)!.slice(1, 3)).toEqual(['2026-12-27T00:00:00+08:00', '2026-12-27T23:59:59.999+08:00'])
  expect(page.has('.charts')).toBe(false)
})

test('other days begin with the chosen period, and wait until the date is complete', async () => {
  await page.find('select').emit('update:modelValue', 'custom')
  await settle()
  const before = server.calls.length
  const [first] = page.all('input')
  await first.emit('update:modelValue', '')
  await settle()
  expect(server.calls).toHaveLength(before)
  await first.emit('update:modelValue', '2026-12-01')
  await settle()
  expect(server.calls.at(-1)![1]).toBe('2026-12-01T00:00:00+08:00')
})

test('the most expensive comes first, and a title sorts by its column', async () => {
  expect(names()).toEqual(['Relay B', 'Relay A'])
  expect(page.all('.share').map(({ text }) => text)).toEqual(['75%', '25%'])
  await click(page.find('th', 'Requests').find('button'))
  expect(names()).toEqual(['Relay A', 'Relay B'])
  await click(page.find('th', 'Requests').find('button'))
  expect(names()).toEqual(['Relay B', 'Relay A'])
})

test('keys and clients have their names', async () => {
  await click(page.find('button', 'API key'))
  expect(names()).toEqual(['Laptop', 'master'])
  await click(page.find('button', 'Client'))
  expect(names()).toEqual(['Office'])
})

test('the exported file has full numbers', () => {
  const titles = {
    name: 'Channel',
    failed: 'Failed',
    requests: 'Requests',
    succeeded: 'Succeeded',
    input: 'Input',
    output: 'Output',
    cacheWrite: 'Cache write',
    cacheRead: 'Cache read',
    cacheHit: 'Cache hit',
    speed: 'Tokens/s',
    time: 'Average time',
    perRequest: 'Per request',
    cost: 'Cost'
  }
  const rows = [{ ...group({ inputTokens: 1234567 }), id: 'a', name: 'Relay "A", new' }]
  expect(toCsv(rows, titles).split('\n')[1]).toBe(
    '"Relay ""A"", new","a","10","90.0","1234567","500","0","3000","0","50.0","2000","0.100000","1.0000","1"'
  )
})

test('equal rows are sorted by name', () => {
  const rows = ['b', 'a'].map(name => ({ ...group(), id: name, name }))
  expect(sortRows(rows, 'cost', false).map(({ name }) => name)).toEqual(['a', 'b'])
  expect(sortRows(rows, 'name', false).map(({ name }) => name)).toEqual(['b', 'a'])
})

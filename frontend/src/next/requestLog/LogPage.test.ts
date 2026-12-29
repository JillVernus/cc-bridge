import { afterEach, beforeEach, describe, expect, test } from 'bun:test'
import { installBrowser } from '../../../test/browser'
import { showPage } from '../../../test/page'
import type { GroupStats, RequestLog, RequestLogStats } from '../../services/api'
import type { LogNames } from '../../utils/requestLogDisplay'
import BreakdownPanel from './BreakdownPanel.vue'
import { useShownColumns } from './columns'
import LogDetail from './LogDetail.vue'
import LogRow from './LogRow.vue'

let browser: ReturnType<typeof installBrowser>
beforeEach(() => {
  browser = installBrowser()
})
afterEach(() => browser.restore())

const names: LogNames = { clients: { user_0123456789: 'Laptop' }, apiKeys: { 0: 'master' } }
const item = {
  id: 'a',
  status: 'completed',
  model: 'gpt',
  type: 'responses',
  providerName: 'Relay',
  channelName: 'Relay',
  clientId: 'user_0123456789',
  sessionId: '3e06aaaad742',
  apiKeyId: 0,
  stream: true,
  initialTime: '2026-12-28T01:00:00Z',
  firstTokenTime: '2026-12-28T01:00:06Z',
  firstTokenDurationMs: 5500,
  durationMs: 15500,
  inputTokens: 1234,
  outputTokens: 500,
  cacheCreationInputTokens: 7,
  cacheReadInputTokens: 90000,
  price: 0.0123,
  httpStatus: 200
} as RequestLog

describe('LogRow', () => {
  const show = async (extra: Partial<RequestLog> = {}) => {
    const { columns } = useShownColumns()
    return showPage(LogRow, {
      item: { ...item, ...extra },
      columns: columns.value,
      names,
      open: false,
      withDate: false
    })
  }

  test('shows a finished request', async () => {
    const row = await show()
    expect(row.find('td.client').text).toContain('Laptop')
    expect(row.find('td.session').text).toBe('3e06...d742')
    expect(row.find('td.apiKey').text).toBe('master')
    expect(row.find('td.firstToken').find('.slow').text).toBe('5.50s')
    expect(row.find('td.total').text).toBe('15.50s')
    expect(row.find('td.total').has('.slow')).toBe(false)
    expect(row.find('td.speed').text).toBe('32.3')
    expect(row.find('td.cost').text).toBe('$0.0123')
    expect(row.find('td.status').text).toBe('200')
  })

  test('shows the four token counts in one cell', async () => {
    const row = await show()
    const cells = row.all('.token-cell').map(cell => cell.text.replace(' ', ''))
    expect(cells).toEqual(['1.23K↑', '500↓', '7+', '90.00K⚡'])
  })

  test('shows how long a request is running, and nothing that is not known yet', async () => {
    const row = await show({ status: 'pending', firstTokenTime: undefined, price: 0 })
    expect(row.find('td.total').has('.running-time')).toBe(true)
    expect(row.find('td.status').text).toBe('Running')
    for (const column of ['firstToken', 'speed', 'tokens', 'cost']) expect(row.find(`td.${column}`).text).toBe('')
    row.close()
  })

  test('marks the requests of cc-bridge itself in a column that is never hidden', async () => {
    const check = { clientId: 'cc-bridge', failoverInfo: 'session search', degradeCheck: 'fail' }
    const row = await show(check)
    expect(row.find('td.model').find('.check-badge').text).toContain('Search')
    expect(row.find('td.model').text).toContain('mdi-shield-alert')
    expect(row.find('td.client').text).toContain('cc-bridge')
    expect((await show({ ...check, clientId: 'codex' })).has('.check-badge')).toBe(false)
  })

  test.each([
    ['error', 502, '502 failed', true],
    ['timeout', 0, 'failed', true],
    ['failover', 429, '429 retried', false]
  ] as const)('shows the state %s', async (status, httpStatus, label, isFailure) => {
    const row = await show({ status, httpStatus })
    expect(row.find('td.status').text).toBe(label)
    expect((row.find('tr').props.class as string).split(' ').includes('failed')).toBe(isFailure)
  })
})

describe('LogDetail', () => {
  const show = (extra: Partial<RequestLog> = {}, listeners = {}) =>
    showPage(LogDetail, { item: { ...item, ...extra }, columnCount: 5, names, ...listeners })

  test('explains a request that was given up, which did not stream', async () => {
    const detail = await show({ status: 'failover', firstTokenTime: undefined, failoverInfo: '429 > next channel' })
    expect(detail.text).toContain('What happened 429 > next channel')
    expect(detail.text).toContain('Afterwards Went on to the next key or channel')
    expect((await show({ status: 'retry_wait' })).text).toContain('Tried again on the same channel')
    expect(detail.text).not.toContain('Streaming')
  })

  test('lets the client be named', async () => {
    const named: string[] = []
    const detail = await show({}, { onEditAlias: (id: string) => named.push(id) })
    expect(detail.text).toContain('Streaming 10.00s')
    await detail.find('button', 'Set name').click()
    expect(named).toEqual(['user_0123456789'])
  })
})

describe('BreakdownPanel', () => {
  const group = (count: number, cost: number) =>
    ({ count, cost, inputTokens: 1, avgTps: 0, avgTpsSampleCount: 0 }) as GroupStats
  const show = () =>
    showPage(BreakdownPanel, {
      stats: {
        byProvider: { A: group(1, 5), B: group(3, 2) },
        byModel: { m: group(4, 7) }
      } as unknown as RequestLogStats,
      bars: [
        { start: 0, end: 1_800_000, requests: 4, failed: 1 },
        { start: Date.now() + 1e6, end: Date.now() + 2e6, requests: 0, failed: 0 }
      ],
      unit: 'day',
      names
    })
  const rows = (page: Awaited<ReturnType<typeof show>>) =>
    page
      .find('tbody')
      .all('tr')
      .map(row => row.find('th').text)

  test('sorts by cost, then by the chosen column', async () => {
    const page = await show()
    expect(rows(page)).toEqual(['A', 'B'])
    expect(page.find('tfoot').text).toContain('Total 4')
    await page.find('thead').find('button', 'Requests').click()
    expect(rows(page)).toEqual(['B', 'A'])
    await page.find('thead').find('button', 'Requests').click()
    expect(rows(page)).toEqual(['A', 'B'])
  })

  test('shows the parts of the period that have begun', async () => {
    const page = await show()
    await page.find('button', 'Half hour').click()
    expect(rows(page)).toHaveLength(1)
    expect(page.find('tbody').text).toContain('4 1')
  })
})

test('hidden columns are remembered, and some cannot be hidden', () => {
  const { choices, toggle } = useShownColumns()
  toggle('client')
  const next = useShownColumns()
  expect(next.columns.value.map(({ id }) => id)).not.toContain('client')
  expect(choices.value.map(({ id }) => id)).not.toContain('time')
})

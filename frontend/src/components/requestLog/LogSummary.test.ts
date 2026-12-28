import { afterEach, beforeEach, expect, test } from 'bun:test'
import { installBrowser } from '../../../test/browser'
import { showPage } from '../../../test/page'
import type { GroupStats, RequestLogStats } from '../../services/api'
import LogSummary from './LogSummary.vue'

const group = (count: number, cost: number, changes: Partial<GroupStats> = {}): GroupStats => ({
  count,
  success: count,
  failure: 0,
  inputTokens: 1000,
  outputTokens: 500,
  cacheCreationInputTokens: 0,
  cacheReadInputTokens: 3000,
  cost,
  avgLatencyMs: 10,
  avgTps: 12.5,
  avgTpsSampleCount: count,
  ...changes
})
const stats = {
  byProvider: { 'Relay A': group(5, 1.5), 'Relay B': group(2, 3, { avgTps: 40 }) },
  byModel: { 'gpt-6-astra': group(7, 4.5) },
  byClient: { user_0123456789: group(4, 1), 'cc-bridge': group(2, 2), '<unknown>': group(1, 0.1) },
  bySession: { '0199-aaaa-cccc': group(3, 1) },
  byApiKey: { master: group(1, 1), '1': group(5, 2), '99': group(3, 0.5) }
} as unknown as RequestLogStats
const nothing = () => new Set<string>()

let browser: ReturnType<typeof installBrowser>
beforeEach(() => (browser = installBrowser()))
afterEach(() => browser.restore())

const show = async (props = {}) => {
  const edited: string[] = []
  const page = await showPage(LogSummary, {
    stats,
    changedGroups: {
      model: nothing(),
      provider: new Set(['Relay B']),
      client: nothing(),
      session: nothing(),
      apiKey: nothing()
    },
    names: { clients: { user_0123456789: 'Laptop' }, apiKeys: { 0: 'master', 1: 'Main key' } },
    isAdmin: true,
    isMobile: false,
    onEditAlias: (userId: string) => edited.push(userId),
    ...props
  })
  return {
    page,
    edited,
    groupBy: (kind: string) => page.find('v-btn-toggle').emit('update:modelValue', kind),
    rows: () => page.all('tr').slice(1).map(row => row.all('td').map(cell => cell.text)),
    names: () => page.all('td.summary-name-cell').map(cell => cell.all('span')[0].text)
  }
}

test('lists the groups by cost, with a total', async () => {
  const { page, rows } = await show()
  expect(page.all('th').map(header => header.all('span')[0].text)).toEqual([
    'Channel',
    'Requests',
    'Input',
    'Output',
    'Cache',
    'Hit',
    'Hit%',
    'TPS',
    'Cost mdi-arrow-down'
  ])
  expect(rows()).toEqual([
    ['Relay B', '2', '1.0K', '500', '0', '3.0K', '75%', '40.0', '$3.00'],
    ['Relay A', '5', '1.0K', '500', '0', '3.0K', '75%', '12.5', '$1.50'],
    ['Total', '7', '2.0K', '1.0K', '0', '6.0K', '75%', '20.4', '$4.50']
  ])
  const [, first, second] = page.all('tr')
  expect([first, second].map(row => row.has('tr.summary-row-flash'))).toEqual([true, false])
})

test('sorts by the clicked column, and turns the order around on a second click', async () => {
  const { page, names } = await show()
  const requests = () => page.find('th', 'Requests')
  await requests().click()
  expect(names()).toEqual(['Relay A', 'Relay B'])
  await requests().click()
  expect(names()).toEqual(['Relay B', 'Relay A'])
  expect(requests().text).toContain('mdi-arrow-up')
})

test('shows the names of API keys, clients and sessions', async () => {
  const { groupBy, names } = await show()
  await groupBy('apiKey')
  expect(names()).toEqual(['Main key', 'master', '99'])
  await groupBy('client')
  expect(names()).toEqual(['cc-b...idge', 'Laptop', '<unknown>'])
  await groupBy('session')
  expect(names()).toEqual(['0199...cccc'])
})

for (const isMobile of [false, true]) {
  test(`admins give an alias by clicking on a known client (${isMobile ? 'phone' : 'desktop'})`, async () => {
    const { page, groupBy, edited } = await show({ isMobile })
    await groupBy('client')
    for (const name of ['Laptop', '<unknown>']) await page.all('span').find(span => span.text === name)!.click()
    await groupBy('session')
    await page.all('span').find(span => span.text === '0199...cccc')!.click()
    expect(edited).toEqual(['user_0123456789'])
  })
}

test('portal users see no channels and cannot edit aliases', async () => {
  const { page, groupBy, names, edited } = await show({ isAdmin: false })
  expect(names()).toEqual(['Main key', 'master', '99'])
  expect(page.all('v-btn').map(button => button.props.value)).toEqual(['model', 'client', 'session', 'apiKey'])
  await groupBy('client')
  expect(page.has('.clickable-id')).toBe(false)
  await page.all('span').find(span => span.text === 'Laptop')!.click()
  expect(edited).toEqual([])
})

test('phones show a card per group and one for the total', async () => {
  const { page } = await show({ isMobile: true })
  const cards = page.all('v-card').slice(1)
  expect(cards.map(card => card.text)).toEqual([
    expect.stringMatching(/^Relay B 2 Requests .* Hit%: 75% TPS: 40\.0 \$3\.00$/),
    expect.stringMatching(/^Relay A 5 Requests .* Hit%: 75% TPS: 12\.5 \$1\.50$/),
    expect.stringMatching(/^Total 7 Requests .* Hit%: 75% TPS: 20\.4 \$4\.50$/)
  ])
})

test('says when there is nothing to show', async () => {
  const { page } = await show({ stats: null })
  expect(page.text).toContain('No data')
})

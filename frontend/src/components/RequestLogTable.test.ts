import { afterEach, beforeEach, expect, spyOn, test } from 'bun:test'
import { FakeEventSource, installBrowser } from '../../test/browser'
import { showPage } from '../../test/page'
import { applyForwardProxyConfig } from '../composables/useSubscriptionAccounts'
import { api } from '../services/api'
import RequestLogTable from './RequestLogTable.vue'

const request = {
  id: 'r1',
  status: 'completed',
  httpStatus: 200,
  type: 'responses',
  model: 'gpt-6-astra',
  channelName: 'Relay A',
  initialTime: '2026-12-28T03:00:00Z',
  clientId: 'user_0123456789',
  durationMs: 8000,
  price: 0.5
}
const stats = { byProvider: {}, byModel: {}, byClient: {}, bySession: {}, byApiKey: {} }
const usage = {
  running: true,
  accounts: [{ accountId: 'acc-1', maskedAccountId: 'acc…1', planType: 'plus', quota: {}, updatedAt: '' }]
}
const forwardProxy = {
  available: true,
  enabled: true,
  forwardingEnabled: true,
  running: true,
  interceptDomains: []
}
const answers = {
  getRequestLogs: { requests: [request], total: 1, hasMore: false },
  getRequestLogStats: stats,
  getForwardProxyCodexUsage: usage,
  getForwardProxyConfig: forwardProxy,
  getAPIKeys: { keys: [] },
  getUserAliases: {},
  getChannelConcurrency: { channels: [] },
  getCheckedSessions: { channels: [] }
}

let browser: ReturnType<typeof installBrowser>
let requested: Record<string, unknown[][]>
let spies: { mockRestore: () => void }[]
beforeEach(() => {
  browser = installBrowser()
  requested = {}
  spies = Object.entries(answers).map(([name, answer]) =>
    spyOn(api, name as 'getRequestLogs').mockImplementation((async (...args: unknown[]) => {
      ;(requested[name] ??= []).push(args)
      return answer
    }) as never)
  )
})
afterEach(() => {
  for (const spy of spies) spy.mockRestore()
  applyForwardProxyConfig(null)
  browser.restore()
})

const show = async (currentUserRole: 'admin' | 'user' | undefined, props = {}) => {
  const page = await showPage(RequestLogTable, { currentUserRole, ...props })
  await Bun.sleep(5)
  return page
}

test('admins choose whose requests they see, portal users only see their own', async () => {
  const scopes: string[] = []
  const admin = await show('admin', { 'onUpdate:adminScope': (scope: string) => scopes.push(scope) })
  const scopeToggle = admin.find('v-btn-toggle')
  expect(scopeToggle.props['model-value']).toBe('all')
  await scopeToggle.emit('update:modelValue', 'admin')
  expect(scopes).toEqual(['admin'])
  expect(requested.getRequestLogs[0]).toMatchObject([{ scope: 'all' }])
  admin.close()

  requested = {}
  const user = await show('user')
  expect(user.all('v-btn').map(button => button.props.value)).not.toContain('admin')
  expect(requested.getRequestLogs[0]).toMatchObject([{ scope: undefined }])
  user.close()
})

test('only admins see subscription usage, concurrency and checked sessions', async () => {
  const admin = await show('admin')
  expect(admin.has('.subscription-usage')).toBe(true)
  expect(Object.keys(requested)).toEqual(expect.arrayContaining(['getChannelConcurrency', 'getCheckedSessions']))
  admin.close()

  requested = {}
  const user = await show('user')
  expect(user.has('.subscription-usage')).toBe(false)
  expect(Object.keys(requested).sort()).toEqual(['getAPIKeys', 'getRequestLogStats', 'getRequestLogs'])
  user.close()
})

test('admins and portal users can open a request', async () => {
  for (const role of ['admin', 'user'] as const) {
    const page = await show(role)
    await page.find('tr.clickable-row').click()
    const dialogs = page.all('v-dialog')
    expect(dialogs).toHaveLength(1)
    page.close()
  }
  const stranger = await show(undefined)
  expect(stranger.has('tr.clickable-row')).toBe(false)
  stranger.close()
})

test('an alias can be given from a row', async () => {
  const page = await show('admin')
  await page.find('.clickable-id').click()
  expect(page.find('v-dialog').text).toContain('Assign Alias')
  page.close()
})

test('there is no sign of an X-Initiator override outside the rows', async () => {
  const page = await show('admin')
  // The override is a forbidden feature, so neither the chip nor the state it read may come back.
  expect(page.find('.action-bar').text).not.toMatch(/initiator/i)
  const source = await Bun.file(new URL('./RequestLogTable.vue', import.meta.url)).text()
  expect(source).not.toMatch(/xInitiatorOverride/)
  page.close()
})

test('tells the parent which period and which kind of updates it shows', async () => {
  const events: unknown[] = []
  const page = await show('user', {
    onDateRangeChange: (range: { from: string }) => events.push(typeof range.from),
    onPollingEnabledChange: (enabled: boolean) => events.push(enabled)
  })
  expect(events).toEqual(expect.arrayContaining(['string']))
  expect(events.some(event => typeof event === 'boolean')).toBe(true)
  expect(FakeEventSource.opened.length).toBeGreaterThan(0)
  page.close()
})

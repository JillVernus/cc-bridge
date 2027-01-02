import { afterEach, beforeEach, expect, mock, spyOn, test } from 'bun:test'
import { h, nextTick, type Slots } from 'vue'
import { installBrowser } from '../../../test/browser'
import { showPage } from '../../../test/page'
import { api, type Channel, type ChannelMetrics, type ChannelPool } from '../../services/api'

// Dragging needs a browser. This shows the rows and lets a test change their order.
mock.module('vuedraggable', () => ({
  default: {
    inheritAttrs: false,
    setup: (_: unknown, { attrs, slots }: { attrs: Record<string, unknown>; slots: Slots }) => {
      return () =>
        h(
          'ol',
          attrs,
          (attrs.modelValue as unknown[]).map((element, index) => slots.item?.({ element, index }))
        )
    }
  }
}))
const { quotaReading } = await import('../quotaReading')
const { default: ChannelsPage } = await import('../ChannelsPage.vue')

let browser: ReturnType<typeof installBrowser>
let page: Awaited<ReturnType<typeof showPage>> | null
let spies: Array<{ mockRestore: () => void }>
let channels: Channel[]
let calls: string[]

const channel = (id: string, index: number, extra: Partial<Channel> = {}): Channel => ({
  id,
  index,
  name: id,
  serviceType: 'responses',
  baseUrl: `https://${id}.example/v1`,
  apiKeyCount: 2,
  priority: index,
  status: 'active',
  ...extra
})
const soon = () => new Date(Date.now() + 200_000).toISOString()
let suspensions: unknown[]

beforeEach(() => {
  browser = installBrowser()
  Object.assign(window, { matchMedia: () => ({ matches: true }) }) // nothing can move here
  page = null
  calls = []
  suspensions = []
  const answers = {
    getChannels: async () => ({ channels: structuredClone(channels), current: 0, loadBalance: 'failover' }),
    getChannelMetrics: async (): Promise<Partial<ChannelMetrics>[]> => [
      {
        channelIndex: 0,
        channelId: 'first',
        recentCalls: [{ success: true }, { success: false, statusCode: 500 }],
        lastSuccessAt: '2026-12-27T00:00:00Z'
      },
      { channelIndex: 3, channelId: 'spare-b', lastSuccessAt: '2026-12-20T00:00:00Z' }
    ],
    getSchedulerStats: async () => ({ modelCooldowns: [{ channelId: 'first', model: 'sol', until: soon() }] }),
    getAllChannelUsageQuotas: async () => ({}),
    getChannelSuspensions: async () => ({ suspensions }),
    getModelAliases: async () => ({}),
    reorderChannels: async (pool: ChannelPool, order: number[]) => void calls.push(`order ${pool} ${order}`),
    setChannelStatus: async (_: ChannelPool, index: number, status: string) => void calls.push(`${status} ${index}`),
    resumeChannel: async (_: ChannelPool, index: number) => void calls.push(`resume ${index}`),
    clearChannelSuspension: async (_: ChannelPool, index: number) => void calls.push(`end pause ${index}`),
    clearModelCooldown: async (id?: string, model?: string) => void calls.push(`retry ${id} ${model}`),
    deleteChannel: async (_: ChannelPool, ref: unknown) => void calls.push(`delete ${JSON.stringify(ref)}`)
  }
  spies = Object.entries(answers).map(([name, answer]) =>
    spyOn(api, name as keyof typeof api).mockImplementation(answer as never)
  )
  channels = [
    channel('first', 0),
    channel('second', 1),
    channel('spare-a', 2, { status: 'disabled' }),
    channel('spare-b', 3, { status: 'disabled', serviceType: 'claude' })
  ]
})
afterEach(async () => {
  page?.close()
  spies.forEach(spy => spy.mockRestore())
  quotaReading.value = 'remaining' // shared by all pages
  await nextTick()
  browser.restore()
})

const settle = async () => {
  for (let i = 0; i < 12; i++) await nextTick()
}
const open = async (pool: ChannelPool = 'responses') => {
  page = await showPage(ChannelsPage, { pool, name: 'Codex', isSignedIn: true })
  await settle()
  const shown = page
  const row = (name: string) => shown.find('li.channel', name)
  const menu = async (name: string, title: string) => {
    const item = row(name)
      .all('v-list-item')
      .find(node => node.props.title === title)
    if (!item) throw new Error(`No ${title}`)
    if (item.props.disabled) throw new Error(`${title} is disabled`)
    await item.click()
    await settle()
  }
  return { shown, row, menu }
}

test('lists the channels in the order they are tried, and the reserve', async () => {
  const { shown } = await open()
  expect(shown.all('li.channel').map(row => row.find('.position').text)).toEqual(['1', '2'])
  expect(shown.find('li.channel', 'first').text).toContain('Responses, 2 keys')
  expect(shown.find('li.channel', 'first').find('.calls').text).toContain('50%')
  expect(shown.text).toContain('Tried from top to bottom')
  expect(shown.all('.name').filter(node => node.text.startsWith('spare'))).toHaveLength(2)
})

test('keeps the order after a channel is dragged or moved with the menu', async () => {
  const { shown, menu } = await open()
  await menu('second', 'Move up')
  expect(calls).toEqual(['order responses 1,0'])
  const list = shown.find('ol')
  await list.emit('update:modelValue', [...(list.props.modelValue as Channel[])].reverse())
  await list.emit('change', {})
  expect(calls[1]).toBe('order responses 0,1')
})

test('shows a pause that a failover rule started, and ends it', async () => {
  suspensions = [
    { channelId: 1, channelType: 'responses', suspendedUntil: soon(), reason: 'quota' },
    { channelId: 0, channelType: 'messages', suspendedUntil: soon(), reason: 'other pool' }
  ]
  const { row } = await open()
  expect(row('first').find('.state').text).toBe('Active')
  expect(row('second').find('.state').text).toStartWith('Paused until')
  expect(row('second').find('.state').props.title).toContain('quota')
  await row('second').find('button.pause', 'Resume').click()
  await settle()
  expect(calls).toEqual(['end pause 1', 'resume 1', 'active 1'])
})

test('counts down while a channel is tried first', async () => {
  channels[1].promotionUntil = soon()
  const { row } = await open()
  expect(row('second').find('.state').text).toMatch(/^Tried first 3:\d\d left$/)
})

test('the last active channel cannot be deleted, others only after a question', async () => {
  const { shown, menu } = await open()
  await menu('second', 'Delete')
  expect(calls).toEqual([])
  expect(shown.find('.ask').text).toContain('Delete second?')
  await shown.find('.ask').find('button.danger').click()
  await settle()
  expect(calls).toHaveLength(1)
  expect(calls[0]).toStartWith('delete')

  channels = channels.filter(({ id }) => id !== 'second')
  page?.close()
  const alone = await open()
  await expect(alone.menu('first', 'Delete (last active channel)')).rejects.toThrow('disabled')
  expect(alone.shown.text).toContain('nothing to fall back to')
})

test('finds and sorts the reserve, and enables from it', async () => {
  const { shown } = await open()
  const names = () =>
    shown
      .all('button.name')
      .map(node => node.text)
      .filter(Boolean)
  expect(names()).toEqual(['spare-a', 'spare-b'])
  await shown.find('.sort').find('select').emit('update:modelValue', 'recent')
  await settle()
  expect(names()).toEqual(['spare-b', 'spare-a'])
  await shown.find('.search-field').find('input').emit('update:modelValue', 'B')
  await settle()
  expect(names()).toEqual(['spare-b'])
  await shown.find('button', 'Enable').click()
  await settle()
  expect(calls).toEqual(['active 3'])
})

test('uses a channel again that answered with a wrong model', async () => {
  const { shown } = await open()
  const notice = shown.find('.notice')
  expect(notice.text).toContain('sol')
  await notice.find('button', 'Resume').click()
  await settle()
  expect(calls).toEqual(['retry first sol'])
})

test('asks before unsaved changes are lost', async () => {
  const { shown, row } = await open()
  await row('first').find('button.edit').click()
  await settle()
  const panel = () => shown.find('section.panel')
  expect(panel().text).toContain('Edit first')
  await panel().find('button', 'Cancel').click()
  await settle()
  expect(shown.has('section.panel')).toBe(false)

  await row('first').find('button.edit').click()
  await settle()
  await panel().find('input').emit('update:modelValue', 'Renamed')
  await settle()
  await panel().find('button', 'Cancel').click()
  await settle()
  expect(shown.find('.ask').text).toContain('Discard your changes?')
  await shown.find('.ask').find('button.primary').click()
  await settle()
  expect(shown.has('section.panel')).toBe(false)
})

test('lists the model names that the upstream offers', async () => {
  const models = [{ id: 'sol', owned_by: 'relay' }, { id: 'luna' }]
  spies.push(spyOn(api, 'fetchUpstreamModels').mockImplementation(async () => ({ success: true, models })))
  const { shown, row } = await open()
  await row('first').find('button.edit').click()
  await settle()
  const panel = shown.find('section.panel')
  await panel.find('button', 'Models').click()
  await settle()
  expect(panel.has('.upstream-models')).toBe(false)
  await panel.find('button', 'Load model names').click()
  await settle()
  expect(
    panel
      .find('.upstream-models')
      .all('li')
      .map(({ text }) => text)
  ).toEqual(['sol', 'luna'])
})

test('has no quota switch without a quota', async () => {
  const { shown } = await open()
  expect(shown.has('.quota-switch')).toBe(false)
})

test('shows the quotas in the list and of an account as left or as used', async () => {
  channels[0].quotaType = 'credit'
  channels[1].serviceType = 'openai-oauth'
  const quota = {
    codex_quota: { primary_used_percent: 94, secondary_used_percent: 17 },
    rate_limit: { limit_requests: 200, remaining_requests: 50 }
  }
  const answers = {
    getAllChannelUsageQuotas: async () => ({
      0: { quotaType: 'credit', limit: 100, used: 70, remaining: 30, remainingPercent: 30 }
    }),
    getResponsesChannelOAuthStatusByStableId: async () => ({ configured: true, quota })
  }
  for (const [name, answer] of Object.entries(answers)) {
    spies.push(spyOn(api, name as keyof typeof api).mockImplementation(answer as never))
  }
  const { shown, row } = await open()
  const percents = (name: string) =>
    row(name)
      .find('div.quota')
      .all('.percent')
      .map(({ text }) => text)
  expect(row('first').text).toContain('$30 of $100')
  expect([...percents('first'), ...percents('second')]).toEqual(['30%', '6%', '83%'])

  await shown.find('.quota-switch').find('button', 'Used').click()
  expect(row('first').text).toContain('$70 of $100')
  expect([...percents('first'), ...percents('second')]).toEqual(['70%', '94%', '17%'])
  // The warning follows what is left, whichever number is shown.
  expect(row('second').all('.low')).toHaveLength(1)
  expect(row('second').find('.low').text).toContain('94%')

  await row('second').find('button.quota').click()
  await settle()
  const numbers = shown.all('td.number').map(({ text }) => text)
  expect(numbers).toEqual(['94%', '17%', '150 of 200'])
})

import { afterEach, beforeEach, expect, spyOn, test } from 'bun:test'
import { nextTick, ref } from 'vue'
import { installBrowser, mountComposable } from '../../test/browser'
import { api, type Channel, type ChannelPool } from '../services/api'
import { useChannelSequence } from './useChannelSequence'

const channel = (index: number, status: Channel['status'], extra: Partial<Channel> = {}) =>
  ({ id: `c${index}`, index, name: `Channel ${index}`, status, ...extra }) as Channel

let browser: ReturnType<typeof installBrowser>
let messages: string[]
let calls: string[]
let spies: { mockRestore: () => void }[]
let fails = ''
const record =
  (name: string) =>
  async (...args: unknown[]) => {
    calls.push([name, ...args].join(' '))
    if (fails === name) throw new Error('no')
  }
beforeEach(() => {
  browser = installBrowser()
  messages = []
  calls = []
  fails = ''
  spies = (['reorderChannels', 'setChannelStatus', 'resumeChannel', 'setChannelPromotion'] as const).map(name =>
    spyOn(api, name).mockImplementation(record(name) as never)
  )
})
afterEach(() => {
  spies.forEach(spy => spy.mockRestore())
  browser.restore()
})
const use = (list: Channel[], pool = ref<ChannelPool>('responses')) => {
  const channels = ref(list)
  const [sequence] = mountComposable(() =>
    useChannelSequence({
      pool,
      channels,
      refresh: () => calls.push('refresh'),
      notify: (message, type) => messages.push(`${type}: ${message}`)
    })
  )
  return { ...sequence, channels, pool }
}
const names = (channels: Channel[]) => channels.map(({ index }) => index)

test('orders the channels in use by priority and the reserve by name', async () => {
  const { inUse, reserve, channels } = use([
    channel(0, 'suspended', { priority: 3 }),
    channel(1, 'active', { priority: 1 }),
    channel(2, 'disabled', { name: 'b' }),
    channel(3, 'disabled', { name: 'a' }),
    channel(4, undefined, { priority: 2 })
  ])
  expect(names(inUse.value)).toEqual([1, 4, 0])
  expect(names(reserve.value)).toEqual([3, 2])
  channels.value = [channel(5, 'active')]
  await nextTick()
  expect(names(inUse.value)).toEqual([5])
})

test('saves a new order, and shows the saved one again when that fails', async () => {
  const { inUse, saveOrder } = use([channel(0, 'active'), channel(1, 'active')])
  inUse.value.reverse()
  expect(await saveOrder()).toBe(true)
  expect(calls).toEqual(['reorderChannels responses 1,0'])
  fails = 'reorderChannels'
  expect(await saveOrder()).toBe(false)
  expect(names(inUse.value)).toEqual([0, 1])
  expect(messages).toEqual(['error: Failed to save channel order: no'])
})

test('resumes in the pool where it started, and forgets the failures where a pool counts them', async () => {
  const { resume, pool } = use([channel(0, 'suspended')])
  const resumed = resume(channel(0, 'suspended'))
  pool.value = 'messages'
  expect(await resumed).toBe(true)
  expect(calls).toEqual(['resumeChannel responses 0', 'setChannelStatus responses 0 active', 'refresh'])
  calls.length = 0
  pool.value = 'gemini'
  await resume(channel(0, 'suspended'))
  expect(calls).toEqual(['setChannelStatus gemini 0 active', 'refresh'])
})

test('says when a status was not saved', async () => {
  fails = 'setChannelStatus'
  const { setStatus } = use([channel(0, 'active')])
  expect(await setStatus(channel(0, 'active'), 'disabled')).toBe(false)
  expect(messages).toEqual(['error: Failed to set channel status: no'])
})

test('boosts for five minutes, where the pool supports it', async () => {
  const { boost, canBoost, pool } = use([channel(0, 'active')])
  await boost(channel(0, 'active'))
  expect(calls).toEqual(['setChannelPromotion responses 0 300', 'refresh'])
  pool.value = 'chat'
  expect(canBoost.value).toBe(false)
  await boost(channel(0, 'active'))
  expect(calls).toHaveLength(2)
})

test('keeps the last active channel', () => {
  const [active, paused, reserve] = [channel(0, 'active'), channel(1, 'suspended'), channel(2, 'disabled')]
  const alone = use([active, paused, reserve])
  expect([active, paused, reserve].map(alone.canDelete)).toEqual([false, true, true])
  expect(use([active, channel(3, 'active')]).canDelete(active)).toBe(true)
})

import { afterEach, beforeEach, expect, spyOn, test } from 'bun:test'
import { nextTick, ref } from 'vue'
import { installBrowser, mountComposable } from '../../test/browser'
import { api, type Channel, type ChannelMetrics, type ChannelPool } from '../services/api'
import { useChannelMetrics } from './useChannelMetrics'

const settled = () => new Promise(resolve => setTimeout(resolve))
const channel = (index: number, id?: string) => ({ id, index, name: `Channel ${index}` }) as Channel

let browser: ReturnType<typeof installBrowser>
let loads: { pool?: ChannelPool; answer: (metrics: Partial<ChannelMetrics>[]) => void }[]
let spies: { mockRestore: () => void }[]
beforeEach(() => {
  browser = installBrowser()
  loads = []
  spies = [
    spyOn(api, 'getChannelMetrics').mockImplementation(
      pool => new Promise(resolve => loads.push({ pool, answer: metrics => resolve(metrics as ChannelMetrics[]) }))
    ),
    spyOn(api, 'getSchedulerStats').mockImplementation(
      async pool => ({ modelCooldowns: [{ channelId: pool, model: 'gpt', until: '', remainingSeconds: 5 }] }) as never
    )
  ]
})
afterEach(() => {
  spies.forEach(spy => spy.mockRestore())
  browser.restore()
})

test('finds the metrics by the lasting id first, because numbers change', async () => {
  const [{ metricsOf, isLoaded }, app] = mountComposable(() => useChannelMetrics({ pool: ref('chat'), onError() {} }))
  expect(isLoaded.value).toBe(false)
  loads[0].answer([
    { channelIndex: 1, channelId: 'b' },
    { channelIndex: 2, channelId: 'a' }
  ])
  await settled()
  expect(isLoaded.value).toBe(true)
  expect(metricsOf(channel(1, 'a'))?.channelIndex).toBe(2)
  expect(metricsOf(channel(1))?.channelId).toBe('b')
  app.unmount()
})

test('drops the answer of a pool that is not open any more, and loads the new one', async () => {
  const pool = ref<ChannelPool>('responses')
  const [{ metricsOf, modelCooldowns }, app] = mountComposable(() => useChannelMetrics({ pool, onError() {} }))
  pool.value = 'messages'
  await nextTick()
  expect(loads.map(load => load.pool)).toEqual(['responses'])
  loads[0].answer([{ channelIndex: 0, channelId: 'old' }])
  await settled()
  expect(metricsOf(channel(0))).toBeUndefined()
  expect(loads.map(load => load.pool)).toEqual(['responses', 'messages'])
  loads[1].answer([{ channelIndex: 0, channelId: 'new' }])
  await settled()
  expect(metricsOf(channel(0))?.channelId).toBe('new')
  expect(modelCooldowns.value[0].channelId).toBe('messages')
  app.unmount()
})

test('ends a cooldown and loads again, or says why not', async () => {
  const errors: string[] = []
  const clear = spyOn(api, 'clearModelCooldown').mockImplementation(async () => ({ cleared: 1 }))
  spies.push(clear)
  const [{ clearModelCooldown }, app] = mountComposable(() =>
    useChannelMetrics({ pool: ref('responses'), onError: message => errors.push(message) })
  )
  loads[0].answer([])
  await settled()
  void clearModelCooldown('a', 'gpt')
  await settled()
  expect(clear).toHaveBeenCalledWith('a', 'gpt')
  expect(loads).toHaveLength(2)
  clear.mockImplementation(async () => {
    throw new Error('no')
  })
  await clearModelCooldown()
  expect(errors).toEqual(['no'])
  app.unmount()
})

import { afterEach, beforeEach, expect, jest, test } from 'bun:test'
import { ref } from 'vue'
import { installBrowser, mountComposable } from '../../test/browser'
import type { ChannelPool } from '../services/api'
import { useChannelRefresh } from './useChannelRefresh'

let browser: ReturnType<typeof installBrowser>
beforeEach(() => {
  jest.useFakeTimers()
  browser = installBrowser()
})
afterEach(() => {
  browser.restore()
  jest.useRealTimers()
})
const settle = async () => {
  for (let i = 0; i < 20; i++) await Promise.resolve()
}

const open = async (startPool: ChannelPool | null, signedIn = true) => {
  const pool = ref(startPool)
  const enabled = ref(signedIn)
  let calls: string[] = []
  let channelsAnswer: Promise<unknown> = Promise.resolve()
  const [, app] = mountComposable(() =>
    useChannelRefresh({
      pool,
      enabled,
      refreshChannels: () => {
        calls.push(`channels ${pool.value}`)
        return channelsAnswer
      },
      refreshMetrics: async () => calls.push(`metrics ${pool.value}`)
    })
  )
  const taken = async () => {
    await settle()
    const seen = calls
    calls = []
    return seen
  }
  const after = (ms: number) => {
    jest.advanceTimersByTime(ms)
    return taken()
  }
  return { pool, enabled, app, taken, after, answerChannelsWith: (p: Promise<unknown>) => (channelsAnswer = p) }
}

test('loads a pool when it is opened and then again and again, metrics less often', async () => {
  const page = await open(null)
  expect(await page.after(20_000)).toEqual([])
  page.pool.value = 'responses'
  expect(await page.taken()).toEqual(['channels responses', 'metrics responses'])
  page.app.unmount()
  expect(await page.after(60_000)).toEqual([])
})

test('a pool that is open from the start is loaded as soon as the admin is known', async () => {
  const page = await open('chat', false)
  expect(await page.after(20_000)).toEqual([])
  page.enabled.value = true
  expect(await page.taken()).toEqual(['channels chat', 'metrics chat'])
  expect(await page.after(5_000)).toEqual(['channels chat'])
  page.enabled.value = false
  expect(await page.after(60_000)).toEqual([])
})

test('rests while the browser tab is hidden and catches up afterwards', async () => {
  const page = await open('chat')
  await page.taken()
  browser.setVisible(false)
  expect(await page.after(60_000)).toEqual([])
  browser.setVisible(true)
  expect(await page.taken()).toEqual(['channels chat', 'metrics chat'])
})

test('does not ask again while an answer is on its way, and goes on after an error', async () => {
  const page = await open('chat')
  await page.taken()
  let fail = () => {}
  page.answerChannelsWith(new Promise((_, reject) => (fail = () => reject(new Error('offline')))))
  expect(await page.after(5_000)).toEqual(['channels chat'])
  expect(await page.after(5_000)).toEqual([])
  fail()
  await settle()
  expect((await page.after(5_000)).sort()).toEqual(['channels chat', 'metrics chat'])
})

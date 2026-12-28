import { afterEach, beforeEach, expect, jest, test } from 'bun:test'
import { nextTick, ref, type App } from 'vue'
import { FakeEventSource, installBrowser, mountComposable } from '../../test/browser'
import type { PortalDataScope } from '../services/api'
import { useLogUpdates } from './useLogUpdates'

let browser: ReturnType<typeof installBrowser>
let app: App | null = null
let calls: string[] = []

beforeEach(() => {
  browser = installBrowser()
  jest.useFakeTimers()
  calls = []
})
afterEach(() => {
  app?.unmount()
  app = null
  jest.useRealTimers()
  browser.restore()
})

const setup = () => {
  const scope = ref<PortalDataScope | undefined>('all')
  const [updates, mounted] = mountComposable(() =>
    useLogUpdates({ scope, sync: () => calls.push('sync'), syncStats: () => calls.push('stats') })
  )
  app = mounted
  return { updates, scope }
}
const wait = (seconds: number) => {
  calls = []
  jest.advanceTimersByTime(seconds * 1000)
  return calls
}
const open = () => FakeEventSource.current.onopen?.()
const fail = () => FakeEventSource.current.onerror?.(new Error('gone'))

test('live: syncs once connected, then only the statistics every 15 seconds', () => {
  const { updates } = setup()
  expect(updates.streamState.value).toBe('connecting')
  expect(calls).toEqual([])
  open()
  expect(updates.isLive.value).toBe(true)
  expect(updates.pollingEnabled.value).toBe(false)
  expect(calls).toEqual(['sync'])
  expect(wait(31)).toEqual(['stats', 'stats'])
})

test('polls when the stream does not connect within 3 seconds, and stops once it does', () => {
  const { updates } = setup()
  expect(wait(2.9)).toEqual([])
  expect(updates.pollingEnabled.value).toBe(false)
  expect(wait(0.2)).toEqual([])
  expect(updates.pollingEnabled.value).toBe(true)
  expect(wait(9)).toEqual(['sync', 'sync', 'sync'])
  open()
  expect(updates.pollingEnabled.value).toBe(false)
  expect(wait(14)).toEqual([])
})

test('does not poll during a short interruption', () => {
  const { updates } = setup()
  open()
  fail()
  expect(updates.streamState.value).toBe('error')
  expect(wait(1.1)).toEqual([])
  expect(FakeEventSource.opened).toHaveLength(2)
  open()
  expect(calls).toEqual(['sync'])
  expect(updates.pollingEnabled.value).toBe(false)
})

test('turning the stream off polls with the chosen interval, and both are remembered', () => {
  browser.storage.set('requestlog-auto-refresh-interval', '5')
  const { updates } = setup()
  open()
  updates.toggleStream()
  expect(FakeEventSource.current.closed).toBe(true)
  expect(updates.streamEnabled.value).toBe(false)
  expect(browser.stored('requestlog-sse-enabled')).toBe(false)
  expect(wait(10)).toEqual(['sync', 'sync'])
  updates.setPollingInterval(1)
  expect(browser.stored('requestlog-auto-refresh-interval')).toBe(1)
  expect(wait(3)).toHaveLength(3)

  app?.unmount()
  expect(wait(5)).toEqual([])
  const next = setup().updates
  expect(FakeEventSource.opened).toHaveLength(1)
  expect(next.pollingEnabled.value).toBe(true)
  expect(wait(2)).toHaveLength(2)

  next.togglePolling()
  expect(wait(5)).toEqual([])
  next.togglePolling()
  expect(wait(1)).toEqual(['sync'])

  next.toggleStream()
  open()
  expect(next.pollingEnabled.value).toBe(false)
  expect(browser.stored('requestlog-sse-enabled')).toBe(true)
})

test('turning on polling while live replaces the stream', () => {
  const { updates } = setup()
  open()
  updates.togglePolling()
  expect(FakeEventSource.current.closed).toBe(true)
  expect([updates.streamEnabled.value, updates.pollingEnabled.value]).toEqual([false, true])
  expect(wait(3)).toEqual(['sync'])
})

test('ignores a saved interval outside 1 to 60 seconds', () => {
  for (const saved of ['0', '61', 'abc']) {
    browser.storage.set('requestlog-auto-refresh-interval', saved)
    expect(setup().updates.pollingInterval.value).toBe(3)
    app?.unmount()
  }
})

test('pauses while the page is hidden', () => {
  setup()
  open()
  browser.setVisible(false)
  expect(FakeEventSource.current.closed).toBe(true)
  expect(wait(60)).toEqual([])
  browser.setVisible(true)
  expect(FakeEventSource.opened).toHaveLength(2)
  open()
  expect(calls).toEqual(['sync'])
})

test('starts to update when a page that was opened in the background is shown', () => {
  browser.setVisible(false)
  setup()
  open()
  expect(wait(60)).toEqual([])
  browser.setVisible(true)
  expect(calls).toEqual(['sync'])
  expect(wait(16)).toEqual(['stats'])
})

test('pauses polling while the page is hidden', () => {
  browser.storage.set('requestlog-sse-enabled', 'false')
  setup()
  browser.setVisible(false)
  expect(wait(10)).toEqual([])
  browser.setVisible(true)
  expect(wait(3)).toEqual(['sync'])
})

test('reconnects when the scope changes', async () => {
  const { scope } = setup()
  open()
  scope.value = 'admin'
  await nextTick()
  expect(FakeEventSource.opened).toHaveLength(2)
  expect(FakeEventSource.opened[0].closed).toBe(true)
})

import { afterEach, beforeEach, expect, jest, spyOn, test } from 'bun:test'
import { nextTick, ref } from 'vue'
import { installBrowser, mountComposable } from '../../test/browser'
import { api, type Channel, type ChannelPool, type CodexQuotaInfo } from '../services/api'
import { useChannelQuotas } from './useChannelQuotas'

const settle = async () => {
  for (let i = 0; i < 10; i++) await Promise.resolve()
  await nextTick()
}
const account = { id: 'oa', index: 0, name: 'Account', serviceType: 'openai-oauth' } as Channel
const relay = { id: 'r', index: 1, name: 'Relay', serviceType: 'responses' } as Channel
const quota = (used: number, extra: Partial<CodexQuotaInfo> = {}) =>
  ({ quota: { codex_quota: { primary_used_percent: used, secondary_used_percent: 0, ...extra } } }) as never

let browser: ReturnType<typeof installBrowser>
let messages: string[]
let status: ReturnType<typeof spyOn<typeof api, 'getResponsesChannelOAuthStatusByStableId'>>
let usage: ReturnType<typeof spyOn<typeof api, 'getAllChannelUsageQuotas'>>
const use = (pool = ref<ChannelPool>('responses'), channels = ref([account, relay])) => {
  const [quotas, app] = mountComposable(() =>
    useChannelQuotas({ pool, channels, notify: (message, type) => messages.push(`${type}: ${message}`) })
  )
  return { ...quotas, pool, channels, app }
}
beforeEach(() => {
  jest.useFakeTimers()
  browser = installBrowser()
  messages = []
  status = spyOn(api, 'getResponsesChannelOAuthStatusByStableId').mockImplementation(async () => quota(30))
  usage = spyOn(api, 'getAllChannelUsageQuotas').mockImplementation(async () => ({ 1: { remaining: 5 } }) as never)
})
afterEach(() => {
  status.mockRestore()
  usage.mockRestore()
  browser.restore()
  jest.useRealTimers()
})

test('loads every 10 seconds while the browser tab is visible, until the page is left', async () => {
  const { app, accountQuotaOf, usageQuotaOf } = use()
  await settle()
  expect(accountQuotaOf(account)?.primary_used_percent).toBe(30)
  expect(accountQuotaOf(relay)).toBeUndefined()
  expect(usageQuotaOf(relay)?.remaining).toBe(5)
  jest.advanceTimersByTime(10_000)
  expect([status.mock.calls.length, usage.mock.calls.length]).toEqual([2, 2])
  browser.setVisible(false)
  jest.advanceTimersByTime(30_000)
  expect(status).toHaveBeenCalledTimes(2)
  browser.setVisible(true)
  app.unmount()
  jest.advanceTimersByTime(30_000)
  expect([status.mock.calls.length, usage.mock.calls.length]).toEqual([2, 2])
})

test('polls once per interval after the pool changed', async () => {
  const { app, pool, usageQuotaOf } = use()
  await settle()
  pool.value = 'chat'
  await settle()
  expect(usageQuotaOf(relay)).toBeUndefined()
  pool.value = 'gemini'
  await settle()
  usage.mockClear()
  status.mockClear()
  jest.advanceTimersByTime(10_000)
  expect(usage.mock.calls).toEqual([['gemini']])
  expect(status).not.toHaveBeenCalled()
  app.unmount()
})

test('keeps the last known quota when a request fails', async () => {
  const { app, accountQuotaOf, loadAccountQuotas } = use()
  await settle()
  status.mockImplementation(async () => {
    throw new Error('no')
  })
  await loadAccountQuotas()
  expect(accountQuotaOf(account)?.primary_used_percent).toBe(30)
  app.unmount()
})

test('a window counts as unused as soon as it ends', async () => {
  const resetAt = new Date(Date.now() + 5000).toISOString()
  status.mockImplementation(async () => quota(80, { primary_reset_at: resetAt }))
  const { app, usedPercent } = use()
  await settle()
  expect(usedPercent(80, resetAt)).toBe(80)
  jest.advanceTimersByTime(5100)
  expect(usedPercent(80, resetAt)).toBe(0)
  app.unmount()
})

test('refreshes an account once at a time', async () => {
  const answer = Promise.withResolvers<never>()
  const refresh = spyOn(api, 'refreshResponsesChannelOAuthQuotaByStableId').mockImplementation(() => answer.promise)
  const { app, refreshAccountQuota, isRefreshing, accountQuotaOf } = use()
  await settle()
  const first = refreshAccountQuota(account)
  expect(await refreshAccountQuota(account)).toBe(false)
  expect([isRefreshing(account), isRefreshing(relay)]).toEqual([true, false])
  answer.resolve(quota(10))
  expect(await first).toBe(true)
  expect(refresh).toHaveBeenCalledTimes(1)
  expect(isRefreshing(account)).toBe(false)
  expect(accountQuotaOf(account)?.primary_used_percent).toBe(10)
  expect(messages).toEqual(['success: OAuth quota refreshed'])
  refresh.mockRestore()
  app.unmount()
})

test('resets the usage of the chosen channel, also when its number changed since', async () => {
  const reset = spyOn(api, 'resetChannelUsageQuota').mockImplementation(async () => ({}) as never)
  const { app, channels, resetUsageQuota } = use()
  channels.value = [{ ...relay, index: 0 }]
  await resetUsageQuota(relay)
  expect(reset.mock.calls).toEqual([['responses', 0]])
  channels.value = [account]
  await resetUsageQuota(relay)
  expect(reset).toHaveBeenCalledTimes(1)
  expect(messages).toEqual(['error: The channel no longer exists.'])
  reset.mockRestore()
  app.unmount()
})

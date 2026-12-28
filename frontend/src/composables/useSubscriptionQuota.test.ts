import { afterEach, beforeEach, expect, spyOn, test } from 'bun:test'
import { ref } from 'vue'
import {
  api,
  type ForwardProxyClaudeUsageAccount,
  type ForwardProxyCodexUsageAccount,
  type ForwardProxyCodexUsageResponse
} from '../services/api'
import { applyForwardProxyConfig, subscriptionAliases } from './useSubscriptionAccounts'
import { useSubscriptionQuota } from './useSubscriptionQuota'

const quota = { plan_type: 'plus' } as ForwardProxyCodexUsageAccount['quota']
const codex = (accountId: string, updatedAt = '2026-12-28T01:00:00Z', extra = {}) =>
  ({ accountId, maskedAccountId: `${accountId}…`, quota, updatedAt, ...extra }) as ForwardProxyCodexUsageAccount
const claude = (organizationId: string, updatedAt = '2026-12-28T01:00:00Z') =>
  ({ organizationId, maskedOrganizationId: `${organizationId}…`, quota, updatedAt }) as ForwardProxyClaudeUsageAccount

let usage: ReturnType<typeof spyOn<typeof api, 'getForwardProxyCodexUsage'>>
let hideRequest: ReturnType<typeof spyOn<typeof api, 'hideForwardProxySubscriptionAccount'>>
let silenced: ReturnType<typeof spyOn>[]

beforeEach(() => {
  usage = spyOn(api, 'getForwardProxyCodexUsage')
  hideRequest = spyOn(api, 'hideForwardProxySubscriptionAccount')
  silenced = [
    spyOn(console, 'warn').mockImplementation(() => {}),
    spyOn(console, 'error').mockImplementation(() => {})
  ]
  answer({ accounts: [codex('b'), codex('a')], claudeAccounts: [claude('org')], aliases: { 'codex:a': 'Work' } })
})
afterEach(() => {
  for (const spy of [usage, hideRequest, ...silenced]) spy.mockRestore()
  applyForwardProxyConfig(null)
})

const answer = (response: Partial<ForwardProxyCodexUsageResponse>) =>
  usage.mockResolvedValue({ running: true, accounts: [], ...response } as ForwardProxyCodexUsageResponse)
const keys = (subscriptions: ReturnType<typeof useSubscriptionQuota>) =>
  subscriptions.accounts.value.map(account => account.key)

test('loads the accounts of both providers with names and plans', async () => {
  const subscriptions = useSubscriptionQuota(ref(true))
  await subscriptions.refresh()
  expect(keys(subscriptions)).toEqual(['codex:a', 'codex:b', 'claude:org'])
  expect(subscriptions.accounts.value.map(account => account.plan)).toEqual(['plus', 'plus', undefined])
  expect(subscriptions.accounts.value[2].maskedAccountId).toBe('org…')
  expect(subscriptionAliases.value).toEqual({ 'codex:a': 'Work' })
})

test('takes live changes without a request, and ignores older ones', async () => {
  const subscriptions = useSubscriptionQuota(ref(true))
  await subscriptions.refresh()
  const planOf = () => subscriptions.accounts.value[0].plan
  subscriptions.receive({ provider: 'codex', accounts: [codex('a', '2026-12-28T02:00:00Z', { planType: 'pro' })] })
  expect(planOf()).toBe('pro')
  subscriptions.receive({ provider: 'codex', accounts: [codex('a', '2026-12-28T01:30:00Z', { planType: 'free' })] })
  expect(planOf()).toBe('pro')
  subscriptions.receive({ provider: 'claude', accounts: [claude('org2')] })
  expect(keys(subscriptions)).toEqual(['codex:a', 'codex:b', 'claude:org', 'claude:org2'])
  expect(usage).toHaveBeenCalledTimes(1)
})

test('shows only accounts whose quota is known', async () => {
  answer({ accounts: [codex('a', undefined, { quota: undefined }), codex('b')] })
  const subscriptions = useSubscriptionQuota(ref(true))
  await subscriptions.refresh()
  expect(keys(subscriptions)).toEqual(['codex:b'])
})

test('nothing is loaded for other users, and an admin who loses the role keeps no copy', async () => {
  const isAdmin = ref(false)
  const subscriptions = useSubscriptionQuota(isAdmin)
  await subscriptions.refresh()
  subscriptions.receive({ provider: 'codex', accounts: [codex('a')] })
  expect(usage).not.toHaveBeenCalled()

  isAdmin.value = true
  expect(keys(subscriptions)).toEqual([])
  await subscriptions.refresh()
  isAdmin.value = false
  expect(keys(subscriptions)).toEqual([])
  await subscriptions.refresh()
  isAdmin.value = true
  expect(keys(subscriptions)).toEqual([])

  // The role ends while the answer is on its way.
  const slow = Promise.withResolvers<ForwardProxyCodexUsageResponse>()
  usage.mockReturnValueOnce(slow.promise)
  const refreshed = subscriptions.refresh()
  isAdmin.value = false
  slow.resolve({ running: true, accounts: [codex('a')] } as ForwardProxyCodexUsageResponse)
  await refreshed
  isAdmin.value = true
  expect(keys(subscriptions)).toEqual([])
})

test('a hidden account comes back when it is used again', async () => {
  hideRequest.mockResolvedValue({ hiddenAccounts: { 'codex:a': '2026-12-28T01:30:00Z' } } as never)
  const subscriptions = useSubscriptionQuota(ref(true))
  await subscriptions.refresh()
  const hidden = subscriptions.hide('codex', 'a')
  subscriptions.hide('codex', 'a')
  expect(subscriptions.hiding.value.has('codex:a')).toBe(true)
  await hidden
  expect(hideRequest).toHaveBeenCalledTimes(1)
  expect(subscriptions.hiding.value.size).toBe(0)
  expect(keys(subscriptions)).toEqual(['codex:b', 'claude:org'])
  subscriptions.receive({ provider: 'codex', accounts: [codex('a', '2026-12-28T02:00:00Z')] })
  expect(keys(subscriptions)).toContain('codex:a')
})

test('says when an account could not be hidden', async () => {
  hideRequest.mockRejectedValue(new Error('no'))
  const subscriptions = useSubscriptionQuota(ref(true))
  await subscriptions.refresh()
  await subscriptions.hide('codex', 'a')
  expect(subscriptions.hideFailed.value).toBe(true)
  expect(keys(subscriptions)).toContain('codex:a')
})

import { afterEach, describe, expect, test } from 'bun:test'
import {
  applyForwardProxyConfig,
  applySubscriptionAccountProfiles,
  applySubscriptionAliases
} from '../composables/useSubscriptionAccounts'
import type { SubscriptionQuotaAccount } from '../composables/useSubscriptionQuota'
import { describeSubscriptionUsage } from './subscriptionUsage'

const now = Date.parse('2026-09-16T12:00:00Z')
const timeZone = 'Asia/Singapore'
const dateTime = (iso: string) =>
  new Date(iso).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short', timeZone })

const quota = { primary_used_percent: 94, secondary_used_percent: 17.5 }
const codex: SubscriptionQuotaAccount = {
  key: 'codex:acc-1',
  provider: 'codex',
  accountId: 'acc-1',
  maskedAccountId: 'acc…1',
  plan: 'plus',
  updatedAt: '2026-09-16T11:40:00Z',
  quota
}

describe('describeSubscriptionUsage', () => {
  afterEach(() => applyForwardProxyConfig(null))

  test('uses column defaults for missing lengths without adding them to tooltip labels', () => {
    const { windows } = describeSubscriptionUsage(codex, now)
    expect(windows[0]).toMatchObject({ duration: '5h', label: '5-hour limit' })
    expect(windows[1]).toMatchObject({ duration: '7d', label: 'Weekly limit' })

    const unusual = describeSubscriptionUsage({ ...codex, quota: { ...quota, secondary_window_minutes: 2880 } }, now)
    expect(unusual.windows[1]).toMatchObject({ duration: '2d', label: 'Weekly limit (2d)' })
  })

  test('shows remaining quota in column order but colours each window by usage', () => {
    const { windows } = describeSubscriptionUsage(codex, now)
    expect(windows).toHaveLength(2)
    expect(windows[0]).toMatchObject({
      key: 'acc-1-primary',
      remaining: 6,
      percent: '6',
      available: '6% available',
      severity: 'error'
    })
    expect(windows[1]).toMatchObject({
      key: 'acc-1-secondary',
      remaining: 82.5,
      percent: '82.50',
      available: '82.50% available',
      severity: 'success'
    })
  })

  test('refills only the elapsed window and keeps its reset time without a countdown', () => {
    const past = '2026-09-16T11:55:00Z'
    const future = '2026-09-18T13:00:00Z'
    const { windows } = describeSubscriptionUsage(
      { ...codex, quota: { ...quota, secondary_used_percent: 78, primary_reset_at: past, secondary_reset_at: future } },
      now
    )
    const clock = new Date(past).toLocaleTimeString(undefined, { timeStyle: 'short', timeZone })
    expect(windows[0]).toMatchObject({
      remaining: 100,
      percent: '100',
      available: '100% available',
      severity: 'success',
      resetTarget: clock,
      reset: `Resets ${clock}`,
      timeLeft: '',
      untilReset: '',
      countdown: ''
    })
    expect(windows[1]).toMatchObject({
      remaining: 22,
      percent: '22',
      available: '22% available',
      severity: 'warning',
      resetTarget: dateTime(future),
      reset: `Resets ${dateTime(future)}`,
      timeLeft: '2d 1h',
      untilReset: 'Resets in 2d 1h',
      countdown: '(in 2d 1h)'
    })
  })

  test('leaves every reset text empty for missing and unreadable times', () => {
    const { windows } = describeSubscriptionUsage({ ...codex, quota: { ...quota, secondary_reset_at: 'unknown' } }, now)
    for (const window of windows) {
      expect(window).toMatchObject({ resetTarget: '', reset: '', timeLeft: '', untilReset: '', countdown: '' })
    }
  })

  test('distinguishes unreported banked resets from a reported zero', () => {
    const missing = describeSubscriptionUsage(codex, now)
    expect(missing.bankedResets).toBeNull()
    expect(missing.creditsExpiryRows).toEqual([])

    const spent = describeSubscriptionUsage(
      { ...codex, quota: { ...quota, rate_limit_reset_credits: { available_count: 0, total_earned_count: 3 } } },
      now
    )
    expect(spent.bankedResets).toEqual({ value: '0 of 3', expiry: '', countdown: '', expiringSoon: false })
    expect(spent.creditsExpiryRows).toEqual([])
  })

  test('heads the banked resets with the soonest expiry and gives each other credit its own row', () => {
    const first = '2026-09-17T12:00:00Z'
    const soon = '2026-09-18T12:00:00Z'
    const later = '2026-09-24T12:00:00Z'
    const account: SubscriptionQuotaAccount = {
      ...codex,
      quota: {
        ...quota,
        rate_limit_reset_credits: {
          available_count: 4,
          total_earned_count: 6,
          credits: [later, first, soon, 'unknown'].map(expires_at => ({ expires_at }))
        }
      }
    }

    const { bankedResets, creditsExpiryRows } = describeSubscriptionUsage(account, now)
    expect(bankedResets).toEqual({
      value: '4 of 6',
      expiry: `expires ${dateTime(first)}`,
      countdown: '(in 1d)',
      expiringSoon: true
    })
    expect(creditsExpiryRows).toEqual([
      { key: 'acc-1-expiry-0', value: dateTime(soon), countdown: '(in 2d)', expiringSoon: true },
      { key: 'acc-1-expiry-1', value: dateTime(later), countdown: '(in 8d)', expiringSoon: false },
      { key: 'acc-1-expiry-2', value: 'unknown', countdown: '', expiringSoon: false }
    ])
  })

  test('keeps the captured Codex plan out of the alias and names it once beside the masked ID', () => {
    applySubscriptionAccountProfiles([{ ...codex, planType: 'plus' }])
    applySubscriptionAliases({ 'codex:acc-1': 'Work' })
    expect(describeSubscriptionUsage(codex, now)).toMatchObject({
      name: 'Codex · Work',
      plan: 'plus',
      title: 'Codex · Work [plus] · acc…1'
    })
  })

  test('omits the plan for Claude and falls back to the organization ID when no mask is available', () => {
    const claude: SubscriptionQuotaAccount = {
      key: 'claude:org-1',
      provider: 'claude',
      accountId: 'org-1',
      maskedAccountId: '',
      plan: undefined,
      updatedAt: codex.updatedAt,
      quota
    }
    applySubscriptionAliases({ 'claude:org-1': 'Lab' })
    expect(describeSubscriptionUsage(claude, now)).toMatchObject({
      name: 'Claude · Lab',
      plan: undefined,
      title: 'Claude · Lab · org-1'
    })
  })

  test('ages the same observation against the clock supplied by the view', () => {
    expect(describeSubscriptionUsage(codex, now).observedAge).toBe('Observed 20m ago')
    expect(describeSubscriptionUsage(codex, now + 60_000).observedAge).toBe('Observed 21m ago')
  })
})

import { describe, expect, test } from 'bun:test'
import { isQuotaAccountHidden, mergeHiddenQuotaAccounts, mergeSubscriptionQuotaAccounts } from './subscriptionQuota'

const account = (id: string, second: number, used: number) => ({
  id,
  updatedAt: `2026-10-22T00:00:${String(second).padStart(2, '0')}Z`,
  used
})
const identity = (value: ReturnType<typeof account>) => value.id

describe('subscription quota snapshots', () => {
  test('applies each observation immediately, including a quota reset', () => {
    let current = [account('a', 1, 80)]
    for (let second = 2; second <= 30; second++) {
      current = mergeSubscriptionQuotaAccounts(current, [account('a', second, 0)], identity, 16)
      expect(current[0]).toEqual(account('a', second, 0))
    }
  })

  test('does not let a stale API response or event overwrite newer SSE data', () => {
    const current = [account('new-account', 10, 70), account('a', 9, 50)]
    const incoming = [account('a', 1, 20), account('b', 2, 10)]
    expect(mergeSubscriptionQuotaAccounts(current, incoming, identity, 16)).toEqual([...current, incoming[1]])
  })

  test('loads all accounts initially and follows the bounded snapshot size when pruning', () => {
    const initial = [account('a', 1, 10), account('b', 2, 20)]
    const current = mergeSubscriptionQuotaAccounts([], initial, identity, 2)
    expect(current.map(identity)).toEqual(['b', 'a'])
    const updated = mergeSubscriptionQuotaAccounts(current, [account('b', 3, 30), account('c', 4, 40)], identity, 2)
    expect(updated.map(identity)).toEqual(['c', 'b'])
  })

  test('preserves ordering between Go timestamps within the same millisecond', () => {
    const newer = { ...account('a', 1, 50), updatedAt: '2026-10-22T00:00:01.123456789Z' }
    const older = { ...account('a', 1, 20), updatedAt: '2026-10-22T00:00:01.123456001Z' }
    expect(mergeSubscriptionQuotaAccounts([newer], [older], identity, 16)).toEqual([newer])
    expect(mergeSubscriptionQuotaAccounts([older], [newer], identity, 16)).toEqual([newer])
  })
})

describe('hidden subscription accounts', () => {
  test('hides only observations at or before the saved cutoff, including nanosecond precision', () => {
    const cutoff = '2026-10-22T00:00:01.123456789Z'
    expect(isQuotaAccountHidden('2026-10-22T00:00:01.123456788Z', cutoff)).toBe(true)
    expect(isQuotaAccountHidden(cutoff, cutoff)).toBe(true)
    expect(isQuotaAccountHidden('2026-10-22T00:00:01.123456790Z', cutoff)).toBe(false)
    expect(isQuotaAccountHidden(cutoff)).toBe(false)
  })

  test('a stale fetch or another provider cannot undo a hide', () => {
    const current = { 'claude:a': '2026-10-22T00:00:10Z' }
    const merged = mergeHiddenQuotaAccounts(current, {
      'claude:a': '2026-10-22T00:00:01Z',
      'codex:a': '2026-10-22T00:00:11Z'
    })
    expect(merged).toEqual({ ...current, 'codex:a': '2026-10-22T00:00:11Z' })
    expect(mergeHiddenQuotaAccounts(merged, {})).toEqual(merged)
    expect(current).toEqual({ 'claude:a': '2026-10-22T00:00:10Z' })
  })

  test('hide, refresh, and fresh observations preserve usage and restore the chip', () => {
    let accounts = [account('a', 1, 55)]
    const hidden = mergeHiddenQuotaAccounts({}, { 'claude:a': account('a', 2, 0).updatedAt })
    const visible = () => accounts.filter(a => !isQuotaAccountHidden(a.updatedAt, hidden[`claude:${a.id}`]))
    expect(visible()).toEqual([])
    accounts = mergeSubscriptionQuotaAccounts(accounts, [account('a', 1, 55)], identity, 8)
    expect(visible()).toEqual([])
    accounts = mergeSubscriptionQuotaAccounts(accounts, [account('a', 3, 60)], identity, 8)
    expect(visible()).toEqual([account('a', 3, 60)])
    accounts = mergeSubscriptionQuotaAccounts(accounts, [account('a', 1, 55)], identity, 8)
    expect(visible()).toEqual([account('a', 3, 60)])
  })
})

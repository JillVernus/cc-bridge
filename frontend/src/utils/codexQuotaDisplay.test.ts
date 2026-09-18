import { describe, expect, test } from 'bun:test'

import {
  codexAccountDisplayName,
  codexAccountPlanLabel,
  formatCodexExpiry,
  summarizeCodexResetCredits,
  codexUsageColor,
  effectiveCodexUsedPercent,
  formatCodexObservedAge,
  formatCodexPercent,
  formatCodexResetCountdown,
  formatCodexResetTarget,
  formatCodexWindowDuration,
  isCodexCreditExpiringSoon,
  parseCodexResetTimestamp,
  summarizeCodexUsage
} from './codexQuotaDisplay'

const now = Date.parse('2026-09-16T12:00:00Z')

describe('codexQuotaDisplay', () => {
  test('formats percentages without trailing noise', () => {
    expect(formatCodexPercent(42)).toBe('42')
    expect(formatCodexPercent(42.5)).toBe('42.50')
    expect(formatCodexPercent(-1)).toBe('0')
    expect(formatCodexPercent(140)).toBe('100')
    expect(formatCodexPercent(Number.NaN)).toBe('0')
  })

  test('colours usage at the same thresholds as the OAuth status dialog', () => {
    expect(codexUsageColor(0)).toBe('success')
    expect(codexUsageColor(69)).toBe('success')
    expect(codexUsageColor(70)).toBe('warning')
    expect(codexUsageColor(89)).toBe('warning')
    expect(codexUsageColor(90)).toBe('error')
  })

  test('treats a window whose reset time has passed as empty', () => {
    expect(effectiveCodexUsedPercent(88, '2026-09-16T13:00:00Z', now)).toBe(88)
    expect(effectiveCodexUsedPercent(88, '2026-09-16T11:00:00Z', now)).toBe(0)
    // No reset time: the last observed percentage is all we know.
    expect(effectiveCodexUsedPercent(88, undefined, now)).toBe(88)
    expect(effectiveCodexUsedPercent(88, 'not-a-date', now)).toBe(88)
  })

  test('formats window lengths using the largest sensible unit', () => {
    expect(formatCodexWindowDuration(300)).toBe('5h')
    expect(formatCodexWindowDuration(10080)).toBe('7d')
    expect(formatCodexWindowDuration(45)).toBe('45m')
    expect(formatCodexWindowDuration(0)).toBe('')
    expect(formatCodexWindowDuration(undefined)).toBe('')
  })

  test('counts down to a reset and stays empty once it has passed', () => {
    expect(formatCodexResetCountdown('2026-09-16T14:30:00Z', now)).toBe('2h 30m')
    expect(formatCodexResetCountdown('2026-09-18T13:00:00Z', now)).toBe('2d 1h')
    expect(formatCodexResetCountdown('2026-09-16T12:00:30Z', now)).toBe('30s')
    expect(formatCodexResetCountdown('2026-09-16T12:00:00Z', now)).toBe('')
    expect(formatCodexResetCountdown('2026-09-16T11:59:00Z', now)).toBe('')
    expect(formatCodexResetCountdown(undefined, now)).toBe('')
  })

  test('names the reset instant, with the date only when it is not today', () => {
    // Asserted against the same formatter rather than a literal, because the output is
    // locale-dependent and the test would otherwise only pass in one timezone.
    const sameDay = new Date(Date.parse('2026-09-16T17:40:00Z'))
    const nextWeek = new Date(Date.parse('2026-09-23T17:40:00Z'))

    // A 5h window resets within the day, where the time alone is what a reader wants.
    if (new Date(now).toDateString() === sameDay.toDateString()) {
      expect(formatCodexResetTarget('2026-09-16T17:40:00Z', now)).toBe(
        sameDay.toLocaleTimeString(undefined, { timeStyle: 'short' })
      )
    }

    // A weekly window resets days out: a bare time would be a lie by omission.
    expect(formatCodexResetTarget('2026-09-23T17:40:00Z', now)).toBe(
      nextWeek.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })
    )
    expect(formatCodexResetTarget('2026-09-23T17:40:00Z', now)).toContain(
      nextWeek.toLocaleDateString(undefined, { dateStyle: 'medium' })
    )

    expect(formatCodexResetTarget(undefined, now)).toBe('')
    expect(formatCodexResetTarget('not a date', now)).toBe('')
  })

  test('reports how stale an observation is', () => {
    expect(formatCodexObservedAge('2026-09-16T11:59:45Z', now)).toBe('15s')
    expect(formatCodexObservedAge('2026-09-16T11:30:00Z', now)).toBe('30m')
    expect(formatCodexObservedAge('2026-09-15T11:00:00Z', now)).toBe('1d 1h')
    // Clock skew must not render a negative age.
    expect(formatCodexObservedAge('2026-09-16T12:00:10Z', now)).toBe('0s')
    expect(formatCodexObservedAge(undefined, now)).toBe('')
  })

  test('summarizes both windows and reports the one closest to its limit', () => {
    const summary = summarizeCodexUsage(
      {
        primary_used_percent: 12,
        primary_window_minutes: 300,
        primary_reset_at: '2026-09-16T14:00:00Z',
        secondary_used_percent: 44,
        secondary_window_minutes: 10080,
        secondary_reset_at: '2026-09-19T14:00:00Z'
      },
      now
    )

    expect(summary.primary.usedPercent).toBe(12)
    expect(summary.primary.availablePercent).toBe(88)
    expect(summary.primary.windowMinutes).toBe(300)
    expect(summary.secondary.usedPercent).toBe(44)
    expect(summary.secondary.availablePercent).toBe(56)
    expect(summary.worstUsedPercent).toBe(44)
  })

  test('summarizing applies the reset rule per window', () => {
    // The 5h window has rolled over while the weekly one has not, which is the common case.
    const summary = summarizeCodexUsage(
      {
        primary_used_percent: 97,
        primary_reset_at: '2026-09-16T11:00:00Z',
        secondary_used_percent: 44,
        secondary_reset_at: '2026-09-19T14:00:00Z'
      },
      now
    )

    expect(summary.primary.usedPercent).toBe(0)
    expect(summary.primary.availablePercent).toBe(100)
    expect(summary.worstUsedPercent).toBe(44)
  })

  test('summarizing a missing snapshot reads as untouched rather than throwing', () => {
    const summary = summarizeCodexUsage(undefined, now)
    expect(summary.primary.availablePercent).toBe(100)
    expect(summary.secondary.availablePercent).toBe(100)
    expect(summary.worstUsedPercent).toBe(0)
  })

  test('labels an account with the shortest thing that still identifies it', () => {
    const account = {
      alias: 'Personal',
      name: 'Demo User',
      maskedEmail: 'j***@example.com',
      planType: 'plus',
      maskedAccountId: '00000000...0001',
      accountId: '00000000-0000-4000-8000-000000000001'
    }

    expect(codexAccountDisplayName(account)).toBe('Personal')
    expect(codexAccountDisplayName({ ...account, alias: '   ' })).toBe('Demo User')
    expect(codexAccountDisplayName({ ...account, alias: undefined, name: undefined })).toBe('j***@example.com')
    expect(codexAccountDisplayName({ planType: 'plus', maskedAccountId: '00000000...0001' })).toBe('plus')
    expect(codexAccountDisplayName({ maskedAccountId: '00000000...0001' })).toBe('00000000...0001')
    expect(codexAccountDisplayName({ accountId: 'raw-id' })).toBe('raw-id')
    expect(codexAccountDisplayName({})).toBe('')
  })

  test('summarizes banked reset credits, falling back to a per-credit expiry', () => {
    expect(
      summarizeCodexResetCredits({
        rate_limit_reset_credits: {
          available_count: 2,
          total_earned_count: 3,
          expires_at: '2026-09-21T14:00:00Z'
        }
      })
    ).toEqual({
      availableCount: 2,
      totalEarnedCount: 3,
      expiresAt: '2026-09-21T14:00:00Z',
      expiries: ['2026-09-21T14:00:00Z']
    })

    expect(
      summarizeCodexResetCredits({
        rate_limit_reset_credits: {
          available_count: 1,
          credits: [{}, { expires_at: '2026-09-22T09:00:00Z' }]
        }
      })
    ).toEqual({
      availableCount: 1,
      totalEarnedCount: 2,
      expiresAt: '2026-09-22T09:00:00Z',
      expiries: ['2026-09-22T09:00:00Z']
    })

    // Spent down to zero is a real reading, not a missing one.
    expect(summarizeCodexResetCredits({ rate_limit_reset_credits: { available_count: 0 } })).toEqual({
      availableCount: 0,
      totalEarnedCount: 0,
      expiresAt: undefined,
      expiries: []
    })

    // Only the usage endpoints report these, so absent is the normal case.
    expect(summarizeCodexResetCredits({})).toBeNull()
    expect(summarizeCodexResetCredits(undefined)).toBeNull()
  })

  test('orders banked reset expiries soonest first and de-duplicates them', () => {
    const credits = summarizeCodexResetCredits({
      rate_limit_reset_credits: {
        available_count: 3,
        credits: [
          { expires_at: '2026-10-01T12:00:00Z' },
          { expires_at: '2026-09-24T12:00:00Z' },
          { expires_at: '2026-10-01T12:00:00Z' },
          { expires_at: 'not-a-date' }
        ]
      }
    })

    // The soonest expiry is the one a single line should name — it is the credit you lose next.
    expect(credits?.expiresAt).toBe('2026-09-24T12:00:00Z')
    // An unparseable date sorts last rather than vanishing: it is still a reported expiry.
    expect(credits?.expiries).toEqual(['2026-09-24T12:00:00Z', '2026-10-01T12:00:00Z', 'not-a-date'])
  })

  test('shows the plan beside the name, but never in place of itself', () => {
    expect(codexAccountPlanLabel({ name: 'Demo User', planType: 'team' })).toBe('team')
    expect(codexAccountPlanLabel({ alias: 'Company', planType: 'team' })).toBe('team')
    expect(codexAccountPlanLabel({ maskedEmail: 'j***@example.com', planType: 'plus' })).toBe('plus')
    // With nothing else to go on, the display name *is* the plan, so `plus (plus)` is suppressed.
    expect(codexAccountPlanLabel({ planType: 'plus', maskedAccountId: '00000000...0001' })).toBe('')
    expect(codexAccountPlanLabel({ name: 'Demo User' })).toBe('')
    expect(codexAccountPlanLabel({})).toBe('')
  })

  test('formats expiries without seconds so a tooltip row stays on one line', () => {
    const formatted = formatCodexExpiry('2026-09-24T12:00:00Z')
    expect(formatted).toContain('2026')
    // Seconds are what made the row wide enough to ellipsise its own label.
    expect(formatted).not.toMatch(/:\d{2}:\d{2}/)
    // An unparseable value is still what upstream reported, so it passes through untouched.
    expect(formatCodexExpiry('whenever')).toBe('whenever')
  })

  test('flags a banked reset only while it is both unspent and close', () => {
    // Inside the window: worth drawing attention to, since a banked reset is use-it-or-lose-it.
    expect(isCodexCreditExpiringSoon('2026-09-18T12:00:00Z', now)).toBe(true)
    expect(isCodexCreditExpiringSoon('2026-09-19T11:59:00Z', now)).toBe(true)

    // Outside it: still banked, nothing to act on yet.
    expect(isCodexCreditExpiringSoon('2026-09-24T12:00:00Z', now)).toBe(false)

    // Already lapsed is not urgent — the credit is gone, not expiring.
    expect(isCodexCreditExpiringSoon('2026-09-15T12:00:00Z', now)).toBe(false)
    // Exactly now counts as lapsed, not as the most urgent case there is.
    expect(isCodexCreditExpiringSoon('2026-09-16T12:00:00Z', now)).toBe(false)

    // A date that cannot be read is not guessed at.
    expect(isCodexCreditExpiringSoon('whenever', now)).toBe(false)
    expect(isCodexCreditExpiringSoon(undefined, now)).toBe(false)
  })

  test('counts down to a banked reset expiry with the same helper as a window reset', () => {
    // The expiries the tooltip renders are ISO strings like any other instant here, so the time
    // left comes from one implementation rather than a second one for credits.
    expect(formatCodexResetCountdown('2026-09-18T18:00:00Z', now)).toBe('2d 6h')
    expect(formatCodexResetCountdown('2026-09-15T12:00:00Z', now)).toBe('')
  })

  test('parses reset timestamps defensively', () => {
    expect(parseCodexResetTimestamp('2026-09-16T12:00:00Z')).toBe(now)
    expect(parseCodexResetTimestamp('nonsense')).toBeNull()
    expect(parseCodexResetTimestamp(undefined)).toBeNull()
  })
})

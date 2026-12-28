// Display helpers for Codex subscription usage.
//
// The forward-proxy usage card and the OAuth status dialog show the same two windows, so the
// thresholds and the window/percentage formatting live here rather than being re-derived. `now`
// is always a parameter: a reset time that has passed means the window is empty again, and the
// caller owns the clock that decides when that happened.

export const clampPercent = (percent: number): number => {
  if (!Number.isFinite(percent)) return 0
  return Math.min(100, Math.max(0, percent))
}

export const formatCodexPercent = (percent: number): string => {
  const clamped = clampPercent(percent)
  return Number.isInteger(clamped) ? `${clamped}` : clamped.toFixed(2)
}

// Thresholds match the OAuth status dialog so the same usage reads the same colour in both views.
export const codexUsageColor = (usedPercent: number): string => {
  if (usedPercent >= 90) return 'error'
  if (usedPercent >= 70) return 'warning'
  return 'success'
}

export const parseCodexResetTimestamp = (resetAt?: string): number | null => {
  if (!resetAt) return null
  const timestamp = Date.parse(resetAt)
  if (!Number.isFinite(timestamp)) return null
  return timestamp
}

// A window whose reset time has passed is empty, even though the last observed snapshot still
// reports the old percentage — nothing refreshes it until the next relayed request.
export const effectiveCodexUsedPercent = (usedPercent: number, resetAt: string | undefined, now: number): number => {
  const resetTimestamp = parseCodexResetTimestamp(resetAt)
  if (resetTimestamp !== null && now >= resetTimestamp) return 0
  return clampPercent(usedPercent)
}

export const formatCodexWindowDuration = (minutes: number | undefined): string => {
  if (!minutes || minutes <= 0) return ''
  if (minutes >= 1440) return `${Math.round(minutes / 1440)}d`
  if (minutes >= 60) return `${Math.round(minutes / 60)}h`
  return `${minutes}m`
}

// Coarse duration for countdowns and ages: the largest two units, or seconds under a minute.
const formatDurationSeconds = (totalSeconds: number): string => {
  const seconds = Math.max(0, Math.floor(totalSeconds))
  if (seconds < 60) return `${seconds}s`

  const days = Math.floor(seconds / 86400)
  const hours = Math.floor((seconds % 86400) / 3600)
  const minutes = Math.floor((seconds % 3600) / 60)
  if (days > 0) return hours > 0 ? `${days}d ${hours}h` : `${days}d`
  if (hours > 0) return minutes > 0 ? `${hours}h ${minutes}m` : `${hours}h`
  return `${minutes}m`
}

// Time left before a window resets. Empty when unknown or already elapsed — the caller shows
// the absolute reset time instead of a "0s" countdown that never ticks.
export const formatCodexResetCountdown = (resetAt: string | undefined, now: number): string => {
  const resetTimestamp = parseCodexResetTimestamp(resetAt)
  if (resetTimestamp === null || resetTimestamp <= now) return ''
  return formatDurationSeconds((resetTimestamp - now) / 1000)
}

// formatCodexResetTarget renders the clock time a window resets at — the thing a reader can act
// on without doing arithmetic.
//
// A countdown on its own invites exactly the mistake it looks like it prevents. The snapshot is
// observed at a point in time and the views say so on the next line ("Observed 6m ago"), so
// "4h 12m" reads as "4h 12m as of that observation" and the reader subtracts the age themselves.
// They shouldn't: the reset instant is absolute and does not go stale between observations, and
// the countdown is recomputed against a ticking clock. Naming the instant removes the doubt.
//
// The date appears only when the reset is not today. A bare "9:40 PM" is what a 5h window wants,
// but a weekly window resets days out, where the time alone would be a lie by omission.
// Singapore time, like every time in the UI.
const timeZone = 'Asia/Singapore'

export const formatCodexResetTarget = (resetAt: string | undefined, now: number): string => {
  const timestamp = parseCodexResetTimestamp(resetAt)
  if (timestamp === null) return ''
  const reset = new Date(timestamp)
  const dayOf = (date: Date) => date.toLocaleDateString('en', { timeZone })
  if (dayOf(new Date(now)) === dayOf(reset)) {
    return reset.toLocaleTimeString(undefined, { timeStyle: 'short', timeZone })
  }
  return reset.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short', timeZone })
}

// codexAccountDisplayName picks the shortest label that still identifies an account.
//
// An operator-assigned alias wins, then the identity carried by the intercepted access token's
// profile claim (name, then masked email). The plan keeps the two-account case readable if a
// token predates that claim, and the masked ID is the last resort.
export const codexAccountDisplayName = (account: {
  alias?: string
  name?: string
  maskedEmail?: string
  planType?: string
  maskedAccountId?: string
  accountId?: string
}): string => {
  return (
    account.alias?.trim() ||
    account.name?.trim() ||
    account.maskedEmail?.trim() ||
    account.planType?.trim() ||
    account.maskedAccountId?.trim() ||
    account.accountId?.trim() ||
    ''
  )
}

// Banked rate-limit reset credits, reduced to what a view renders. Only the ChatGPT usage
// endpoints report these, so they can be absent while the windows are known.
export interface CodexResetCreditsSummary {
  availableCount: number
  totalEarnedCount: number
  // The soonest expiry — the credit you lose next, and so the one a single line should name.
  expiresAt?: string
  // Every distinct expiry, soonest first. ChatGPT reports the dates per credit rather than as one
  // account-level value, so several banked resets can expire on different days.
  expiries: string[]
}

// codexAccountPlanLabel returns the plan to show beside the display name, or '' when that would be
// redundant: the display name itself falls back to the plan, and `plus (plus)` reads as a bug.
export const codexAccountPlanLabel = (account: {
  alias?: string
  name?: string
  maskedEmail?: string
  planType?: string
  maskedAccountId?: string
  accountId?: string
}): string => {
  const plan = account.planType?.trim() ?? ''
  if (!plan) return ''
  return codexAccountDisplayName(account) === plan ? '' : plan
}

export const summarizeCodexResetCredits = (quota?: {
  rate_limit_reset_credits?: {
    available_count?: number
    total_earned_count?: number
    expires_at?: string
    credits?: Array<{ expires_at?: string }>
  }
}): CodexResetCreditsSummary | null => {
  const credits = quota?.rate_limit_reset_credits
  if (!credits) return null

  // The account-level `expires_at` is usually absent and the dates arrive on the individual
  // credits instead, which is how the OAuth status dialog lists them.
  const expiries = [credits.expires_at, ...(credits.credits ?? []).map(credit => credit.expires_at)]
    .filter((value): value is string => typeof value === 'string' && value.trim() !== '')
    .filter((value, index, all) => all.indexOf(value) === index)
    // An unparseable date sorts last rather than being dropped: it is still a reported expiry.
    .sort(
      (a, b) =>
        (parseCodexResetTimestamp(a) ?? Number.MAX_SAFE_INTEGER) -
        (parseCodexResetTimestamp(b) ?? Number.MAX_SAFE_INTEGER)
    )

  const availableCount = credits.available_count ?? 0
  return {
    availableCount,
    totalEarnedCount: credits.total_earned_count ?? credits.credits?.length ?? 0,
    expiresAt: expiries[0],
    expiries
  }
}

// formatCodexExpiry renders a banked-reset expiry for a single tooltip or card row.
//
// Seconds are dropped deliberately: a credit expires on a day, not at an instant, and the full
// locale timestamp was wide enough to push the row's label into an ellipsis. An unparseable value
// is passed through rather than hidden — it is still what the upstream reported.
export const formatCodexExpiry = (expiresAt: string): string => {
  const timestamp = parseCodexResetTimestamp(expiresAt)
  if (timestamp === null) return expiresAt
  return new Date(timestamp).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short', timeZone })
}

// How close an expiry has to be before it is worth drawing attention to.
//
// Three days is the point where a banked reset stops being a reserve and becomes use-it-or-lose-it:
// it is long enough not to nag, short enough that there is still time to spend the credit.
export const codexCreditExpiringSoonMs = 3 * 24 * 60 * 60 * 1000

// isCodexCreditExpiringSoon reports whether a banked reset lapses soon enough to flag.
//
// An expiry that has already passed is not urgent — the credit is gone, and the upstream stops
// listing it — and an unparseable date is not flagged rather than being guessed at.
export const isCodexCreditExpiringSoon = (expiresAt: string | undefined, now: number): boolean => {
  const timestamp = parseCodexResetTimestamp(expiresAt)
  if (timestamp === null || timestamp <= now) return false
  return timestamp - now <= codexCreditExpiringSoonMs
}

// One window of a snapshot, already reduced to what a view needs to render it.
export interface CodexUsageWindowSummary {
  usedPercent: number
  availablePercent: number
  windowMinutes?: number
  resetAt?: string
}

export interface CodexUsageSummary {
  primary: CodexUsageWindowSummary
  secondary: CodexUsageWindowSummary
  // The window closest to its limit — what a single-colour indicator should reflect.
  worstUsedPercent: number
}

// Minimal shape of the quota snapshot, so this module does not depend on the API types.
interface CodexUsageQuotaLike {
  primary_used_percent?: number
  primary_window_minutes?: number
  primary_reset_at?: string
  secondary_used_percent?: number
  secondary_window_minutes?: number
  secondary_reset_at?: string
}

// summarizeCodexUsage maps a snapshot onto its two windows with the reset rule applied, so a
// card, a toolbar chip, and a tooltip cannot disagree about which field belongs to which
// window or about when a window counts as empty.
export const summarizeCodexUsage = (quota: CodexUsageQuotaLike | undefined, now: number): CodexUsageSummary => {
  const window = (usedPercent: number | undefined, windowMinutes?: number, resetAt?: string) => {
    const used = effectiveCodexUsedPercent(usedPercent ?? 0, resetAt, now)
    return { usedPercent: used, availablePercent: 100 - used, windowMinutes, resetAt }
  }

  const primary = window(quota?.primary_used_percent, quota?.primary_window_minutes, quota?.primary_reset_at)
  const secondary = window(quota?.secondary_used_percent, quota?.secondary_window_minutes, quota?.secondary_reset_at)
  return { primary, secondary, worstUsedPercent: Math.max(primary.usedPercent, secondary.usedPercent) }
}

// How stale a snapshot is. Forward-proxied usage is only as fresh as the last relayed request,
// so the age is part of the reading, not decoration.
export const formatCodexObservedAge = (observedAt: string | undefined, now: number): string => {
  const timestamp = parseCodexResetTimestamp(observedAt)
  if (timestamp === null) return ''
  if (timestamp > now) return formatDurationSeconds(0)
  return formatDurationSeconds((now - timestamp) / 1000)
}

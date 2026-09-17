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

// codexAccountDisplayName picks the shortest label that still identifies an account.
//
// The access token carries no name or email — those live in the id_token, which never leaves
// the client — so an operator-assigned alias is the only human label available. Falling back to
// the plan keeps the common two-account case ("plus" vs "team") readable without any setup, and
// the masked ID is the last resort.
export const codexAccountDisplayName = (account: {
  alias?: string
  planType?: string
  maskedAccountId?: string
  accountId?: string
}): string => {
  const alias = account.alias?.trim()
  if (alias) return alias
  const plan = account.planType?.trim()
  if (plan) return plan
  return account.maskedAccountId?.trim() || account.accountId?.trim() || ''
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

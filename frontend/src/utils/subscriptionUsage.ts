import i18n from '../plugins/i18n'
import type { SubscriptionQuotaAccount } from '../composables/useSubscriptionQuota'
import { displaySubscriptionAccount } from '../composables/useSubscriptionAccounts'
import {
  codexUsageColor,
  formatCodexExpiry,
  formatCodexObservedAge,
  formatCodexPercent,
  formatCodexResetCountdown,
  formatCodexResetTarget,
  formatCodexWindowDuration,
  isCodexCreditExpiringSoon,
  summarizeCodexResetCredits,
  summarizeCodexUsage
} from './codexQuotaDisplay'

// The texts and colours of one subscription in the usage section of the log page.
export const describeSubscriptionUsage = (account: SubscriptionQuotaAccount, now: number) => {
  const { t } = i18n.global
  const name = displaySubscriptionAccount(account.key, account.provider === 'claude')
  const summary = summarizeCodexUsage(account.quota, now)
  const windowRow = (key: 'primary' | 'secondary', labelKey: string) => {
    const window = summary[key]
    const label = t(labelKey)
    const duration = formatCodexWindowDuration(window.windowMinutes)
    const percent = formatCodexPercent(window.availablePercent)
    const countdown = formatCodexResetCountdown(window.resetAt, now)
    const resetTarget = formatCodexResetTarget(window.resetAt, now)
    return {
      key: `${account.accountId}-${key}`,
      label: duration ? t('forwardProxy.codexUsageWindowLabel', { label, window: duration }) : label,
      duration: duration || (key === 'primary' ? '5h' : '7d'),
      remaining: window.availablePercent,
      percent,
      available: t('forwardProxy.codexUsageAvailablePercent', { percent }),
      resetTarget,
      timeLeft: countdown,
      untilReset: countdown ? t('forwardProxy.quotaResetsIn', { countdown }) : '',
      severity: codexUsageColor(window.usedPercent),
      reset: resetTarget ? t('forwardProxy.codexUsageResetsAt', { time: resetTarget }) : '',
      countdown: resetTarget && countdown ? t('forwardProxy.codexUsageResetCountdown', { countdown }) : ''
    }
  }

  const maskedID = account.maskedAccountId || account.accountId
  // Banked resets only exist once a usage endpoint has been observed, so the row is omitted
  // rather than shown as zero when nothing has reported them.
  const credits = summarizeCodexResetCredits(account.quota)
  // How long a credit has left, not only the date it lapses: a banked reset is
  // use-it-or-lose-it, and "Oct 4" answers a different question than "in 15d" does.
  const expiryCountdown = (expiresAt?: string) => {
    const countdown = formatCodexResetCountdown(expiresAt, now)
    return countdown ? t('forwardProxy.codexUsageResetCountdown', { countdown }) : ''
  }
  // ChatGPT dates each credit separately, so the remaining expiries get their own rows rather
  // than being collapsed into the soonest one.
  const creditsExpiryRows = (credits?.expiries ?? []).slice(1).map((expiry, index) => ({
    key: `${account.accountId}-expiry-${index}`,
    value: formatCodexExpiry(expiry),
    countdown: expiryCountdown(expiry),
    expiringSoon: isCodexCreditExpiringSoon(expiry, now)
  }))
  // Kept as fields rather than one joined string, for the same reason the window rows were
  // split in v1.5.97: the count, the date it lapses and the time left are three facts of
  // unequal weight, and joined they all arrive in the same grey.
  const bankedResets = credits
    ? {
        value: t('forwardProxy.codexUsageBankedResetsValue', {
          available: credits.availableCount,
          total: credits.totalEarnedCount
        }),
        expiry: credits.expiresAt
          ? t('forwardProxy.codexUsageBankedResetsExpiry', { time: formatCodexExpiry(credits.expiresAt) })
          : '',
        countdown: expiryCountdown(credits.expiresAt),
        expiringSoon: isCodexCreditExpiringSoon(credits.expiresAt, now)
      }
    : null

  return {
    accountId: account.accountId,
    key: account.key,
    provider: account.provider,
    name,
    plan: account.plan,
    bankedResets,
    creditsExpiryRows,
    title: `${name}${account.plan ? ` [${account.plan}]` : ''} · ${maskedID}`,
    observedAge: t('forwardProxy.codexUsageObservedAge', {
      age: formatCodexObservedAge(account.updatedAt, now)
    }),
    windows: [
      windowRow('primary', 'forwardProxy.codexUsagePrimaryWindow'),
      windowRow('secondary', 'forwardProxy.codexUsageSecondaryWindow')
    ]
  }
}

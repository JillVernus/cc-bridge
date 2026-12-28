import { computed, onMounted, onUnmounted, ref, watch, type Ref } from 'vue'
import i18n from '../plugins/i18n'
import {
  api,
  type Channel,
  type ChannelPool,
  type ChannelUsageStatus,
  type CodexQuotaInfo,
  type OAuthStatusResponse,
  type QuotaInfo
} from '../services/api'
import { effectiveCodexUsedPercent, parseCodexResetTimestamp } from '../utils/codexQuotaDisplay'

const POLL_MS = 10_000

interface UseChannelQuotasOptions {
  pool: Ref<ChannelPool>
  channels: Ref<Channel[]>
  notify: (message: string, type: 'success' | 'error') => void
}

const keyOf = ({ id, index }: Channel) => (id?.trim() ? `id:${id}` : `idx:${index}`)
const textOf = (error: unknown) => (error instanceof Error ? error.message : i18n.global.t('common.unknown'))

const nextResetOf = (quota: CodexQuotaInfo | undefined, now: number) => {
  if (!quota) return []
  return [quota, ...(quota.detailed_limits ?? [])]
    .flatMap(limit => [
      parseCodexResetTimestamp(limit.primary_reset_at),
      parseCodexResetTimestamp(limit.secondary_reset_at)
    ])
    .filter((time): time is number => time !== null && time > now)
}

// What is left of the quota of a channel: the one an admin set, and that of an OpenAI account.
export const useChannelQuotas = ({ pool, channels, notify }: UseChannelQuotasOptions) => {
  const { t } = i18n.global

  // OpenAI accounts
  const accountQuotas = ref<Record<string, QuotaInfo>>({})
  const now = ref(Date.now()) // changes when a window ends, which then counts as unused
  let resetTimer: ReturnType<typeof setTimeout> | undefined
  const showQuotas = (quotas: Record<string, QuotaInfo>) => {
    accountQuotas.value = quotas
    now.value = Date.now()
    clearTimeout(resetTimer)
    const resets = Object.values(quotas).flatMap(quota => nextResetOf(quota.codex_quota, now.value))
    if (resets.length) resetTimer = setTimeout(() => showQuotas(quotas), Math.min(...resets) - now.value + 50)
  }

  let latestLoad = 0
  const loadAccountQuotas = async () => {
    const load = ++latestLoad
    const accounts = pool.value === 'responses' ? channels.value.filter(ch => ch.serviceType === 'openai-oauth') : []
    const loaded = await Promise.all(
      accounts.map(async channel => {
        try {
          const { quota } = channel.id
            ? await api.getResponsesChannelOAuthStatusByStableId(channel.id)
            : await api.getResponsesChannelOAuthStatus(channel.index)
          return quota
        } catch {
          return undefined
        }
      })
    )
    if (load !== latestLoad) return
    // A failed request keeps the last known quota.
    const entries = accounts.map((channel, i) => [keyOf(channel), loaded[i] ?? accountQuotas.value[keyOf(channel)]])
    showQuotas(Object.fromEntries(entries.filter(([, quota]) => quota)))
  }

  const accountQuotaOf = (channel: Channel) => accountQuotas.value[keyOf(channel)]?.codex_quota
  const usedPercent = (percent: number, resetAt?: string) => effectiveCodexUsedPercent(percent, resetAt, now.value)

  // One request per account at a time
  const busyAccounts = (request: (channel: Channel) => Promise<OAuthStatusResponse>, done: string, failed: string) => {
    const busy = ref<string[]>([])
    const run = async (channel: Channel) => {
      const key = keyOf(channel)
      if (busy.value.includes(key)) return false
      busy.value = [...busy.value, key]
      try {
        const { quota } = await request(channel)
        if (quota) showQuotas({ ...accountQuotas.value, [key]: quota })
        notify(t(done), 'success')
        return true
      } catch (error) {
        console.error(error)
        notify(t(failed, { error: textOf(error) }), 'error')
        return false
      } finally {
        busy.value = busy.value.filter(other => other !== key)
      }
    }
    return { run, isBusy: (channel: Channel) => busy.value.includes(keyOf(channel)) }
  }
  const refreshing = busyAccounts(
    ({ id, index }) =>
      id ? api.refreshResponsesChannelOAuthQuotaByStableId(id) : api.refreshResponsesChannelOAuthQuota(index),
    'oauth.quotaRefreshSuccess',
    'oauth.quotaRefreshFailed'
  )
  const resetting = busyAccounts(
    ({ id, index }) =>
      id ? api.resetResponsesChannelOAuthQuotaCreditByStableId(id) : api.resetResponsesChannelOAuthQuotaCredit(index),
    'oauth.resetCreditSuccess',
    'oauth.resetCreditFailedWithError'
  )
  const resetCreditsOf = (channel: Channel) => accountQuotaOf(channel)?.rate_limit_reset_credits?.available_count ?? 0

  // Quotas set by an admin, by the number of the channel
  const usageQuotas = ref<Record<number, ChannelUsageStatus>>({})
  const loadUsageQuotas = async () => {
    const loaded = pool.value
    try {
      // The server keeps no quota usage for the Chat pool.
      const quotas = loaded === 'chat' ? {} : await api.getAllChannelUsageQuotas(loaded)
      if (loaded === pool.value) usageQuotas.value = quotas
    } catch (error) {
      console.warn('Failed to fetch usage quotas:', error)
    }
  }
  const usageQuotaOf = ({ index }: Channel): ChannelUsageStatus | undefined => usageQuotas.value[index]
  const resetUsageQuota = async (channel: Channel) => {
    if (pool.value === 'chat') return
    // The server only takes the number, and that can have changed since the question was asked.
    const index = channel.id ? channels.value.find(({ id }) => id === channel.id)?.index : channel.index
    try {
      if (index === undefined) throw new Error(t('channel.gone'))
      await api.resetChannelUsageQuota(pool.value, index)
      await loadUsageQuotas()
    } catch (error) {
      console.error('Failed to reset usage quota:', error)
      notify(textOf(error), 'error')
    }
  }

  const load = () => Promise.all([loadAccountQuotas(), loadUsageQuotas()])
  let timer: ReturnType<typeof setInterval> | undefined
  onMounted(() => {
    void load()
    timer = setInterval(() => {
      if (document.visibilityState === 'visible') void load()
    }, POLL_MS)
  })
  onUnmounted(() => {
    clearInterval(timer)
    clearTimeout(resetTimer)
    latestLoad++
  })
  // Numbers can change when channels are added, removed or moved.
  const listed = computed(() =>
    channels.value.map(ch => [ch.id, ch.index, ch.priority, ch.status, ch.serviceType].join(':')).join('|')
  )
  watch(pool, () => (usageQuotas.value = {}))
  watch([pool, listed], () => void load())

  return {
    loadAccountQuotas,
    accountQuotaOf,
    usedPercent,
    refreshAccountQuota: refreshing.run,
    isRefreshing: refreshing.isBusy,
    resetAccountQuota: resetting.run,
    isResetting: resetting.isBusy,
    resetCreditsOf,
    usageQuotaOf,
    resetUsageQuota
  }
}

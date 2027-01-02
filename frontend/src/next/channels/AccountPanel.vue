<template>
  <SidePanel :open="open" :title="t('nextChannels.accountOf', { name: shown?.name ?? '' })" @close="emit('close')">
    <template #header>
      <button type="button" class="button" :disabled="busy" @click="emit('refresh')">
        <v-icon size="16">mdi-refresh</v-icon>{{ t('oauth.refreshQuota') }}
      </button>
    </template>

    <p v-if="error" class="problem">{{ error }}</p>
    <p v-else-if="!answer" class="soft">{{ t('common.loading') }}</p>
    <p v-else-if="!answer.configured" class="problem">{{ t('oauth.notConfigured') }}</p>
    <template v-else>
      <p class="sign-in" :class="answer.tokenStatus">
        <v-icon size="18">{{ SIGN_IN_ICONS[answer.tokenStatus ?? 'valid'] }}</v-icon>
        {{ t(`nextChannels.signIn.${answer.tokenStatus ?? 'valid'}`) }}
        <span v-if="answer.tokenExpiresIn && answer.tokenExpiresIn > 0" class="soft">{{
          t('nextChannels.signInRenews', { time: timeLeft(answer.tokenExpiresIn * 1000) })
        }}</span>
      </p>
      <p v-if="answer.quota?.is_exceeded" class="exceeded">
        <b>{{ t('oauth.quotaExceeded') }}</b>
        <template v-if="answer.quota.recover_at">{{
          t('oauth.recoversAt', { time: dateTime(answer.quota.recover_at) })
        }}</template>
      </p>

      <section v-if="limits.length">
        <div class="title">
          <h3>{{ t('nextLogs.quota') }}</h3>
          <QuotaSwitch />
        </div>
        <table>
          <template v-for="limit in limits" :key="limit.name">
            <tbody>
              <tr v-if="limits.length > 1">
                <th colspan="4">{{ limit.name }}</th>
              </tr>
              <tr v-for="window in limit.windows" :key="window.name" :class="{ low: window.left < 25 }">
                <td>{{ window.name }}</td>
                <td><MeterBlocks :percent="shownPercent(window.left)" /></td>
                <td class="number">{{ formatCodexPercent(shownPercent(window.left)) }}%</td>
                <td class="soft">{{ window.reset }}</td>
              </tr>
            </tbody>
          </template>
        </table>
      </section>
      <p v-else-if="!rates.length" class="soft">{{ t('oauth.noQuotaData') }}</p>

      <section v-if="rates.length">
        <div class="title">
          <h3>{{ t('oauth.rateLimits') }}</h3>
          <QuotaSwitch v-if="!limits.length" />
        </div>
        <table>
          <tbody>
            <tr v-for="rate in rates" :key="rate.name" :class="{ low: rate.left < 25 }">
              <td>{{ rate.name }}</td>
              <td><MeterBlocks :percent="shownPercent(rate.left)" /></td>
              <td class="number">{{ rate.text }}</td>
              <td class="soft">{{ rate.reset }}</td>
            </tr>
          </tbody>
        </table>
      </section>

      <section v-if="credits">
        <h3>{{ t('oauth.resetCredits') }}</h3>
        <p>
          {{ t('nextChannels.resetCreditsLeft', { count: credits.available_count }, credits.available_count) }}
          <button
            type="button"
            class="button"
            :disabled="busy || !credits.available_count"
            @click="emit('useResetCredit')"
          >
            {{ t('nextChannels.useOne') }}
          </button>
        </p>
        <ul v-if="creditList.length">
          <li v-for="(credit, index) in creditList" :key="credit.id ?? index">
            {{ credit.title || t('oauth.resetCreditItem', { index: index + 1 }) }}
            <span class="soft">{{ creditTimes(credit) }}</span>
          </li>
        </ul>
        <p v-else class="soft">{{ creditTimes(credits) }}</p>
      </section>

      <section>
        <h3>{{ t('nextChannels.details') }}</h3>
        <dl>
          <div v-for="[name, value] in details" :key="name">
            <dt>{{ name }}</dt>
            <dd>{{ value }}</dd>
          </div>
        </dl>
      </section>
    </template>
  </SidePanel>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type Channel, type CodexQuotaInfo, type OAuthStatusResponse } from '../../services/api'
import { formatCodexPercent, formatCodexWindowDuration, summarizeCodexUsage } from '../../utils/codexQuotaDisplay'
import { formatNumber } from '../../utils/format'
import MeterBlocks from '../MeterBlocks.vue'
import { quotaReading, shownPercent } from '../quotaReading'
import QuotaSwitch from '../QuotaSwitch.vue'
import SidePanel from '../SidePanel.vue'
import { dateTime, timeLeft } from '../time'

const SIGN_IN_ICONS = {
  valid: 'mdi-check-circle-outline',
  expiring_soon: 'mdi-alert-outline',
  expired: 'mdi-close-circle-outline'
}

const props = defineProps<{
  channel: Channel | null // none when the panel is closed
  quota?: CodexQuotaInfo // kept up to date by the page
  now: number
  busy: boolean
}>()
const emit = defineEmits<{ close: []; refresh: []; useResetCredit: [] }>()

const { t } = useI18n()

const open = computed(() => !!props.channel)
const shown = ref<Channel | null>(null) // stays while the panel slides out
const answer = ref<OAuthStatusResponse | null>(null)
const error = ref('')
const load = async () => {
  const { channel } = props
  if (!channel) return
  try {
    const loaded = channel.id
      ? await api.getResponsesChannelOAuthStatusByStableId(channel.id)
      : await api.getResponsesChannelOAuthStatus(channel.index)
    if (channel !== props.channel) return
    answer.value = loaded
    error.value = ''
  } catch (cause) {
    if (channel === props.channel) error.value = cause instanceof Error ? cause.message : t('oauth.loadError')
  }
}
watch(
  () => props.channel,
  channel => {
    if (!channel) return
    shown.value = channel
    answer.value = null
    error.value = ''
    void load()
  },
  { immediate: true }
)
watch(
  () => props.busy,
  busy => {
    if (!busy) void load()
  }
)

const quota = computed(() => props.quota ?? answer.value?.quota?.codex_quota)
const limits = computed(() => {
  if (!quota.value) return []
  return [
    { ...quota.value, limit_name: t('nextChannels.allRequests'), limit_id: '' },
    ...(quota.value.detailed_limits ?? [])
  ].map(limit => {
    const { primary, secondary } = summarizeCodexUsage(limit, props.now)
    return {
      name: limit.limit_name || limit.limit_id,
      windows: [
        { ...primary, fallback: t('oauth.primaryWindow') },
        { ...secondary, fallback: t('oauth.secondaryWindow') }
      ].map(({ availablePercent, windowMinutes, resetAt, fallback }) => ({
        name: formatCodexWindowDuration(windowMinutes) || fallback,
        left: availablePercent,
        reset: resetAt ? t('oauth.resetsAt', { time: dateTime(resetAt, props.now) }) : ''
      }))
    }
  })
})

const rates = computed(() => {
  const rate = answer.value?.quota?.rate_limit
  if (!rate) return []
  return [
    {
      name: t('oauth.requestLimit'),
      limit: rate.limit_requests,
      left: rate.remaining_requests,
      reset: rate.reset_requests
    },
    { name: t('oauth.tokenLimit'), limit: rate.limit_tokens, left: rate.remaining_tokens, reset: rate.reset_tokens }
  ].flatMap(({ name, limit, left = 0, reset }) =>
    limit
      ? {
          name,
          left: (left / limit) * 100,
          text: t('nextChannels.amountOf', {
            amount: formatNumber(quotaReading.value === 'used' ? limit - left : left),
            limit: formatNumber(limit)
          }),
          reset: reset ? t('oauth.resetsAt', { time: dateTime(reset, props.now) || reset }) : ''
        }
      : []
  )
})

const credits = computed(() => quota.value?.rate_limit_reset_credits)
const creditList = computed(() => credits.value?.credits ?? [])
const creditTimes = (credit: { granted_at?: string; created_at?: string; expires_at?: string }) => {
  const created = credit.granted_at || credit.created_at
  return [
    credit.expires_at && t('oauth.resetCreditExpiresAt', { time: dateTime(credit.expires_at, props.now) }),
    created && t('oauth.resetCreditCreatedAt', { time: dateTime(created, props.now) })
  ]
    .filter(Boolean)
    .join(', ')
}

const details = computed(() => {
  const account = answer.value?.status
  const used = quota.value
  const balance = used?.credits_unlimited
    ? t('nextChannels.unlimited')
    : used?.credits_has_credits
      ? used.credits_balance || t('nextChannels.available')
      : ''
  const rows: [string, string | undefined][] = [
    [t('oauth.email'), account?.email],
    [t('nextChannels.plan'), account?.plan_type || used?.plan_type],
    [t('nextChannels.activeLimit'), used?.active_limit],
    [t('nextChannels.credits'), balance],
    [t('nextChannels.accountId'), account?.masked_account_id],
    [t('nextChannels.paidUntil'), dateTime(account?.subscription_active_until, props.now)],
    [t('nextChannels.accessUntil'), dateTime(account?.token_expires_at, props.now)],
    [t('nextChannels.accessRenewed'), dateTime(account?.last_refresh, props.now)],
    [t('nextChannels.quotaRead'), dateTime(used?.updated_at || answer.value?.quota?.rate_limit?.updated_at, props.now)]
  ]
  return rows.filter(([, value]) => value)
})
</script>

<style scoped>
p {
  margin: 10px 0;
}

.soft {
  color: var(--soft);
}

.sign-in {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 4px 8px;
}

.sign-in.expiring_soon .v-icon {
  color: var(--warn);
}

.sign-in.expired {
  color: var(--bad);
}

.exceeded {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 10px;
  padding: 10px 14px;
  border-left: 4px solid var(--bad);
  background: var(--bad-bg);
}

section {
  margin-top: 18px;
}

section p {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 6px 12px;
  margin: 4px 0;
}

h3 {
  margin: 0 0 6px;
  font-size: 15px;
  font-weight: 650;
}

.title {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-bottom: 6px;
}

.title h3 {
  margin: 0;
}

table {
  border-collapse: collapse;
}

th,
td {
  height: 28px;
  padding: 0 18px 0 0;
  text-align: left;
}

th {
  font-weight: 600;
}

.number {
  font-family: var(--mono);
  font-size: 13px;
  text-align: right;
}

.low {
  --meter: var(--warn);
}

.low .number {
  color: var(--warn);
}

ul {
  margin: 0;
  padding: 0;
  list-style: none;
}

li {
  padding: 3px 0;
}

dl {
  margin: 0;
}

dl div {
  display: grid;
  grid-template-columns: 180px minmax(0, 1fr);
  gap: 12px;
  padding: 5px 0;
  border-top: 1px solid var(--line);
}

dt {
  color: var(--soft);
}

dd {
  margin: 0;
  overflow-wrap: anywhere;
}

@media (max-width: 760px) {
  dl div {
    grid-template-columns: minmax(0, 1fr);
    gap: 0;
  }

  td {
    padding-right: 10px;
  }
}
</style>

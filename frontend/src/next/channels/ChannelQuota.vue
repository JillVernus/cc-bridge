<template>
  <button
    v-if="windows.length"
    type="button"
    class="quota"
    :title="t('nextChannels.openAccount')"
    @click="emit('openAccount')"
  >
    <span v-for="window in windows" :key="window.name" class="row" :class="{ low: window.left < LOW_PERCENT }">
      <span>{{ window.name }}</span>
      <MeterBlocks :percent="shownPercent(window.left)" />
      <span class="percent">{{ formatCodexPercent(shownPercent(window.left)) }}%</span>
      <span>{{ window.reset }}</span>
    </span>
  </button>
  <div v-if="usage" class="quota" :title="usage.title">
    <span class="row" :class="{ low: usage.left < LOW_PERCENT }">
      <span>{{ usage.sign }}</span>
      <MeterBlocks :percent="shownPercent(usage.left)" />
      <span class="percent">{{ Math.round(shownPercent(usage.left)) }}%</span>
    </span>
    <span class="text">{{ usage.text }}</span>
  </div>
  <div v-if="concurrency" class="text">{{ running }}</div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { Channel, ChannelConcurrencyEntry, ChannelUsageStatus, CodexQuotaInfo } from '../../services/api'
import { formatCodexPercent, formatCodexWindowDuration, summarizeCodexUsage } from '../../utils/codexQuotaDisplay'
import MeterBlocks from '../MeterBlocks.vue'
import { quotaReading, shownPercent } from '../quotaReading'
import { dateTime, dayOf, timeLeft } from '../time'

const LOW_PERCENT = 25

const props = defineProps<{
  channel: Channel
  now: number
  account?: CodexQuotaInfo
  usageStatus?: ChannelUsageStatus
  concurrency?: ChannelConcurrencyEntry
}>()
const emit = defineEmits<{ openAccount: [] }>()

const { t } = useI18n()

const running = computed(() => {
  const { inFlight: count = 0, limit = 0, queued = 0 } = props.concurrency ?? {}
  const text = t('nextChannels.runningNow', { count, limit })
  return queued ? `${text}, ${t('nextChannels.waiting', { count: queued })}` : text
})

const windows = computed(() => {
  if (!props.account) return []
  const { primary, secondary } = summarizeCodexUsage(props.account, props.now)
  return [
    { ...primary, fallback: '5h' },
    { ...secondary, fallback: '7d' }
  ].map(({ availablePercent, windowMinutes, resetAt, fallback }) => {
    const resetsIn = resetAt ? Date.parse(resetAt) - props.now : 0
    return {
      name: formatCodexWindowDuration(windowMinutes) || fallback,
      left: availablePercent,
      reset: resetsIn > 0 ? timeLeft(resetsIn) : ''
    }
  })
})

const usage = computed(() => {
  const { usageStatus: status, channel } = props
  if (!status || !channel.quotaType) return null
  const isCredit = channel.quotaType === 'credit'
  const amount = (value: number) =>
    isCredit ? `$${value.toFixed(value % 1 ? 2 : 0)}` : Math.round(value).toLocaleString('en')
  const shown = t('nextChannels.amountOf', { amount: amount(status[quotaReading.value]), limit: amount(status.limit) })
  return {
    sign: isCredit ? '$' : '#',
    left: status.remainingPercent,
    text: status.nextResetAt
      ? t('nextChannels.renewsOn', { amount: shown, day: dayOf(status.nextResetAt, props.now) })
      : shown,
    title: [
      status.nextResetAt && t('nextChannels.renewsAt', { time: dateTime(status.nextResetAt, props.now) }),
      channel.quotaModels?.length && t('nextChannels.countsOnly', { models: channel.quotaModels.join(', ') })
    ]
      .filter(Boolean)
      .join('\n')
  }
})
</script>

<style scoped>
.quota {
  display: block;
  text-align: left;
}

.row {
  display: grid;
  grid-template-columns: 22px auto 38px auto;
  gap: 6px;
  align-items: center;
  justify-content: start;
  color: var(--soft);
  font-size: 12.5px;
  line-height: 18px;
  white-space: nowrap;
}

button.quota:hover .row {
  color: var(--text);
}

.percent {
  color: var(--text);
  font: 12.5px var(--mono);
}

.low {
  --meter: var(--warn);
}

.low .percent {
  color: var(--warn);
}

.text {
  color: var(--soft);
  font-size: 12.5px;
}
</style>

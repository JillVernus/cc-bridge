<template>
  <div class="traffic">
    <section>
      <h3>{{ t('nextChannels.last24Hours') }}</h3>
      <p v-if="error" class="problem">{{ error }}</p>
      <TrafficBars v-else :bars="bars" unit="day" />
    </section>
    <section>
      <table>
        <thead>
          <tr>
            <th>{{ t('nextLogs.period') }}</th>
            <th>{{ t('nextChannels.requestsTitle') }}</th>
            <th>{{ t('nextChannels.succeeded') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in periods" :key="row.name">
            <td>{{ row.name }}</td>
            <td>{{ row.requests }}</td>
            <td>{{ row.succeeded }}</td>
          </tr>
        </tbody>
      </table>
      <dl v-if="summary">
        <div v-for="[name, value] in totals" :key="name">
          <dt>{{ name }}</dt>
          <dd>{{ value }}</dd>
        </div>
      </dl>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  api,
  type Channel,
  type ChannelMetrics,
  type ChannelPool,
  type ChannelStatsHistoryResponse
} from '../../services/api'
import { formatNumber } from '../../utils/format'
import { trafficBars } from '../../utils/trafficBars'
import { ago } from '../time'
import TrafficBars from '../TrafficBars.vue'
import { ENDPOINTS } from './serviceTypes'

const REFRESH_MS = 15_000
const HALF_HOUR = 1_800_000

const props = defineProps<{ channel: Channel; pool: ChannelPool; metrics?: ChannelMetrics }>()

const { t } = useI18n()

const history = ref<ChannelStatsHistoryResponse | null>(null)
const loadedAt = ref(Date.now())
const error = ref('')
const load = async () => {
  try {
    history.value = await api.getChannelStatsHistory(props.channel.index, '24h', ENDPOINTS[props.pool])
    loadedAt.value = Date.now()
    error.value = ''
  } catch (cause) {
    if (!history.value) error.value = cause instanceof Error ? cause.message : t('chart.error.fetchFailed')
  }
}
let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  void load()
  timer = setInterval(() => {
    if (document.visibilityState === 'visible') void load()
  }, REFRESH_MS)
})
onUnmounted(() => clearInterval(timer))

const bars = computed(() => {
  const end = Math.ceil(loadedAt.value / HALF_HOUR) * HALF_HOUR
  const range = { from: new Date(end - 48 * HALF_HOUR).toISOString(), to: new Date(end).toISOString() }
  return trafficBars(history.value?.dataPoints ?? [], range, 'day')
})

// The points stand for a quarter of an hour, so these start with a whole one.
const QUARTER = 900_000
const PERIODS = [1, 6, 24] as const
const periods = computed(() =>
  PERIODS.map(hours => {
    const start = Math.floor((loadedAt.value - hours * 3_600_000) / QUARTER) * QUARTER
    const points = (history.value?.dataPoints ?? []).filter(({ timestamp }) => Date.parse(timestamp) >= start)
    const requests = points.reduce((sum, point) => sum + point.requests, 0)
    const succeeded = points.reduce((sum, point) => sum + point.success, 0)
    return {
      name: t(`nextChannels.periods.${hours}`),
      requests: requests.toLocaleString('en'),
      succeeded: requests ? `${Number(((succeeded / requests) * 100).toFixed(1))}%` : '–'
    }
  })
)

const summary = computed(() => history.value?.summary)
const totals = computed(() => {
  const { metrics } = props
  const sums = summary.value
  if (!sums) return []
  const rows: [string, string][] = [
    [t('nextChannels.tokensIn'), formatNumber(sums.totalInputTokens)],
    [t('nextChannels.tokensOut'), formatNumber(sums.totalOutputTokens)],
    [t('nextLogs.cacheRead'), formatNumber(sums.totalCacheReadTokens)],
    [t('nextLogs.cacheWrite'), formatNumber(sums.totalCacheCreationTokens)]
  ]
  if (metrics?.lastSuccessAt) rows.push([t('nextChannels.lastSuccess'), ago(metrics.lastSuccessAt)])
  if (metrics?.lastFailureAt) rows.push([t('nextChannels.lastFailure'), ago(metrics.lastFailureAt)])
  if (metrics?.consecutiveFailures) rows.push([t('nextChannels.failuresInARow'), String(metrics.consecutiveFailures)])
  return rows
})
</script>

<style scoped>
.traffic {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 330px;
  gap: 10px 28px;
  padding: 4px 16px 16px 74px;
}

h3 {
  margin: 0;
  font-size: 13px;
  font-weight: 600;
}

table {
  width: 100%;
  border-collapse: collapse;
}

th,
td {
  padding: 4px 0;
  font-size: 13px;
  text-align: right;
}

th {
  color: var(--faint);
  font-weight: 400;
}

td:not(:first-child) {
  font-family: var(--mono);
}

th:first-child,
td:first-child {
  text-align: left;
}

dl {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 2px 20px;
  margin: 8px 0 0;
  padding-top: 8px;
  border-top: 1px solid var(--line);
  font-size: 13px;
}

dl div {
  display: flex;
  justify-content: space-between;
  gap: 8px;
}

dt {
  color: var(--faint);
}

dd {
  margin: 0;
  white-space: nowrap;
}

@media (max-width: 980px) {
  .traffic {
    grid-template-columns: minmax(0, 1fr);
    padding-left: 16px;
  }
}
</style>

<template>
  <PageHeader :title="t('next.report')">
    <select v-model="period" class="select" :aria-label="t('nextLogs.period')">
      <option v-for="id in REPORT_PRESETS" :key="id" :value="id">{{ t(`nextReport.periods.${id}`) }}</option>
      <option value="custom">{{ t('nextReport.periods.custom') }}</option>
    </select>
    <div v-if="period === 'custom'" class="days">
      <input v-model="custom.first" class="input" type="date" :max="custom.last" :aria-label="t('nextReport.first')" />
      –
      <input
        v-model="custom.last"
        class="input"
        type="date"
        :min="custom.first"
        :max="todayInSingapore()"
        :aria-label="t('nextReport.last')"
      />
    </div>
    <select v-model="endpoint" class="select" :aria-label="t('nextReport.endpoint')">
      <option value="">{{ t('nextReport.allEndpoints') }}</option>
      <option v-for="pool in POOLS" :key="pool" :value="ENDPOINTS[pool]">
        {{ t(`nextAccess.endpoints.${pool}.name`) }}
      </option>
    </select>
    <SegmentedButtons
      v-model="scope"
      :label="t('nextLogs.whose')"
      :options="[
        { value: 'all', label: t('auth.scopeAll') },
        { value: 'admin', label: t('auth.scopeAdmin') }
      ]"
    />
    <button
      type="button"
      class="icon-button"
      :title="t('common.refresh')"
      :aria-label="t('common.refresh')"
      :disabled="isLoading"
      @click="load"
    >
      <v-icon size="18">mdi-refresh</v-icon>
    </button>
  </PageHeader>
  <p v-if="error" class="problem">{{ error }}</p>
  <p v-else-if="!stats" class="empty">{{ t('common.loading') }}</p>

  <div v-if="stats" class="report" :class="{ stale: isLoading }">
    <section class="box overview">
      <SumList :sums="sums" />
      <div v-if="days.length > 1" class="charts">
        <DayBars
          v-for="chart in charts"
          :key="chart.title"
          :title="chart.title"
          :days="chart.days"
          :format="chart.format"
        />
      </div>
    </section>

    <div class="tools">
      <SegmentedButtons v-model="groupBy" class="groups" :label="t('nextLogs.groupBy')" :options="groupings" />
      <button type="button" class="button export" :disabled="!rows.length || !loadedDays" @click="exportCsv">
        <v-icon size="16">mdi-download</v-icon>{{ t('nextReport.export') }}
      </button>
    </div>
    <div class="box table-box">
      <table>
        <thead>
          <tr>
            <th
              v-for="id in ['name', ...BREAKDOWN_COLUMN_IDS] as const"
              :key="id"
              :class="{ right: id !== 'name' }"
              :aria-sort="id === sortColumn ? (isAscending ? 'ascending' : 'descending') : undefined"
            >
              <button type="button" @click="sortBy(id)">
                {{ columnTitles[id]
                }}<v-icon v-if="id === sortColumn" size="13">{{
                  isAscending ? 'mdi-arrow-up' : 'mdi-arrow-down'
                }}</v-icon>
              </button>
            </th>
            <th>{{ t('nextReport.share') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="row in rows" :key="row.id">
            <td class="name" :title="row.id">{{ row.name }}</td>
            <td v-for="id in BREAKDOWN_COLUMN_IDS" :key="id" class="right">
              {{ BREAKDOWN_COLUMNS[id].text(BREAKDOWN_COLUMNS[id].value(row)) }}
            </td>
            <td class="share">
              <i :style="{ width: `${shareOf(row)}%` }" /><span>{{ shareOf(row).toFixed(0) }}%</span>
            </td>
          </tr>
          <tr v-if="!rows.length">
            <td :colspan="BREAKDOWN_COLUMN_IDS.length + 2" class="empty">{{ t('nextLogs.noRequests') }}</td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useApiKeyNames } from '../composables/useApiKeyNames'
import { useSubscriptionAccountLabels } from '../composables/useSubscriptionAccounts'
import { useUserAliases } from '../composables/useUserAliases'
import { api, type DailyStatsDataPoint, type PortalDataScope, type RequestLogStats } from '../services/api'
import { formatAverageDuration, formatNumber } from '../utils/format'
import {
  listDays,
  presetDays,
  rangeOfDays,
  REPORT_PRESETS,
  todayInSingapore,
  type Days,
  type ReportPreset
} from '../utils/reportPeriod'
import { formatTotalPrice, groupName, type LogNames } from '../utils/requestLogDisplay'
import { cacheHitRate, groupsOf } from '../utils/requestLogSummary'
import { formatRequestLogTps } from '../utils/requestLogTps'
import { POOLS } from './access/endpoints'
import { ENDPOINTS } from './channels/serviceTypes'
import PageHeader from './PageHeader.vue'
import {
  BREAKDOWN_COLUMN_IDS,
  BREAKDOWN_COLUMNS,
  sortRows,
  toCsv,
  type BreakdownColumn,
  type BreakdownRow
} from './report/breakdown'
import DayBars from './report/DayBars.vue'
import SegmentedButtons from './SegmentedButtons.vue'
import SumList from './SumList.vue'
import { errorText } from './useAction'

const { t } = useI18n()

// What is shown
const period = ref<ReportPreset | 'custom'>('7d')
const custom = reactive<Days>(presetDays('7d'))
watch(period, (now, before) => {
  if (now === 'custom' && before !== 'custom') Object.assign(custom, presetDays(before))
})
const endpoint = ref('')
const scope = ref<PortalDataScope>('all')
// Asked for at every load, because "today" changes.
const chosenDays = (): Days => (period.value === 'custom' ? { ...custom } : presetDays(period.value))

const stats = ref<RequestLogStats | null>(null)
const days = ref<(Partial<DailyStatsDataPoint> & { date: string })[]>([])
const loadedDays = ref<Days | null>(null) // none while the numbers do not belong to the chosen filter
const isLoading = ref(false)
const error = ref('')
let request = 0
const load = async () => {
  const chosen = chosenDays()
  loadedDays.value = null
  const current = ++request
  isLoading.value = false
  if (!chosen.first || !chosen.last || chosen.first > chosen.last) return // a date is being typed
  const { from, to } = rangeOfDays(chosen)
  const filter = [from, to, endpoint.value || undefined, scope.value] as const
  isLoading.value = true
  try {
    const [sums, daily] = await Promise.all([api.getReportStats(...filter), api.getReportDailyStats(...filter)])
    if (current !== request) return
    stats.value = sums
    // The server leaves out days without requests.
    const points = new Map((daily.dataPoints ?? []).map(point => [point.date, point]))
    days.value = listDays(chosen).map(date => points.get(date) ?? { date })
    loadedDays.value = chosen
    error.value = ''
  } catch (e) {
    if (current === request) error.value = errorText(e)
  } finally {
    if (current === request) isLoading.value = false
  }
}
watch([period, custom, endpoint, scope], load)
onMounted(load)

// The whole period
const sums = computed(() => {
  if (!stats.value) return []
  const { totalRequests, totalSuccess, totalCost, totalTokens, ...rest } = stats.value
  return [
    { label: t('nextLogs.requests', totalRequests), value: totalRequests.toLocaleString('en') },
    {
      label: t('nextReport.succeeded'),
      value: `${(totalRequests ? (totalSuccess / totalRequests) * 100 : 0).toFixed(1)}%`
    },
    { label: t('nextLogs.cost'), value: formatTotalPrice(totalCost) },
    { label: t('nextReport.tokensIn'), value: formatNumber(totalTokens.inputTokens) },
    { label: t('nextReport.tokensOut'), value: formatNumber(totalTokens.outputTokens) },
    { label: t('nextLogs.cacheHit'), value: `${cacheHitRate(totalTokens)}%` },
    { label: t('nextLogs.speed'), value: formatRequestLogTps(rest.avgTps) },
    { label: t('nextReport.average'), value: formatAverageDuration(rest.avgLatencyMs) },
    { label: t('nextReport.p95'), value: formatAverageDuration(rest.p95LatencyMs) }
  ]
})

// Per day
const tokenParts = (day: Partial<DailyStatsDataPoint>) =>
  [
    [day.inputTokens, t('requestLog.input')],
    [day.outputTokens, t('requestLog.output')],
    [day.cacheCreationInputTokens, t('nextLogs.cacheWrite')],
    [day.cacheReadInputTokens, t('nextLogs.cacheRead')]
  ] as [number | undefined, string][]
const charts = computed(() => [
  {
    title: t('nextReport.costPerDay'),
    days: days.value.map(({ date, cost = 0 }) => ({ date, value: cost })),
    format: formatTotalPrice
  },
  {
    title: t('nextReport.requestsPerDay'),
    days: days.value.map(({ date, requests = 0, failure }) => ({
      date,
      value: requests,
      note: failure ? t('nextReport.failed', { count: failure }) : undefined
    })),
    format: (value: number) => value.toLocaleString('en')
  },
  {
    title: t('nextReport.tokensPerDay'),
    days: days.value.map(day => ({
      date: day.date,
      value: tokenParts(day).reduce((sum, [count]) => sum + (count ?? 0), 0),
      note: tokenParts(day)
        .filter(([count]) => count)
        .map(([count, name]) => `${name} ${formatNumber(count)}`)
        .join(', ')
    })),
    format: (value: number) => formatNumber(value)
  },
  {
    title: t('nextReport.speedPerDay'),
    days: days.value.map(({ date, avgTps = 0 }) => ({ date, value: avgTps })),
    format: formatRequestLogTps
  }
])

// Per channel, model, key or client
useSubscriptionAccountLabels(() => 'admin')
const aliases = reactive(useUserAliases(ref(true)))
const apiKeyNames = useApiKeyNames()
const names = computed<LogNames>(() => ({ clients: aliases.names, apiKeys: apiKeyNames.value }))

const groupBy = ref<'provider' | 'model' | 'apiKey' | 'client'>('provider')
const groupings = computed(() => [
  { value: 'provider' as const, label: t('requestLog.channel') },
  { value: 'model' as const, label: t('requestLog.model') },
  { value: 'apiKey' as const, label: t('nextLogs.columns.apiKey') },
  { value: 'client' as const, label: t('requestLog.client') }
])
const columnTitles = computed(
  () =>
    Object.fromEntries([
      ['name', groupings.value.find(({ value }) => value === groupBy.value)!.label],
      ...BREAKDOWN_COLUMN_IDS.map(id => [id, t(`nextReport.columns.${id}`)])
    ]) as Record<BreakdownColumn | 'name', string>
)
const sortColumn = ref<BreakdownColumn | 'name'>('cost')
const isAscending = ref(false)
const sortBy = (column: BreakdownColumn | 'name') => {
  isAscending.value = sortColumn.value === column ? !isAscending.value : column === 'name'
  sortColumn.value = column
}
const rows = computed(() =>
  sortRows(
    Object.entries(groupsOf(stats.value, groupBy.value)).map(([id, values]) => ({
      ...values,
      id,
      name: groupName(groupBy.value, id, names.value)
    })),
    sortColumn.value,
    isAscending.value
  )
)
const shareOf = ({ cost }: BreakdownRow) => (stats.value?.totalCost ? (cost / stats.value.totalCost) * 100 : 0)

const exportCsv = () => {
  const { first, last } = loadedDays.value!
  const titles = {
    ...columnTitles.value,
    succeeded: `${columnTitles.value.succeeded} (%)`,
    cacheHit: `${columnTitles.value.cacheHit} (%)`,
    failed: t('nextLogs.columns.failed')
  }
  const url = URL.createObjectURL(new Blob([toCsv(rows.value, titles)], { type: 'text/csv;charset=utf-8' }))
  const link = document.createElement('a')
  link.href = url
  link.download = `report-${groupBy.value}-${first}-${last}.csv`.toLowerCase()
  link.click()
  URL.revokeObjectURL(url)
}
</script>

<style scoped>
.days {
  display: flex;
  align-items: center;
  gap: 6px;
}

.days .input {
  width: 140px;
}

p.empty {
  color: var(--soft);
}

.stale {
  opacity: 0.5;
}

.overview {
  padding: 12px 16px 14px;
}

.charts {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 18px 28px;
  margin-top: 16px;
}

.tools {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin: 18px 0 10px;
}

.export {
  margin-left: auto;
}

th button {
  white-space: nowrap;
}

th button:hover {
  color: var(--text);
}

td {
  white-space: nowrap;
}

td.name {
  min-width: 150px;
  max-width: 320px;
  white-space: normal;
  overflow-wrap: anywhere;
}

.share i {
  display: inline-block;
  height: 8px;
  background: var(--brand);
}

.share {
  min-width: 120px;
}

.share span {
  margin-left: 6px;
  color: var(--soft);
  font: 13px var(--mono);
}

@media (max-width: 1300px) {
  .charts {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

@media (max-width: 760px) {
  .charts {
    grid-template-columns: minmax(0, 1fr);
  }

  .overview {
    padding: 12px;
  }
}
</style>

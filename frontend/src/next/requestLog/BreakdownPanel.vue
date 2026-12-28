<template>
  <section class="breakdown" :aria-label="t('nextLogs.breakdown')">
    <SegmentedButtons v-model="groupBy" class="groups" :label="t('nextLogs.groupBy')" :options="groupings" />
    <div class="scroll">
      <table v-if="groupBy === 'time'" class="times">
        <thead>
          <tr>
            <th>{{ t(`nextLogs.slot.${unit}`) }}</th>
            <th>{{ t('requestLog.requests') }}</th>
            <th>{{ t('nextLogs.columns.failed') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="bar in pastBars" :key="bar.start">
            <th scope="row">{{ barTime(bar, unit) }}</th>
            <td><LiveValue :value="bar.requests.toLocaleString('en')" /></td>
            <td><LiveValue :value="bar.failed.toLocaleString('en')" /></td>
          </tr>
        </tbody>
      </table>
      <table v-else>
        <thead>
          <tr>
            <th
              v-for="column in columns"
              :key="column.id"
              :aria-sort="column.id === sortColumn ? (isAscending ? 'ascending' : 'descending') : undefined"
            >
              <button type="button" @click="sortBy(column.id)">
                {{ column.title }}
                <v-icon v-if="column.id === sortColumn" size="13">
                  {{ isAscending ? 'mdi-arrow-up' : 'mdi-arrow-down' }}
                </v-icon>
              </button>
            </th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="[id, values] in groups" :key="id">
            <th scope="row" :title="id">
              {{ groupName(groupBy, id, names) }}
              <button
                v-if="groupBy === 'client' && id !== UNKNOWN_GROUP"
                type="button"
                class="rename"
                :aria-label="t('nextLogs.nameClient', { client: groupName(groupBy, id, names) })"
                @click="emit('editAlias', id)"
              >
                <v-icon size="14">mdi-pencil-outline</v-icon>
              </button>
            </th>
            <td v-for="column in valueColumns" :key="column.id">
              <LiveValue :key="`${groupBy} ${id}`" :value="column.format(values)" />
            </td>
          </tr>
          <tr v-if="groups.length === 0">
            <td class="none" :colspan="columns.length">{{ t('common.noData') }}</td>
          </tr>
        </tbody>
        <tfoot v-if="groups.length > 0">
          <tr>
            <th scope="row">{{ t('nextLogs.total') }}</th>
            <td v-for="column in valueColumns" :key="column.id">{{ column.format(total) }}</td>
          </tr>
        </tfoot>
      </table>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { DateUnit } from '../../composables/useLogDateRange'
import type { GroupStats, RequestLogStats } from '../../services/api'
import { formatNumber } from '../../utils/format'
import { formatTotalPrice, groupName, type LogNames } from '../../utils/requestLogDisplay'
import {
  cacheHitRate,
  groupsOf,
  sortGroups,
  totalOfGroups,
  UNKNOWN_GROUP,
  type SummaryGroupBy,
  type SummarySortColumn
} from '../../utils/requestLogSummary'
import { formatRequestLogTps } from '../../utils/requestLogTps'
import { barTime, type TrafficBar } from '../../utils/trafficBars'
import SegmentedButtons from '../SegmentedButtons.vue'
import LiveValue from './LiveValue.vue'

const props = defineProps<{
  stats: RequestLogStats | null
  bars: TrafficBar[]
  unit: DateUnit
  names: LogNames
}>()
const emit = defineEmits<{ editAlias: [userId: string] }>()

const { t } = useI18n()

const groupBy = ref<SummaryGroupBy | 'time'>('provider')
const groupings = computed(() => [
  { value: 'provider' as const, label: t('requestLog.channel') },
  { value: 'model' as const, label: t('requestLog.model') },
  { value: 'client' as const, label: t('requestLog.client') },
  { value: 'session' as const, label: t('requestLog.session') },
  { value: 'apiKey' as const, label: t('nextLogs.columns.apiKey') },
  { value: 'time' as const, label: t(`nextLogs.slot.${props.unit}`) }
])

const valueColumns = computed<{ id: SummarySortColumn; title: string; format: (values: GroupStats) => string }[]>(
  () => [
    { id: 'requests', title: t('requestLog.requests'), format: ({ count }) => count.toLocaleString('en') },
    { id: 'input', title: t('requestLog.input'), format: ({ inputTokens }) => formatNumber(inputTokens) },
    { id: 'output', title: t('requestLog.output'), format: ({ outputTokens }) => formatNumber(outputTokens) },
    {
      id: 'cacheCreation',
      title: t('nextLogs.cacheWrite'),
      format: ({ cacheCreationInputTokens }) => formatNumber(cacheCreationInputTokens)
    },
    {
      id: 'cacheHit',
      title: t('nextLogs.cacheRead'),
      format: ({ cacheReadInputTokens }) => formatNumber(cacheReadInputTokens)
    },
    { id: 'cacheHitRate', title: t('nextLogs.cacheHitRate'), format: values => `${cacheHitRate(values)}%` },
    { id: 'avgTps', title: t('nextLogs.columns.speed'), format: ({ avgTps }) => formatRequestLogTps(avgTps) },
    { id: 'cost', title: t('requestLog.cost'), format: ({ cost }) => formatTotalPrice(cost) }
  ]
)
const columns = computed(() => [
  { id: 'name' as const, title: groupings.value.find(({ value }) => value === groupBy.value)!.label },
  ...valueColumns.value
])

const sortColumn = ref<SummarySortColumn>('cost')
const isAscending = ref(false)
const sortBy = (column: SummarySortColumn) => {
  isAscending.value = sortColumn.value === column && !isAscending.value
  sortColumn.value = column
}
const allGroups = computed(() => (groupBy.value === 'time' ? {} : groupsOf(props.stats, groupBy.value)))
const groups = computed(() => sortGroups(allGroups.value, sortColumn.value, isAscending.value ? 'asc' : 'desc'))
const total = computed(() => totalOfGroups(allGroups.value))
const pastBars = computed(() => props.bars.filter(({ start }) => start <= Date.now()).reverse())
</script>

<style scoped>
section {
  padding: 10px 16px 12px;
  border-top: 1px solid var(--line);
}

.groups {
  overflow: auto;
  width: max-content;
  max-width: 100%;
  margin-bottom: 6px;
}

.scroll {
  overflow: auto;
  max-height: 260px;
}

table {
  width: 100%;
  max-width: 1000px;
  border-collapse: collapse;
  font-size: 13px;
}

th,
td {
  padding: 5px 10px;
  text-align: right;
  white-space: nowrap;
}

td {
  font-family: var(--mono);
}

table.times {
  max-width: 480px;
}

tbody th {
  font-weight: 400;
}

th:first-child {
  padding-left: 0;
  text-align: left;
}

thead th {
  position: sticky;
  top: 0;
  background: var(--panel);
  color: var(--faint);
  font-weight: 500;
}

thead button:hover,
.rename:hover {
  color: var(--text);
}

tfoot th,
tfoot td {
  position: sticky;
  bottom: 0;
  border-top: 1px solid var(--line);
  background: var(--panel);
  font-weight: 600;
}

.rename {
  color: var(--faint);
}

.none {
  color: var(--soft);
  text-align: center;
}

@media (max-width: 760px) {
  section {
    padding: 10px 12px;
  }
}
</style>

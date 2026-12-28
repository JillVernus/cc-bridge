<template>
  <section :aria-label="t('nextLogs.traffic')">
    <SumList :sums="sums" />
    <TrafficBars :bars="bars" :unit="unit" />
    <slot />
  </section>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { DateUnit } from '../../composables/useLogDateRange'
import type { RequestLogStats } from '../../services/api'
import { formatTotalPrice } from '../../utils/requestLogDisplay'
import { cacheHitRate, groupsOf, totalOfGroups } from '../../utils/requestLogSummary'
import { formatRequestLogTps } from '../../utils/requestLogTps'
import type { TrafficBar } from '../../utils/trafficBars'
import SumList from '../SumList.vue'
import TrafficBars from '../TrafficBars.vue'

const props = defineProps<{ stats: RequestLogStats | null; bars: TrafficBar[]; unit: DateUnit }>()

const { t } = useI18n()

const sums = computed(() => {
  const { stats } = props
  if (!stats) return []
  return [
    { label: t('nextLogs.requests', stats.totalRequests), value: stats.totalRequests.toLocaleString('en') },
    { label: t('nextLogs.cost'), value: formatTotalPrice(stats.totalCost) },
    { label: t('nextLogs.cacheHit'), value: `${cacheHitRate(stats.totalTokens)}%` },
    { label: t('nextLogs.speed'), value: formatRequestLogTps(totalOfGroups(groupsOf(stats, 'model')).avgTps) },
    { label: t('nextLogs.failed'), value: stats.totalFailure.toLocaleString('en'), isBad: stats.totalFailure > 0 }
  ]
})
</script>

<style scoped>
section {
  min-width: 0;
  padding: 12px 16px;
}

@media (max-width: 760px) {
  section {
    padding: 12px;
  }
}
</style>

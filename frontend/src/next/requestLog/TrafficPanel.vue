<template>
  <section :aria-label="t('nextLogs.traffic')">
    <div class="sums">
      <span v-for="sum in sums" :key="sum.label" :class="{ bad: sum.isBad }">
        <LiveValue class="value" :value="sum.value" />{{ sum.label }}
      </span>
    </div>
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
import TrafficBars from '../TrafficBars.vue'
import LiveValue from './LiveValue.vue'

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

.sums {
  display: flex;
  flex-wrap: wrap;
  align-items: baseline;
  gap: 4px 22px;
  min-height: 24px;
  color: var(--soft);
  font-size: 13px;
}

.value {
  margin-right: 5px;
  color: var(--text);
  font: 600 18px/1.2 var(--mono);
  letter-spacing: -0.02em;
}

.bad .value {
  color: var(--bad);
}

@media (max-width: 760px) {
  section {
    padding: 12px;
  }

  .sums {
    gap: 4px 16px;
  }

  .value {
    font-size: 16px;
  }
}
</style>

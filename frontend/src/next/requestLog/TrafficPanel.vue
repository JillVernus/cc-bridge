<template>
  <section :aria-label="t('nextLogs.traffic')">
    <div class="sums">
      <span v-for="sum in sums" :key="sum.label" :class="{ bad: sum.isBad }">
        <LiveValue class="value" :value="sum.value" />{{ sum.label }}
      </span>
    </div>
    <div class="bars" :style="columns">
      <v-tooltip
        v-for="bar in bars"
        :key="bar.start"
        location="bottom"
        open-on-click
        :text="describe(bar)"
        :disabled="!bar.requests"
      >
        <template v-slot:activator="{ props: tooltip }">
          <div v-bind="tooltip" class="bar" role="img" :aria-label="describe(bar)">
            <i class="blocks" :style="{ height: `${blocksOf(bar) * BLOCK_HEIGHT}px` }" />
            <i class="failure" :class="{ failed: bar.failed }" />
          </div>
        </template>
      </v-tooltip>
    </div>
    <div class="axis" :style="columns" aria-hidden="true">
      <span v-for="tick in ticks" :key="tick.label" :style="{ gridColumn: `span ${tick.span}` }">{{ tick.label }}</span>
    </div>
    <div class="legend">
      <span
        ><i class="block" />{{ t('nextLogs.blockSize', { count: blockSize.toLocaleString('en') }, blockSize) }}</span
      >
      <span><i class="failure failed" />{{ t(`nextLogs.withFailure.${unit}`) }}</span>
    </div>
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
import { barTime, formatPeriodTime, requestsPerBlock, TRAFFIC_BLOCKS, type TrafficBar } from '../../utils/trafficBars'
import LiveValue from './LiveValue.vue'

const BLOCK_HEIGHT = 6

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

const columns = computed(() => ({ gridTemplateColumns: `repeat(${props.bars.length}, minmax(0, 1fr))` }))
const blockSize = computed(() => requestsPerBlock(props.bars))
const blocksOf = ({ requests }: TrafficBar) =>
  requests ? Math.min(TRAFFIC_BLOCKS, Math.max(1, Math.round(requests / blockSize.value))) : 0

const describe = (bar: TrafficBar) =>
  t('nextLogs.barDetails', {
    time: barTime(bar, props.unit),
    requests: bar.requests.toLocaleString('en'),
    failed: bar.failed
  })

const TICK_SPANS: Record<DateUnit, number> = { day: 12, week: 6, month: 5 }
const ticks = computed(() => {
  const span = TICK_SPANS[props.unit]
  return props.bars
    .filter((_, index) => index % span === 0)
    .map(({ start }, index) => ({
      span: Math.min(span, props.bars.length - index * span),
      label: {
        day: formatPeriodTime(start, { hour: '2-digit', minute: '2-digit' }),
        week: formatPeriodTime(start, { weekday: 'short', day: 'numeric' }),
        month: formatPeriodTime(start, { day: 'numeric' })
      }[props.unit]
    }))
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

.bars {
  display: grid;
  height: 74px;
  margin-top: 8px;
}

.bar {
  display: flex;
  flex-direction: column;
  justify-content: flex-end;
  height: 100%;
  padding: 0 1px;
}

.bar:hover {
  background: var(--raise);
}

.blocks {
  background: repeating-linear-gradient(to top, var(--brand) 0 4.6px, transparent 4.6px 6px);
  transition: height 0.4s ease-out;
}

.failure {
  height: 4px;
  margin-top: 2px;
}

.failure.failed {
  background: var(--bad);
}

.axis {
  display: grid;
  margin-top: 3px;
  color: var(--faint);
  font: 11px var(--mono);
  white-space: nowrap;
}

.legend {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 14px;
  margin-top: 4px;
  color: var(--faint);
  font-size: 12px;
}

.legend span {
  display: flex;
  align-items: center;
  gap: 6px;
}

.legend i {
  width: 8px;
  margin: 0;
}

.block {
  height: 6px;
  background: var(--brand);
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

<template>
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
    <span><i class="block" />{{ t('nextLogs.blockSize', { count: blockSize.toLocaleString('en') }, blockSize) }}</span>
    <span><i class="failure failed" />{{ t(`nextLogs.withFailure.${unit}`) }}</span>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { DateUnit } from '../composables/useLogDateRange'
import { barTime, formatPeriodTime, requestsPerBlock, TRAFFIC_BLOCKS, type TrafficBar } from '../utils/trafficBars'

const BLOCK_HEIGHT = 6

const props = defineProps<{ bars: TrafficBar[]; unit: DateUnit }>()

const { t } = useI18n()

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
</style>

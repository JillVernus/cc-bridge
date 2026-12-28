<template>
  <div v-if="item.status === 'pending'" class="skeleton-bar" style="width: 96px; height: 28px" />
  <v-tooltip v-else location="top" max-width="340">
    <template v-slot:activator="{ props: tooltip }">
      <div v-bind="tooltip" class="timing-stacked">
        <span v-for="timing in timings" :key="timing.symbol" class="timing-cell">
          <span class="timing-num" :class="timing.class">{{ timing.value }}</span>
          <span class="timing-sym">{{ timing.symbol }}</span>
        </span>
      </div>
    </template>
    <div class="timing-tooltip">
      <div v-for="timing in timings" :key="timing.symbol" class="timing-tooltip-row">
        <span class="timing-tooltip-label">{{ timing.label }}:</span>
        <span class="timing-tooltip-value">{{ timing.fullValue }}</span>
      </div>
    </div>
  </v-tooltip>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RequestLog } from '../../services/api'
import { durationClass, formatPaddedDuration, formatTimings } from '../../utils/requestLogDisplay'
import { calculateRequestLogStreamingDurationMs, calculateRequestLogTps } from '../../utils/requestLogTps'

const props = defineProps<{ item: RequestLog }>()

const { t } = useI18n()

const timings = computed(() => {
  const { item } = props
  const { firstToken, duration, streaming, tps } = formatTimings(item)
  const firstTokenMs = item.firstTokenTime ? (item.firstTokenDurationMs ?? 0) : null
  const classOf = (ms: number | null) => (ms === null ? 'timing-muted' : durationClass(ms))
  return [
    {
      symbol: 'F',
      label: t('requestLog.firstTokenDuration'),
      value: firstToken,
      fullValue: firstTokenMs === null ? '—\u00A0\u00A0' : formatPaddedDuration(firstTokenMs),
      class: classOf(firstTokenMs)
    },
    {
      symbol: 'D',
      label: t('requestLog.duration'),
      value: duration,
      fullValue: formatPaddedDuration(item.durationMs),
      class: classOf(item.durationMs)
    },
    {
      symbol: 'S',
      label: t('requestLog.streamingDuration'),
      value: streaming,
      fullValue: streaming,
      class: classOf(calculateRequestLogStreamingDurationMs(item))
    },
    {
      symbol: 'T',
      label: t('requestLog.tps'),
      value: tps,
      fullValue: tps,
      class: calculateRequestLogTps(item) === null ? 'timing-muted' : ''
    }
  ]
})
</script>

<style scoped src="./shared.css"></style>

<style scoped>
.timing-tooltip {
  font-size: 0.85rem;
  line-height: 1.5;
}

.timing-tooltip-row {
  display: grid;
  grid-template-columns: max-content minmax(72px, 1fr);
  gap: 12px;
  align-items: baseline;
}

.timing-tooltip-label {
  color: rgba(255, 255, 255, 0.7);
}

.timing-tooltip-value {
  text-align: right;
  font-family: 'Courier New', monospace;
  font-variant-numeric: tabular-nums;
}

.timing-stacked {
  display: inline-grid;
  grid-template-columns: auto auto;
  gap: 2px 6px;
  line-height: 1.3;
}

.timing-cell {
  display: inline-flex;
  min-width: 58px;
  font-family: 'JetBrains Mono', 'Fira Code', 'SF Mono', Consolas, 'Courier New', monospace;
  font-size: 0.75rem;
  font-weight: 500;
  font-variant-numeric: tabular-nums;
}

.timing-num {
  flex: 1;
  text-align: right;
  letter-spacing: -0.02em;
}

.timing-sym {
  width: 12px;
  text-align: center;
  flex-shrink: 0;
  opacity: 0.85;
}

.timing-muted {
  color: rgba(var(--v-theme-on-surface), 0.6);
}

.duration-success {
  color: rgb(var(--v-theme-success));
}

.duration-warning {
  color: rgb(var(--v-theme-warning));
}

.duration-error {
  color: rgb(var(--v-theme-error));
}
</style>

<template>
  <td
    v-for="cell in cells"
    :key="cell.column"
    class="text-end text-caption"
    :class="[$attrs.class, cell.class]"
    :style="{ width: `${widths[cell.column]}px` }"
  >
    <v-tooltip v-if="cell.column === 'cacheHitRate'" :text="t('requestLog.cacheHitRateTooltip')" location="top">
      <template v-slot:activator="{ props: tooltip }">
        <span v-bind="tooltip" class="hit-rate-value">{{ cell.value }}</span>
      </template>
    </v-tooltip>
    <template v-else>{{ cell.value }}</template>
  </td>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { GroupStats } from '../../services/api'
import { formatNumber } from '../../utils/format'
import { formatTotalPrice } from '../../utils/requestLogDisplay'
import { cacheHitRate } from '../../utils/requestLogSummary'
import { formatRequestLogTps } from '../../utils/requestLogTps'

defineOptions({ inheritAttrs: false })
const props = defineProps<{ values: GroupStats; widths: Record<string, number> }>()

const { t } = useI18n()

const cells = computed<{ column: string; value: string | number; class?: string }[]>(() => [
  { column: 'requests', value: props.values.count },
  { column: 'input', value: formatNumber(props.values.inputTokens) },
  { column: 'output', value: formatNumber(props.values.outputTokens) },
  { column: 'cacheCreation', value: formatNumber(props.values.cacheCreationInputTokens), class: 'text-success' },
  { column: 'cacheHit', value: formatNumber(props.values.cacheReadInputTokens), class: 'text-warning' },
  { column: 'cacheHitRate', value: `${cacheHitRate(props.values)}%` },
  { column: 'avgTps', value: formatRequestLogTps(props.values.avgTps) },
  { column: 'cost', value: formatTotalPrice(props.values.cost), class: 'cost-cell' }
])
</script>

<style scoped>
/* Hit rate value with tooltip indicator */
.hit-rate-value {
  cursor: help;
  border-bottom: 1px dotted currentColor;
}

/* Cost cell in summary tables */
.cost-cell {
  font-family: 'Courier New', monospace;
  font-weight: 600;
  color: #4caf50 !important;
}

.v-theme--dark .cost-cell {
  color: #81c784 !important;
}
</style>

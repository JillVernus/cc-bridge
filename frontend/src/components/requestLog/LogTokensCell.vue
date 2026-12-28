<template>
  <div v-if="item.status === 'pending'" class="skeleton-bar" style="width: 72px; height: 12px" />
  <v-tooltip v-else location="top" max-width="300">
    <template v-slot:activator="{ props: tooltip }">
      <div v-bind="tooltip" class="tokens-stacked">
        <span
          v-for="{ symbol, count, color, isCache } in tokens"
          :key="symbol"
          class="token-cell"
          :class="[color, { 'cache-cell': isCache }]"
          ><span class="token-num">{{ formatNumber(count, 2) }}</span
          ><span class="token-sym">{{ symbol }}</span></span
        >
      </div>
    </template>
    <div class="tokens-tooltip">
      <div v-for="{ symbol, label, count, color } in tokens" :key="symbol" class="tooltip-row">
        <span class="tooltip-label">{{ label }}:</span>
        <span :class="color">{{ formatNumber(count) }}</span>
      </div>
    </div>
  </v-tooltip>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RequestLog } from '../../services/api'
import { formatNumber } from '../../utils/format'

const props = defineProps<{
  item: Pick<RequestLog, 'inputTokens' | 'outputTokens' | 'cacheCreationInputTokens' | 'cacheReadInputTokens'> & {
    status?: RequestLog['status']
  }
}>()

const { t } = useI18n()

const tokens = computed(() => [
  { symbol: '↑', label: t('requestLog.input'), count: props.item.inputTokens, color: 'input-color' },
  { symbol: '↓', label: t('requestLog.output'), count: props.item.outputTokens, color: 'output-color' },
  {
    symbol: '+',
    label: t('requestLog.cacheCreation'),
    count: props.item.cacheCreationInputTokens,
    color: 'cache-create-color',
    isCache: true
  },
  {
    symbol: '⚡',
    label: t('requestLog.cacheHit'),
    count: props.item.cacheReadInputTokens,
    color: 'cache-hit-color',
    isCache: true
  }
])
</script>

<style scoped src="./shared.css"></style>

<style scoped>
/* Token color coding */
.input-color {
  color: #4caf50 !important; /* Green for input */
}

.output-color {
  color: #2196f3 !important; /* Blue for output */
}

.v-theme--dark .input-color {
  color: #81c784 !important;
}

.v-theme--dark .output-color {
  color: #64b5f6 !important;
}

/* Stacked tokens display - using inline-grid for alignment */
.tokens-stacked {
  display: inline-grid;
  grid-template-columns: auto auto;
  gap: 2px 6px;
  line-height: 1.3;
}

.token-cell {
  display: inline-flex;
  min-width: 58px;
  font-family: 'JetBrains Mono', 'Fira Code', 'SF Mono', Consolas, 'Courier New', monospace;
  font-size: 0.75rem;
  font-weight: 500;
  font-variant-numeric: tabular-nums;
}

.token-num {
  flex: 1;
  text-align: right;
  letter-spacing: -0.02em;
}

.token-sym {
  width: 12px;
  text-align: center;
  flex-shrink: 0;
}

.cache-cell {
  font-size: 0.7rem;
  opacity: 0.85;
}

/* Tokens tooltip styles */
.tokens-tooltip {
  font-size: 0.85rem;
  line-height: 1.5;
}

.tokens-tooltip .tooltip-row {
  display: flex;
  justify-content: space-between;
  gap: 12px;
}

.tokens-tooltip .tooltip-label {
  color: rgba(255, 255, 255, 0.7);
}
</style>

<template>
  <div class="mobile-summary-list pa-2">
    <v-card
      v-for="[id, values] in sortedGroups"
      :key="id"
      role="region"
      :aria-label="`${nameOf(id)}: ${values.count} requests, cost ${formatTotalPrice(values.cost)}`"
      variant="outlined"
      class="mobile-summary-card mb-2"
      :class="{ 'summary-row-flash': changed.has(id) }"
    >
      <div class="pa-2">
        <div class="text-subtitle-2 mb-1 d-flex align-center justify-space-between">
          <slot name="name" :id="id" />
          <v-chip size="small" variant="tonal" class="mobile-chip">
            {{ values.count }} {{ t('requestLog.requests') }}
          </v-chip>
        </div>
        <div class="text-caption text-grey">
          <div class="d-flex justify-space-between mb-1">
            <span>
              <v-icon size="12" class="mr-1">mdi-arrow-down</v-icon>
              {{ t('requestLog.input') }}: {{ formatNumber(values.inputTokens) }}
            </span>
            <span>
              <v-icon size="12" class="mr-1">mdi-arrow-up</v-icon>
              {{ t('requestLog.output') }}: {{ formatNumber(values.outputTokens) }}
            </span>
          </div>
          <div class="d-flex justify-space-between">
            <span class="text-success">
              <v-icon size="12" class="mr-1">mdi-database-plus</v-icon>
              {{ t('requestLog.cacheCreation') }}: {{ formatNumber(values.cacheCreationInputTokens) }}
            </span>
            <span class="text-warning">
              <v-icon size="12" class="mr-1">mdi-database-check</v-icon>
              {{ t('requestLog.cacheHit') }}: {{ formatNumber(values.cacheReadInputTokens) }}
            </span>
          </div>
          <div class="d-flex justify-space-between mt-1">
            <span>{{ t('requestLog.cacheHitRate') }}: {{ cacheHitRate(values) }}%</span>
            <span>{{ t('requestLog.tps') }}: {{ formatRequestLogTps(values.avgTps) }}</span>
            <span class="font-weight-bold">{{ formatTotalPrice(values.cost) }}</span>
          </div>
        </div>
      </div>
    </v-card>

    <v-card variant="flat" class="mobile-summary-total mt-2 pa-2" color="primary">
      <div class="text-subtitle-2 mb-1 d-flex align-center justify-space-between">
        <span>Total</span>
        <v-chip size="small" variant="flat" color="white" class="mobile-chip">
          {{ total.count }} {{ t('requestLog.requests') }}
        </v-chip>
      </div>
      <div class="text-caption">
        <div class="d-flex justify-space-between mb-1">
          <span>{{ t('requestLog.input') }}: {{ formatNumber(total.inputTokens) }}</span>
          <span>{{ t('requestLog.output') }}: {{ formatNumber(total.outputTokens) }}</span>
        </div>
        <div class="d-flex justify-space-between mb-1">
          <span>{{ t('requestLog.cacheCreation') }}: {{ formatNumber(total.cacheCreationInputTokens) }}</span>
          <span>{{ t('requestLog.cacheHit') }}: {{ formatNumber(total.cacheReadInputTokens) }}</span>
        </div>
        <div class="d-flex justify-space-between">
          <span>{{ t('requestLog.cacheHitRate') }}: {{ cacheHitRate(total) }}%</span>
          <span>{{ t('requestLog.tps') }}: {{ formatRequestLogTps(total.avgTps) }}</span>
          <span class="font-weight-bold">{{ formatTotalPrice(total.cost) }}</span>
        </div>
      </div>
    </v-card>

    <div v-if="sortedGroups.length === 0" class="text-center text-caption text-grey pa-4">
      {{ t('common.noData') }}
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { formatNumber } from '../../utils/format'
import { formatTotalPrice } from '../../utils/requestLogDisplay'
import { cacheHitRate, sortGroups, totalOfGroups, type SummaryGroups } from '../../utils/requestLogSummary'
import { formatRequestLogTps } from '../../utils/requestLogTps'

const props = defineProps<{ groups: SummaryGroups; changed: Set<string>; nameOf: (id: string) => string }>()

const { t } = useI18n()

const sortedGroups = computed(() => sortGroups(props.groups, 'cost', 'desc'))
const total = computed(() => totalOfGroups(props.groups))
</script>

<style scoped>
/* Mobile Summary Cards */
.mobile-summary-list {
  max-height: 400px;
  overflow-y: auto;
}

.mobile-summary-card {
  border: 2px solid rgb(var(--v-theme-on-surface));
  box-shadow: 2px 2px 0 0 rgb(var(--v-theme-on-surface));
  border-radius: 0 !important;
  transition: all 0.2s ease;
}

.v-theme--dark .mobile-summary-card {
  border-color: rgba(255, 255, 255, 0.7);
  box-shadow: 2px 2px 0 0 rgba(255, 255, 255, 0.7);
}

.mobile-summary-total {
  border: 2px solid rgb(var(--v-theme-primary));
  box-shadow: 3px 3px 0 0 rgb(var(--v-theme-primary));
  border-radius: 0 !important;
}

.v-theme--dark .mobile-summary-total {
  border-color: rgb(var(--v-theme-primary));
  box-shadow: 3px 3px 0 0 rgb(var(--v-theme-primary));
}

/* Mobile chip - better touch targets */
.mobile-chip {
  min-height: 28px;
  padding: 0 12px;
}
</style>

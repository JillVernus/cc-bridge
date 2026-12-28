<template>
  <div v-if="item.status === 'pending'" class="skeleton-bar" style="width: 48px; height: 12px" />
  <v-tooltip v-else :disabled="!hasBreakdown" location="top" max-width="300">
    <template v-slot:activator="{ props: tooltip }">
      <span
        v-bind="tooltip"
        class="text-caption price-value"
        :class="{ 'price-with-tooltip': hasBreakdown, 'price-zero': !item.price }"
      >
        {{ formatRequestPrice(item.price) }}
        <span v-if="item.pricedByTargetModel" class="priced-by-target-badge" title="Priced by target model">T</span>
      </span>
    </template>
    <div class="cost-breakdown-tooltip">
      <div class="cost-breakdown-title">Cost Breakdown</div>
      <div v-if="item.pricedByTargetModel" class="cost-breakdown-row" style="color: #7c4dff; font-style: italic">
        <span class="cost-label">Priced by target model</span>
      </div>
      <div v-for="part in parts" :key="part.label" class="cost-breakdown-row" :class="part.class">
        <span class="cost-label">{{ part.label }}:</span>
        <span class="cost-value">{{ formatRequestPrice(part.cost) }}</span>
      </div>
      <div class="cost-breakdown-total">
        <span class="cost-label">Total:</span>
        <span class="cost-value">{{ formatRequestPrice(item.price) }}</span>
      </div>
    </div>
  </v-tooltip>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import type { RequestLog } from '../../services/api'
import { formatRequestPrice, hasCostBreakdown } from '../../utils/requestLogDisplay'

const props = defineProps<{ item: RequestLog }>()

const hasBreakdown = computed(() => hasCostBreakdown(props.item))
const parts = computed(() =>
  [
    { label: 'Input', cost: props.item.inputCost, class: '' },
    { label: 'Output', cost: props.item.outputCost, class: '' },
    { label: 'Cache Create', cost: props.item.cacheCreationCost, class: 'cache-create-row' },
    { label: 'Cache Hit', cost: props.item.cacheReadCost, class: 'cache-hit-row' }
  ].filter(({ cost }) => cost)
)
</script>

<style scoped src="./shared.css"></style>

<style scoped>
/* Price column styles */
.price-value {
  font-family: 'Courier New', monospace;
  font-weight: 600;
  color: #4caf50;
}

.price-zero {
  color: #9e9e9e;
  font-weight: 400;
}

.priced-by-target-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 14px;
  height: 14px;
  margin-left: 3px;
  font-size: 9px;
  font-weight: 700;
  font-style: normal;
  line-height: 1;
  color: #fff;
  background: #7c4dff;
  border-radius: 3px;
  vertical-align: middle;
  cursor: help;
}

.price-with-tooltip {
  cursor: pointer;
  text-decoration: underline dotted;
  text-underline-offset: 3px;
}

.v-theme--dark .price-value {
  color: #81c784;
}

.v-theme--dark .price-zero {
  color: #757575;
}

/* Cost breakdown tooltip */
.cost-breakdown-tooltip {
  padding: 4px 0;
  font-family: 'Courier New', monospace;
  font-size: 12px;
  color: #fff;
}

.cost-breakdown-title {
  font-weight: 600;
  margin-bottom: 6px;
  padding-bottom: 4px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.2);
  color: #fff;
}

.cost-breakdown-row {
  display: flex;
  justify-content: space-between;
  margin: 2px 0;
  gap: 16px;
}

.cost-breakdown-row .cost-label {
  color: rgba(255, 255, 255, 0.7);
}

.cost-breakdown-row .cost-value {
  font-weight: 500;
  color: #fff;
}

.cost-breakdown-row.cache-create-row .cost-value {
  color: rgb(var(--v-theme-success));
}

.cost-breakdown-row.cache-hit-row .cost-value {
  color: rgb(var(--v-theme-warning));
}

.cost-breakdown-total {
  display: flex;
  justify-content: space-between;
  margin-top: 6px;
  padding-top: 4px;
  border-top: 1px solid rgba(255, 255, 255, 0.2);
  font-weight: 600;
  gap: 16px;
  color: #fff;
}

.cost-breakdown-total .cost-label {
  color: rgba(255, 255, 255, 0.9);
}

.cost-breakdown-total .cost-value {
  color: #81c784;
}
</style>

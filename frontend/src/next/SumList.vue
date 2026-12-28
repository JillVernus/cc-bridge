<template>
  <div class="sums">
    <span v-for="sum in sums" :key="sum.label" :class="{ bad: sum.isBad }">
      <LiveValue class="value" :value="sum.value" />{{ sum.label }}
    </span>
  </div>
</template>

<script setup lang="ts">
import LiveValue from './requestLog/LiveValue.vue'

// The most important numbers, in one line when there is room.
defineProps<{ sums: { label: string; value: string; isBad?: boolean }[] }>()
</script>

<style scoped>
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
  .sums {
    gap: 4px 16px;
  }

  .value {
    font-size: 16px;
  }
}
</style>

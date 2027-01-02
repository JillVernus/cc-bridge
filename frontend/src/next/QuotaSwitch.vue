<template>
  <SegmentedButtons
    v-model="quotaReading"
    class="quota-switch"
    :label="t('nextLogs.quotaReading')"
    :options="READINGS.map(value => ({ value, label: t(`nextLogs.quotaReadings.${value}`) }))"
  />
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { quotaReading, READINGS } from './quotaReading'
import SegmentedButtons from './SegmentedButtons.vue'

const { t } = useI18n()
</script>

<style scoped>
.quota-switch :deep(button) {
  height: 24px;
  padding: 0 9px;
  font-size: 12.5px;
}

@media (max-width: 760px) {
  .quota-switch :deep(button) {
    height: 36px;
  }
}
</style>

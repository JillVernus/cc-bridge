<template>
  <div class="d-flex align-center ga-1">
    <div
      v-if="item.status === 'pending'"
      class="skeleton-bar"
      style="width: 52px; height: 20px; border-radius: 10px"
    />
    <v-tooltip v-else :disabled="!hasDetails" location="top" max-width="400">
      <template v-slot:activator="{ props: tooltip }">
        <v-chip v-bind="tooltip" size="x-small" :color="statusColor(item.status)" variant="flat">
          {{ statusLabel(item) }}
        </v-chip>
      </template>
      <div class="error-tooltip">
        <div v-if="item.failoverInfo" class="failover-info-line">
          <span class="error-label">{{ t('requestLog.failoverInfo') }}:</span>
          <span class="failover-info-text">{{ item.failoverInfo }}</span>
        </div>
        <div v-if="item.error" class="error-line">
          <span class="error-label">{{ t('requestLog.error') }}:</span>
          <span>{{ item.error }}</span>
        </div>
        <div v-if="item.upstreamError" class="upstream-error-line">
          <span class="error-label">{{ t('requestLog.upstreamResponse') }}:</span>
          <span class="upstream-error-text">{{ item.upstreamError }}</span>
        </div>
      </div>
    </v-tooltip>
    <v-tooltip v-if="item.hasDebugData" location="top">
      <template v-slot:activator="{ props: tooltip }">
        <v-icon v-bind="tooltip" size="14" color="info" class="debug-indicator">mdi-bug-outline</v-icon>
      </template>
      {{ t('requestLog.hasDebugData') }}
    </v-tooltip>
  </div>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RequestLog } from '../../services/api'
import { statusColor, statusLabel } from '../../utils/requestLogDisplay'

const props = defineProps<{ item: RequestLog }>()

const { t } = useI18n()
const hasDetails = computed(() => !!(props.item.error || props.item.upstreamError || props.item.failoverInfo))
</script>

<style scoped src="./shared.css"></style>

<style scoped>
/* Error tooltip styles */
.error-tooltip {
  font-size: 0.85rem;
  line-height: 1.4;
  color: #fff;
}

.failover-info-line {
  margin-bottom: 8px;
  color: #fff;
}

.failover-info-text {
  font-family: 'Courier New', monospace;
  font-size: 0.85rem;
  color: #90caf9;
}

.error-line {
  margin-bottom: 8px;
  color: #fff;
}

.upstream-error-line {
  padding-top: 8px;
  border-top: 1px solid rgba(255, 255, 255, 0.2);
  color: #fff;
}

.error-label {
  font-weight: 600;
  margin-right: 4px;
  color: #ff9800;
}

.upstream-error-text {
  font-family: 'Courier New', monospace;
  font-size: 0.8rem;
  word-break: break-all;
  white-space: pre-wrap;
  display: block;
  margin-top: 4px;
  max-height: 200px;
  overflow-y: auto;
  color: rgba(255, 255, 255, 0.9);
}
</style>

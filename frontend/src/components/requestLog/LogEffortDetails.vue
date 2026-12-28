<template>
  <div class="reasoning-effort-tooltip">
    <span class="effort-label">{{ t('requestLog.reasoningEffort') }}</span>
    <span class="effort-value" :class="effortClass(effort)">{{ effortLabel(effort) }}</span>
    <slot />
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { effortClass, effortLabel } from '../../utils/requestLogDisplay'

defineProps<{ effort: string }>()

const { t } = useI18n()
</script>

<style scoped>
.reasoning-effort-tooltip {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  font-family: 'Courier New', monospace;
  font-size: 12px;
  color: #fff;
}

.reasoning-effort-tooltip .effort-label,
.reasoning-effort-tooltip :slotted(.effort-label) {
  color: rgba(255, 255, 255, 0.7);
}

.reasoning-effort-tooltip .effort-value {
  font-weight: 600;
  letter-spacing: 0;
  text-transform: lowercase;
}

.reasoning-effort-tooltip .effort-value.effort-low {
  color: #4caf50;
}

.reasoning-effort-tooltip .effort-value.effort-medium {
  color: #64b5f6;
}

.reasoning-effort-tooltip .effort-value.effort-high {
  color: #ffb74d;
}

.reasoning-effort-tooltip .effort-value.effort-xhigh {
  color: #ef5350;
}

.reasoning-effort-tooltip .effort-value.effort-max {
  color: #ec407a;
}

.reasoning-effort-tooltip .effort-value.effort-ultra {
  color: #ce93d8;
}

.reasoning-effort-tooltip .effort-value.effort-persistent {
  color: #4db6ac;
}

.reasoning-effort-tooltip .effort-value.effort-neutral {
  color: #bdbdbd;
}
</style>

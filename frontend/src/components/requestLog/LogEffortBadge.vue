<template>
  <span class="reasoning-effort-badge" :class="effortClass(effort)">{{ effortLabel(effort) }}</span>
</template>

<script setup lang="ts">
import { effortClass, effortLabel } from '../../utils/requestLogDisplay'

defineProps<{ effort: string }>()
</script>

<style scoped>
.reasoning-effort-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 38px;
  max-width: 84px;
  height: 20px;
  padding: 0 6px;
  margin-left: 6px;
  overflow: hidden;
  border: 1px solid currentColor;
  border-radius: 6px;
  font-size: 11px;
  font-weight: 600;
  line-height: 1;
  letter-spacing: 0;
  text-overflow: ellipsis;
  text-transform: lowercase;
  vertical-align: middle;
  white-space: nowrap;
}

.reasoning-effort-badge.effort-low {
  color: #2e7d32;
  background: rgba(46, 125, 50, 0.1);
}

.reasoning-effort-badge.effort-medium {
  color: #0277bd;
  background: rgba(2, 119, 189, 0.1);
}

.reasoning-effort-badge.effort-high {
  color: #a65f00;
  background: rgba(166, 95, 0, 0.1);
}

.reasoning-effort-badge.effort-xhigh {
  color: #c62828;
  background: rgba(198, 40, 40, 0.1);
}

.reasoning-effort-badge.effort-max {
  color: #ad1457;
  background: rgba(173, 20, 87, 0.1);
}

.reasoning-effort-badge.effort-ultra {
  color: #6a1b9a;
  background: rgba(106, 27, 154, 0.1);
}

.reasoning-effort-badge.effort-persistent {
  color: #00695c;
  background: rgba(0, 105, 92, 0.1);
}

.reasoning-effort-badge.effort-neutral {
  color: #616161;
  background: rgba(97, 97, 97, 0.1);
}
</style>

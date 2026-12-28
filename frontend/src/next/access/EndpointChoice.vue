<template>
  <label v-for="endpoint in endpoints" :key="endpoint">
    <input v-model="chosen" type="checkbox" :value="endpoint" />
    {{ t(`nextAccess.endpoints.${endpoint}.name`) }}
    <code>{{ t(`nextAccess.endpoints.${endpoint}.path`) }}</code>
  </label>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'

defineProps<{ endpoints: readonly string[] }>()
const chosen = defineModel<string[]>({ required: true })

const { t } = useI18n()
</script>

<style scoped>
label {
  display: flex;
  flex-basis: 100%;
  flex-wrap: wrap;
  align-items: center;
  gap: 0 10px;
  min-height: 28px;
  cursor: pointer;
}

input {
  width: 17px;
  height: 17px;
  margin: 0;
  appearance: auto;
  accent-color: var(--brand);
}

code {
  color: var(--soft);
  font: 12.5px var(--mono);
}
</style>

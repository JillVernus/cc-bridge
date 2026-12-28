<template>
  <input
    class="input number"
    type="number"
    min="1"
    :value="unit === 'days' ? (hours === '' ? '' : hours / 24) : hours"
    :aria-label="label"
    :disabled="disabled"
    @input="set(($event.target as HTMLInputElement).value)"
  />
  <select v-model="unit" class="select" :aria-label="t('nextSettings.unitOf', { name: label })" :disabled="disabled">
    <option value="hours">{{ t('nextSettings.hours') }}</option>
    <option value="days">{{ t('nextSettings.days') }}</option>
  </select>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'

defineProps<{ label: string; disabled?: boolean }>()
const hours = defineModel<number | ''>({ required: true })

const { t } = useI18n()
const unit = ref<'hours' | 'days'>(hours.value !== '' && hours.value >= 48 && hours.value % 24 === 0 ? 'days' : 'hours')
const set = (text: string) => {
  hours.value = text === '' ? '' : Number(text) * (unit.value === 'days' ? 24 : 1)
}
// Choosing another unit changes the amount, not the number.
watch(unit, (now, before) => {
  if (hours.value === '' || now === before) return
  hours.value = now === 'days' ? hours.value * 24 : hours.value / 24
})
</script>

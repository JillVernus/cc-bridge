<template>
  <span v-for="value in chosen" :key="value" class="chip">
    {{ nameOf(value) }}
    <button
      type="button"
      :aria-label="t('nextForm.remove', { name: nameOf(value) })"
      @click="chosen = chosen.filter(other => other !== value)"
    >
      <v-icon size="14">mdi-close</v-icon>
    </button>
  </span>
  <select
    v-if="others.length"
    class="select"
    value=""
    :aria-label="label"
    @change="add($event.target as HTMLSelectElement)"
  >
    <option value="">{{ label }}</option>
    <option v-for="option in others" :key="option.value" :value="option.value">{{ option.label }}</option>
  </select>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'

// A chosen value without an option, such as a deleted channel, is shown as it is.
const props = defineProps<{ label: string; options: { value: string; label: string }[] }>()
const chosen = defineModel<string[]>({ required: true })

const { t } = useI18n()
const nameOf = (value: string) => props.options.find(option => option.value === value)?.label ?? value
const others = computed(() => props.options.filter(({ value }) => !chosen.value.includes(value)))
const add = (select: HTMLSelectElement) => {
  if (select.value) chosen.value = [...chosen.value, select.value]
  select.value = ''
}
</script>

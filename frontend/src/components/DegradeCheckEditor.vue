<template>
  <v-card variant="outlined" rounded="lg">
    <v-card-text class="pa-4">
      <div class="degrade-head">
        <v-icon color="primary">mdi-shield-search</v-icon>
        <div class="degrade-copy">
          <div class="text-body-1 font-weight-medium">{{ t('degradeCheck.title') }}</div>
          <div class="text-caption text-medium-emphasis">{{ t('degradeCheck.hint') }}</div>
        </div>
        <v-switch
          :model-value="modelValue.enabled"
          :aria-label="t('degradeCheck.title')"
          inset
          color="primary"
          hide-details
          @update:model-value="value => setEnabled(!!value)"
        />
      </div>

      <template v-if="modelValue.enabled">
        <div class="text-caption text-medium-emphasis mt-3 mb-3">{{ t('degradeCheck.rulesHint') }}</div>

        <div v-for="(rule, index) in modelValue.rules" :key="index" class="degrade-rule">
          <v-combobox
            :model-value="rule.model"
            :items="modelSuggestions"
            :label="t('degradeCheck.model')"
            variant="outlined"
            density="compact"
            hide-details
            @update:model-value="value => updateRule(index, { model: String(value ?? '').trim() })"
          />
          <v-btn
            icon
            size="small"
            variant="text"
            color="error"
            :aria-label="t('degradeCheck.removeRule')"
            @click="removeRule(index)"
          >
            <v-icon size="small">mdi-close</v-icon>
          </v-btn>
        </div>

        <v-btn size="small" variant="tonal" color="primary" prepend-icon="mdi-plus" @click="addRule">
          {{ t('degradeCheck.addRule') }}
        </v-btn>

        <div v-if="!hasModel" class="text-caption text-error mt-2">{{ t('degradeCheck.modelRequired') }}</div>

        <div class="degrade-numbers mt-4">
          <v-text-field
            v-for="field in numberFields"
            :key="field.name"
            :model-value="modelValue[field.name] ?? field.initial"
            :label="t(`degradeCheck.${field.name}`)"
            :hint="t(`degradeCheck.${field.name}Hint`)"
            persistent-hint
            type="number"
            min="1"
            :max="field.max"
            variant="outlined"
            density="compact"
            @update:model-value="value => setNumber(field, Number(value))"
          />
        </div>

        <div class="text-caption text-medium-emphasis mt-3">{{ t('degradeCheck.transportNote') }}</div>
      </template>
    </v-card-text>
  </v-card>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { DegradeCheck, DegradeCheckRule } from '../services/api'

const props = defineProps<{
  modelValue: DegradeCheck
  modelSuggestions: string[]
}>()

const emit = defineEmits<{
  'update:modelValue': [value: DegradeCheck]
}>()

const { t } = useI18n()

const hasModel = computed(() => props.modelValue.rules.some(rule => rule.model))

const setRules = (rules: DegradeCheckRule[]) => emit('update:modelValue', { ...props.modelValue, rules })

const setEnabled = (enabled: boolean) => {
  const rules = props.modelValue.rules
  // Start with an empty row, so the switch leads straight to the choice it needs.
  emit('update:modelValue', {
    ...props.modelValue,
    enabled,
    rules: enabled && rules.length === 0 ? [{ model: '' }] : rules
  })
}

// The server applies the same defaults and limits.
const numberFields = [
  { name: 'checkMinutes', initial: 1, max: 30 },
  { name: 'searchLimit', initial: 8, max: 20 }
] as const

const setNumber = (field: (typeof numberFields)[number], value: number) =>
  emit('update:modelValue', {
    ...props.modelValue,
    [field.name]: Math.min(Math.max(Math.floor(value) || field.initial, 1), field.max)
  })

const updateRule = (index: number, change: Partial<DegradeCheckRule>) =>
  setRules(props.modelValue.rules.map((rule, i) => (i === index ? { ...rule, ...change } : rule)))

const addRule = () => setRules([...props.modelValue.rules, { model: '' }])

const removeRule = (index: number) => setRules(props.modelValue.rules.filter((_, i) => i !== index))
</script>

<style scoped>
.degrade-head {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) auto;
  align-items: center;
  gap: 8px;
}

.degrade-numbers {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 16px;
}

.degrade-copy {
  min-width: 0;
}

.degrade-rule {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  align-items: center;
  gap: 8px;
  margin-bottom: 12px;
}

@media (max-width: 600px) {
  .degrade-numbers {
    grid-template-columns: minmax(0, 1fr);
  }
}
</style>

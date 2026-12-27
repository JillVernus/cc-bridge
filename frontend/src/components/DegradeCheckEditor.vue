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
          <v-select
            :model-value="rule.efforts"
            :items="effortOptions"
            :label="t('degradeCheck.efforts')"
            :placeholder="t('degradeCheck.allEfforts')"
            persistent-placeholder
            multiple
            chips
            closable-chips
            clearable
            variant="outlined"
            density="compact"
            hide-details
            @update:model-value="value => updateRule(index, { efforts: value ?? [] })"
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
  effortOptions: readonly string[]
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
  emit('update:modelValue', { enabled, rules: enabled && rules.length === 0 ? [{ model: '', efforts: [] }] : rules })
}

const updateRule = (index: number, change: Partial<DegradeCheckRule>) =>
  setRules(props.modelValue.rules.map((rule, i) => (i === index ? { ...rule, ...change } : rule)))

const addRule = () => setRules([...props.modelValue.rules, { model: '', efforts: [] }])

const removeRule = (index: number) => setRules(props.modelValue.rules.filter((_, i) => i !== index))
</script>

<style scoped>
.degrade-head {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) auto;
  align-items: center;
  gap: 8px;
}

.degrade-copy {
  min-width: 0;
}

.degrade-rule {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) auto;
  align-items: center;
  gap: 8px;
  margin-bottom: 12px;
}

@media (max-width: 600px) {
  .degrade-rule {
    grid-template-columns: minmax(0, 1fr) auto;
  }

  .degrade-rule > :nth-child(2) {
    grid-column: 1;
    grid-row: 2;
  }
}
</style>

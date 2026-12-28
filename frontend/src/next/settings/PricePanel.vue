<template>
  <EditPanel
    :open="open"
    :title="title"
    :action="model ? t('nextForm.save') : t('nextSettings.prices.add')"
    :draft="draft"
    :problem="problem && t(`nextSettings.prices.problems.${problem}`)"
    :busy="busy"
    @close="emit('close')"
    @save="emit('save', draft.name.trim(), toPrice(draft))"
  >
    <FormField :label="t('nextSettings.prices.model')">
      <input
        v-model="draft.name"
        class="input mono"
        :disabled="!!model"
        :aria-label="t('nextSettings.prices.model')"
        spellcheck="false"
      />
    </FormField>
    <FormField :label="t('nextSettings.prices.description')">
      <input v-model="draft.description" class="input" :aria-label="t('nextSettings.prices.description')" />
    </FormField>
    <FormField :label="t('nextSettings.prices.listed')" :hint="t('nextSettings.prices.listedHint')">
      <ToggleSwitch v-model="draft.isListed" :label="t('nextSettings.prices.listedOn')" />
    </FormField>
    <FormField
      v-for="group in GROUPS"
      :key="group"
      wide
      :label="t(`nextSettings.prices.groups.${group}.name`)"
      :hint="t(`nextSettings.prices.groups.${group}.hint`)"
    >
      <div class="rates">
        <label v-for="rate in RATES" :key="rate">
          {{ t(`nextSettings.prices.rates.${rate}`) }}
          <input
            v-model.number="draft.groups[group][rate]"
            class="input number"
            type="number"
            min="0"
            step="any"
            :placeholder="placeholder(group, rate)"
          />
        </label>
      </div>
      <div v-for="(tier, index) in draft.groups[group].tiers" :key="index" class="tier">
        <div class="above">
          <label>
            {{ t('nextSettings.prices.above') }}
            <input v-model.number="tier.aboveInputTokens" class="input number" type="number" min="1" />
            {{ t('nextSettings.prices.inputTokens') }}
          </label>
          <button
            type="button"
            class="icon-button"
            :title="t('nextSettings.prices.removeTier')"
            :aria-label="t('nextSettings.prices.removeTier')"
            @click="draft.groups[group].tiers.splice(index, 1)"
          >
            <v-icon size="16">mdi-close</v-icon>
          </button>
        </div>
        <div class="rates">
          <label v-for="rate in RATES" :key="rate">
            {{ t(`nextSettings.prices.rates.${rate}`) }}
            <input
              v-model.number="tier[rate]"
              class="input number"
              type="number"
              min="0"
              step="any"
              :placeholder="t('nextSettings.prices.same')"
            />
          </label>
        </div>
      </div>
      <button type="button" class="link-button" @click="addTier(group)">
        <v-icon size="16">mdi-plus</v-icon>{{ t('nextSettings.prices.addTier') }}
      </button>
    </FormField>
  </EditPanel>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ModelPricing } from '../../services/api'
import EditPanel from '../EditPanel.vue'
import FormField from '../form/FormField.vue'
import ToggleSwitch from '../form/ToggleSwitch.vue'
import { GROUPS, RATES, priceProblem, toPrice, toPriceDraft, type RateDraft, type RateGroup } from './priceForm'

const props = defineProps<{
  open: boolean
  model: string | null // none for a new one
  copied: string | null // whose prices a new one starts with
  models: Record<string, ModelPricing>
  busy: boolean
}>()
const emit = defineEmits<{ close: []; save: [name: string, price: ModelPricing] }>()

const { t } = useI18n()

const draft = ref(toPriceDraft(''))
watch(
  () => props.open,
  open => {
    if (!open) return
    const { model, copied, models } = props
    draft.value = toPriceDraft(model ?? (copied ? `${copied}-copy` : ''), models[model ?? copied ?? ''])
  },
  { immediate: true }
)

const title = computed(() =>
  props.model ? t('nextSettings.prices.editTitle', { model: props.model }) : t('nextSettings.prices.add')
)
const problem = computed(() => priceProblem(draft.value, props.model ? [] : Object.keys(props.models)))

const placeholder = (group: RateGroup, rate: keyof RateDraft) => {
  if (group !== 'standard') return t('nextSettings.prices.sameAsStandard')
  const input = Number(draft.value.groups.standard.inputPrice)
  if (rate === 'cacheCreationPrice') return String(Number((input * 1.25).toPrecision(6)))
  return rate === 'cacheReadPrice' ? String(Number((input * 0.1).toPrecision(6))) : ''
}
const addTier = (group: RateGroup) => {
  const { tiers } = draft.value.groups[group]
  tiers.push({
    aboveInputTokens: Number(tiers[tiers.length - 1]?.aboveInputTokens ?? 0) + 200_000,
    inputPrice: '',
    outputPrice: '',
    cacheCreationPrice: '',
    cacheReadPrice: ''
  })
}
</script>

<style scoped>
.rates {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 8px;
  width: 100%;
}

label {
  color: var(--soft);
  font-size: 13px;
}

.rates .input.number {
  display: block;
  width: 100%;
  margin-top: 3px;
}

.tier {
  width: 100%;
  padding: 8px 0 0 14px;
  border-left: 3px solid var(--line);
}

.above {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-bottom: 6px;
}

.above .input.number {
  width: 110px;
}

@media (max-width: 560px) {
  .rates {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}
</style>

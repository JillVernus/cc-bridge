<template>
  <v-dialog :model-value="modelValue" @update:model-value="$emit('update:modelValue', $event)" max-width="1000">
    <v-card class="settings-card modal-card">
      <v-card-title class="d-flex align-center modal-header pa-4">
        <v-icon class="mr-2">mdi-currency-usd</v-icon>
        <span class="pricing-title">{{ t('pricing.title') }}</span>
        <v-spacer />
        <v-btn
          icon
          variant="text"
          size="small"
          :aria-label="t('common.close')"
          @click="$emit('update:modelValue', false)"
          class="modal-action-btn"
        >
          <v-icon>mdi-close</v-icon>
        </v-btn>
      </v-card-title>
      <v-card-text class="modal-content">
        <v-alert
          v-if="errorMessage"
          type="error"
          variant="tonal"
          density="compact"
          class="mb-3"
          closable
          @click:close="errorMessage = ''"
          >{{ errorMessage }}</v-alert
        >
        <v-alert v-if="refreshSummary" type="success" variant="tonal" density="compact" class="mb-3">{{
          refreshSummary
        }}</v-alert>
        <div class="d-flex align-center justify-space-between flex-wrap ga-3 mb-3">
          <div class="text-caption text-grey">{{ t('pricing.priceUnit') }}</div>
          <div class="d-flex ga-2 flex-wrap">
            <v-btn
              size="small"
              variant="flat"
              color="primary"
              :loading="refreshingPricing"
              :disabled="busy"
              @click="refreshPricing"
            >
              <v-icon class="mr-1">mdi-cloud-download-outline</v-icon>
              {{ t('pricing.refreshPrices') }}
            </v-btn>
            <v-btn size="small" variant="tonal" color="primary" @click="showAddModelDialog = true" :disabled="busy">
              <v-icon class="mr-1">mdi-plus</v-icon>
              {{ t('pricing.addModel') }}
            </v-btn>
            <v-btn
              size="small"
              variant="tonal"
              color="warning"
              @click="confirmResetPricing"
              :loading="resettingPricing"
              :disabled="busy"
            >
              <v-icon class="mr-1">mdi-refresh</v-icon>
              {{ t('pricing.resetDefault') }}
            </v-btn>
          </div>
        </div>
        <div class="text-body-2 text-medium-emphasis mb-3">{{ t('pricing.refreshHint') }}</div>
        <div class="text-body-2 text-medium-emphasis mb-3">{{ t('pricing.rateScope') }}</div>
        <div v-if="pricingConfig?.refreshedAt" class="text-caption text-medium-emphasis mb-3">
          {{ t('pricing.lastRefreshed', { time: new Date(pricingConfig.refreshedAt).toLocaleString('en-US') }) }}
          · <a :href="pricingConfig.source" target="_blank" rel="noopener noreferrer">LiteLLM</a>
        </div>
        <div v-if="pricingConfig" class="mb-4">
          <v-switch
            :model-value="!pricingConfig.priceByRequestModel"
            :label="t('pricing.useReturnedModel')"
            :hint="t('pricing.useReturnedModelHint')"
            :disabled="busy"
            persistent-hint
            color="primary"
            density="compact"
            @update:model-value="setModelPolicy(!!$event)"
          />
          <v-switch
            v-if="mappingVisibility !== null"
            :model-value="mappingVisibility"
            :label="t('debugLog.showResponseModelToUsers')"
            :hint="t('debugLog.showResponseModelToUsersHint')"
            :disabled="busy"
            persistent-hint
            color="primary"
            density="compact"
            @update:model-value="setMappingVisibility(!!$event)"
          />
        </div>
        <v-text-field
          v-model="search"
          :label="t('pricing.searchModels')"
          prepend-inner-icon="mdi-magnify"
          density="compact"
          variant="outlined"
          hide-details
          clearable
          class="mb-3"
        />

        <v-table density="compact" class="pricing-table" v-if="pricingConfig">
          <thead>
            <tr>
              <th>{{ t('pricing.modelName') }}</th>
              <th class="text-end">{{ t('pricing.inputPrice') }}</th>
              <th class="text-end">{{ t('pricing.outputPrice') }}</th>
              <th class="text-end">{{ t('pricing.cacheCreationPrice') }}</th>
              <th class="text-end">{{ t('pricing.cacheReadPrice') }}</th>
              <th class="text-center">{{ t('pricing.contextTiers') }}</th>
              <th class="text-center">{{ t('pricing.exportToModels') }}</th>
              <th class="text-center">{{ t('pricing.operation') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="[model, pricing] in visibleModels" :key="model">
              <td class="text-caption font-weight-medium">
                {{ model }}
                <span v-if="pricing.description" class="text-grey ml-1">({{ pricing.description }})</span>
                <PriorityPricingDetails :pricing="pricing.priority" :base-rate-only="pricing.baseRateOnly" />
                <PriorityPricingDetails v-if="pricing.ultrafast" ultrafast :pricing="pricing.ultrafast" :base-rate-only="pricing.baseRateOnly" />
                <ContextPricingDetails
                  v-if="pricing.longContextTiers?.length"
                  :tiers="pricing.longContextTiers"
                  :base-rate-only="pricing.baseRateOnly"
                />
              </td>
              <td class="text-end text-caption">${{ pricing.inputPrice }}</td>
              <td class="text-end text-caption">${{ pricing.outputPrice }}</td>
              <td class="text-end text-caption">{{ formatCachePrice(pricing.cacheCreationPrice) }}</td>
              <td class="text-end text-caption">{{ formatCachePrice(pricing.cacheReadPrice) }}</td>
              <td class="text-center">
                <v-switch
                  v-if="pricing.longContextTiers?.length || pricing.priority?.longContextTiers?.length || pricing.ultrafast?.longContextTiers?.length"
                  :model-value="!pricing.baseRateOnly"
                  :disabled="busy"
                  :loading="togglingContext === model"
                  :aria-label="t('pricing.contextSwitchLabel', { model })"
                  :title="t('pricing.contextSwitchHint')"
                  color="primary"
                  density="compact"
                  hide-details
                  inset
                  class="d-inline-flex export-switch"
                  @update:model-value="toggleContext(model, !!$event)"
                />
                <span v-else class="text-caption text-medium-emphasis">—</span>
              </td>
              <td class="text-center">
                <v-switch
                  :model-value="pricing.exportToModels !== false"
                  :loading="togglingExport === String(model)"
                  :disabled="busy"
                  :aria-label="t('pricing.exportSwitchLabel', { model })"
                  :title="
                    pricing.exportToModels !== false
                      ? t('pricing.exportToModelsDisable')
                      : t('pricing.exportToModelsEnable')
                  "
                  color="success"
                  density="compact"
                  hide-details
                  inset
                  class="d-inline-flex export-switch"
                  @update:model-value="toggleExport(String(model), !!$event)"
                />
              </td>
              <td class="text-center pricing-actions">
                <v-btn
                  icon
                  size="x-small"
                  variant="text"
                  :disabled="busy"
                  @click="editModel(String(model))"
                  :title="t('common.edit')"
                >
                  <v-icon size="16">mdi-pencil</v-icon>
                </v-btn>
                <v-btn
                  icon
                  size="x-small"
                  variant="text"
                  :disabled="busy"
                  @click="duplicateModel(String(model))"
                  :title="t('pricing.duplicate')"
                >
                  <v-icon size="16">mdi-content-copy</v-icon>
                </v-btn>
                <v-btn
                  icon
                  size="x-small"
                  variant="text"
                  color="error"
                  :disabled="busy"
                  @click="confirmDeleteModel(String(model))"
                  :title="t('common.delete')"
                >
                  <v-icon size="16">mdi-delete</v-icon>
                </v-btn>
              </td>
            </tr>
            <tr v-if="filteredModels.length === 0">
              <td colspan="8" class="text-center text-caption text-grey">{{ t('pricing.noPricingConfig') }}</td>
            </tr>
          </tbody>
        </v-table>
        <v-pagination
          v-if="pageCount > 1"
          v-model="page"
          :length="pageCount"
          :total-visible="5"
          density="compact"
          class="mt-3"
        />
        <div v-if="!pricingConfig" class="text-center pa-4 text-grey">
          <v-progress-circular v-if="loadingPricing" indeterminate size="24" />
          <span v-else>{{ t('pricing.loadPricingFailed') }}</span>
        </div>
      </v-card-text>
    </v-card>
  </v-dialog>

  <v-dialog v-model="showAddModelDialog" max-width="450">
    <v-card class="modal-card">
      <v-card-title class="d-flex align-center modal-header pa-4">
        {{ editingModel ? t('pricing.editModelPricing') : t('pricing.addModelPricing') }}
        <v-spacer />
        <v-btn icon variant="text" size="small" @click="cancelModelEdit" class="modal-action-btn">
          <v-icon>mdi-close</v-icon>
        </v-btn>
        <v-btn
          icon
          variant="flat"
          size="small"
          color="primary"
          @click="saveModelPricing"
          :loading="savingPricing"
          class="modal-action-btn"
        >
          <v-icon>mdi-check</v-icon>
        </v-btn>
      </v-card-title>
      <v-card-text class="modal-content">
        <v-text-field
          v-model="modelForm.name"
          :label="t('pricing.modelName')"
          :placeholder="t('pricing.modelNamePlaceholder')"
          :disabled="!!editingModel"
          density="compact"
          class="mb-2"
        />
        <v-text-field
          v-model="modelForm.description"
          :label="t('pricing.descriptionOptional')"
          :placeholder="t('pricing.modelDescription')"
          density="compact"
          class="mb-2"
        />
        <v-row>
          <v-col cols="6">
            <v-text-field
              v-model.number="modelForm.inputPrice"
              :label="t('pricing.inputPriceLabel')"
              type="number"
              step="0.01"
              density="compact"
            />
          </v-col>
          <v-col cols="6">
            <v-text-field
              v-model.number="modelForm.outputPrice"
              :label="t('pricing.outputPriceLabel')"
              type="number"
              step="0.01"
              density="compact"
            />
          </v-col>
        </v-row>
        <v-row>
          <v-col cols="6">
            <v-text-field
              v-model.number="modelForm.cacheCreationPrice"
              :label="t('pricing.cacheCreationLabel')"
              type="number"
              step="0.01"
              density="compact"
              :hint="t('pricing.cacheCreationHint')"
              persistent-hint
            />
          </v-col>
          <v-col cols="6">
            <v-text-field
              v-model.number="modelForm.cacheReadPrice"
              :label="t('pricing.cacheReadLabel')"
              type="number"
              step="0.01"
              density="compact"
              :hint="t('pricing.cacheReadHint')"
              persistent-hint
            />
          </v-col>
        </v-row>
        <template v-for="rateGroup in rateGroups" :key="rateGroup">
          <div class="text-subtitle-2 mt-4">{{ t(rateGroup === 'priority' ? 'pricing.priorityRates' : 'pricing.ultrafastRates') }}</div>
          <div class="text-caption text-medium-emphasis mb-2">{{ t(rateGroup === 'priority' ? 'pricing.priorityEditHint' : 'pricing.ultrafastEditHint') }}</div>
          <v-row>
            <v-col v-for="field in priorityFields" :key="field" cols="6">
              <v-text-field
                :model-value="modelForm[rateGroup]?.[field]"
                @update:model-value="setPriorityRate(rateGroup, field, $event)"
                :label="t('pricing.' + field)"
                type="number"
                min="0"
                step="any"
                clearable
                density="compact"
              />
            </v-col>
          </v-row>
          <div v-for="(tier, index) in modelForm[rateGroup]?.longContextTiers || []" :key="index" class="mb-3">
            <v-text-field
              v-model.number="tier.aboveInputTokens"
              :label="t('pricing.priorityThreshold')"
              type="number"
              min="1"
              density="compact"
            />
            <v-row>
              <v-col v-for="field in priorityFields" :key="field" cols="6">
                <v-text-field
                  :model-value="tier[field]"
                  @update:model-value="setPriorityTierRate(rateGroup, index, field, $event)"
                  :label="t('pricing.' + field)"
                  type="number"
                  min="0"
                  step="any"
                  clearable
                  density="compact"
                />
              </v-col>
            </v-row>
            <v-btn size="small" variant="text" @click="modelForm[rateGroup]?.longContextTiers?.splice(index, 1)">
              {{ t('pricing.removeContextTier') }}
            </v-btn>
          </div>
          <v-btn size="small" variant="text" @click="addPriorityTier(rateGroup)">{{ t('pricing.addContextTier') }}</v-btn>
        </template>
        <v-checkbox
          v-model="modelForm.exportToModels"
          :label="t('pricing.exportToModels')"
          :hint="t('pricing.exportToModelsHint')"
          persistent-hint
          density="compact"
          class="mt-2"
        />
      </v-card-text>
    </v-card>
  </v-dialog>

  <v-dialog v-model="showDeleteModelDialog" max-width="400">
    <v-card class="modal-card">
      <v-card-title class="d-flex align-center modal-header pa-4 text-error">
        {{ t('common.confirm') }}
        <v-spacer />
        <v-btn icon variant="text" size="small" @click="showDeleteModelDialog = false" class="modal-action-btn">
          <v-icon>mdi-close</v-icon>
        </v-btn>
        <v-btn
          icon
          variant="flat"
          size="small"
          color="error"
          @click="deleteModelPricing"
          :loading="deletingPricingModel"
          class="modal-action-btn"
        >
          <v-icon>mdi-check</v-icon>
        </v-btn>
      </v-card-title>
      <v-card-text class="modal-content">{{ t('pricing.confirmDeleteModel', { model: deletingModel }) }}</v-card-text>
    </v-card>
  </v-dialog>

  <v-dialog v-model="showResetPricingDialog" max-width="400">
    <v-card class="modal-card">
      <v-card-title class="d-flex align-center modal-header pa-4 text-warning">
        {{ t('pricing.confirmReset') }}
        <v-spacer />
        <v-btn icon variant="text" size="small" @click="showResetPricingDialog = false" class="modal-action-btn">
          <v-icon>mdi-close</v-icon>
        </v-btn>
        <v-btn
          icon
          variant="flat"
          size="small"
          color="warning"
          @click="resetPricing"
          :loading="resettingPricing"
          class="modal-action-btn"
        >
          <v-icon>mdi-check</v-icon>
        </v-btn>
      </v-card-title>
      <v-card-text class="modal-content">{{ t('pricing.confirmResetDesc') }}</v-card-text>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type PricingConfig, type ModelPricing } from '../services/api'
import ContextPricingDetails from './ContextPricingDetails.vue'
import PriorityPricingDetails from './PriorityPricingDetails.vue'

// i18n
const { t } = useI18n()

const props = defineProps<{
  modelValue: boolean
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
}>()

// Pricing configuration
const pricingConfig = ref<PricingConfig | null>(null)
const loadingPricing = ref(false)
const savingPolicy = ref(false)
const mappingVisibility = ref<boolean | null>(null)
const showAddModelDialog = ref(false)
const showDeleteModelDialog = ref(false)
const showResetPricingDialog = ref(false)
const editingModel = ref<string | null>(null)
const deletingModel = ref<string | null>(null)
const savingPricing = ref(false)
const deletingPricingModel = ref(false)
const resettingPricing = ref(false)
const togglingExport = ref<string | null>(null)
const togglingContext = ref<string | null>(null)
const refreshingPricing = ref(false)
const refreshSummary = ref('')
const errorMessage = ref('')
const search = ref('')
const page = ref(1)
const busy = computed(
  () =>
    loadingPricing.value ||
    savingPolicy.value ||
    refreshingPricing.value ||
    resettingPricing.value ||
    savingPricing.value ||
    deletingPricingModel.value ||
    togglingExport.value !== null ||
    togglingContext.value !== null
)
const filteredModels = computed(() =>
  Object.entries(pricingConfig.value?.models || {})
    .filter(([model, price]) =>
      `${model} ${price.description || ''}`.toLowerCase().includes((search.value || '').trim().toLowerCase())
    )
    .sort(([a], [b]) => a.localeCompare(b))
)
const pageCount = computed(() => Math.max(1, Math.ceil(filteredModels.value.length / 25)))
const visibleModels = computed(() => filteredModels.value.slice((page.value - 1) * 25, page.value * 25))
watch(search, () => {
  page.value = 1
})
watch(pageCount, count => {
  page.value = Math.min(page.value, count)
})

const modelForm = ref<ModelPricing & { name: string }>({
  name: '',
  description: '',
  inputPrice: 0,
  outputPrice: 0,
  cacheCreationPrice: 0,
  cacheReadPrice: 0,
  exportToModels: true
})

// Load pricing when dialog opens
watch(
  () => props.modelValue,
  newVal => {
    if (newVal) {
      loadPricing()
    }
  }
)

const loadPricing = async () => {
  loadingPricing.value = true
  try {
    const [prices, visibility] = await Promise.all([api.getPricing(), api.getDebugLogConfig()])
    pricingConfig.value = prices
    mappingVisibility.value = visibility.showResponseModelToUsers ?? false
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    loadingPricing.value = false
  }
}

const setModelPolicy = async (useReturnedModel: boolean) => {
  if (!pricingConfig.value) return
  savingPolicy.value = true
  errorMessage.value = ''
  try {
    await api.setPricingModelPolicy(!useReturnedModel)
    pricingConfig.value.priceByRequestModel = !useReturnedModel
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    savingPolicy.value = false
  }
}

const setMappingVisibility = async (showResponseModelToUsers: boolean) => {
  savingPolicy.value = true
  errorMessage.value = ''
  try {
    const config = await api.updateDebugLogConfig({ showResponseModelToUsers })
    mappingVisibility.value = config.showResponseModelToUsers ?? false
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    savingPolicy.value = false
  }
}

const editModel = (model: string) => {
  editingModel.value = model
  const pricing = pricingConfig.value?.models[model]
  if (pricing) {
    modelForm.value = {
      ...pricing,
      ultrafast: pricing.ultrafast
        ? { ...pricing.ultrafast, longContextTiers: pricing.ultrafast.longContextTiers?.map(tier => ({ ...tier })) }
        : undefined,
      priority: pricing.priority
        ? { ...pricing.priority, longContextTiers: pricing.priority.longContextTiers?.map(tier => ({ ...tier })) }
        : undefined,
      name: model,
      description: pricing.description || '',
      inputPrice: pricing.inputPrice,
      outputPrice: pricing.outputPrice,
      cacheCreationPrice: pricing.cacheCreationPrice || 0,
      cacheReadPrice: pricing.cacheReadPrice || 0,
      exportToModels: pricing.exportToModels !== false
    }
    showAddModelDialog.value = true
  }
}

const duplicateModel = (model: string) => {
  const pricing = pricingConfig.value?.models[model]
  if (pricing) {
    editingModel.value = null
    modelForm.value = {
      ...pricing,
      ultrafast: pricing.ultrafast
        ? { ...pricing.ultrafast, longContextTiers: pricing.ultrafast.longContextTiers?.map(tier => ({ ...tier })) }
        : undefined,
      priority: pricing.priority
        ? { ...pricing.priority, longContextTiers: pricing.priority.longContextTiers?.map(tier => ({ ...tier })) }
        : undefined,
      name: model + '-copy',
      description: pricing.description || '',
      inputPrice: pricing.inputPrice,
      outputPrice: pricing.outputPrice,
      cacheCreationPrice: pricing.cacheCreationPrice || 0,
      cacheReadPrice: pricing.cacheReadPrice || 0,
      exportToModels: pricing.exportToModels !== false
    }
    showAddModelDialog.value = true
  }
}

const cancelModelEdit = () => {
  showAddModelDialog.value = false
  editingModel.value = null
  modelForm.value = {
    name: '',
    description: '',
    inputPrice: 0,
    outputPrice: 0,
    cacheCreationPrice: 0,
    cacheReadPrice: 0,
    exportToModels: true
  }
}

const rateGroups = ['priority', 'ultrafast'] as const
type RateGroup = (typeof rateGroups)[number]
const priorityFields = ['inputPrice', 'outputPrice', 'cacheCreationPrice', 'cacheReadPrice'] as const
type PriorityField = (typeof priorityFields)[number]

const setPriorityRate = (group: RateGroup, field: PriorityField, value: string | number | null) => {
  modelForm.value[group] ??= {}
  modelForm.value[group][field] = value === '' || value === null ? null : Number(value)
}
const setPriorityTierRate = (group: RateGroup, index: number, field: PriorityField, value: string | number | null) => {
  const tier = modelForm.value[group]?.longContextTiers?.[index]
  if (tier) tier[field] = value === '' || value === null ? undefined : Number(value)
}
const addPriorityTier = (group: RateGroup) => {
  modelForm.value[group] ??= {}
  modelForm.value[group].longContextTiers ??= []
  const tiers = modelForm.value[group].longContextTiers
  tiers.push({ aboveInputTokens: (tiers[tiers.length - 1]?.aboveInputTokens ?? 0) + 200000 })
}

const saveModelPricing = async () => {
  if (!modelForm.value.name) return

  savingPricing.value = true
  try {
    const pricing: ModelPricing = {
      inputPrice: modelForm.value.inputPrice,
      outputPrice: modelForm.value.outputPrice,
      cacheCreationPrice:
        modelForm.value.cacheCreationPrice === 0 ? 0 : modelForm.value.cacheCreationPrice || undefined,
      cacheReadPrice: modelForm.value.cacheReadPrice === 0 ? 0 : modelForm.value.cacheReadPrice || undefined,
      description: modelForm.value.description || undefined,
      exportToModels: modelForm.value.exportToModels,
      longContextTiers: modelForm.value.longContextTiers,
      baseRateOnly: modelForm.value.baseRateOnly,
      ultrafast: modelForm.value.ultrafast,
      priority: modelForm.value.priority
    }
    await api.setModelPricing(modelForm.value.name, pricing)
    await loadPricing()
    cancelModelEdit()
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : String(error)
  } finally {
    savingPricing.value = false
  }
}

// Flip /v1/models export straight from the table; the row's other fields are sent back unchanged
const toggleExport = async (model: string, exportToModels: boolean) => {
  const pricing = pricingConfig.value?.models[model]
  if (!pricing) return

  const previous = pricing.exportToModels
  pricing.exportToModels = exportToModels
  togglingExport.value = model
  try {
    await api.setModelPricing(model, { ...pricing, exportToModels })
  } catch (error) {
    pricing.exportToModels = previous
    console.error('Failed to toggle model export:', error)
    errorMessage.value = error instanceof Error ? error.message : t('pricing.saveFailed')
  } finally {
    togglingExport.value = null
  }
}

const refreshPricing = async () => {
  refreshingPricing.value = true
  errorMessage.value = ''
  refreshSummary.value = ''
  try {
    const result = await api.refreshPricing()
    pricingConfig.value = result.config
    refreshSummary.value = t('pricing.refreshSummary', result)
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : t('pricing.refreshFailed')
  } finally {
    refreshingPricing.value = false
  }
}

const toggleContext = async (model: string, enabled: boolean) => {
  const pricing = pricingConfig.value?.models[model]
  if (!pricing) return
  togglingContext.value = model
  errorMessage.value = ''
  try {
    await api.setBaseRateOnly(model, !enabled)
    pricing.baseRateOnly = !enabled
  } catch (error) {
    errorMessage.value = error instanceof Error ? error.message : t('pricing.saveFailed')
  } finally {
    togglingContext.value = null
  }
}

const confirmDeleteModel = (model: string) => {
  deletingModel.value = model
  showDeleteModelDialog.value = true
}

const deleteModelPricing = async () => {
  if (!deletingModel.value) return

  deletingPricingModel.value = true
  try {
    await api.deleteModelPricing(deletingModel.value)
    await loadPricing()
    showDeleteModelDialog.value = false
    deletingModel.value = null
  } catch (error) {
    console.error('Failed to delete model pricing:', error)
  } finally {
    deletingPricingModel.value = false
  }
}

const confirmResetPricing = () => {
  showResetPricingDialog.value = true
}

const resetPricing = async () => {
  resettingPricing.value = true
  try {
    const result = await api.resetPricingToDefault()
    pricingConfig.value = result.config
    showResetPricingDialog.value = false
  } catch (error) {
    console.error('Failed to reset pricing:', error)
  } finally {
    resettingPricing.value = false
  }
}

const formatCachePrice = (price: number | null | undefined): string => {
  if (price === null || price === undefined) {
    return '-'
  }
  return `$${price}`
}
</script>

<style scoped>
.pricing-title {
  min-width: 0;
  white-space: normal;
}

.settings-card {
  border: 2px solid rgb(var(--v-theme-on-surface));
  box-shadow: 6px 6px 0 0 rgb(var(--v-theme-on-surface));
  border-radius: 0 !important;
}

.v-theme--dark .settings-card {
  border-color: rgba(255, 255, 255, 0.7);
  box-shadow: 6px 6px 0 0 rgba(255, 255, 255, 0.7);
}

/* Pricing table styles */
.pricing-table {
  border: 1px solid rgba(var(--v-theme-on-surface), 0.1);
  border-radius: 0 !important;
}

.pricing-table th {
  background: rgba(var(--v-theme-on-surface), 0.05) !important;
  font-weight: 600 !important;
  font-size: 0.8rem !important;
  padding: 8px 12px !important;
  white-space: nowrap;
}

.pricing-table td {
  padding: 6px 12px !important;
}

.pricing-actions {
  white-space: nowrap;
}

.export-switch :deep(.v-selection-control) {
  min-height: 0;
}

.pricing-table tbody tr:hover {
  background: rgba(var(--v-theme-primary), 0.05);
}
</style>

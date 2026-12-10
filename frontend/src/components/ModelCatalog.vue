<template>
  <div class="model-catalog d-flex flex-column ga-4">
    <v-card variant="outlined" class="pa-4">
      <div class="d-flex align-center justify-space-between flex-wrap ga-3">
        <div class="d-flex align-center ga-3">
          <v-avatar color="primary" variant="tonal" size="42">
            <v-icon>mdi-tag-text-outline</v-icon>
          </v-avatar>
          <div>
            <div class="text-h6 font-weight-semibold">{{ t('modelCatalog.title') }}</div>
            <div class="text-caption text-medium-emphasis">{{ t('modelCatalog.subtitle') }}</div>
          </div>
        </div>
        <div class="d-flex align-center ga-3 flex-wrap catalog-controls">
          <v-text-field
            v-model="search"
            :label="t('modelCatalog.search')"
            prepend-inner-icon="mdi-magnify"
            density="compact"
            variant="outlined"
            hide-details
            clearable
            class="catalog-search"
          />
          <v-switch
            v-model="exportedOnly"
            :label="t('modelCatalog.exportedOnly')"
            color="primary"
            density="compact"
            hide-details
            inset
          />
        </div>
      </div>
    </v-card>

    <v-card variant="outlined">
      <v-card-text class="pa-0">
        <div v-if="loading" class="d-flex justify-center pa-8">
          <v-progress-circular indeterminate size="28" />
        </div>

        <v-alert v-else-if="loadError" type="error" variant="tonal" density="compact" class="ma-4">
          <div class="d-flex align-center justify-space-between flex-wrap ga-2">
            <span>{{ t('modelCatalog.loadFailed') }}</span>
            <v-btn size="small" variant="text" @click="loadCatalog">{{ t('modelCatalog.retry') }}</v-btn>
          </div>
        </v-alert>

        <template v-else>
          <v-table density="compact" class="catalog-table">
            <thead>
              <tr>
                <th>{{ t('modelCatalog.modelName') }}</th>
                <th class="text-end">{{ t('modelCatalog.inputPrice') }}</th>
                <th class="text-end">{{ t('modelCatalog.outputPrice') }}</th>
                <th class="text-end">{{ t('modelCatalog.cacheCreationPrice') }}</th>
                <th class="text-end">{{ t('modelCatalog.cacheReadPrice') }}</th>
                <th class="text-center">{{ t('modelCatalog.published') }}</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="model in visibleModels" :key="model.id">
                <td>
                  <div class="text-caption font-weight-medium">{{ model.id }}</div>
                  <div v-if="model.description" class="text-caption text-medium-emphasis">
                    {{ model.description }}
                  </div>
                  <PriorityPricingDetails :pricing="model.priority" :base-rate-only="model.baseRateOnly" />
                  <PriorityPricingDetails v-if="model.ultrafast" ultrafast :pricing="model.ultrafast" :base-rate-only="model.baseRateOnly" />
                  <ContextPricingDetails
                    v-if="model.longContextTiers?.length"
                    :tiers="model.longContextTiers"
                    :base-rate-only="model.baseRateOnly"
                  />
                </td>
                <td class="text-end text-caption">{{ formatPrice(model.inputPrice) }}</td>
                <td class="text-end text-caption">{{ formatPrice(model.outputPrice) }}</td>
                <td class="text-end text-caption">
                  <span :title="model.cacheCreationDerived ? t('modelCatalog.derivedHint') : undefined">
                    {{ formatPrice(model.effectiveCacheCreationPrice) }}
                    <span v-if="model.cacheCreationDerived" class="text-medium-emphasis">
                      ({{ t('modelCatalog.derivedMarker') }})
                    </span>
                  </span>
                </td>
                <td class="text-end text-caption">
                  <span :title="model.cacheReadDerived ? t('modelCatalog.derivedHint') : undefined">
                    {{ formatPrice(model.effectiveCacheReadPrice) }}
                    <span v-if="model.cacheReadDerived" class="text-medium-emphasis">
                      ({{ t('modelCatalog.derivedMarker') }})
                    </span>
                  </span>
                </td>
                <td class="text-center">
                  <v-icon size="16" :color="model.exportedToModelsAPI ? 'success' : 'grey'">
                    {{ model.exportedToModelsAPI ? 'mdi-check-circle' : 'mdi-close-circle' }}
                  </v-icon>
                </td>
              </tr>
              <tr v-if="visibleModels.length === 0">
                <td colspan="6" class="text-center text-caption text-medium-emphasis pa-4">
                  {{ models.length === 0 ? t('modelCatalog.empty') : t('modelCatalog.emptyFiltered') }}
                </td>
              </tr>
            </tbody>
          </v-table>

          <div class="d-flex flex-column ga-1 pa-4 text-caption text-medium-emphasis">
            <div>{{ t('modelCatalog.modelCount', { shown: visibleModels.length, total: models.length }) }}</div>
            <div>{{ t('modelCatalog.prefixNote') }}</div>
            <div>{{ t('modelCatalog.multiplierNote') }}</div>
          </div>
        </template>
      </v-card-text>
    </v-card>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type ModelCatalogEntry } from '../services/api'
import ContextPricingDetails from './ContextPricingDetails.vue'
import PriorityPricingDetails from './PriorityPricingDetails.vue'

const { t } = useI18n()

const models = ref<ModelCatalogEntry[]>([])
const loading = ref(false)
const loadError = ref(false)
const search = ref('')
const exportedOnly = ref(true)

const loadCatalog = async () => {
  loading.value = true
  loadError.value = false
  try {
    const catalog = await api.getModelCatalog()
    models.value = catalog.models
  } catch (error) {
    console.error('Failed to load model catalog:', error)
    loadError.value = true
  } finally {
    loading.value = false
  }
}

const visibleModels = computed(() => {
  const term = (search.value || '').trim().toLowerCase()
  return models.value.filter(model => {
    if (exportedOnly.value && !model.exportedToModelsAPI) return false
    if (!term) return true
    return model.id.toLowerCase().includes(term) || (model.description || '').toLowerCase().includes(term)
  })
})

// Prices are credits, not a currency amount — 1 credit is worth $1, and "$" is
// how the credit ledger already writes a per-request debit. Intl's currency style
// is therefore wrong twice over: it names a currency the system does not bill in,
// and given the USD code it renders "US$" outside en-US. A fixed en-US decimal
// format keeps the separator consistent with the English-only UI.
const priceFormatter = new Intl.NumberFormat('en-US', {
  minimumFractionDigits: 2,
  maximumFractionDigits: 4
})

const formatPrice = (price: number): string => `$${priceFormatter.format(price)}`

onMounted(loadCatalog)
</script>

<style scoped>
.catalog-search {
  min-width: 220px;
}

.catalog-table th {
  background: rgba(var(--v-theme-on-surface), 0.05) !important;
  font-weight: 600 !important;
  font-size: 0.8rem !important;
  white-space: nowrap;
}

.catalog-table td {
  padding: 6px 12px !important;
}

.catalog-table tbody tr:hover {
  background: rgba(var(--v-theme-primary), 0.05);
}
</style>

<template>
  <PageHeader :title="t('next.models')">
    <a class="link-button" href="#settings/prices">{{ t('nextModels.edit') }}</a>
  </PageHeader>
  <p class="hint">{{ t('modelCatalog.subtitle') }}. {{ t('modelCatalog.multiplierNote') }}</p>
  <div class="tools">
    <label class="search-field">
      <v-icon size="16">mdi-magnify</v-icon>
      <input
        v-model="search"
        type="search"
        :placeholder="t('modelCatalog.search')"
        :aria-label="t('modelCatalog.search')"
      />
    </label>
    <ToggleSwitch v-model="publishedOnly" :label="t('nextModels.publishedOnly')" />
    <span class="shown">{{ t('modelCatalog.modelCount', { shown: shown.length, total: models.length }) }}</span>
  </div>
  <p v-if="error" class="problem">
    {{ error }} <button type="button" class="link-button" @click="load">{{ t('modelCatalog.retry') }}</button>
  </p>
  <div class="box table-box">
    <table>
      <thead>
        <tr>
          <th>{{ t('modelCatalog.modelName') }}</th>
          <th class="right">{{ t('modelCatalog.inputPrice') }}</th>
          <th class="right">{{ t('modelCatalog.outputPrice') }}</th>
          <th class="right">{{ t('nextLogs.cacheWrite') }}</th>
          <th class="right">{{ t('nextLogs.cacheRead') }}</th>
          <th>{{ t('modelCatalog.published') }}</th>
        </tr>
      </thead>
      <tbody>
        <tr v-for="model in shown" :key="model.id">
          <td class="name">
            <b>{{ model.id }}</b>
            <small v-if="model.description">{{ model.description }}</small>
            <PriorityPricingDetails :pricing="model.priority" :base-rate-only="model.baseRateOnly" />
            <PriorityPricingDetails
              v-if="model.ultrafast"
              ultrafast
              :pricing="model.ultrafast"
              :base-rate-only="model.baseRateOnly"
            />
            <ContextPricingDetails
              v-if="model.longContextTiers?.length"
              :tiers="model.longContextTiers"
              :base-rate-only="model.baseRateOnly"
            />
          </td>
          <td class="right">{{ priceText(model.inputPrice) }}</td>
          <td class="right">{{ priceText(model.outputPrice) }}</td>
          <td class="right">
            {{ priceText(model.effectiveCacheCreationPrice)
            }}<small v-if="model.cacheCreationDerived">{{ t('nextModels.derived') }}</small>
          </td>
          <td class="right">
            {{ priceText(model.effectiveCacheReadPrice)
            }}<small v-if="model.cacheReadDerived">{{ t('nextModels.derived') }}</small>
          </td>
          <td>{{ t(model.exportedToModelsAPI ? 'common.yes' : 'common.no') }}</td>
        </tr>
        <tr v-if="!shown.length">
          <td colspan="6" class="empty">{{ emptyText }}</td>
        </tr>
      </tbody>
    </table>
  </div>
  <p class="hint">{{ t('modelCatalog.prefixNote') }}</p>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import ContextPricingDetails from '../components/ContextPricingDetails.vue'
import PriorityPricingDetails from '../components/PriorityPricingDetails.vue'
import { api, type ModelCatalogEntry } from '../services/api'
import ToggleSwitch from './form/ToggleSwitch.vue'
import PageHeader from './PageHeader.vue'
import { errorText } from './useAction'

const { t } = useI18n()

const models = ref<ModelCatalogEntry[]>([])
const isLoaded = ref(false)
const error = ref('')
const load = async () => {
  try {
    models.value = (await api.getModelCatalog()).models
    isLoaded.value = true
    error.value = ''
  } catch (e) {
    error.value = errorText(e)
  }
}
onMounted(load)

const search = ref('')
const publishedOnly = ref(true)
const shown = computed(() => {
  const words = search.value.trim().toLowerCase()
  return models.value.filter(
    ({ id, description, exportedToModelsAPI }) =>
      (exportedToModelsAPI || !publishedOnly.value) &&
      [id, description].some(text => text?.toLowerCase().includes(words))
  )
})
const emptyText = computed(() => {
  if (!isLoaded.value) return t(error.value ? 'modelCatalog.loadFailed' : 'common.loading')
  return t(models.value.length ? 'modelCatalog.emptyFiltered' : 'modelCatalog.empty')
})

const priceFormat = new Intl.NumberFormat('en', { minimumFractionDigits: 2, maximumFractionDigits: 4 })
const priceText = (price: number) => `$${priceFormat.format(price)}`
</script>

<style scoped>
.hint {
  max-width: 90ch;
  margin: 0 0 12px;
  color: var(--soft);
}

.box + .hint {
  margin-top: 10px;
}

.tools {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px 16px;
  margin-bottom: 10px;
}

.shown {
  margin-left: auto;
  color: var(--soft);
}

.name {
  min-width: 200px;
  overflow-wrap: anywhere;
}

/* The details are shared with the classic UI. */
.name :deep(details) {
  font-family: var(--ui) !important;
}

td.right small {
  font-family: var(--ui);
}
</style>

<template>
  <template v-if="draft">
    <div class="box fields">
      <FormField :label="t('nextSettings.prices.charge')" :hint="t('nextSettings.prices.chargeHint')">
        <fieldset class="choices" :disabled="isBusy">
          <label v-for="byRequest in [true, false]" :key="String(byRequest)">
            <input
              type="radio"
              :name="chargeId"
              :checked="byRequest === !!draft.config.priceByRequestModel"
              @change="chargeBy(byRequest)"
            />
            {{ t(byRequest ? 'nextSettings.prices.requested' : 'nextSettings.prices.answered') }}
          </label>
        </fieldset>
      </FormField>
      <FormField :label="t('nextSettings.prices.visibility')" :hint="t('nextSettings.prices.visibilityHint')">
        <ToggleSwitch
          :model-value="draft.showsAnsweringModel"
          :label="t('nextSettings.prices.visibilityOn')"
          :disabled="isBusy"
          @update:model-value="show"
        />
      </FormField>
    </div>

    <div class="tools">
      <label class="search-field">
        <v-icon size="16">mdi-magnify</v-icon>
        <input
          v-model="search"
          type="search"
          :placeholder="t('nextSettings.prices.search', { count: Object.keys(draft.config.models).length })"
          :aria-label="t('nextSettings.prices.searchLabel')"
        />
      </label>
      <button type="button" class="button" :disabled="isBusy" @click="asksUpdate = true">
        {{ t('nextSettings.prices.update') }}
      </button>
      <button type="button" class="button" :disabled="isBusy" @click="edit(null)">
        <v-icon size="16">mdi-plus</v-icon>{{ t('nextSettings.prices.add') }}
      </button>
    </div>
    <div class="box table-box">
      <table>
        <thead>
          <tr>
            <th>{{ t('nextSettings.prices.model') }}</th>
            <th v-for="rate in RATES" :key="rate" class="right">{{ t(`nextSettings.prices.rates.${rate}`) }}</th>
            <th>{{ t('nextSettings.prices.longContext') }}</th>
            <th>{{ t('nextSettings.prices.listed') }}</th>
            <th />
          </tr>
        </thead>
        <tbody>
          <tr v-for="[model, price] in shown" :key="model">
            <td>
              <button type="button" class="model" @click="edit(model)">{{ model }}</button>
              <small v-if="aboutOf(price)">{{ aboutOf(price) }}</small>
            </td>
            <td class="right">${{ price.inputPrice }}</td>
            <td class="right">${{ price.outputPrice }}</td>
            <td
              v-for="{ rate, amount, isDerived } in cachePrices(price)"
              :key="rate"
              class="right"
              :class="{ derived: isDerived }"
              :title="isDerived ? t('nextSettings.prices.derived') : undefined"
            >
              ${{ amount }}
            </td>
            <td>
              <ToggleSwitch
                v-if="hasLongContext(price)"
                :model-value="!price.baseRateOnly"
                hide-label
                :label="t('nextSettings.prices.longContextOf', { model })"
                :title="t('nextSettings.prices.longContextHint')"
                :disabled="isBusy"
                @update:model-value="on => change(() => api.setBaseRateOnly(model, !on))"
              />
            </td>
            <td>
              <ToggleSwitch
                :model-value="price.exportToModels !== false"
                hide-label
                :label="t('nextSettings.prices.listedOf', { model })"
                :disabled="isBusy"
                @update:model-value="on => change(() => api.setModelPricing(model, { ...price, exportToModels: on }))"
              />
            </td>
            <td class="buttons">
              <button
                v-for="{ name, icon, act } in ACTIONS"
                :key="name"
                type="button"
                class="icon-button"
                :disabled="isBusy"
                :title="t(`nextSettings.prices.${name}`)"
                :aria-label="t(`nextSettings.prices.${name}Of`, { model })"
                @click="act(model)"
              >
                <v-icon size="18">{{ icon }}</v-icon>
              </button>
            </td>
          </tr>
          <tr v-if="!shown.length">
            <td colspan="8" class="empty">{{ t('nextSettings.prices.none') }}</td>
          </tr>
        </tbody>
      </table>
    </div>
    <div class="actions">
      <div v-if="pages > 1" class="pages">
        <button
          type="button"
          class="icon-button"
          :disabled="page === 1"
          :aria-label="t('nextSettings.prices.previous')"
          @click="page--"
        >
          <v-icon size="18">mdi-chevron-left</v-icon>
        </button>
        {{ t('nextSettings.prices.page', { page, pages }) }}
        <button
          type="button"
          class="icon-button"
          :disabled="page === pages"
          :aria-label="t('nextSettings.prices.next')"
          @click="page++"
        >
          <v-icon size="18">mdi-chevron-right</v-icon>
        </button>
      </div>
      <span v-if="draft.config.refreshedAt" class="unit">
        {{ t('nextSettings.prices.updated', { time: dateTime(draft.config.refreshedAt) }) }}
      </span>
      <ResetButton
        :text="t('nextSettings.prices.resetText')"
        :run="run"
        :reset="
          async () => {
            await api.resetPricingToDefault()
            await reload()
          }
        "
      />
    </div>

    <PricePanel
      :open="isEditing"
      :model="edited"
      :copied="copied"
      :models="draft.config.models"
      :busy="isBusy"
      @close="isEditing = false"
      @save="save"
    />
    <ConfirmDialog
      v-model="asksUpdate"
      :title="t('nextSettings.prices.updateTitle')"
      :text="t('nextSettings.prices.updateText')"
      :action="t('nextSettings.prices.updateAction')"
      @confirm="update"
    />
    <ConfirmDialog
      :model-value="deleted !== null"
      :title="t('nextSettings.prices.deleteTitle', { model: deleted })"
      :text="t('nextSettings.prices.deleteText')"
      :action="t('nextSettings.prices.delete')"
      danger
      @update:model-value="deleted = null"
      @confirm="remove"
    />
  </template>
</template>

<script setup lang="ts">
import { computed, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type ModelPricing, type PricingConfig } from '../../services/api'
import ConfirmDialog from '../ConfirmDialog.vue'
import FormField from '../form/FormField.vue'
import ToggleSwitch from '../form/ToggleSwitch.vue'
import { dateTime } from '../time'
import { RATES, cachePrice, hasLongContext } from './priceForm'
import PricePanel from './PricePanel.vue'
import ResetButton from './ResetButton.vue'
import { useSettings } from './useSettings'

const ROWS = 25

const { t } = useI18n()
const chargeId = useId()

// Every change here is saved at once, so the draft never differs from what is stored.
const { draft, isBusy, reload, run } = useSettings<{ config: PricingConfig; showsAnsweringModel: boolean }>('prices', {
  load: async () => {
    const [config, debug] = await Promise.all([api.getPricing(), api.getDebugLogConfig()])
    return { config: { ...config, models: config.models ?? {} }, showsAnsweringModel: !!debug.showResponseModelToUsers }
  }
})

const change = async (action: () => Promise<unknown>, done = t('nextSettings.prices.saved')) => {
  const isDone = await run(async () => {
    await action()
    return done
  })
  await reload() // also after an error, so that the switches show what is stored
  return isDone
}
const chargeBy = (byRequest: boolean) => change(() => api.setPricingModelPolicy(byRequest))
const show = (on: boolean) => change(() => api.updateDebugLogConfig({ showResponseModelToUsers: on }))

const search = ref('')
const page = ref(1)
const found = computed(() => {
  const words = search.value.trim().toLowerCase()
  return Object.entries(draft.value?.config.models ?? {})
    .filter(([model, { description }]) => `${model} ${description ?? ''}`.toLowerCase().includes(words))
    .sort(([a], [b]) => a.localeCompare(b))
})
const pages = computed(() => Math.max(1, Math.ceil(found.value.length / ROWS)))
const shown = computed(() => found.value.slice((page.value - 1) * ROWS, page.value * ROWS))
watch(search, () => (page.value = 1))
watch(pages, last => (page.value = Math.min(page.value, last)))

const cachePrices = (price: ModelPricing) =>
  (['cacheCreationPrice', 'cacheReadPrice'] as const).map(rate => ({ rate, ...cachePrice(price, rate) }))
const aboutOf = ({ description, priority, ultrafast }: ModelPricing) =>
  [description, priority && t('nextSettings.prices.hasFast'), ultrafast && t('nextSettings.prices.hasUltrafast')]
    .filter(Boolean)
    .join(' · ')

const isEditing = ref(false)
const edited = ref<string | null>(null)
const copied = ref<string | null>(null)
const edit = (model: string | null, from: string | null = null) => {
  edited.value = model
  copied.value = from
  isEditing.value = true
}
const save = async (name: string, price: ModelPricing) => {
  if (await change(() => api.setModelPricing(name, price))) isEditing.value = false
}

const deleted = ref<string | null>(null)
const remove = async () => {
  const model = deleted.value!
  deleted.value = null
  await change(() => api.deleteModelPricing(model), t('nextSettings.prices.deleteDone', { model }))
}
const ACTIONS = [
  { name: 'edit', icon: 'mdi-pencil-outline', act: (model: string) => edit(model) },
  { name: 'copy', icon: 'mdi-content-copy', act: (model: string) => edit(null, model) },
  { name: 'delete', icon: 'mdi-delete-outline', act: (model: string) => (deleted.value = model) }
]

const asksUpdate = ref(false)
const update = async () => {
  asksUpdate.value = false
  await run(async () => {
    const { added, updated } = await api.refreshPricing()
    return t('nextSettings.prices.updateDone', { added, updated })
  })
  await reload()
}
</script>

<style scoped src="./settings.css"></style>
<style scoped>
.choices {
  display: grid;
  gap: 8px;
  padding: 5px 0;
  border: 0;
}

.choices label {
  display: flex;
  align-items: center;
  gap: 10px;
  cursor: pointer;
}

.choices input {
  width: 16px;
  height: 16px;
  margin: 0;
  appearance: auto;
  accent-color: var(--brand);
}

.tools {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin: 18px 0 10px;
}

.search-field {
  margin-right: auto;
}

td {
  white-space: nowrap;
}

.model {
  font: 13px var(--mono);
}

.model:hover {
  text-decoration: underline;
}

small {
  display: block;
  color: var(--soft);
  font-size: 12px;
}

.derived {
  color: var(--faint);
}

.buttons {
  text-align: right;
}

.buttons .icon-button {
  vertical-align: middle;
}

.empty,
.pages {
  color: var(--soft);
}

.pages {
  display: flex;
  align-items: center;
  gap: 4px;
}

.unit {
  font-size: 13px;
}
</style>

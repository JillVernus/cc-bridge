<template>
  <FormField wide :label="t('nextChannels.renames')" :hint="t('nextChannels.renamesHint')">
    <div v-for="(row, index) in renames" :key="index" class="rename">
      <SuggestInput
        v-model="row.from"
        :suggestions="editor.knownModels.value"
        :aria-label="t('nextChannels.requested')"
        :placeholder="t('nextChannels.requested')"
      />
      <v-icon size="16">mdi-arrow-right</v-icon>
      <SuggestInput
        v-model="row.to"
        :suggestions="upstreamModels"
        :aria-label="t('nextChannels.sentAs')"
        :placeholder="t('nextChannels.sentAs')"
      />
      <select
        class="select"
        :value="effortOf(row.to)"
        :disabled="!row.to.trim()"
        :aria-label="t('nextChannels.effort')"
        :title="t('nextChannels.effort')"
        @change="row.to = withSuffix(row.to, ($event.target as HTMLSelectElement).value)"
      >
        <option value="">{{ t('nextChannels.anyEffort') }}</option>
        <option v-for="level in THINKING_SUFFIX_LEVELS" :key="level" :value="level">{{ level }}</option>
      </select>
      <button
        type="button"
        class="icon-button"
        :aria-label="t('nextForm.remove', { name: row.from })"
        @click="renames.splice(index, 1)"
      >
        <v-icon size="18">mdi-close</v-icon>
      </button>
    </div>
    <div class="buttons">
      <button type="button" class="link-button" @click="renames.push({ from: '', to: '' })">
        <v-icon size="16">mdi-plus</v-icon>{{ t('nextChannels.addRename') }}
      </button>
      <button
        v-if="editor.isEditing.value"
        type="button"
        class="link-button"
        :disabled="mapping.isFetching"
        @click="mapping.fetchUpstreamModels"
      >
        <v-icon size="16">mdi-refresh</v-icon>{{ t('nextChannels.fetchModels') }}
      </button>
    </div>
    <p v-if="mapping.fetchError" class="problem">{{ mapping.fetchError }}</p>
    <template v-else-if="upstreamModels.length">
      <p class="unit">{{ t('nextChannels.fetched', { count: upstreamModels.length }) }}</p>
      <ul class="upstream-models">
        <li v-for="model in upstreamModels" :key="model">{{ model }}</li>
      </ul>
    </template>
  </FormField>

  <FormField wide :label="t('nextChannels.prices')" :hint="t('nextChannels.pricesHint')">
    <div v-if="prices.length" class="scroll">
      <table>
        <thead>
          <tr>
            <th>{{ t('nextChannels.model') }}</th>
            <th v-for="kind in PRICE_KINDS" :key="kind">{{ t(`nextChannels.priceKinds.${kind}`) }}</th>
            <th />
          </tr>
        </thead>
        <tbody>
          <tr v-for="(row, index) in prices" :key="index">
            <td>
              <span v-if="row.model === ALL_MODELS">{{ t('nextChannels.allModels') }}</span>
              <SuggestInput
                v-else
                v-model="row.model"
                :suggestions="editor.knownModels.value"
                :aria-label="t('nextChannels.model')"
              />
            </td>
            <td v-for="kind in PRICE_KINDS" :key="kind">
              <input
                v-model.number="row[kind]"
                class="input number"
                type="number"
                min="0"
                step="any"
                placeholder="1"
                :aria-label="t(`nextChannels.priceKinds.${kind}`)"
              />
            </td>
            <td>
              <button
                type="button"
                class="icon-button"
                :aria-label="t('nextForm.remove', { name: row.model })"
                @click="prices.splice(index, 1)"
              >
                <v-icon size="18">mdi-close</v-icon>
              </button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <div class="buttons">
      <button v-if="!hasAllModels" type="button" class="link-button" @click="prices.unshift({ model: ALL_MODELS })">
        <v-icon size="16">mdi-plus</v-icon>{{ t('nextChannels.addAllModels') }}
      </button>
      <button type="button" class="link-button" @click="prices.push({ model: '' })">
        <v-icon size="16">mdi-plus</v-icon>{{ t('nextChannels.addModel') }}
      </button>
    </div>
  </FormField>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { ChannelPool } from '../../services/api'
import {
  isKnownSuffix,
  normalizeSuffix,
  splitModelSuffix,
  THINKING_SUFFIX_LEVELS,
  withSuffix
} from '../../utils/modelSuffix'
import FormField from '../form/FormField.vue'
import SuggestInput from '../form/SuggestInput.vue'
import { ALL_MODELS, PRICE_KINDS, type ChannelEditor } from './useChannelEditor'

const props = defineProps<{ editor: ChannelEditor; pool: ChannelPool }>()

const { t } = useI18n()
const { mapping, renames, prices } = props.editor

const upstreamModels = computed(() => mapping.upstreamModels.map(({ value }) => value))
const effortOf = (model: string) => {
  const { suffix } = splitModelSuffix(model)
  return isKnownSuffix(suffix) ? normalizeSuffix(suffix) : ''
}
const hasAllModels = computed(() => prices.value.some(({ model }) => model === ALL_MODELS))
</script>

<style scoped>
.rename {
  display: grid;
  grid-template-columns: minmax(0, 1fr) 16px minmax(0, 1fr) 110px 32px;
  align-items: center;
  gap: 6px;
  width: 100%;
}

.rename .v-icon {
  color: var(--faint);
}

.buttons {
  display: flex;
  flex-wrap: wrap;
  gap: 4px 20px;
  width: 100%;
}

.upstream-models {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(220px, 100%), 1fr));
  gap: 4px 20px;
  width: 100%;
  max-height: 200px;
  margin: 0;
  padding: 10px 12px;
  overflow-y: auto;
  border: 1px solid var(--line);
  border-radius: 3px;
  font: 13px var(--mono);
  list-style: none;
}

.upstream-models li {
  overflow-wrap: anywhere;
}

.scroll {
  width: 100%;
  overflow-x: auto;
}

table {
  width: 100%;
  border-collapse: collapse;
}

th {
  padding: 0 8px 4px 0;
  color: var(--soft);
  font-size: 12.5px;
  font-weight: 400;
  text-align: right;
  white-space: nowrap;
}

th:first-child {
  text-align: left;
}

td {
  padding: 3px 8px 3px 0;
  text-align: right;
}

td:first-child {
  min-width: 160px;
  text-align: left;
}

td:last-child {
  width: 32px;
  padding-right: 0;
}

@media (max-width: 760px) {
  .rename {
    grid-template-columns: minmax(0, 1fr) 40px;
    padding-bottom: 10px;
    border-bottom: 1px solid var(--line);
  }

  .rename > .v-icon {
    display: none;
  }

  .rename .icon-button {
    grid-row: 1;
    grid-column: 2;
  }

  .rename .select {
    grid-column: 1;
  }
}
</style>

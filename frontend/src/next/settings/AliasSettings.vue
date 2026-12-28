<template>
  <template v-if="draft">
    <div class="tools">
      <SegmentedButtons
        v-model="list"
        :label="t('nextSettings.aliases.endpoint')"
        :options="
          LISTS.map(value => ({ value, label: t(`nextSettings.aliases.${value}`), count: draft![value].length }))
        "
      />
      <button type="button" class="button" @click="add">
        <v-icon size="16">mdi-plus</v-icon>{{ t('nextSettings.aliases.add') }}
      </button>
    </div>
    <div class="box table-box">
      <table>
        <thead>
          <tr>
            <th>{{ t('nextSettings.aliases.model') }}</th>
            <th>{{ t('nextSettings.aliases.description') }}</th>
            <th />
          </tr>
        </thead>
        <tbody>
          <tr v-for="(row, index) in draft[list]" :key="index">
            <td>
              <input
                v-model="row.value"
                class="input mono"
                :aria-label="t('nextSettings.aliases.model')"
                spellcheck="false"
              />
            </td>
            <td>
              <input v-model="row.description" class="input" :aria-label="t('nextSettings.aliases.description')" />
            </td>
            <td class="right">
              <button
                type="button"
                class="icon-button"
                :title="t('common.delete')"
                :aria-label="t('nextForm.remove', { name: row.value })"
                @click="draft[list].splice(index, 1)"
              >
                <v-icon size="18">mdi-delete-outline</v-icon>
              </button>
            </td>
          </tr>
          <tr v-if="!draft[list].length">
            <td colspan="3" class="empty">{{ t('nextSettings.aliases.none') }}</td>
          </tr>
        </tbody>
      </table>
    </div>
    <div class="actions">
      <ResetButton
        :text="t('nextSettings.aliases.resetText')"
        :run="run"
        :reset="async () => keep(toDraft((await api.resetModelAliasesToDefault()).config))"
      />
    </div>
  </template>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type AliasesConfig } from '../../services/api'
import SegmentedButtons from '../SegmentedButtons.vue'
import ResetButton from './ResetButton.vue'
import { useSettings } from './useSettings'

const LISTS = ['responsesModels', 'messagesModels', 'geminiModels'] as const
type ListName = (typeof LISTS)[number]
type AliasDraft = Record<ListName, { value: string; description: string }[]>

const { t } = useI18n()
const list = ref<ListName>('responsesModels')

const eachList = <T,>(rows: (name: ListName) => T[]) =>
  Object.fromEntries(LISTS.map(name => [name, rows(name)])) as Record<ListName, T[]>
const toDraft = (config: AliasesConfig): AliasDraft =>
  eachList(name => (config[name] ?? []).map(({ value, description }) => ({ value, description: description ?? '' })))
const toConfig = (draft: AliasDraft): AliasesConfig =>
  eachList(name =>
    draft[name]
      .map(({ value, description }) => ({ value: value.trim(), description: description.trim() || undefined }))
      .filter(({ value, description }) => value || description)
  )

const { draft, keep, run } = useSettings<AliasDraft>('aliases', {
  load: async () => toDraft(await api.getModelAliases()),
  save: async value => toDraft((await api.updateModelAliases(toConfig(value))).config),
  problem: value =>
    LISTS.map(name => toConfig(value)[name]).some(rows => rows.some(row => !row.value))
      ? t('nextSettings.aliases.noName')
      : ''
})

const add = () => {
  draft.value![list.value].unshift({ value: '', description: '' })
}
</script>

<style scoped src="./settings.css"></style>
<style scoped>
.tools {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  gap: 8px;
  margin-bottom: 10px;
}

td .input {
  min-width: 200px;
  max-width: none;
}

td:last-child {
  width: 52px;
}

.empty {
  color: var(--soft);
}
</style>

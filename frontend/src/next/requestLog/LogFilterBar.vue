<template>
  <div class="filters">
    <label class="search">
      <v-icon size="18">mdi-magnify</v-icon>
      <input
        v-model="search"
        type="search"
        :placeholder="t('nextLogs.searchHint')"
        :aria-label="t('nextLogs.search')"
        @keydown.enter="applySearch"
      />
    </label>
    <select
      class="select"
      :value="requests.filters.channel ?? ''"
      :aria-label="t('requestLog.channel')"
      @change="requests.setFilters({ channel: chosen($event) })"
    >
      <option value="">{{ t('nextLogs.allChannels') }}</option>
      <option
        v-for="channel in withChosen(requests.channels, requests.filters.channel)"
        :key="channel"
        :value="channel"
      >
        {{ groupName('provider', channel, names) }}
      </option>
    </select>
    <select
      class="select"
      :value="requests.filters.model ?? ''"
      :aria-label="t('requestLog.model')"
      @change="requests.setFilters({ model: chosen($event) })"
    >
      <option value="">{{ t('nextLogs.allModels') }}</option>
      <option v-for="model in withChosen(models, requests.filters.model)" :key="model" :value="model">
        {{ model }}
      </option>
    </select>
    <SegmentedButtons
      class="views"
      :model-value="requests.filters.view ?? 'all'"
      :label="t('nextLogs.show')"
      :options="views"
      @update:model-value="requests.setFilters({ view: $event })"
    />
    <span class="space" />
    <slot />
    <v-menu :close-on-content-click="false" location="bottom end">
      <template v-slot:activator="{ props: menu }">
        <button v-bind="menu" type="button" class="button columns" :title="t('nextLogs.columnMenu')">
          <v-icon size="18">mdi-view-column-outline</v-icon>
          <span>{{ t('nextLogs.columnMenu') }}</span>
        </button>
      </template>
      <div class="column-menu">
        <label v-for="choice in columnChoices" :key="choice.id">
          <input type="checkbox" :checked="choice.shown" @change="emit('toggleColumn', choice.id)" />
          {{ t(`nextLogs.columns.${choice.id}`) }}
        </label>
      </div>
    </v-menu>
    <button
      type="button"
      class="icon-button"
      :title="t('requestLog.settings')"
      :aria-label="t('requestLog.settings')"
      @click="emit('openSettings')"
    >
      <v-icon size="18">mdi-cog-outline</v-icon>
    </button>
  </div>
</template>

<script setup lang="ts">
import { computed, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RequestLogs } from '../../composables/useRequestLogs'
import { groupName, type LogNames } from '../../utils/requestLogDisplay'
import { UNKNOWN_GROUP } from '../../utils/requestLogSummary'
import SegmentedButtons from '../SegmentedButtons.vue'
import type { LogColumnId } from './columns'

const SEARCH_DELAY_MS = 300

const props = defineProps<{
  requests: RequestLogs
  names: LogNames
  columnChoices: { id: LogColumnId; shown: boolean }[]
}>()
const emit = defineEmits<{ toggleColumn: [column: LogColumnId]; openSettings: [] }>()

const { t } = useI18n()

const search = ref(props.requests.filters.search)
let timer: ReturnType<typeof setTimeout> | undefined
const applySearch = () => {
  clearTimeout(timer)
  const text = search.value.trim()
  if (text !== props.requests.filters.search) props.requests.setFilters({ search: text })
}
watch(search, () => {
  clearTimeout(timer)
  timer = setTimeout(applySearch, SEARCH_DELAY_MS)
})
watch(
  () => props.requests.filters.search,
  applied => {
    if (applied !== search.value.trim()) search.value = applied
  }
)
onUnmounted(() => clearTimeout(timer))

const chosen = (event: Event) => (event.target as HTMLSelectElement).value || null
const models = computed(() =>
  Object.keys(props.requests.stats?.byModel ?? {})
    .filter(model => model !== UNKNOWN_GROUP && model !== 'unknown')
    .sort((a, b) => a.localeCompare(b))
)
// Another period may not have the chosen name.
const withChosen = (names: string[], name: string | null) => (!name || names.includes(name) ? names : [name, ...names])

const views = computed(() => {
  const { viewCounts } = props.requests
  return [
    { value: 'all' as const, label: t('nextLogs.all') },
    { value: 'problems' as const, label: t('nextLogs.problems'), count: viewCounts?.problems },
    { value: 'slow' as const, label: t('nextLogs.slow'), count: viewCounts?.slow }
  ]
})
</script>

<style scoped>
.filters {
  position: sticky;
  top: 0;
  z-index: 5;
  display: flex;
  align-items: center;
  gap: 8px;
  height: 54px;
  background: var(--bg);
}

.search {
  display: flex;
  flex: 0 1 220px;
  align-items: center;
  gap: 7px;
  min-width: 120px;
  height: 32px;
  padding: 0 9px;
  border: 1px solid var(--line);
  border-radius: 3px;
  background: var(--panel);
  color: var(--faint);
}

.search:focus-within {
  border-color: var(--brand);
}

.search input {
  width: 100%;
  border: 0;
  outline: 0;
  background: none;
  color: var(--text);
}

.search input::placeholder {
  color: var(--faint);
  opacity: 1;
}

.select {
  flex: 0 1 150px;
  min-width: 100px;
  max-width: 170px;
}

.space {
  flex: 1;
}

.filters :deep(.v-chip) {
  flex: none;
  height: 32px;
  margin: 0 !important;
}

.column-menu {
  min-width: 210px;
  padding: 8px;
  border: 2px solid var(--text);
  background: var(--panel);
  box-shadow: 4px 4px 0 var(--shadow);
  color: var(--text);
}

.column-menu label {
  display: flex;
  align-items: center;
  gap: 9px;
  height: 30px;
  padding: 0 6px;
  cursor: pointer;
}

.column-menu label:hover {
  background: var(--raise);
}

.column-menu input {
  accent-color: var(--brand);
}

@media (max-width: 1500px) {
  .columns {
    width: 34px;
    padding: 0;
    justify-content: center;
  }

  .columns span {
    display: none;
  }
}

@media (max-width: 1100px) {
  .filters {
    position: static;
    flex-wrap: wrap;
    height: auto;
    padding: 12px 0 10px;
  }

  .search {
    height: 40px;
  }

  .columns {
    width: 40px;
  }
}

@media (max-width: 760px) {
  .search,
  .views {
    flex: 1 0 100%;
  }

  .select {
    flex: 1 1 calc(50% - 4px);
    max-width: none;
    min-width: 0;
  }

  .filters .columns,
  .space {
    display: none;
  }
}
</style>

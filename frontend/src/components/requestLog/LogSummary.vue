<template>
  <v-card class="summary-card" density="compact">
    <div class="summary-header d-flex align-center px-2 py-1">
      <v-btn-toggle v-model="groupBy" mandatory density="compact" class="group-by-toggle">
        <v-tooltip v-for="grouping in groupings" :key="grouping.value" :text="grouping.tooltip" location="top">
          <template v-slot:activator="{ props: tooltip }">
            <v-btn v-bind="tooltip" :value="grouping.value" size="x-small">
              <v-icon size="18">{{ grouping.icon }}</v-icon>
            </v-btn>
          </template>
        </v-tooltip>
      </v-btn-toggle>
    </div>

    <component
      :is="isMobile ? LogSummaryCards : LogSummaryTable"
      :groups="groups"
      :changed="changedGroups[groupBy]"
      v-bind="isMobile ? { nameOf } : { nameTitle }"
    >
      <template #name="{ id }">
        <v-tooltip v-if="hasFullId(id)" location="top" max-width="600">
          <template v-slot:activator="{ props: tooltip }">
            <span v-bind="tooltip" :class="{ 'clickable-id': canEditAlias }" @click.stop="editAlias(id)">
              {{ nameOf(id) }}
            </span>
          </template>
          <div v-if="groupBy === 'client'" class="id-tooltip">
            <div v-if="names.clients[id]" class="alias-tooltip-row">
              <span class="alias-label">{{ t('requestLog.alias') }}:</span> {{ names.clients[id] }}
            </div>
            <div><span class="id-label">{{ t('requestLog.clientId') }}:</span> {{ plainUserId(id) }}</div>
          </div>
          <span v-else class="id-tooltip">{{ id }}</span>
        </v-tooltip>
        <span v-else>{{ nameOf(id) }}</span>
      </template>
    </component>
  </v-card>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RequestLogStats } from '../../services/api'
import { groupName, plainUserId, type LogNames } from '../../utils/requestLogDisplay'
import { groupsOf, UNKNOWN_GROUP, type ChangedGroups, type SummaryGroupBy } from '../../utils/requestLogSummary'
import LogSummaryCards from './LogSummaryCards.vue'
import LogSummaryTable from './LogSummaryTable.vue'

const props = defineProps<{
  stats: RequestLogStats | null
  changedGroups: ChangedGroups
  names: LogNames
  isAdmin: boolean
  isMobile: boolean
}>()
const emit = defineEmits<{ editAlias: [userId: string] }>()

const { t } = useI18n()

// Only admins see channels.
const groupBy = ref<SummaryGroupBy>(props.isAdmin ? 'provider' : 'apiKey')
watch(
  () => props.isAdmin,
  isAdmin => {
    if (!isAdmin && groupBy.value === 'provider') groupBy.value = 'apiKey'
  }
)
const groupings = computed(() => [
  ...(props.isAdmin
    ? [{ value: 'provider', icon: 'mdi-cloud-outline', tooltip: t('requestLog.groupByProvider') }]
    : []),
  { value: 'model', icon: 'mdi-head-snowflake-outline', tooltip: t('requestLog.groupByModel') },
  { value: 'client', icon: 'mdi-laptop', tooltip: t('requestLog.groupByClient') },
  { value: 'session', icon: 'mdi-chat-processing-outline', tooltip: t('requestLog.groupBySession') },
  { value: 'apiKey', icon: 'mdi-key-outline', tooltip: t('requestLog.groupByApiKey') }
])

const groups = computed(() => groupsOf(props.stats, groupBy.value))
const nameTitle = computed(
  () =>
    ({
      model: t('requestLog.model'),
      provider: t('requestLog.channel'),
      client: t('requestLog.clientId'),
      session: t('requestLog.sessionId'),
      apiKey: t('requestLog.apiKey')
    })[groupBy.value]
)
const nameOf = (id: string) => groupName(groupBy.value, id, props.names)
const hasFullId = (id: string) => ['client', 'session'].includes(groupBy.value) && id && id !== UNKNOWN_GROUP

const canEditAlias = computed(() => props.isAdmin && groupBy.value === 'client')
const editAlias = (id: string) => {
  if (canEditAlias.value) emit('editAlias', id)
}
</script>

<style scoped src="./shared.css"></style>

<style scoped>
/* Summary header alignment - ensure consistent height across all panels */
.summary-header {
  height: 36px;
  min-height: 36px;
  max-height: 36px;
  border-bottom: 1px solid rgba(var(--v-theme-on-surface), 0.1);
  box-sizing: border-box;
}

/* Group by toggle styling */
.group-by-toggle {
  height: 28px;
}

/* =========================================
   Global Tooltip Theme Styles
   Note: Tooltip styles are in src/assets/style.css
   because tooltips are teleported to body.
   ========================================= */
.group-by-toggle .v-btn {
  height: 28px !important;
  min-width: 36px !important;
}
</style>

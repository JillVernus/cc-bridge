<template>
  <LogDialog v-model="shown" :title="t('requestLog.settings')" :width="500" max-height="80vh" icon="mdi-cog">
    <template v-if="columns">
      <div class="settings-section mb-4">
        <div class="text-subtitle-2 mb-2">{{ t('requestLog.columnVisibility') }}</div>
        <div class="column-visibility-grid">
          <v-checkbox
            v-for="(name, column) in columns.names"
            :key="column"
            :model-value="columns.visibility[column]"
            :label="name"
            density="compact"
            hide-details
            class="column-visibility-checkbox"
            @update:model-value="columns.toggleVisibility(column)"
          />
        </div>
        <div class="d-flex align-center ga-2 mt-2">
          <v-btn size="small" variant="tonal" @click="columns.showAll">
            <v-icon class="mr-1" size="16">mdi-eye</v-icon>
            {{ t('requestLog.showAllColumns') }}
          </v-btn>
        </div>
        <div class="text-caption text-grey mt-2">{{ t('requestLog.columnVisibilityDesc') }}</div>
      </div>

      <v-divider class="my-4" />

      <div class="settings-section mb-4">
        <div class="text-subtitle-2 mb-2 d-flex align-center">
          <v-icon size="18" class="mr-1">mdi-arrow-collapse-vertical</v-icon>
          {{ t('requestLog.columnStacking') }}
        </div>
        <div class="stacking-options">
          <div v-for="pair in columns.stackPairs" :key="pair.primary" class="stacking-row">
            <span class="text-body-2 stacking-label">{{ pair.label }}</span>
            <v-btn-toggle
              :model-value="pair.mode"
              mandatory
              density="compact"
              variant="outlined"
              divided
              class="stacking-toggle"
              @update:model-value="columns.setStackMode(pair.primary, $event)"
            >
              <v-btn value="expanded" size="x-small">{{ t('requestLog.stackExpanded') }}</v-btn>
              <v-btn value="stacked" size="x-small">{{ t('requestLog.stackStacked') }}</v-btn>
              <v-btn value="responsive" size="x-small">{{ t('requestLog.stackAuto') }}</v-btn>
            </v-btn-toggle>
          </div>
        </div>
        <div class="d-flex align-center ga-2 mt-2">
          <v-btn size="small" variant="tonal" @click="columns.resetStackModes">
            <v-icon size="16" class="mr-1">mdi-restore</v-icon>
            {{ t('requestLog.resetStacking') }}
          </v-btn>
        </div>
        <div class="text-caption text-grey mt-2">{{ t('requestLog.columnStackingDesc') }}</div>
      </div>

      <v-divider class="my-4" />

      <div class="settings-section mb-4">
        <div class="text-subtitle-2 mb-2">{{ t('requestLog.columnWidthSettings') }}</div>
        <v-btn color="primary" variant="tonal" @click="columns.resetWidths">
          <v-icon class="mr-1">mdi-table-refresh</v-icon>
          {{ t('requestLog.resetColumnWidth') }}
        </v-btn>
        <div class="text-caption text-grey mt-2">{{ t('requestLog.resetColumnWidthDesc') }}</div>
      </div>

      <v-divider class="my-4" />
    </template>

    <div class="settings-section mb-4">
      <div class="text-subtitle-2 mb-2">{{ t('requestLog.autoRefreshInterval') }}</div>
      <div class="d-flex align-center ga-3">
        <v-slider
          :model-value="pollingInterval"
          :min="1"
          :max="60"
          :step="1"
          thumb-label
          hide-details
          style="max-width: 300px"
          @update:model-value="emit('update:pollingInterval', $event)"
        />
        <span class="text-body-2" style="min-width: 60px">{{ pollingInterval }}s</span>
      </div>
      <div class="text-caption text-grey mt-2">{{ t('requestLog.autoRefreshIntervalDesc') }}</div>
    </div>

    <template v-if="isAdmin">
      <v-divider class="my-4" />

      <div class="settings-section mb-4">
        <div class="text-subtitle-2 mb-2">{{ t('requestLog.retentionCleanup') }}</div>
        <div class="d-flex align-center ga-2">
          <v-select
            v-model="retentionDays"
            :items="retentionOptions"
            item-title="label"
            item-value="value"
            density="compact"
            variant="outlined"
            hide-details
            style="max-width: 180px"
          />
          <v-btn color="warning" variant="tonal" :loading="cleaning" @click="confirmingCleanup = true">
            <v-icon class="mr-1">mdi-broom</v-icon>
            {{ t('requestLog.cleanup') }}
          </v-btn>
        </div>
        <div class="text-caption text-grey mt-2">{{ t('requestLog.retentionCleanupDesc') }}</div>
      </div>

      <v-divider class="my-4" />

      <div class="settings-section mb-4">
        <div class="text-subtitle-2 mb-2">{{ t('requestLog.userAliasManagement') }}</div>
        <div v-if="Object.keys(aliases.names).length > 0" class="alias-list mb-3">
          <div v-for="(alias, userId) in aliases.names" :key="userId" class="alias-item d-flex align-center">
            <span class="alias-name font-weight-medium">{{ alias }}</span>
            <span class="mx-2 text-grey">→</span>
            <v-tooltip location="top">
              <template v-slot:activator="{ props: tooltip }">
                <span v-bind="tooltip" class="alias-userid mono-text">{{ shortenUserId(userId) }}</span>
              </template>
              <span class="id-tooltip">{{ plainUserId(userId) }}</span>
            </v-tooltip>
            <v-spacer />
            <v-btn icon size="x-small" variant="text" @click="emit('editAlias', userId)">
              <v-icon size="16">mdi-pencil</v-icon>
            </v-btn>
            <v-btn icon size="x-small" variant="text" color="error" @click="removeAlias(userId)">
              <v-icon size="16">mdi-delete</v-icon>
            </v-btn>
          </div>
        </div>
        <div v-else class="text-caption text-grey mb-3">
          {{ t(columns ? 'requestLog.noAliases' : 'nextLogs.noAliases') }}
        </div>
        <div class="text-caption text-grey">{{ t(columns ? 'requestLog.userAliasDesc' : 'nextLogs.aliasHint') }}</div>
      </div>

      <v-divider class="my-4" />

      <div class="settings-section">
        <div class="text-subtitle-2 mb-2">{{ t('requestLog.databaseOps') }}</div>
        <v-btn color="error" variant="tonal" :loading="clearing" @click="confirmingClear = true">
          <v-icon class="mr-1">mdi-delete</v-icon>
          {{ t('requestLog.clearLogs') }}
        </v-btn>
        <div class="text-caption text-grey mt-2">{{ t('requestLog.clearLogsDesc') }}</div>
      </div>
    </template>
  </LogDialog>

  <template v-if="isAdmin">
    <LogDialog
      v-model="confirmingClear"
      :title="t('requestLog.confirmClear')"
      :width="400"
      color="error"
      confirm-color="error"
      :confirming="clearing"
      @confirm="clearLogs"
    >
      <div>{{ t('requestLog.confirmClearDesc') }}</div>
      <v-alert type="warning" variant="tonal" density="compact" class="mt-3 text-caption">
        {{ t('requestLog.confirmClearArchiveWarning') }}
      </v-alert>
    </LogDialog>

    <LogDialog
      v-model="confirmingCleanup"
      :title="t('requestLog.confirmCleanup')"
      :width="400"
      color="warning"
      confirm-color="warning"
      :confirming="cleaning"
      @confirm="cleanupLogs"
    >
      {{ t('requestLog.confirmCleanupDesc', { days: retentionDays }) }}
    </LogDialog>

    <LogDialog
      v-model="showingCleanupResult"
      :title="t('requestLog.cleanupComplete')"
      :width="400"
      icon="mdi-check-circle"
      color="success"
    >
      <div class="text-body-1">
        {{
          t('requestLog.cleanupResultDesc', { count: cleanupResult.deletedCount, days: cleanupResult.retentionDays })
        }}
      </div>
    </LogDialog>
  </template>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { LogColumns } from '../../composables/useLogColumns'
import type { UserAliases } from '../../composables/useUserAliases'
import { api } from '../../services/api'
import { plainUserId, shortenUserId } from '../../utils/requestLogDisplay'
import LogDialog from './LogDialog.vue'

const props = defineProps<{
  isAdmin: boolean
  columns?: LogColumns // the new UI has a menu for its columns
  pollingInterval: number
  aliases: UserAliases
}>()
const emit = defineEmits<{
  'update:pollingInterval': [seconds: number]
  editAlias: [userId: string]
  logsRemoved: []
}>()
const shown = defineModel<boolean>({ required: true })

const { t } = useI18n()

const removeAlias = (userId: string) =>
  props.aliases.remove(userId).catch(e => console.error('Failed to remove alias:', e))

const confirmingClear = ref(false)
const clearing = ref(false)
const clearLogs = async () => {
  clearing.value = true
  try {
    await api.clearRequestLogs()
    confirmingClear.value = false
    shown.value = false
    emit('logsRemoved')
  } catch (error) {
    console.error('Failed to clear logs:', error)
  } finally {
    clearing.value = false
  }
}

const retentionDays = ref(30)
const retentionOptions = computed(() =>
  [30, 60, 90, 180, 365].map(days => ({ label: t(`requestLog.retention${days}`), value: days }))
)
const confirmingCleanup = ref(false)
const cleaning = ref(false)
const showingCleanupResult = ref(false)
const cleanupResult = ref({ deletedCount: 0, retentionDays: 0 })
const cleanupLogs = async () => {
  cleaning.value = true
  try {
    cleanupResult.value = await api.cleanupRequestLogs(retentionDays.value)
    confirmingCleanup.value = false
    showingCleanupResult.value = true
    emit('logsRemoved')
  } catch (error) {
    console.error('Failed to cleanup logs:', error)
  } finally {
    cleaning.value = false
  }
}
</script>

<style scoped src="./shared.css"></style>

<style scoped>
/* Alias list in settings */
.alias-list {
  max-height: 200px;
  overflow-y: auto;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.1);
  border-radius: 4px;
}

.alias-item {
  padding: 8px 12px;
  border-bottom: 1px solid rgba(var(--v-theme-on-surface), 0.1);
}

.alias-item:last-child {
  border-bottom: none;
}

.alias-name {
  min-width: 80px;
  color: rgb(var(--v-theme-primary));
}

.alias-userid {
  font-size: 0.8rem;
  color: rgba(var(--v-theme-on-surface), 0.7);
}

/* Column visibility grid */
.column-visibility-grid {
  display: grid;
  grid-template-columns: repeat(2, 1fr);
  gap: 0;
}

.column-visibility-checkbox {
  margin: 0;
}

.column-visibility-checkbox :deep(.v-label) {
  font-size: 0.875rem;
}

/* Settings stacking rows */
.stacking-options {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.stacking-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 4px 8px;
  border-radius: 6px;
  transition: background-color 200ms;
}

.stacking-row:hover {
  background-color: rgba(var(--v-theme-on-surface), 0.04);
}

.stacking-label {
  font-weight: 500;
  min-width: 140px;
}

.stacking-toggle {
  height: 28px;
}

.stacking-toggle .v-btn {
  font-size: 0.7rem !important;
  padding: 0 8px !important;
}
</style>

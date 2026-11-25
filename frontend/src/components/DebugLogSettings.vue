<template>
  <v-dialog :model-value="modelValue" @update:model-value="$emit('update:modelValue', $event)" max-width="550">
    <v-card class="settings-card modal-card">
      <v-card-title class="d-flex align-center modal-header pa-4">
        <v-icon class="mr-2">mdi-bug</v-icon>
        {{ t('debugLog.title') }}
        <v-spacer />
        <v-btn icon variant="text" size="small" @click="$emit('update:modelValue', false)" class="modal-action-btn">
          <v-icon>mdi-close</v-icon>
        </v-btn>
        <v-btn
          icon
          variant="flat"
          size="small"
          color="primary"
          @click="saveConfig"
          :loading="saving"
          class="modal-action-btn"
        >
          <v-icon>mdi-check</v-icon>
        </v-btn>
      </v-card-title>
      <v-card-text class="modal-content">
        <div v-if="loading" class="text-center pa-4">
          <v-progress-circular indeterminate size="24" />
        </div>
        <div v-else-if="config">
          <v-card variant="outlined" class="mb-4 pa-3">
            <v-switch
              v-model="config.showResponseModelToUsers"
              :label="t('debugLog.showResponseModelToUsers')"
              :hint="t('debugLog.showResponseModelToUsersHint')"
              persistent-hint
              color="primary"
              density="compact"
            />
          </v-card>
          <!-- Enable/Disable Toggle -->
          <v-card variant="outlined" class="mb-4 pa-3">
            <v-switch
              v-model="config.enabled"
              :label="config.enabled ? t('debugLog.enabled') : t('debugLog.disabled')"
              color="primary"
              density="compact"
              hide-details
            />
            <div class="text-caption text-grey mt-2">{{ t('debugLog.enableDescription') }}</div>
          </v-card>

          <!-- Retention Hours -->
          <div class="section-title mb-2">{{ t('debugLog.retentionSection') }}</div>
          <v-card variant="outlined" class="mb-4 pa-3">
            <!-- Full retention (headers + bodies) -->
            <v-slider
              v-model="config.fullRetentionHours"
              :min="1"
              :max="168"
              :step="1"
              :label="t('debugLog.fullRetentionHours')"
              thumb-label
              hide-details
              :disabled="!config.enabled"
              class="mb-4"
            >
              <template #append>
                <span class="text-body-2" style="min-width: 60px">
                  {{ formatRetention(config.fullRetentionHours) }}
                </span>
              </template>
            </v-slider>
            <div class="text-caption text-grey mb-4">{{ t('debugLog.fullRetentionDescription') }}</div>

            <!-- Header retention (headers only) -->
            <v-switch
              v-model="headerRetentionForever"
              :label="t('debugLog.headerRetentionForever')"
              color="primary"
              density="compact"
              hide-details
              class="mb-2"
            />
            <v-slider
              v-model="headerRetentionHoursForSlider"
              :min="config.fullRetentionHours"
              :max="720"
              :step="1"
              :label="t('debugLog.headerRetentionHours')"
              thumb-label
              hide-details
              :disabled="headerRetentionForever"
            >
              <template #append>
                <span class="text-body-2" style="min-width: 60px">
                  {{ formatHeaderRetention(config.headerRetentionHours) }}
                </span>
              </template>
            </v-slider>
            <div class="text-caption text-grey mt-2">{{ t('debugLog.headerRetentionDescription') }}</div>
          </v-card>

          <!-- Max Body Size -->
          <div class="section-title mb-2">{{ t('debugLog.maxSizeSection') }}</div>
          <v-card variant="outlined" class="mb-4 pa-3">
            <v-slider
              v-model="maxBodySizeKB"
              :min="64"
              :max="2048"
              :step="64"
              :label="t('debugLog.maxBodySize')"
              thumb-label
              hide-details
              :disabled="!config.enabled"
            >
              <template #append>
                <span class="text-body-2" style="min-width: 60px">
                  {{ formatSize(config.maxBodySize) }}
                </span>
              </template>
            </v-slider>
            <div class="text-caption text-grey mt-2">{{ t('debugLog.maxSizeDescription') }}</div>
          </v-card>

          <!-- Archive PostgreSQL Section -->
          <div class="section-title mb-2">{{ t('debugLog.archiveSection') }}</div>
          <v-card variant="outlined" class="mb-4 pa-3">
            <!-- Read-Only Status -->
            <div class="text-caption font-weight-medium mb-2">{{ t('debugLog.archiveStatusTitle') }}</div>
            <div class="d-flex flex-wrap ga-2 mb-3">
              <v-chip size="x-small" :color="config.archiveConfigured ? 'primary' : 'default'" variant="tonal">
                {{ config.archiveConfigured ? t('debugLog.archiveConfigured') : t('debugLog.archiveNotConfigured') }}
              </v-chip>
              <v-chip
                v-if="config.archiveConfigured"
                size="x-small"
                :color="config.archiveConnected ? 'success' : 'error'"
                variant="tonal"
              >
                {{ config.archiveConnected ? t('debugLog.archiveConnected') : t('debugLog.archiveDisconnected') }}
              </v-chip>
              <v-chip
                v-if="config.archiveConfigured"
                size="x-small"
                :color="config.archiveSchemaReady ? 'success' : 'warning'"
                variant="tonal"
              >
                {{ config.archiveSchemaReady ? t('debugLog.archiveSchemaReady') : t('debugLog.archiveSchemaNotReady') }}
              </v-chip>
            </div>

            <div class="text-caption text-grey mb-3">
              <div :class="inventoryDisplay.hasError ? 'text-error font-weight-medium' : ''">
                {{ t('debugLog.archivePendingCount') }}: {{ inventoryDisplay.pendingText }}
                <span v-if="config.archiveInventoryError"> ({{ config.archiveInventoryError }})</span>
              </div>
              <div :class="inventoryDisplay.hasError ? 'text-error' : ''">
                {{ t('debugLog.archiveOldestPendingAt') }}:
                {{ inventoryDisplay.oldestText }}
              </div>
              <div>
                {{ t('debugLog.archiveLastSuccessAt') }}:
                {{ formatTimestamp(config.archiveLastSuccessAt) }}
              </div>
              <div v-if="config.archiveLastErrorCategory" class="text-error">
                {{ t('debugLog.archiveLastErrorCategory') }}: {{ config.archiveLastErrorCategory }}
              </div>
              <div class="mt-1">{{ t('debugLog.archiveWorkerNote') }}</div>
            </div>

            <!-- Editable Target Selectors -->
            <v-autocomplete
              v-model="editableArchiveUserIds"
              :items="archiveUserItems"
              item-title="title"
              item-value="value"
              :label="t('debugLog.archiveUsers')"
              :hint="t('debugLog.archiveUsersHint')"
              persistent-hint
              multiple
              chips
              closable-chips
              clearable
              density="compact"
              variant="outlined"
              class="mb-3"
            />

            <v-combobox
              v-model="editableArchiveApiKeyIds"
              :items="archiveApiKeyItems"
              item-title="title"
              item-value="value"
              :return-object="false"
              :error-messages="archiveApiKeyErrorMessages"
              :label="t('debugLog.archiveApiKeys')"
              :hint="t('debugLog.archiveApiKeysHint')"
              persistent-hint
              multiple
              chips
              closable-chips
              clearable
              density="compact"
              variant="outlined"
            />
          </v-card>

          <!-- Stats (Primary-only) -->
          <div v-if="stats" class="mt-4 pa-3 bg-surface-variant rounded">
            <div class="d-flex align-center justify-space-between">
              <span class="text-caption">
                <v-icon size="16" class="mr-1">mdi-database</v-icon>
                {{ t('debugLog.storedLogs', { count: stats.count }) }}
              </span>
              <div v-if="stats.count > 0" class="d-flex align-center ga-2">
                <v-btn
                  size="x-small"
                  variant="text"
                  color="warning"
                  @click="confirmPurgeHeaders"
                  :loading="purgingHeaders"
                >
                  {{ t('debugLog.purgeHeaders') }}
                </v-btn>
                <v-btn size="x-small" variant="text" color="error" @click="confirmPurge" :loading="purging">
                  {{ t('debugLog.purgeAll') }}
                </v-btn>
              </div>
            </div>
            <div class="text-caption text-grey mt-1">{{ t('debugLog.primaryOnlyNote') }}</div>
          </div>
        </div>
        <div v-else class="text-center pa-4 text-grey">
          {{ t('debugLog.loadFailed') }}
        </div>
      </v-card-text>
    </v-card>
  </v-dialog>

  <!-- Purge Confirmation Dialog -->
  <v-dialog v-model="showPurgeDialog" max-width="400">
    <v-card class="modal-card">
      <v-card-title class="d-flex align-center modal-header pa-4 text-error">
        {{ t('debugLog.confirmPurge') }}
        <v-spacer />
        <v-btn icon variant="text" size="small" @click="showPurgeDialog = false" class="modal-action-btn">
          <v-icon>mdi-close</v-icon>
        </v-btn>
        <v-btn
          icon
          variant="flat"
          size="small"
          color="error"
          @click="purgeAll"
          :loading="purging"
          class="modal-action-btn"
        >
          <v-icon>mdi-check</v-icon>
        </v-btn>
      </v-card-title>
      <v-card-text class="modal-content">{{ t('debugLog.confirmPurgeDesc') }}</v-card-text>
    </v-card>
  </v-dialog>

  <!-- Purge Headers Confirmation Dialog -->
  <v-dialog v-model="showPurgeHeadersDialog" max-width="400">
    <v-card class="modal-card">
      <v-card-title class="d-flex align-center modal-header pa-4 text-warning">
        {{ t('debugLog.confirmPurgeHeaders') }}
        <v-spacer />
        <v-btn icon variant="text" size="small" @click="showPurgeHeadersDialog = false" class="modal-action-btn">
          <v-icon>mdi-close</v-icon>
        </v-btn>
        <v-btn
          icon
          variant="flat"
          size="small"
          color="warning"
          @click="purgeHeaders"
          :loading="purgingHeaders"
          class="modal-action-btn"
        >
          <v-icon>mdi-check</v-icon>
        </v-btn>
      </v-card-title>
      <v-card-text class="modal-content">{{ t('debugLog.confirmPurgeHeadersDesc') }}</v-card-text>
    </v-card>
  </v-dialog>

  <!-- Snackbar for notifications -->
  <v-snackbar v-model="snackbar.show" :color="snackbar.color" :timeout="3000">
    {{ snackbar.text }}
  </v-snackbar>
</template>

<script setup lang="ts">
import { ref, watch, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, ApiError, type APIKey, type DebugLogConfig, type PortalUser } from '../services/api'
import {
  buildDebugLogConfigUpdatePayload,
  formatArchiveInventoryDisplay,
  parseArchiveApiKeyIds
} from '../utils/debugLogArchive'

const { t } = useI18n()

const props = defineProps<{
  modelValue: boolean
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
}>()

const config = ref<DebugLogConfig | null>(null)
const editableArchiveUserIds = ref<string[]>([])
const editableArchiveApiKeyIds = ref<Array<number | string>>([])
const availableUsers = ref<PortalUser[]>([])
const availableKeys = ref<APIKey[]>([])
const stats = ref<{ count: number } | null>(null)
const loading = ref(false)
const saving = ref(false)
const purging = ref(false)
const purgingHeaders = ref(false)
const showPurgeDialog = ref(false)
const showPurgeHeadersDialog = ref(false)

// Snackbar
const snackbar = ref({
  show: false,
  text: '',
  color: 'error'
})

const showSnackbar = (text: string, color: string = 'error') => {
  snackbar.value = { show: true, text, color }
}

// Convert bytes to KB for slider
const maxBodySizeKB = computed({
  get: () => (config.value ? Math.round(config.value.maxBodySize / 1024) : 512),
  set: (kb: number) => {
    if (config.value) {
      config.value.maxBodySize = kb * 1024
    }
  }
})

const headerRetentionForever = computed({
  get: () => Boolean(config.value?.headerRetentionForever || config.value?.headerRetentionHours === 0),
  set: (forever: boolean) => {
    if (!config.value) return
    config.value.headerRetentionForever = forever
    config.value.headerRetentionHours = forever ? 0 : Math.max(config.value.fullRetentionHours, 168)
  }
})

const headerRetentionHoursForSlider = computed({
  get: () => {
    if (!config.value) return 168
    if (headerRetentionForever.value) {
      return Math.max(config.value.fullRetentionHours, 168)
    }
    return Math.max(config.value.headerRetentionHours, config.value.fullRetentionHours)
  },
  set: (hours: number) => {
    if (!config.value) return
    config.value.headerRetentionForever = false
    config.value.headerRetentionHours = Math.max(hours, config.value.fullRetentionHours)
  }
})

const formatRetention = (hours: number): string => {
  if (hours >= 24) {
    const days = Math.floor(hours / 24)
    const remainingHours = hours % 24
    if (remainingHours === 0) {
      return `${days}d`
    }
    return `${days}d ${remainingHours}h`
  }
  return `${hours}h`
}

const formatHeaderRetention = (hours: number): string => {
  if (headerRetentionForever.value || hours === 0) {
    return t('debugLog.forever')
  }
  return formatRetention(hours)
}

const formatSize = (bytes: number): string => {
  if (bytes >= 1024 * 1024) {
    return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
  }
  return `${Math.round(bytes / 1024)} KB`
}

const formatTimestamp = (value?: string | null): string => {
  if (!value) return t('debugLog.none')
  const parsed = new Date(value)
  if (Number.isNaN(parsed.getTime())) return value
  return parsed.toLocaleString()
}

const archiveUserItems = computed(() => {
  const byId = new Map<string, string>()
  for (const user of availableUsers.value) {
    byId.set(user.id, `${user.username} (${user.id})`)
  }
  for (const id of editableArchiveUserIds.value) {
    if (!byId.has(id)) {
      byId.set(id, id)
    }
  }
  return Array.from(byId.entries()).map(([value, title]) => ({ value, title }))
})

const archiveApiKeyItems = computed(() => {
  const byId = new Map<number, string>([[0, t('debugLog.archiveMasterKeyOption')]])
  for (const key of availableKeys.value) {
    byId.set(key.id, `${key.name} (ID ${key.id})`)
  }
  return Array.from(byId.entries()).map(([value, title]) => ({ value, title }))
})

const archiveApiKeyValidation = computed(() => parseArchiveApiKeyIds(editableArchiveApiKeyIds.value))
const archiveApiKeyErrorMessages = computed(() =>
  archiveApiKeyValidation.value.error ? [archiveApiKeyValidation.value.error] : []
)

const inventoryDisplay = computed(() =>
  formatArchiveInventoryDisplay(config.value ?? {}, {
    unavailable: t('debugLog.archiveInventoryUnavailable'),
    unknown: t('debugLog.archiveInventoryUnknown'),
    none: t('debugLog.none'),
    formatTimestamp
  })
)

// Load config when dialog opens
watch(
  () => props.modelValue,
  newVal => {
    if (newVal) {
      loadConfig()
      loadStats()
      loadArchiveOptions()
    }
  }
)

const loadArchiveOptions = async () => {
  try {
    const [users, keyRes] = await Promise.all([
      api.listUsers().catch(() => [] as PortalUser[]),
      api.getAPIKeys({ limit: 1000 }).catch(() => ({ keys: [] as APIKey[] }))
    ])
    availableUsers.value = users
    availableKeys.value = keyRes.keys ?? []
  } catch {
    // Non-fatal: selector remains usable with current IDs.
  }
}

const loadConfig = async () => {
  loading.value = true
  try {
    const loaded = await api.getDebugLogConfig()
    config.value = loaded
    editableArchiveUserIds.value = [...(loaded.archiveUserIds ?? [])]
    editableArchiveApiKeyIds.value = [...(loaded.archiveApiKeyIds ?? [])]
  } catch (error) {
    console.error('Failed to load debug log config:', error)
    showSnackbar(t('debugLog.loadFailed'), 'error')
  } finally {
    loading.value = false
  }
}

const loadStats = async () => {
  try {
    stats.value = await api.getDebugLogStats()
  } catch (error) {
    console.error('Failed to load debug log stats:', error)
  }
}

const saveConfig = async () => {
  if (!config.value) return

  if (headerRetentionForever.value) {
    config.value.headerRetentionHours = 0
    config.value.headerRetentionForever = true
  } else {
    config.value.headerRetentionForever = false
    config.value.headerRetentionHours = Math.max(config.value.headerRetentionHours, config.value.fullRetentionHours)
  }

  const buildResult = buildDebugLogConfigUpdatePayload(
    config.value,
    editableArchiveUserIds.value,
    editableArchiveApiKeyIds.value
  )
  if (!buildResult.ok) {
    showSnackbar(buildResult.error, 'error')
    return
  }

  saving.value = true
  try {
    await api.updateDebugLogConfig(buildResult.payload)
    showSnackbar(t('common.success'), 'success')
    emit('update:modelValue', false)
  } catch (error) {
    console.error('Failed to save debug log config:', error)
    if (error instanceof ApiError && error.status === 409) {
      showSnackbar(t('debugLog.saveConflict'), 'warning')
      await Promise.all([loadConfig(), loadStats()])
      return
    }
    showSnackbar(t('debugLog.saveFailed'), 'error')
  } finally {
    saving.value = false
  }
}

const confirmPurge = () => {
  showPurgeDialog.value = true
}

const confirmPurgeHeaders = () => {
  showPurgeHeadersDialog.value = true
}

const purgeHeaders = async () => {
  purgingHeaders.value = true
  try {
    const result = await api.purgeDebugLogHeaders()
    showPurgeHeadersDialog.value = false
    showSnackbar(t('debugLog.headersPurged', { count: result.headersCleared, deleted: result.deleted }), 'success')
    await loadStats()
  } catch (error) {
    console.error('Failed to purge debug log headers:', error)
    showSnackbar(t('debugLog.purgeHeadersFailed'), 'error')
  } finally {
    purgingHeaders.value = false
  }
}

const purgeAll = async () => {
  purging.value = true
  try {
    const result = await api.purgeDebugLogs()
    showPurgeDialog.value = false
    showSnackbar(t('debugLog.purged', { count: result.deleted }), 'success')
    await loadStats()
  } catch (error) {
    console.error('Failed to purge debug logs:', error)
    showSnackbar(t('debugLog.purgeFailed'), 'error')
  } finally {
    purging.value = false
  }
}
</script>

<style scoped>
.settings-card {
  border: 2px solid rgb(var(--v-theme-on-surface));
  box-shadow: 6px 6px 0 0 rgb(var(--v-theme-on-surface));
  border-radius: 0 !important;
}

.v-theme--dark .settings-card {
  border-color: rgba(255, 255, 255, 0.7);
  box-shadow: 6px 6px 0 0 rgba(255, 255, 255, 0.7);
}

.section-title {
  font-weight: 600;
  font-size: 0.9rem;
  color: rgb(var(--v-theme-primary));
}
</style>

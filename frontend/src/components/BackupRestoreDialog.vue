<template>
  <v-dialog :model-value="modelValue" @update:model-value="$emit('update:modelValue', $event)" max-width="600">
    <v-card class="modal-card">
      <v-card-title class="d-flex align-center modal-header pa-4">
        <v-icon class="mr-3">mdi-backup-restore</v-icon>
        {{ t('backup.title') }}
        <v-spacer />
        <v-btn icon variant="text" size="small" @click="$emit('update:modelValue', false)" class="modal-action-btn">
          <v-icon>mdi-close</v-icon>
        </v-btn>
      </v-card-title>
      <v-card-text class="modal-content">
        <v-btn
          color="primary"
          variant="elevated"
          block
          size="large"
          class="mb-4"
          :loading="isCreatingBackup"
          @click="createBackup"
          prepend-icon="mdi-content-save"
        >
          {{ t('backup.createBackup') }}
        </v-btn>

        <v-divider class="mb-4" />

        <div class="text-subtitle-1 font-weight-medium mb-2">{{ t('backup.backupList') }}</div>

        <v-progress-linear v-if="isLoadingBackups" indeterminate color="primary" class="mb-4" />

        <v-alert v-else-if="backupList.length === 0" type="info" variant="tonal" density="compact" class="mb-0">
          {{ t('backup.noBackups') }}
        </v-alert>

        <v-list v-else density="compact" class="backup-list">
          <v-list-item v-for="backup in backupList" :key="backup.filename" class="backup-item mb-2">
            <template #prepend>
              <v-icon color="primary">mdi-file-document</v-icon>
            </template>
            <v-list-item-title class="text-body-2 font-weight-medium">
              {{ formatDateTime(backup.createdAt) }}
            </v-list-item-title>
            <v-list-item-subtitle class="text-caption">
              {{ formatFileSize(backup.size) }}
            </v-list-item-subtitle>
            <template #append>
              <v-btn
                icon
                variant="text"
                size="small"
                color="success"
                :title="t('backup.restore')"
                @click="confirmRestore(backup.filename)"
              >
                <v-icon>mdi-restore</v-icon>
              </v-btn>
              <v-btn
                icon
                variant="text"
                size="small"
                color="error"
                :title="t('common.delete')"
                @click="deleteBackup(backup.filename)"
              >
                <v-icon>mdi-delete</v-icon>
              </v-btn>
            </template>
          </v-list-item>
        </v-list>
      </v-card-text>
    </v-card>
  </v-dialog>

  <v-dialog v-model="showRestoreConfirm" max-width="400">
    <v-card class="modal-card">
      <v-card-title class="d-flex align-center modal-header pa-4 text-warning">
        <v-icon class="mr-2" color="warning">mdi-alert-circle</v-icon>
        {{ t('backup.confirmRestore') }}
        <v-spacer />
        <v-btn
          icon
          variant="text"
          size="small"
          @click="showRestoreConfirm = false"
          :disabled="isRestoringBackup"
          class="modal-action-btn"
        >
          <v-icon>mdi-close</v-icon>
        </v-btn>
        <v-btn
          icon
          variant="flat"
          size="small"
          color="warning"
          @click="executeRestore"
          :loading="isRestoringBackup"
          class="modal-action-btn"
        >
          <v-icon>mdi-check</v-icon>
        </v-btn>
      </v-card-title>
      <v-card-text class="modal-content">{{ t('backup.confirmRestoreDesc') }}</v-card-text>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type BackupInfo } from '../services/api'
import { formatDateTime, formatFileSize } from '../utils/format'

const props = defineProps<{ modelValue: boolean }>()

const emit = defineEmits<{
  'update:modelValue': [value: boolean]
  notify: [message: string, type: 'success' | 'error']
  restored: []
}>()

const { t } = useI18n()

const backupList = ref<BackupInfo[]>([])
const isLoadingBackups = ref(false)
const isCreatingBackup = ref(false)
const isRestoringBackup = ref(false)
const showRestoreConfirm = ref(false)
const pendingRestoreFilename = ref<string | null>(null)

const loadBackupList = async () => {
  isLoadingBackups.value = true
  try {
    const response = await api.listBackups()
    backupList.value = response.backups || []
  } catch (error) {
    emit('notify', t('backup.loadFailed'), 'error')
    console.error('Failed to load backups:', error)
  } finally {
    isLoadingBackups.value = false
  }
}

const createBackup = async () => {
  isCreatingBackup.value = true
  try {
    await api.createBackup()
    emit('notify', t('backup.createSuccess'), 'success')
    await loadBackupList()
  } catch (error) {
    emit('notify', t('backup.createFailed'), 'error')
    console.error('Failed to create backup:', error)
  } finally {
    isCreatingBackup.value = false
  }
}

const confirmRestore = (filename: string) => {
  pendingRestoreFilename.value = filename
  showRestoreConfirm.value = true
}

const executeRestore = async () => {
  if (!pendingRestoreFilename.value) return

  isRestoringBackup.value = true
  try {
    await api.restoreBackup(pendingRestoreFilename.value)
    emit('notify', t('backup.restoreSuccess'), 'success')
    showRestoreConfirm.value = false
    emit('update:modelValue', false)
    emit('restored')
  } catch (error) {
    emit('notify', t('backup.restoreFailed'), 'error')
    console.error('Failed to restore backup:', error)
  } finally {
    isRestoringBackup.value = false
    pendingRestoreFilename.value = null
  }
}

const deleteBackup = async (filename: string) => {
  try {
    await api.deleteBackup(filename)
    emit('notify', t('backup.deleteSuccess'), 'success')
    await loadBackupList()
  } catch (error) {
    emit('notify', t('backup.deleteFailed'), 'error')
    console.error('Failed to delete backup:', error)
  }
}

watch(
  () => props.modelValue,
  open => {
    if (open) {
      void loadBackupList()
    } else {
      showRestoreConfirm.value = false
    }
  }
)
</script>

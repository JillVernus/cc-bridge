<template>
  <template v-if="backups">
    <div class="tools">
      <button type="button" class="button primary" :disabled="isBusy" @click="create">
        {{ t('nextSettings.backups.create') }}
      </button>
    </div>
    <div class="box table-box">
      <table>
        <thead>
          <tr>
            <th>{{ t('nextSettings.backups.created') }}</th>
            <th class="right">{{ t('nextSettings.backups.size') }}</th>
            <th />
          </tr>
        </thead>
        <tbody>
          <tr v-for="backup in backups" :key="backup.filename">
            <td :title="backup.filename">{{ dateTime(backup.createdAt) }}</td>
            <td class="right">{{ formatFileSize(backup.size) }}</td>
            <td class="buttons">
              <button type="button" class="button" :disabled="isBusy" @click="ask('restore', backup)">
                {{ t('nextSettings.backups.restore') }}
              </button>
              <button
                type="button"
                class="icon-button"
                :disabled="isBusy"
                :title="t('common.delete')"
                :aria-label="t('nextForm.remove', { name: dateTime(backup.createdAt) })"
                @click="ask('delete', backup)"
              >
                <v-icon size="18">mdi-delete-outline</v-icon>
              </button>
            </td>
          </tr>
          <tr v-if="!backups.length">
            <td colspan="3" class="empty">{{ t('nextSettings.backups.none') }}</td>
          </tr>
        </tbody>
      </table>
    </div>
    <ConfirmDialog
      v-if="chosen"
      v-model="asks"
      :title="t(`nextSettings.backups.${action}Title`, { time: dateTime(chosen.createdAt) })"
      :text="t(`nextSettings.backups.${action}Text`)"
      :action="t(`nextSettings.backups.${action}Action`)"
      danger
      @confirm="confirm"
    />
  </template>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type BackupInfo } from '../../services/api'
import { formatFileSize } from '../../utils/format'
import ConfirmDialog from '../ConfirmDialog.vue'
import { dateTime } from '../time'
import { useSettings } from './useSettings'

const { t } = useI18n()

const {
  draft: backups,
  isBusy,
  reload,
  run
} = useSettings<BackupInfo[]>('backups', { load: async () => (await api.listBackups()).backups ?? [] })

const create = async () => {
  await run(async () => {
    await api.createBackup()
    return t('nextSettings.backups.createDone')
  })
  await reload()
}

const asks = ref(false)
const action = ref<'restore' | 'delete'>('restore')
const chosen = ref<BackupInfo | null>(null)
const ask = (what: 'restore' | 'delete', backup: BackupInfo) => {
  action.value = what
  chosen.value = backup
  asks.value = true
}
const confirm = async () => {
  asks.value = false
  const { filename } = chosen.value!
  await run(async () => {
    if (action.value === 'restore') await api.restoreBackup(filename)
    else await api.deleteBackup(filename)
    return t(`nextSettings.backups.${action.value}Done`)
  })
  await reload()
}
</script>

<style scoped src="./settings.css"></style>
<style scoped>
.tools {
  margin-bottom: 12px;
}

.buttons {
  text-align: right;
  white-space: nowrap;
}

.buttons > * {
  vertical-align: middle;
}

.empty {
  color: var(--soft);
}
</style>

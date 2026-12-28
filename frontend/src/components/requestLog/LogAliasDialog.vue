<template>
  <LogDialog
    v-model="shown"
    :title="t('requestLog.assignAlias')"
    :width="450"
    icon="mdi-account-edit"
    confirm-color="primary"
    :confirm-disabled="!!error || !alias.trim()"
    @confirm="save"
  >
    <div class="text-caption text-grey mb-1">{{ t('requestLog.clientId') }}</div>
    <div class="mono-text text-body-2 mb-4 user-id-display">
      {{ plainUserId(userId) }}
    </div>

    <v-text-field
      v-model="alias"
      :label="t('requestLog.aliasName')"
      :error-messages="error"
      :placeholder="t('requestLog.aliasPlaceholder')"
      density="compact"
      variant="outlined"
      maxlength="30"
      counter
    />
    <v-btn
      v-if="aliases.names[userId]"
      color="error"
      variant="tonal"
      size="small"
      class="mt-2"
      @click="remove"
    >
      <v-icon class="mr-1" size="16">mdi-delete</v-icon>
      {{ t('requestLog.removeAlias') }}
    </v-btn>
  </LogDialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { UserAliases } from '../../composables/useUserAliases'
import { plainUserId } from '../../utils/requestLogDisplay'
import LogDialog from './LogDialog.vue'

const props = defineProps<{ aliases: UserAliases }>()

const { t } = useI18n()

const shown = ref(false)
const userId = ref('')
const alias = ref('')
const saveError = ref('')
watch(alias, () => (saveError.value = ''))

const error = computed(() =>
  alias.value.trim() && props.aliases.isTaken(alias.value, userId.value)
    ? t('requestLog.aliasNotUnique')
    : saveError.value
)

const open = (id: string) => {
  userId.value = id
  alias.value = props.aliases.names[id] ?? ''
  saveError.value = ''
  shown.value = true
}

const save = async () => {
  try {
    await props.aliases.save(userId.value, alias.value.trim())
    shown.value = false
  } catch (e) {
    const isTaken = e instanceof Error && e.message.includes('already in use')
    if (!isTaken) console.error('Failed to save alias:', e)
    saveError.value = isTaken ? t('requestLog.aliasNotUnique') : 'Failed to save alias'
  }
}

const remove = async () => {
  try {
    await props.aliases.remove(userId.value)
    shown.value = false
  } catch (e) {
    console.error('Failed to remove alias:', e)
  }
}

defineExpose({ open })
</script>

<style scoped src="./shared.css"></style>

<style scoped>
/* User ID display in dialog */
.user-id-display {
  background: rgba(var(--v-theme-on-surface), 0.05);
  padding: 8px 12px;
  border-radius: 4px;
  word-break: break-all;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.1);
}
</style>

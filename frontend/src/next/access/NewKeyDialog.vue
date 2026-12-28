<template>
  <ConfirmDialog
    :model-value="newKey !== null"
    :title="t('nextAccess.keys.newTitle')"
    :text="t('nextAccess.keys.newText')"
    :action="t('nextAccess.keys.copy')"
    :cancel="t('nextAccess.keys.done')"
    persistent
    @update:model-value="newKey = null"
    @confirm="copy"
  >
    <input class="input mono" readonly :value="newKey" :aria-label="t('nextAccess.keys.newTitle')" />
  </ConfirmDialog>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { showToast } from '../../composables/useToasts'
import { copyText } from '../../utils/clipboard'
import ConfirmDialog from '../ConfirmDialog.vue'

const newKey = defineModel<string | null>({ required: true })

const { t } = useI18n()
const copy = async () => {
  await copyText(newKey.value ?? '')
  showToast(t('nextAccess.keys.copied'), 'success')
}
</script>

<style scoped>
.input.mono {
  max-width: none;
  margin-top: 14px;
}
</style>

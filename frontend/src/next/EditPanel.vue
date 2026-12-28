<template>
  <SidePanel :open="open" :title="title" @close="close">
    <form :id="formId" @submit.prevent="save"><slot /></form>
    <template #footer>
      <span v-if="problem" class="problem">{{ problem }}</span>
      <button type="button" class="button" @click="close">{{ t('common.cancel') }}</button>
      <button type="submit" :form="formId" class="button primary" :disabled="busy || !!problem">{{ action }}</button>
    </template>
  </SidePanel>
  <ConfirmDialog
    v-model="asksDiscard"
    :title="t('nextForm.discardTitle')"
    :text="t('nextForm.discardText')"
    :action="t('nextForm.discard')"
    :cancel="t('nextForm.keepEditing')"
    @confirm="discard"
  />
</template>

<script setup lang="ts">
import { nextTick, ref, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import ConfirmDialog from './ConfirmDialog.vue'
import SidePanel from './SidePanel.vue'

// A form in a side panel, which asks before it throws changes away.
const props = defineProps<{
  open: boolean
  title: string
  action: string
  draft: unknown // what the inputs change
  problem?: string | null
  busy?: boolean
}>()
const emit = defineEmits<{ close: []; save: [] }>()

const { t } = useI18n()
const formId = useId()

let initial = ''
watch(
  () => props.open,
  async open => {
    if (!open) return
    await nextTick() // the page fills in the draft when it opens the panel
    initial = JSON.stringify(props.draft)
  },
  { immediate: true }
)

const save = () => {
  if (!props.busy && !props.problem) emit('save')
}
const asksDiscard = ref(false)
const close = () => {
  if (JSON.stringify(props.draft) !== initial) asksDiscard.value = true
  else emit('close')
}
const discard = () => {
  asksDiscard.value = false
  emit('close')
}
</script>

<style scoped>
.problem {
  flex: 1;
}
</style>

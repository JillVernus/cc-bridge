<template>
  <SidePanel
    :open="open"
    :title="edited ? t('nextChannels.editTitle', { name: edited.name }) : t('nextChannels.addTitle')"
    @close="close"
  >
    <template #tabs>
      <TabList v-model="tab" :tabs="tabs" />
    </template>
    <!-- Only one tab is there at a time, so `problem` checks the inputs instead of the browser. -->
    <form :id="formId" novalidate @submit.prevent="save">
      <!-- Stays while another tab is open: it knows which rules are saved. -->
      <div v-if="editor.isComposite.value" v-show="tab === 'routing'" :key="opened">
        <RoutingTab
          :editor="editor"
          :pool="pool"
          :channel="edited"
          :messages-channels="messagesChannels"
          :responses-channels="responsesChannels"
        />
      </div>
      <ConnectionTab
        v-if="tab === 'connection'"
        :editor="editor"
        :pool="pool"
        :channel="edited"
        :responses-channels="responsesChannels"
      />
      <ModelsTab v-else-if="tab === 'models'" :editor="editor" :pool="pool" />
      <LimitsTab v-else-if="tab === 'limits'" :editor="editor" />
      <AdvancedTab v-else-if="tab === 'advanced'" :editor="editor" :pool="pool" :channel="edited" />
    </form>
    <template #footer>
      <button v-if="editor.problem.value" type="button" class="problem" @click="tab = editor.problem.value.tab">
        {{ editor.problem.value.text }}
      </button>
      <button type="button" class="button" @click="close">{{ t('common.cancel') }}</button>
      <button type="submit" :form="formId" class="button primary" :disabled="saving || !!editor.problem.value">
        {{ edited ? t('nextForm.save') : t('nextChannels.addTitle') }}
      </button>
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
import { computed, ref, toRef, useId, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import type { NewChannel, SaveChannelOptions } from '../../composables/useChannels'
import type { Channel, ChannelPool } from '../../services/api'
import ConfirmDialog from '../ConfirmDialog.vue'
import SidePanel from '../SidePanel.vue'
import TabList from '../TabList.vue'
import AdvancedTab from './AdvancedTab.vue'
import ConnectionTab from './ConnectionTab.vue'
import LimitsTab from './LimitsTab.vue'
import ModelsTab from './ModelsTab.vue'
import RoutingTab from './RoutingTab.vue'
import { useChannelEditor, type ChannelTab } from './useChannelEditor'

const props = defineProps<{
  open: boolean
  pool: ChannelPool
  channel: Channel | null // none for a new one
  messagesChannels: Channel[]
  responsesChannels: Channel[]
  saving: boolean
}>()
const emit = defineEmits<{ close: []; save: [channel: NewChannel, options: SaveChannelOptions] }>()

const { t } = useI18n()
const formId = useId()

// The list is loaded again every few seconds. The form keeps the channel as it was when it was opened.
const edited = ref<Channel | null>(null)
const editor = useChannelEditor({
  pool: toRef(props, 'pool'),
  channel: edited,
  messagesChannels: toRef(props, 'messagesChannels'),
  responsesChannels: toRef(props, 'responsesChannels')
})
const tab = ref<ChannelTab>('connection')
const opened = ref(0) // the rules keep a state of their own
watch(
  () => props.open,
  open => {
    if (!open) return
    edited.value = props.channel
    editor.load()
    tab.value = editor.isComposite.value ? 'routing' : 'connection'
    opened.value++
  },
  { immediate: true }
)

const tabs = computed(() => {
  const ids: ChannelTab[] = !editor.isComposite.value
    ? ['connection', 'models', 'limits', 'advanced']
    : ['connection', 'routing', ...(editor.options.value.webSocket ? (['advanced'] as const) : [])]
  return ids.map(id => ({ id, label: t(`nextChannels.tabs.${id}`), marked: editor.problem.value?.tab === id }))
})
watch(tabs, shown => {
  if (!shown.some(({ id }) => id === tab.value)) tab.value = 'connection'
})

const save = () => {
  if (props.saving || editor.problem.value) return
  const built = editor.build()
  if (!built) return
  emit('save', built.channel, {
    removeExistingKeys: built.removeExistingKeys,
    ...(edited.value ? {} : { isQuickAdd: editor.putFirst.value })
  })
}

const asksDiscard = ref(false)
const close = () => {
  if (editor.isDirty.value) asksDiscard.value = true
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
  text-align: left;
}
</style>

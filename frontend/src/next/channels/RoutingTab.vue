<template>
  <ResponsesRouting
    v-if="pool === 'responses'"
    v-model="form.compositeMappings"
    :channels="responsesChannels"
    :messages-channels="messagesChannels"
    :channel-index="channel?.index"
    :models="editor.knownModels.value"
  />
  <MessagesRouting
    v-else
    v-model="form.compositeMappings"
    :messages-channels="messagesChannels"
    :responses-channels="responsesChannels"
  />
</template>

<script setup lang="ts">
import type { Channel, ChannelPool } from '../../services/api'
import MessagesRouting from './MessagesRouting.vue'
import ResponsesRouting from './ResponsesRouting.vue'
import type { ChannelEditor } from './useChannelEditor'

const props = defineProps<{
  editor: ChannelEditor
  pool: ChannelPool
  channel: Channel | null
  messagesChannels: Channel[]
  responsesChannels: Channel[]
}>()
const { form } = props.editor
</script>

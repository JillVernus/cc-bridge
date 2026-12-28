import { ref, type Ref } from 'vue'
import type { Channel, ChannelPool } from '../services/api'
import type { NewChannel, SaveChannelOptions, useChannels } from './useChannels'

interface UseChannelDialogsOptions {
  currentPool: Ref<ChannelPool>
  channels: Pick<ReturnType<typeof useChannels>, 'ensureResponsesLoaded' | 'save' | 'remove'>
  isSignedIn: Ref<boolean>
}

// The channel form and the question before a channel is deleted.
export const useChannelDialogs = ({ currentPool, channels, isSignedIn }: UseChannelDialogsOptions) => {
  const showForm = ref(false)
  const editing = ref<Channel | null>(null)

  const openForm = async (channel: Channel | null) => {
    editing.value = channel
    if (currentPool.value === 'messages') {
      await channels.ensureResponsesLoaded()
      if (!isSignedIn.value) return // the session ended meanwhile
    }
    showForm.value = true
  }
  const closeForm = () => {
    showForm.value = false
    editing.value = null
  }
  const save = (channel: NewChannel, options?: SaveChannelOptions) => {
    const edited = editing.value
    return channels.save(channel, edited, {
      ...options,
      onSaved: () => {
        // The form can have been closed and opened for another channel in the meantime.
        if (editing.value === edited) closeForm()
      }
    })
  }

  const showDelete = ref(false)
  const isDeleting = ref(false)
  let pendingDelete: { pool: ChannelPool; channel: Channel } | null = null

  const askDelete = (channel: Channel) => {
    pendingDelete = { pool: currentPool.value, channel }
    showDelete.value = true
  }
  const closeDelete = () => {
    showDelete.value = false
    pendingDelete = null
  }
  const confirmDelete = async () => {
    if (!pendingDelete) return
    isDeleting.value = true
    await channels.remove(pendingDelete.pool, pendingDelete.channel)
    isDeleting.value = false
    closeDelete()
  }

  return { showForm, editing, openForm, closeForm, save, showDelete, isDeleting, askDelete, closeDelete, confirmDelete }
}

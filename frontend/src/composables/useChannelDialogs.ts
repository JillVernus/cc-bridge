import { ref, type Ref } from 'vue'
import type { Channel, ChannelPool } from '../services/api'
import type { NewChannel, SaveChannelOptions, useChannels } from './useChannels'

interface UseChannelDialogsOptions {
  currentPool: Ref<ChannelPool>
  channels: Pick<ReturnType<typeof useChannels>, 'ensureLoaded' | 'save' | 'remove'>
  isSignedIn: Ref<boolean>
}

// The other pool whose channels the form shows. A Claude channel can import from a Codex channel, and the rules of a Codex
// composite from before the match types can send to Claude channels.
const referredPool = (pool: ChannelPool, channel: Channel | null): ChannelPool | null => {
  if (pool === 'messages') return 'responses'
  const isOldComposite = channel?.compositeMappings?.some(({ matchType }) => !matchType)
  return pool === 'responses' && isOldComposite ? 'messages' : null
}

// The channel form and the question before a channel is deleted.
export const useChannelDialogs = ({ currentPool, channels, isSignedIn }: UseChannelDialogsOptions) => {
  const showForm = ref(false)
  const editing = ref<Channel | null>(null)

  const openForm = async (channel: Channel | null) => {
    editing.value = channel
    const otherPool = referredPool(currentPool.value, channel)
    if (otherPool) {
      await channels.ensureLoaded(otherPool)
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

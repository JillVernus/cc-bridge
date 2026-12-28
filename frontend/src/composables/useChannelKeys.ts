import { computed, ref, type Ref } from 'vue'
import i18n from '../plugins/i18n'
import { api, isFullChannelPool, type Channel, type ChannelPool, type MaskedKey } from '../services/api'

const COPIED_MS = 2000

const moved = <T>(items: T[], from: number, to: 'top' | 'bottom'): T[] => {
  const others = items.filter((_, index) => index !== from)
  return to === 'top' ? [items[from], ...others] : [...others, items[from]]
}

const copyText = async (text: string) => {
  try {
    await navigator.clipboard.writeText(text)
  } catch (error) {
    // Without HTTPS a page has no clipboard.
    console.error('failed to copy key:', error)
    const input = document.createElement('textarea')
    input.value = text
    Object.assign(input.style, { position: 'fixed', left: '-999999px', top: '-999999px' })
    document.body.appendChild(input)
    input.focus()
    input.select()
    try {
      document.execCommand('copy')
    } finally {
      input.remove()
    }
  }
}

interface UseChannelKeysOptions {
  pool: Ref<ChannelPool>
  channel: Ref<Channel | null | undefined> // the edited channel
  newKeys: Ref<string[]>
}

// The API keys in the channel form: those the channel has, shown masked, and new ones.
export const useChannelKeys = ({ pool, channel, newKeys }: UseChannelKeysOptions) => {
  const { t } = i18n.global

  const existingKeys = ref<MaskedKey[]>([])
  const existingCount = ref(0) // the server can send the number without the keys
  const removedKeys = ref<MaskedKey[]>([])
  const movingIndex = ref<number | null>(null)
  const canMoveExisting = computed(() => isFullChannelPool(pool.value))

  const typedKey = ref('')
  const typedKeyError = ref('')
  const duplicateIndex = ref(-1)
  const copiedIndex = ref<number | null>(null)

  const clearError = () => {
    typedKeyError.value = ''
    duplicateIndex.value = -1
  }
  let loads = 0
  const load = (edited: Channel | null) => {
    loads++
    existingKeys.value = edited?.maskedKeys ?? []
    existingCount.value = edited?.apiKeyCount ?? 0
    removedKeys.value = []
    movingIndex.value = null
    typedKey.value = ''
    clearError()
  }

  const add = () => {
    const key = typedKey.value.trim()
    if (!key) return
    clearError()
    duplicateIndex.value = newKeys.value.indexOf(key)
    if (duplicateIndex.value === -1) newKeys.value.push(key)
    else typedKeyError.value = t('addChannel.duplicateKey')
    typedKey.value = ''
  }
  const remove = (index: number) => {
    newKeys.value.splice(index, 1)
    if (duplicateIndex.value === index) clearError()
    else if (duplicateIndex.value > index) duplicateIndex.value--
  }
  const move = (index: number, to: 'top' | 'bottom') => {
    newKeys.value = moved(newKeys.value, index, to)
    duplicateIndex.value = -1
    copiedIndex.value = null
  }
  const copy = async (index: number) => {
    try {
      await copyText(newKeys.value[index])
    } catch (error) {
      console.error('fallback copy method also failed:', error)
      return
    }
    copiedIndex.value = index
    setTimeout(() => (copiedIndex.value = null), COPIED_MS)
  }

  // Removed with the save, so that the only key can be replaced.
  const removeExisting = (index: number) => {
    removedKeys.value = [...removedKeys.value, ...existingKeys.value.filter(key => key.index === index)]
    existingKeys.value = existingKeys.value.filter(key => key.index !== index)
    existingCount.value = existingKeys.value.length
  }
  // Moved at once, without a save. Another channel can be open when the answer arrives.
  const moveExisting = async (index: number, to: 'top' | 'bottom') => {
    const position = existingKeys.value.findIndex(key => key.index === index)
    if (!channel.value || !isFullChannelPool(pool.value) || position === -1) return
    const startedAt = loads
    movingIndex.value = index
    try {
      await api.moveApiKey(pool.value, channel.value.index, index, to)
      if (startedAt !== loads) return
      existingKeys.value = moved(existingKeys.value, position, to).map((key, i) => ({ ...key, index: i }))
    } catch (error) {
      console.error(`Failed to move key to ${to}:`, error)
    } finally {
      if (startedAt === loads) movingIndex.value = null
    }
  }

  return {
    existingKeys,
    removedKeys,
    movingIndex,
    canMoveExisting,
    typedKey,
    typedKeyError,
    duplicateIndex,
    copiedIndex,
    total: computed(() => existingCount.value + newKeys.value.length),
    load,
    clearError,
    add,
    remove,
    move,
    copy,
    removeExisting,
    moveExisting
  }
}

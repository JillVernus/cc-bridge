import { computed, reactive, ref, type Ref } from 'vue'
import i18n from '../plugins/i18n'
import {
  api,
  ApiError,
  isFullChannelPool,
  type Channel,
  type ChannelMutationResponse,
  type ChannelPool,
  type ChannelsResponse,
  type MaskedKey
} from '../services/api'
import { changedFields } from '../utils/channelForm'

export type NewChannel = Omit<Channel, 'index' | 'latency' | 'status'>

export interface SaveChannelOptions {
  isQuickAdd?: boolean
  removeExistingKeys?: MaskedKey[]
  onSaved?: () => void // the form can close
}

interface UseChannelsOptions {
  pool: Ref<ChannelPool | null> // the pool on screen, null when another page is open
  notify: (message: string, type: 'success' | 'error' | 'warning' | 'info') => void
  onError: (error: unknown) => void
}

const QUICK_ADD_PROMOTION_SECONDS = 300

const emptyChannels = (): ChannelsResponse => ({ channels: [], current: -1, loadBalance: 'round-robin' })
const isConflict = (error: unknown) => error instanceof ApiError && error.status === 409
const errorMessage = (error: unknown) => (error instanceof Error ? error.message : String(error))

const toCreatedChannel = (channel: NewChannel, response: ChannelMutationResponse): Channel => {
  if (typeof response.index !== 'number') {
    throw new Error('Create channel response did not include a channel index')
  }
  return { ...channel, id: response.id || channel.id, index: response.index, status: 'active' }
}

// The channels of the four pools and the changes an admin makes to them.
export const useChannels = ({ pool, notify, onError }: UseChannelsOptions) => {
  const { t } = i18n.global

  const channelsByPool = reactive<Record<ChannelPool, ChannelsResponse>>({
    messages: emptyChannels(),
    responses: emptyChannels(),
    gemini: emptyChannels(),
    chat: emptyChannels()
  })
  const isSaving = ref(false)

  const currentPool = computed<ChannelPool>(() => pool.value ?? 'messages')
  const currentChannels = computed(() => channelsByPool[currentPool.value])
  const activeCount = computed(() => currentChannels.value.channels?.filter(ch => ch.status === 'active').length ?? 0)
  const failoverCount = computed(
    () => currentChannels.value.channels?.filter(ch => ch.status !== 'disabled').length ?? 0
  )

  const reset = () => {
    for (const name of Object.keys(channelsByPool) as ChannelPool[]) {
      channelsByPool[name] = emptyChannels()
    }
  }

  const load = async (loadedPool: ChannelPool) => {
    try {
      channelsByPool[loadedPool] = await api.getChannels(loadedPool)
    } catch (error) {
      onError(error)
    }
  }

  const refresh = async () => {
    if (pool.value) await load(pool.value)
  }

  // The form of a channel can refer to channels of another pool.
  const ensureLoaded = async (neededPool: ChannelPool) => {
    if (channelsByPool[neededPool].channels.length > 0) return
    try {
      channelsByPool[neededPool] = await api.getChannels(neededPool)
    } catch (error) {
      console.warn(`Failed to preload the ${neededPool} channels:`, error)
    }
  }

  const merge = (savedPool: ChannelPool, saved: Channel) => {
    const data = channelsByPool[savedPool]
    const channels = data.channels || []
    const existing = channels.findIndex(ch => (saved.id && ch.id ? ch.id === saved.id : ch.index === saved.index))
    channelsByPool[savedPool] = {
      ...data,
      channels:
        existing >= 0 ? channels.map((ch, i) => (i === existing ? { ...ch, ...saved } : ch)) : [...channels, saved]
    }
  }

  // Where the keys are now: they can have been moved since the form was opened, and the server only takes positions.
  // The list on screen is right when the save names its revision, because the server refuses an old one.
  const positionsOf = (savedPool: ChannelPool, { id, index }: Channel, keys: MaskedKey[]): number[] => {
    const listed = channelsByPool[savedPool].channels?.find(ch => (id && ch.id ? ch.id === id : ch.index === index))
    const current = listed?.maskedKeys
    if (!current) return keys.map(key => key.index)
    const found = keys.map(
      ({ index: before, masked }) =>
        current.find(key => key.index === before && key.masked === masked) ?? current.find(key => key.masked === masked)
    )
    return [...new Set(found.flatMap(key => (key ? [key.index] : [])))]
  }

  const update = async (
    savedPool: ChannelPool,
    existing: Channel,
    { apiKeys, ...edited }: NewChannel,
    removeExistingKeys: MaskedKey[]
  ) => {
    const removeIndexes = positionsOf(savedPool, existing, removeExistingKeys)
    const listEtag = removeExistingKeys.length ? channelsByPool[savedPool].etag : undefined
    const identity = { id: existing.id, index: existing.index }
    // The number can have changed since the form was opened, and the requests for keys only take the number.
    const changes = changedFields(existing, savedPool, edited)
    const { index = existing.index } = await api.updateChannel(savedPool, identity, changes, listEtag)

    // Keys are added before old ones are removed, so the channel is never without a key.
    const addErrors: string[] = []
    for (const key of (apiKeys || []).map(k => k.trim()).filter(Boolean)) {
      try {
        await api.addApiKey(savedPool, index, key)
      } catch (error) {
        if (errorMessage(error).includes('authentication failed')) throw error
        addErrors.push(errorMessage(error))
      }
    }

    // From the last key to the first, because removing one moves those after it.
    const removeErrors: string[] = []
    const removesKeys = addErrors.length === 0 // the old keys can be the only ones that work
    for (const keyIndex of removesKeys ? removeIndexes.sort((a, b) => b - a) : []) {
      try {
        await api.removeApiKey(savedPool, index, keyIndex)
      } catch (error) {
        removeErrors.push(errorMessage(error))
      }
    }

    notify(t('channel.updateSuccess'), 'success')
    const firstError = addErrors[0] ?? removeErrors[0]
    if (firstError === undefined) return
    const keepsKeys = !removesKeys && removeIndexes.length > 0
    notify(keepsKeys ? t('channel.oldKeysKept', { error: firstError }) : firstError, 'warning')
  }

  const moveToFront = async (savedPool: ChannelPool, channel: Channel) => {
    const others = channelsByPool[savedPool].channels
      .filter(ch => ch.status !== 'disabled' && ch.index !== channel.index)
      .sort((a, b) => (a.priority ?? a.index) - (b.priority ?? b.index))
      .map(ch => ch.index)
    try {
      await api.reorderChannels(savedPool, [channel.index, ...others])
      if (isFullChannelPool(savedPool)) {
        await api.setChannelPromotion(savedPool, channel.index, QUICK_ADD_PROMOTION_SECONDS)
      }
      notify(t('channel.prioritySet', { name: channel.name }), 'info')
    } catch (error) {
      if (isConflict(error)) throw error
      console.warn('failed to set quick-add priority:', error)
    }
  }

  // Creates the channel, or updates `existing`.
  const save = async (channel: NewChannel, existing: Channel | null, options: SaveChannelOptions = {}) => {
    if (isSaving.value) return
    isSaving.value = true
    const savedPool = currentPool.value
    try {
      if (existing) {
        await update(savedPool, existing, channel, options.removeExistingKeys ?? [])
        // The form closes after this: opened again from the old list, it would remove keys by their old positions.
        await load(savedPool)
        options.onSaved?.()
      } else {
        const created = toCreatedChannel(channel, await api.addChannel(savedPool, channel))
        merge(savedPool, created)
        notify(t('channel.addSuccess'), 'success')
        if (options.isQuickAdd) await moveToFront(savedPool, created)
        options.onSaved?.()
        await load(savedPool)
      }
    } catch (error) {
      if (isConflict(error)) {
        notify(t('channel.changedElsewhere'), 'warning')
        await load(savedPool)
      } else {
        onError(error)
      }
    } finally {
      isSaving.value = false
    }
  }

  const remove = async (channelPool: ChannelPool, { id, index }: Channel) => {
    try {
      await api.deleteChannel(channelPool, { id, index })
      notify(t('channel.deleteSuccess'), 'success')
      await load(channelPool)
    } catch (error) {
      onError(error)
    }
  }

  const setLoadBalance = async (strategy: string) => {
    const changedPool = currentPool.value
    try {
      await api.updateLoadBalance(changedPool, strategy)
      channelsByPool[changedPool].loadBalance = strategy
      notify(t('loadBalance.updated', { strategy }), 'success')
      // The answer does not contain the new revision, without which the next change is refused.
      await load(changedPool)
    } catch (error) {
      notify(
        t('loadBalance.updateFailed', { error: error instanceof Error ? error.message : 'Unknown error' }),
        'error'
      )
    }
  }

  return {
    channelsByPool,
    currentPool,
    currentChannels,
    activeCount,
    failoverCount,
    isSaving,
    reset,
    refresh,
    ensureLoaded,
    save,
    remove,
    setLoadBalance
  }
}

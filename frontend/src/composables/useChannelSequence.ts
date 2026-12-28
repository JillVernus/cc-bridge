import { computed, ref, watch, type Ref } from 'vue'
import i18n from '../plugins/i18n'
import { api, isFullChannelPool, type Channel, type ChannelPool, type ChannelStatus } from '../services/api'

const BOOST_SECONDS = 300

interface UseChannelSequenceOptions {
  pool: Ref<ChannelPool>
  channels: Ref<Channel[]>
  refresh: () => unknown
  notify: (message: string, type: 'success' | 'error') => void
}

export const isActive = ({ status }: Channel) => status === 'active' || status === undefined

// The channels in use in the order they are tried, the ones in reserve, and what an admin does with them.
export const useChannelSequence = ({ pool, channels, refresh, notify }: UseChannelSequenceOptions) => {
  const { t } = i18n.global
  const report = (message: string, error: unknown) => {
    console.error(error)
    notify(t(message, { error: error instanceof Error ? error.message : t('common.unknown') }), 'error')
  }

  const inUse = ref<Channel[]>([])
  const showSaved = () => {
    inUse.value = channels.value
      .filter(channel => channel.status !== 'disabled')
      .sort((a, b) => (a.priority ?? a.index) - (b.priority ?? b.index))
  }
  watch(channels, showSaved, { immediate: true, deep: true })
  const reserve = computed(() =>
    channels.value
      .filter(channel => channel.status === 'disabled')
      .sort((a, b) => a.name.localeCompare(b.name) || a.index - b.index)
  )

  const isSavingOrder = ref(false)
  const saveOrder = async () => {
    isSavingOrder.value = true
    try {
      await api.reorderChannels(
        pool.value,
        inUse.value.map(channel => channel.index)
      )
      return true
    } catch (error) {
      report('orchestration.saveOrderFailed', error)
      showSaved()
      return false
    } finally {
      isSavingOrder.value = false
    }
  }

  const setStatus = async ({ index }: Channel, status: ChannelStatus, changedPool = pool.value) => {
    try {
      await api.setChannelStatus(changedPool, index, status)
      await refresh()
      return true
    } catch (error) {
      report('orchestration.setStatusFailed', error)
      return false
    }
  }
  // Also forgets the failures of the channel.
  const resume = async (channel: Channel) => {
    const changedPool = pool.value // another one can be open when the first request is answered
    try {
      // Gemini and Chat channels have nothing to resume, setting the status is enough.
      if (isFullChannelPool(changedPool)) await api.resumeChannel(changedPool, channel.index)
    } catch (error) {
      report('orchestration.setStatusFailed', error)
      return false
    }
    return setStatus(channel, 'active', changedPool)
  }

  const canBoost = computed(() => isFullChannelPool(pool.value))
  const boost = async (channel: Channel) => {
    if (!isFullChannelPool(pool.value)) {
      notify('Promotion not supported for Gemini/Chat channels', 'error')
      return
    }
    try {
      await api.setChannelPromotion(pool.value, channel.index, BOOST_SECONDS)
      await refresh()
      notify(t('channel.prioritySet', { name: channel.name }), 'success')
    } catch (error) {
      report('orchestration.setPriorityFailed', error)
    }
  }

  // The last active channel stays.
  const canDelete = (channel: Channel) => !isActive(channel) || inUse.value.filter(isActive).length > 1

  return { inUse, reserve, isSavingOrder, saveOrder, setStatus, resume, canBoost, boost, canDelete }
}

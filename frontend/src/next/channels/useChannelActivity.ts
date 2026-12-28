import { computed, ref, type Ref } from 'vue'
import i18n from '../../plugins/i18n'
import {
  api,
  type Channel,
  type ChannelConcurrencyEntry,
  type ChannelPool,
  type ChannelSuspension
} from '../../services/api'

interface UseChannelActivityOptions {
  pool: Ref<ChannelPool>
  channels: Ref<Channel[]>
  notify: (message: string, type: 'error') => void
}

// What goes on at the channels right now: pauses that a failover rule started, and requests that run.
export const useChannelActivity = ({ pool, channels, notify }: UseChannelActivityOptions) => {
  const suspensions = ref<ChannelSuspension[]>([])
  const running = ref<ChannelConcurrencyEntry[]>([])
  const hasLimit = computed(() => channels.value.some(({ maxConcurrent }) => maxConcurrent))

  const refresh = async () => {
    const [paused, load] = await Promise.all([
      api.getChannelSuspensions(),
      hasLimit.value ? api.getChannelConcurrency() : { channels: [] }
    ])
    suspensions.value = paused.suspensions
    running.value = load.channels
  }

  const suspensionOf = ({ index }: Channel) =>
    suspensions.value.find(({ channelId, channelType }) => channelId === index && channelType === pool.value)
  const endSuspension = async ({ index }: Channel) => {
    try {
      await api.clearChannelSuspension(pool.value, index)
      await refresh()
      return true
    } catch (error) {
      const reason = error instanceof Error ? error.message : String(error)
      notify(i18n.global.t('orchestration.setStatusFailed', { error: reason }), 'error')
      return false
    }
  }
  const concurrencyOf = ({ id }: Channel) =>
    running.value.find(entry => entry.pool === pool.value && entry.channelId === id)

  return { refresh, suspensionOf, endSuspension, concurrencyOf }
}

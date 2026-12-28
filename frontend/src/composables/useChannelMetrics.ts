import { onMounted, ref, watch, type Ref } from 'vue'
import { api, type Channel, type ChannelMetrics, type ChannelPool, type ModelCooldownEntry } from '../services/api'

interface UseChannelMetricsOptions {
  pool: Ref<ChannelPool>
  onError: (message: string) => void
}

// How the channels of a pool did lately, and which of them are avoided because they answered with a wrong model.
export const useChannelMetrics = ({ pool, onError }: UseChannelMetricsOptions) => {
  const metrics = ref<ChannelMetrics[]>([])
  const modelCooldowns = ref<ModelCooldownEntry[]>([])
  const isLoaded = ref(false)

  const isLoading = ref(false)
  let isQueued = false
  const refresh = async () => {
    if (isLoading.value) {
      isQueued = true
      return
    }
    isLoading.value = true
    const requested = pool.value
    try {
      const [loaded, stats] = await Promise.all([api.getChannelMetrics(requested), api.getSchedulerStats(requested)])
      if (requested !== pool.value) return
      metrics.value = loaded
      modelCooldowns.value = stats.modelCooldowns ?? []
      isLoaded.value = true
    } catch (error) {
      console.error('Failed to load metrics:', error)
    } finally {
      isLoading.value = false
      if (isQueued) {
        isQueued = false
        void refresh()
      }
    }
  }
  onMounted(refresh)
  watch(pool, () => {
    isLoaded.value = false
    metrics.value = []
    modelCooldowns.value = []
    void refresh()
  })

  const metricsOf = ({ id, index }: Channel): ChannelMetrics | undefined =>
    (id?.trim() && metrics.value.find(entry => entry.channelId === id)) ||
    metrics.value.find(entry => entry.channelIndex === index)

  const isClearingCooldown = ref(false)
  // No channel ends all of them, a channel and a model just that one.
  const clearModelCooldown = async (channelId?: string, model?: string) => {
    isClearingCooldown.value = true
    try {
      await api.clearModelCooldown(channelId, model)
      await refresh()
    } catch (error) {
      onError(error instanceof Error ? error.message : String(error))
    } finally {
      isClearingCooldown.value = false
    }
  }

  return {
    modelCooldowns,
    isLoading,
    isLoaded,
    refresh,
    metricsOf,
    isClearingCooldown,
    clearModelCooldown
  }
}

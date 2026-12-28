import { onMounted, onUnmounted, watch, type Ref } from 'vue'
import type { ChannelPool } from '../services/api'

const CHANNELS_INTERVAL_MS = 5000
const METRICS_INTERVAL_MS = 15000 // less often, because it can be heavier

interface UseChannelRefreshOptions {
  pool: Ref<ChannelPool | null> // the pool on screen, null when another page is open
  enabled: Ref<boolean>
  refreshChannels: () => Promise<unknown>
  refreshMetrics: () => Promise<unknown>
}

// Keeps the channels on screen up to date while the browser tab is visible.
export const useChannelRefresh = ({ pool, enabled, refreshChannels, refreshMetrics }: UseChannelRefreshOptions) => {
  const oneAtATime = (what: string, refresh: () => Promise<unknown>) => {
    let running = false
    return async () => {
      if (running || !enabled.value || !pool.value || document.visibilityState === 'hidden') return
      running = true
      try {
        await refresh()
      } catch (error) {
        console.warn(`auto-refresh ${what} failed:`, error)
      } finally {
        running = false
      }
    }
  }
  const channels = oneAtATime('channels', refreshChannels)
  const metrics = oneAtATime('metrics', refreshMetrics)

  let timers: ReturnType<typeof setInterval>[] = []
  const stop = () => {
    timers.forEach(clearInterval)
    timers = []
  }
  const start = () => {
    stop()
    timers = [
      setInterval(() => void channels(), CHANNELS_INTERVAL_MS),
      setInterval(() => void metrics(), METRICS_INTERVAL_MS)
    ]
  }
  watch(enabled, isEnabled => (isEnabled ? start() : stop()), { immediate: true })

  watch(
    [pool, enabled],
    async () => {
      await channels()
      await metrics()
    },
    { immediate: true }
  )

  const onVisibilityChange = () => {
    if (document.visibilityState === 'hidden') return stop()
    if (!enabled.value) return
    start()
    void channels()
    void metrics()
  }
  onMounted(() => document.addEventListener('visibilitychange', onVisibilityChange))
  onUnmounted(() => {
    stop()
    document.removeEventListener('visibilitychange', onVisibilityChange)
  })
}

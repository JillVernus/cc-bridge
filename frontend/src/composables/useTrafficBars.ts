import { computed, onUnmounted, ref, shallowRef, watch, type Ref } from 'vue'
import { api, type PortalDataScope, type StatsHistoryDataPoint } from '../services/api'
import { trafficBars } from '../utils/trafficBars'
import type { DateUnit } from './useLogDateRange'
import type { FinishedRequests } from './useRequestLogs'

const RELOAD_DELAY_MS = 15_000

interface UseTrafficBarsOptions {
  totalRequests: Ref<number | undefined> // of the period; when it changes, the bars are out of date
  finished: Ref<FinishedRequests>
  range: Ref<{ from: string; to: string }>
  unit: Ref<DateUnit>
  scope: Ref<PortalDataScope>
  showsNow: Ref<boolean>
}

// How the requests of a period are spread over it.
export const useTrafficBars = ({ totalRequests, finished, range, unit, scope, showsNow }: UseTrafficBarsOptions) => {
  const points = shallowRef<StatsHistoryDataPoint[]>([])
  const finishedAtLoad = ref({ requests: 0, failed: 0 })
  let loads = 0

  const load = async () => {
    const current = ++loads
    const before = { ...finished.value }
    try {
      const { from, to } = range.value
      const { dataPoints } = await api.getStatsHistory('period', undefined, from, to, scope.value)
      if (current !== loads) return
      points.value = dataPoints ?? []
      finishedAtLoad.value = before
    } catch (error) {
      console.error('Failed to load traffic:', error)
    }
  }

  let timer: ReturnType<typeof setTimeout> | undefined
  const cancelReload = () => {
    clearTimeout(timer)
    timer = undefined
  }
  watch(
    [range, scope],
    () => {
      cancelReload()
      points.value = []
      load()
    },
    { immediate: true }
  )
  watch(totalRequests, () => {
    timer ??= setTimeout(() => {
      timer = undefined
      load()
    }, RELOAD_DELAY_MS)
  })
  onUnmounted(cancelReload)

  // Requests that finish between two loads are added to the newest bar.
  return computed(() => {
    const bars = trafficBars(points.value, range.value, unit.value)
    const newest = showsNow.value && bars.find(({ end }) => end > Date.now())
    if (newest) {
      newest.requests += finished.value.requests - finishedAtLoad.value.requests
      newest.failed += finished.value.failed - finishedAtLoad.value.failed
    }
    return bars
  })
}

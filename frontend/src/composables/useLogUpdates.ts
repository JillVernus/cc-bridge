import { computed, onMounted, onUnmounted, ref, watch, type Ref } from 'vue'
import type { PortalDataScope } from '../services/api'
import { loadStored, saveStored } from '../utils/storage'
import { useLogStream, type ConnectionState, type UseLogStreamOptions } from './useLogStream'

type LogStreamHandlers = Pick<
  UseLogStreamOptions,
  'onLogCreated' | 'onLogUpdated' | 'onLogDebugData' | 'onSubscriptionQuota'
>

interface UseLogUpdatesOptions extends LogStreamHandlers {
  scope: Ref<PortalDataScope | undefined>
  sync: () => void // load the rows and the statistics
  syncStats: () => void
}

const STREAM_KEY = 'requestlog-sse-enabled'
const INTERVAL_KEY = 'requestlog-auto-refresh-interval'
const DEFAULT_INTERVAL_SECONDS = 3
const STATS_INTERVAL_MS = 15000
const POLLING_FALLBACK_DELAY_MS = 3000 // short interruptions of the stream do not start polling

const loadInterval = () => {
  const saved = loadStored<number>(INTERVAL_KEY)
  return saved && saved >= 1 && saved <= 60 ? saved : DEFAULT_INTERVAL_SECONDS
}

// Keeps the log page up to date: by the event stream, or by polling when that is turned off or does not connect.
// Nothing runs while the page is hidden.
export const useLogUpdates = ({ scope, sync, syncStats, ...handlers }: UseLogUpdatesOptions) => {
  const streamEnabled = ref(loadStored<boolean>(STREAM_KEY) !== false)
  const streamState = ref<ConnectionState>('disconnected')
  const isLive = computed(() => streamState.value === 'connected')
  const pollingEnabled = ref(!streamEnabled.value)
  const pollingInterval = ref(loadInterval()) // seconds
  let streamPaused = false
  let pollingTimer: ReturnType<typeof setInterval> | undefined
  let statsTimer: ReturnType<typeof setInterval> | undefined
  let fallbackTimer: ReturnType<typeof setTimeout> | undefined

  const isHidden = () => document.visibilityState === 'hidden'

  const stopTimers = () => {
    clearInterval(pollingTimer)
    clearInterval(statsTimer)
    clearTimeout(fallbackTimer)
  }
  const startPolling = () => {
    clearInterval(pollingTimer)
    if (pollingEnabled.value && !isHidden()) pollingTimer = setInterval(sync, pollingInterval.value * 1000)
  }
  const pollUnlessLiveSoon = () => {
    clearTimeout(fallbackTimer)
    fallbackTimer = setTimeout(() => {
      if (!streamEnabled.value || isLive.value) return
      pollingEnabled.value = true
      startPolling()
    }, POLLING_FALLBACK_DELAY_MS)
  }

  const onConnectionChange = (state: ConnectionState) => {
    streamState.value = state
    stopTimers()
    if (isHidden()) return
    pollingEnabled.value = false
    if (state === 'connected') {
      // The events do not carry everything in the statistics.
      statsTimer = setInterval(syncStats, STATS_INTERVAL_MS)
      sync()
    } else {
      pollUnlessLiveSoon()
    }
  }
  const stream = useLogStream({ ...handlers, onConnectionChange })
  const connect = () => stream.connect(scope.value ?? null)

  const setStreamEnabled = (enabled: boolean) => {
    streamEnabled.value = enabled
    saveStored(STREAM_KEY, enabled)
  }
  const toggleStream = () => {
    setStreamEnabled(!streamEnabled.value)
    if (streamEnabled.value) {
      connect()
      return
    }
    stream.disconnect()
    pollingEnabled.value = true
    startPolling()
  }
  const togglePolling = () => {
    if (!pollingEnabled.value && streamEnabled.value) {
      toggleStream() // polling replaces the stream
      return
    }
    pollingEnabled.value = !pollingEnabled.value
    startPolling()
  }
  const setPollingInterval = (seconds: number) => {
    pollingInterval.value = seconds
    saveStored(INTERVAL_KEY, seconds)
    startPolling()
  }

  const onVisibilityChange = () => {
    stopTimers()
    if (isHidden()) {
      if (streamEnabled.value && streamState.value !== 'disconnected') {
        streamPaused = true
        stream.disconnect()
      }
      return
    }
    if (!streamEnabled.value) {
      startPolling()
      return
    }
    if (isLive.value) {
      onConnectionChange('connected') // connected while hidden, for example when opened in a background tab
      return
    }
    if (streamPaused) {
      streamPaused = false
      connect()
    }
    pollUnlessLiveSoon()
  }

  watch(scope, () => {
    if (streamEnabled.value) connect()
  })

  onMounted(() => {
    if (streamEnabled.value) connect()
    else startPolling()
    document.addEventListener('visibilitychange', onVisibilityChange)
  })
  onUnmounted(() => {
    document.removeEventListener('visibilitychange', onVisibilityChange)
    stream.disconnect()
    stopTimers()
  })

  return {
    streamEnabled,
    streamState,
    isLive,
    pollingEnabled,
    pollingInterval,
    toggleStream,
    togglePolling,
    setPollingInterval
  }
}

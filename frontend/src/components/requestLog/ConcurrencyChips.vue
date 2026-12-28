<template>
  <!-- One chip per concurrency-limited channel: slots in use and requests waiting -->
  <v-tooltip v-for="channel in chips" :key="channel.key" location="top">
    <template v-slot:activator="{ props }">
      <v-chip v-bind="props" class="mr-2" size="small" variant="tonal" :color="channel.color">
        <v-icon size="14" class="mr-1">mdi-traffic-light</v-icon>
        {{ channel.label }}
      </v-chip>
    </template>
    <div>{{ channel.tooltip }}</div>
    <div>{{ channel.queueLine }}</div>
  </v-tooltip>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type ChannelConcurrencyEntry } from '../../services/api'

const REFRESH_INTERVAL = 3000

const { t } = useI18n()
const channels = ref<ChannelConcurrencyEntry[]>([])

const refresh = async () => {
  if (document.visibilityState === 'hidden') return
  try {
    channels.value = (await api.getChannelConcurrency()).channels
  } catch (error) {
    console.error('Failed to load channel concurrency:', error)
  }
}

const chipColor = ({ queued, inFlight, limit }: ChannelConcurrencyEntry) => {
  if (queued > 0) return 'warning'
  return inFlight >= limit ? 'info' : undefined
}

const chips = computed(() =>
  channels.value.map(channel => {
    const { pool, name, limit, inFlight, queued } = channel
    return {
      key: `${pool}:${channel.channelId}`,
      label: `${name} ${inFlight}/${limit}${queued > 0 ? ` · ${queued}` : ''}`,
      color: chipColor(channel),
      tooltip: t('channelConcurrency.chipTooltip', { pool: t(`channelConcurrency.pools.${pool}`), inFlight, limit }),
      queueLine: channel.queueEnabled
        ? t('channelConcurrency.chipQueued', { count: queued })
        : t('channelConcurrency.chipNoQueue')
    }
  })
)

let timer: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  refresh()
  timer = setInterval(refresh, REFRESH_INTERVAL)
})
onUnmounted(() => clearInterval(timer))
</script>

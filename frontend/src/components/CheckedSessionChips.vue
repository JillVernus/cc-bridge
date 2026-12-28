<template>
  <!-- One chip per channel with model degrade detection: the time to its next check -->
  <v-tooltip v-for="channel in channels" :key="channel.channelId" location="top">
    <template v-slot:activator="{ props }">
      <v-chip
        v-bind="props"
        tag="button"
        type="button"
        class="mr-2 checked-session-chip"
        size="small"
        variant="tonal"
        :color="channel.color"
        @click="openChannelId = channel.channelId"
      >
        <v-icon size="14" class="mr-1">{{ channel.icon }}</v-icon>
        {{ channels.length > 1 ? `${channel.name} · ${channel.label}` : channel.label }}
      </v-chip>
    </template>
    {{ t('checkedSessions.chipTooltip', { name: channel.name }) }}
  </v-tooltip>

  <v-dialog v-model="open" max-width="860">
    <v-card v-if="openChannel">
      <v-card-title class="text-wrap">{{ t('checkedSessions.title', { name: openChannel.name }) }}</v-card-title>
      <v-card-subtitle class="text-wrap">
        {{ t('checkedSessions.subtitle', { minutes: openChannel.checkMinutes }) }}
        <template v-if="openChannel.searching"> · {{ t('checkedSessions.searchingMore') }}</template>
      </v-card-subtitle>
      <v-card-text>
        <v-table v-if="openChannel.sessions.length" density="compact">
          <thead>
            <tr>
              <th>{{ t('checkedSessions.account') }}</th>
              <th>{{ t('checkedSessions.model') }}</th>
              <th>{{ t('checkedSessions.usedBy') }}</th>
              <th>{{ t('checkedSessions.lastCheck') }}</th>
              <th>{{ t('checkedSessions.nextCheck') }}</th>
              <th>{{ t('checkedSessions.usableFor') }}</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="item in openChannel.sessions" :key="`${item.model} ${item.session}`">
              <td class="account-cell" :title="item.session">
                {{ item.account || t('checkedSessions.unknownAccount') }}
              </td>
              <td class="text-no-wrap">{{ item.model }}</td>
              <td>{{ sessionUsers(item.usedBy, apiKeyNames) || t('checkedSessions.spare') }}</td>
              <td class="text-no-wrap">{{ t('checkedSessions.ago', { time: formatClock(item.checkedAgo) }) }}</td>
              <td class="text-no-wrap">{{ nextCheckLabel(item) }}</td>
              <td class="text-no-wrap">{{ formatClock(item.expiresIn) }}</td>
            </tr>
          </tbody>
        </v-table>
        <p v-else>{{ t(openChannel.searching ? 'checkedSessions.emptySearching' : 'checkedSessions.empty') }}</p>
        <p class="text-caption text-medium-emphasis mt-4">{{ t('checkedSessions.hint') }}</p>
      </v-card-text>
      <v-card-actions>
        <v-spacer />
        <v-btn @click="open = false">{{ t('common.close') }}</v-btn>
      </v-card-actions>
    </v-card>
  </v-dialog>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { api, type CheckedSession, type CheckedSessionsChannel } from '../services/api'
import {
  advanceSessions,
  alignSessions,
  formatClock,
  nextSessionCheck,
  sessionUsers,
  type NextCheck
} from '../utils/checkedSessions'

const REFRESH_INTERVAL = 3000

defineProps<{ apiKeyNames: Record<string, string> }>()

const { t } = useI18n()

const loaded = ref<CheckedSessionsChannel[]>([])
const startedAt = Date.now()
const tick = ref(0) // whole seconds since then
const openChannelId = ref<string | null>(null)

const refresh = async () => {
  if (document.visibilityState === 'hidden') return
  try {
    const { channels } = await api.getCheckedSessions()
    const sinceStart = (Date.now() - startedAt) / 1000
    loaded.value = channels.map(channel => {
      const previous = loaded.value.find(({ channelId }) => channelId === channel.channelId)?.sessions ?? []
      return { ...channel, sessions: alignSessions(channel.sessions, sinceStart, previous) }
    })
  } catch (error) {
    console.error('Failed to load checked sessions:', error)
  }
}

const chipStyles: Record<NextCheck['state'], { icon: string; color?: string }> = {
  countdown: { icon: 'mdi-shield-check', color: 'success' },
  due: { icon: 'mdi-shield-check' },
  checking: { icon: 'mdi-shield-sync', color: 'info' },
  searching: { icon: 'mdi-shield-search', color: 'warning' },
  none: { icon: 'mdi-shield-outline' }
}

const channels = computed(() =>
  loaded.value.map(channel => {
    const sessions = advanceSessions(channel.sessions, tick.value)
    const next = nextSessionCheck({ searching: channel.searching, sessions })
    const time = next.state === 'countdown' ? formatClock(next.seconds) : ''
    const count = sessions.filter(session => session.conversations > 0).length
    const inUse = count ? `${t('checkedSessions.chip.inUse', { count })} · ` : ''
    const label = inUse + t(`checkedSessions.chip.${next.state}`, { time })
    return { ...channel, sessions, ...chipStyles[next.state], label }
  })
)

const openChannel = computed(() => channels.value.find(channel => channel.channelId === openChannelId.value))
const open = computed({
  get: () => !!openChannel.value,
  set: value => {
    if (!value) openChannelId.value = null
  }
})

const nextCheckLabel = (item: CheckedSession) => {
  if (item.checking) return t('checkedSessions.checkingNow')
  return item.nextCheckIn > 0 ? formatClock(item.nextCheckIn) : t('checkedSessions.onNextRequest')
}

let refreshTimer: ReturnType<typeof setInterval> | undefined
let clockTimer: ReturnType<typeof setInterval> | undefined

onMounted(() => {
  refresh()
  refreshTimer = setInterval(refresh, REFRESH_INTERVAL)
  clockTimer = setInterval(() => {
    tick.value = Math.round((Date.now() - startedAt) / 1000)
  }, 1000)
})

onUnmounted(() => {
  clearInterval(refreshTimer)
  clearInterval(clockTimer)
})
</script>

<style scoped>
.checked-session-chip {
  font-variant-numeric: tabular-nums;
}

.account-cell {
  font-family: monospace;
  font-size: 0.75rem;
  word-break: break-all;
}
</style>

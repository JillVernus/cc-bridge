<template>
  <div class="action-bar mb-4">
    <!-- Live indicator (clickable to toggle SSE) -->
    <v-tooltip
      :text="streamEnabled ? t('requestLog.clickToDisableSSE') : t('requestLog.clickToEnableSSE')"
      location="top"
    >
      <template v-slot:activator="{ props }">
        <v-chip
          v-if="streamEnabled && streamState === 'connected'"
          v-bind="props"
          color="success"
          size="small"
          variant="flat"
          class="mr-2 live-indicator clickable-chip"
          @click="emit('toggleStream')"
        >
          <v-icon size="12" class="mr-1 pulse-icon">mdi-circle</v-icon>
          Live
        </v-chip>
        <v-chip
          v-else-if="streamEnabled && streamState === 'connecting'"
          v-bind="props"
          color="warning"
          size="small"
          variant="tonal"
          class="mr-2 clickable-chip"
          @click="emit('toggleStream')"
        >
          <v-icon size="14" class="mr-1 spin">mdi-loading</v-icon>
          Connecting...
        </v-chip>
        <v-chip
          v-else
          v-bind="props"
          color="grey"
          size="small"
          variant="tonal"
          class="mr-2 clickable-chip"
          @click="emit('toggleStream')"
        >
          <v-icon size="12" class="mr-1">mdi-circle-outline</v-icon>
          {{ t('requestLog.polling') }}
        </v-chip>
      </template>
    </v-tooltip>
    <!-- Auto-refresh toggle: same small clickable chip as the live indicator, so the state reads
         as one icon and the wording moves into the tooltip -->
    <v-tooltip
      :text="pollingEnabled ? t('requestLog.autoRefreshing') : t('requestLog.autoRefreshOff')"
      location="top"
    >
      <template v-slot:activator="{ props }">
        <v-chip
          v-bind="props"
          :color="pollingEnabled ? 'info' : 'grey'"
          size="small"
          :variant="pollingEnabled ? 'flat' : 'tonal'"
          class="mr-2 clickable-chip auto-refresh-chip"
          :aria-label="pollingEnabled ? t('requestLog.autoRefreshing') : t('requestLog.autoRefreshOff')"
          @click="emit('togglePolling')"
        >
          <v-icon size="14" :class="{ spin: pollingEnabled && streamState !== 'connected' }">{{
            pollingEnabled ? 'mdi-sync' : 'mdi-sync-off'
          }}</v-icon>
        </v-chip>
      </template>
    </v-tooltip>
    <v-spacer />
    <slot />
    <v-chip class="mr-2" size="small" variant="tonal">
      {{ t('requestLog.totalRecords', { count: total }) }}
    </v-chip>
    <v-btn icon variant="text" size="small" class="neo-btn" @click="emit('openSettings')">
      <v-icon size="20">mdi-cog</v-icon>
    </v-btn>
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { ConnectionState } from '../../composables/useLogStream'

defineProps<{
  streamEnabled: boolean
  streamState: ConnectionState
  pollingEnabled: boolean
  total: number
}>()
const emit = defineEmits<{ toggleStream: []; togglePolling: []; openSettings: [] }>()

const { t } = useI18n()
</script>

<style scoped src="./shared.css"></style>

<style scoped>
/* Live indicator pulse animation */
.live-indicator {
  font-weight: 600;
}

.clickable-chip {
  cursor: pointer;
  transition: opacity 0.2s;
}

.clickable-chip:hover {
  opacity: 0.8;
}

/* Icon-only chip: the default chip padding is sized for a label */
.auto-refresh-chip {
  padding-inline: 6px;
}

.pulse-icon {
  animation: pulse 1.5s ease-in-out infinite;
}

/* Spinning animation for sync icon */
.spin {
  animation: spin 1.5s linear infinite;
}

.action-bar {
  display: flex;
  align-items: center;
  padding: 12px 16px;
  background: rgb(var(--v-theme-surface));
  border: 2px solid rgb(var(--v-theme-on-surface));
  box-shadow: 4px 4px 0 0 rgb(var(--v-theme-on-surface));
}

.v-theme--dark .action-bar {
  border-color: rgba(255, 255, 255, 0.7);
  box-shadow: 4px 4px 0 0 rgba(255, 255, 255, 0.7);
}

@media (max-width: 600px) {
  /* Action bar - stack elements */
  .action-bar {
    flex-wrap: wrap;
    gap: 8px;
    padding: 8px !important;
  }
}

@keyframes pulse {
  0%,
  100% {
    opacity: 1;
  }

  50% {
    opacity: 0.4;
  }
}

@keyframes spin {
  from {
    transform: rotate(0deg);
  }

  to {
    transform: rotate(360deg);
  }
}
</style>

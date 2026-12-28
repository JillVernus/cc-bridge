<template>
  <div class="mobile-log-list">
    <v-progress-linear v-if="requests.loading" indeterminate color="primary" class="mb-2" />
    <div v-else-if="requests.logs.length === 0" class="text-center pa-8 text-grey">
      {{ t('requestLog.noData') }}
    </div>

    <v-card
      v-for="item in requests.logs"
      :key="item.id"
      role="article"
      :aria-label="cardLabel(item)"
      variant="outlined"
      class="mobile-log-card mb-3"
      :class="{
        'pending-card': item.status === 'pending',
        'session-check-card': sessionCheckKind(item),
        'card-enter': requests.newIds.has(item.id),
        'card-flash': requests.updatedIds.has(item.id)
      }"
      @click="emit('open', item)"
    >
      <div class="mobile-card-header d-flex align-center justify-space-between pa-3 pb-2">
        <div class="d-flex align-center ga-2">
          <div
            v-if="item.status === 'pending'"
            class="skeleton-bar"
            style="width: 52px; height: 24px; border-radius: 12px"
          />
          <v-chip v-else size="small" :color="statusColor(item.status)" variant="flat">{{ statusLabel(item) }}</v-chip>
          <v-icon v-if="item.hasDebugData" size="16" color="info">mdi-bug-outline</v-icon>
        </div>
        <span class="text-caption text-grey">{{ formatLogTime(item.initialTime) }}</span>
      </div>

      <div class="mobile-card-section px-3 pb-2">
        <div class="d-flex align-center justify-space-between">
          <div class="text-body-2">
            <v-icon size="16" class="mr-1">mdi-head-snowflake-outline</v-icon>
            {{ displayModel(item) || t('common.unknown') }}
            <v-tooltip v-if="item.reasoningEffort" location="top">
              <template v-slot:activator="{ props: tooltip }">
                <LogEffortBadge v-bind="tooltip" :effort="item.reasoningEffort" />
              </template>
              <LogEffortDetails :effort="item.reasoningEffort" />
            </v-tooltip>
          </div>
          <div v-if="isAdmin" class="text-caption text-grey">
            <v-icon size="14" class="mr-1">mdi-cloud-outline</v-icon>
            {{ channelDisplayName(item) }}
          </div>
        </div>
      </div>

      <v-divider />

      <div class="mobile-card-section px-3 py-2">
        <div class="text-caption">
          <div class="d-flex align-center mb-1">
            <v-icon size="14" class="mr-1">mdi-chat-processing-outline</v-icon>
            <span class="text-grey mr-1">{{ t('requestLog.sessionId') }}:</span>
            <v-tooltip :disabled="!item.sessionId" :text="item.sessionId" location="top" max-width="400">
              <template v-slot:activator="{ props: tooltip }">
                <span v-bind="tooltip" class="text-truncate">{{ item.sessionId || '-' }}</span>
              </template>
            </v-tooltip>
          </div>
          <div class="d-flex align-center">
            <v-icon size="14" class="mr-1">mdi-laptop</v-icon>
            <span class="text-grey mr-1">{{ t('requestLog.client') }}:</span>
            <v-chip v-if="sessionCheckKind(item)" size="x-small" variant="flat" color="info">
              <v-icon start size="12">mdi-shield-search</v-icon>
              {{ t(`requestLog.sessionCheck.${sessionCheckKind(item)}`) }}
            </v-chip>
            <v-tooltip v-else :disabled="!item.clientId" :text="item.clientId" location="top" max-width="400">
              <template v-slot:activator="{ props: tooltip }">
                <span v-bind="tooltip" class="text-truncate">{{ item.clientId || '-' }}</span>
              </template>
            </v-tooltip>
          </div>
        </div>
      </div>

      <v-divider />

      <div class="mobile-card-section px-3 py-2">
        <div class="d-flex justify-space-between text-caption mb-1">
          <span>
            <v-icon size="14" class="mr-1">mdi-clock-outline</v-icon>
            {{ timingLine(item) }}
          </span>
        </div>
        <div class="d-flex justify-space-between text-caption">
          <span>
            <v-icon size="14" class="mr-1">mdi-message-outline</v-icon>
            In: {{ formatNumber(item.inputTokens) }} | Out: {{ formatNumber(item.outputTokens) }}
          </span>
          <span v-if="item.price" class="text-success">
            <v-icon size="14" class="mr-1">mdi-currency-usd</v-icon>
            {{ formatRequestPrice(item.price) }}
          </span>
        </div>
        <div class="d-flex justify-space-between text-caption mt-1">
          <span class="cache-create-color">
            <v-icon size="14" class="mr-1">mdi-database-plus</v-icon>
            {{ t('requestLog.cacheCreation') }}: {{ formatNumber(item.cacheCreationInputTokens) }}
          </span>
          <span class="cache-hit-color">
            <v-icon size="14" class="mr-1">mdi-database-check</v-icon>
            {{ t('requestLog.cacheHit') }}: {{ formatNumber(item.cacheReadInputTokens) }}
          </span>
        </div>
      </div>
    </v-card>

    <LogPager :requests="requests" class="mobile-pagination justify-center pa-4" text-class="text-grey" />
  </div>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { RequestLogs } from '../../composables/useRequestLogs'
import type { RequestLog } from '../../services/api'
import { sessionCheckKind } from '../../utils/checkedSessions'
import { formatNumber } from '../../utils/format'
import {
  channelDisplayName,
  displayModel,
  formatLogTime,
  formatRequestPrice,
  formatTimings,
  statusColor,
  statusLabel
} from '../../utils/requestLogDisplay'
import LogEffortBadge from './LogEffortBadge.vue'
import LogEffortDetails from './LogEffortDetails.vue'
import LogPager from './LogPager.vue'

const props = defineProps<{ requests: RequestLogs; isAdmin: boolean }>()
const emit = defineEmits<{ open: [item: RequestLog] }>()

const { t } = useI18n()

const cardLabel = (item: RequestLog) => {
  const label = `Request log: ${item.status} status, ${displayModel(item) || item.model} model`
  return props.isAdmin ? `${label}, ${item.channelName} channel` : label
}
const timingLine = (item: RequestLog) => {
  const { firstToken, duration, streaming } = formatTimings(item)
  return `F: ${firstToken} | D: ${duration} | S: ${streaming}`
}
</script>

<style scoped src="./shared.css"></style>

<style scoped>
/* Mobile Card View */
.mobile-log-list {
  padding: 12px;
  position: relative;
}

.mobile-log-card {
  cursor: pointer;
  transition: all 0.2s ease;
  border: 2px solid rgb(var(--v-theme-on-surface));
  box-shadow: 3px 3px 0 0 rgb(var(--v-theme-on-surface));
  border-radius: 0 !important;
  transition:
    transform 0.5s ease-out,
    margin 0.5s ease-out,
    opacity 0.3s ease-out;
}

.v-theme--dark .mobile-log-card {
  border-color: rgba(255, 255, 255, 0.7);
  box-shadow: 3px 3px 0 0 rgba(255, 255, 255, 0.7);
}

.mobile-log-card:active {
  transform: translate(2px, 2px);
  box-shadow: 1px 1px 0 0 rgb(var(--v-theme-on-surface));
}

.v-theme--dark .mobile-log-card:active {
  box-shadow: 1px 1px 0 0 rgba(255, 255, 255, 0.7);
}

.mobile-log-card.session-check-card {
  border-left: 6px solid rgb(var(--v-theme-info));
}

.mobile-log-card.pending-card {
  opacity: 0.7;
}

/* New card slide-in animation */
.mobile-log-card.card-enter {
  animation: card-enter 1s ease-out;
}

/* Updated card flash animation */
.mobile-log-card.card-flash {
  animation: card-flash 2s ease-out;
}

.mobile-card-header {
  background-color: rgba(var(--v-theme-primary), 0.05);
}

.mobile-card-section {
  font-size: 0.875rem;
}

.mobile-pagination {
  border-top: 1px solid rgba(var(--v-theme-on-surface), 0.12);
}

@keyframes card-enter {
  0% {
    background-color: rgba(76, 175, 80, 0.4);
    transform: translateY(-80px);
    opacity: 0;
    margin-bottom: -80px;
  }

  30% {
    transform: translateY(0);
    margin-bottom: 12px;
    opacity: 1;
  }

  50% {
    background-color: rgba(76, 175, 80, 0.2);
  }

  100% {
    background-color: transparent;
    transform: translateY(0);
    margin-bottom: 12px;
    opacity: 1;
  }
}

@keyframes card-flash {
  0% {
    background-color: rgba(255, 193, 7, 0.3);
  }

  50% {
    background-color: rgba(255, 193, 7, 0.15);
  }

  100% {
    background-color: transparent;
  }
}
</style>

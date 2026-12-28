<template>
  <v-data-table
    ref="table"
    :headers="columns.headers"
    :items="requests.logs"
    :loading="requests.loading"
    :items-per-page="requests.pageSize"
    density="compact"
    class="log-table resizable-table"
    :row-props="rowProps"
  >
    <template v-slot:headers="{ columns: headers }">
      <tr>
        <th
          v-for="column in headers"
          :key="column.key ?? column.title"
          :style="{ width: column.width }"
          class="v-data-table__th"
        >
          <div
            :class="[
              column.key === 'status' ? 'resizable-header-last' : 'resizable-header',
              { 'channel-header-filter': column.key === 'providerName' }
            ]"
          >
            <span>{{ column.title }}</span>
            <LogChannelFilter v-if="column.key === 'providerName'" :requests="requests" />
            <div
              v-if="column.key && column.key !== 'status'"
              class="resize-handle"
              @pointerdown="columns.startResize($event, column.key)"
            ></div>
          </div>
        </th>
      </tr>
    </template>

    <template v-slot:item.status="{ item }">
      <LogStatusCell :item="item" />
    </template>

    <template v-slot:item.initialTime="{ item }">
      <span class="text-caption">{{ formatLogTime(item.initialTime) }}</span>
    </template>

    <template v-slot:item.firstTokenDurationMs="{ item }">
      <LogTimingCell :item="item" />
    </template>

    <template v-slot:item.providerName="{ item }">
      <LogChannelCell :item="item" :with-model="columns.isStacked('providerName')" />
    </template>

    <template v-slot:item.model="{ item }">
      <LogModelCell :item="item" />
    </template>

    <template v-slot:item.apiKeyId="{ item }">
      <v-tooltip v-if="apiKeyName(item)" location="top" max-width="300">
        <template v-slot:activator="{ props: tooltip }">
          <v-chip
            v-bind="tooltip"
            size="x-small"
            variant="tonal"
            :color="item.apiKeyId === 0 ? 'warning' : 'primary'"
          >
            {{ apiKeyName(item) }}
          </v-chip>
        </template>
        <span class="id-tooltip">{{
          item.apiKeyId === 0 ? 'Master Key (from .env)' : `ID: ${item.apiKeyId}`
        }}</span>
      </v-tooltip>
      <span v-else class="text-caption mono-text id-cell">—</span>
    </template>

    <template v-slot:item.clientId="{ item }">
      <LogClientCell
        :item="item"
        :aliases="names.clients"
        :with-session="columns.isStacked('clientId')"
        :can-edit-alias="isAdmin"
        @edit-alias="emit('editAlias', $event)"
      />
    </template>

    <template v-slot:item.sessionId="{ item }">
      <v-tooltip v-if="item.sessionId" location="top" max-width="600">
        <template v-slot:activator="{ props: tooltip }">
          <span v-bind="tooltip" class="text-caption mono-text id-cell">{{ shortenId(item.sessionId) }}</span>
        </template>
        <span class="id-tooltip">{{ item.sessionId }}</span>
      </v-tooltip>
      <span v-else class="text-caption mono-text id-cell">—</span>
    </template>

    <template v-slot:item.tokens="{ item }">
      <LogTokensCell :item="item" />
    </template>

    <template v-slot:item.price="{ item }">
      <LogPriceCell :item="item" />
    </template>

    <template v-slot:bottom>
      <LogPager :requests="requests" class="justify-end pa-2" />
    </template>
  </v-data-table>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import type { LogColumns } from '../../composables/useLogColumns'
import type { RequestLogs } from '../../composables/useRequestLogs'
import type { RequestLog } from '../../services/api'
import { sessionCheckKind } from '../../utils/checkedSessions'
import { formatLogTime, shortenId, type LogNames } from '../../utils/requestLogDisplay'
import LogChannelCell from './LogChannelCell.vue'
import LogChannelFilter from './LogChannelFilter.vue'
import LogClientCell from './LogClientCell.vue'
import LogModelCell from './LogModelCell.vue'
import LogPager from './LogPager.vue'
import LogPriceCell from './LogPriceCell.vue'
import LogStatusCell from './LogStatusCell.vue'
import LogTimingCell from './LogTimingCell.vue'
import LogTokensCell from './LogTokensCell.vue'

const props = defineProps<{
  requests: RequestLogs
  columns: LogColumns
  names: LogNames
  isAdmin: boolean
  canOpen: boolean
}>()
const emit = defineEmits<{ open: [item: RequestLog]; editAlias: [userId: string] }>()

const apiKeyName = ({ apiKeyId }: RequestLog) =>
  apiKeyId === undefined || apiKeyId === null ? '' : props.names.apiKeys[apiKeyId]

const rowProps = ({ item }: { item: RequestLog }) => {
  const { newIds, updatedIds } = props.requests
  return {
    class: {
      'row-enter': newIds.has(item.id),
      'row-flash': updatedIds.has(item.id) && !newIds.has(item.id),
      'clickable-row': props.canOpen,
      'session-check-row': !!sessionCheckKind(item)
    },
    onClick: () => {
      if (props.canOpen) emit('open', item)
    }
  }
}

const ROW_SHIFT_MS = 300
const table = ref<{ $el: HTMLElement } | null>(null)
const rowElements = () =>
  Array.from(table.value?.$el.querySelectorAll<HTMLElement>('tbody > tr.v-data-table__tr') ?? [])

// Existing rows glide down when a new one is added: they are first moved back to where they were, then released.
const trackRowShift = () => {
  // Rows render in the same order as the logs.
  const idOfRow = (index: number) => props.requests.logs[index]?.id
  const oldTops = new Map(rowElements().map((row, index) => [idOfRow(index), row.getBoundingClientRect().top]))
  return () => {
    rowElements().forEach((row, index) => {
      const oldTop = oldTops.get(idOfRow(index))
      if (oldTop === undefined) return // the new row, which has an animation of its own
      const distance = oldTop - row.getBoundingClientRect().top
      if (!distance) return
      row.style.transition = 'none'
      row.style.transform = `translateY(${distance}px)`
      requestAnimationFrame(() => {
        row.style.transition = `transform ${ROW_SHIFT_MS}ms ease-out`
        row.style.transform = ''
      })
      window.setTimeout(() => {
        row.style.transition = ''
        row.style.transform = ''
      }, ROW_SHIFT_MS + 50)
    })
  }
}

defineExpose({ trackRowShift })
</script>

<style scoped src="./shared.css"></style>

<style scoped>
.log-table {
  font-family: 'Courier New', monospace;
}

/* Override Vuetify table cell padding for tighter layout */
.log-table :deep(.v-table__wrapper > table > thead > tr > th),
.log-table :deep(.v-table__wrapper > table > tbody > tr > td) {
  padding: 0 4px;
  vertical-align: middle !important;
}

.log-table :deep(th) {
  font-weight: 700 !important;
  font-size: 0.9rem !important;
}

.log-table :deep(td) {
  font-size: 0.9rem !important;
  font-family: inherit !important;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  max-width: 0; /* This forces the cell to respect column width */
}

.log-table :deep(td .text-caption) {
  font-size: 0.9rem !important;
  font-family: inherit !important;
  display: inline-block;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.log-table :deep(td .v-chip) {
  font-size: 0.9rem !important;
  font-family: inherit !important;
  text-transform: none !important;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
}

.log-table :deep(tr.row-flash) {
  animation: row-flash 1s ease-out;
}

.log-table :deep(tr.row-enter) {
  animation: row-enter 1s ease-out;
}

/* Clickable row style */
.log-table :deep(tr.clickable-row) {
  cursor: pointer;
  transition: background-color 0.15s ease;
}

.log-table :deep(tr.clickable-row:hover) {
  background-color: rgba(var(--v-theme-primary), 0.08) !important;
}

/* Requests that cc-bridge sent itself to check upstream sessions */
.log-table :deep(tr.session-check-row > td) {
  background-color: rgba(var(--v-theme-info), 0.08);
}

.log-table :deep(tr.session-check-row > td:first-child) {
  box-shadow: inset 4px 0 0 0 rgb(var(--v-theme-info));
}

/* Resize handle styles */
.resizable-header,
.resizable-header-last {
  position: relative;
  display: block;
  width: 100%;
}

.resizable-table :deep(thead th) {
  position: relative !important;
  overflow: visible !important;
}

/* Ensure resize handles are above adjacent cells */
.resizable-table :deep(thead th:hover) {
  z-index: 20 !important;
}

.resizable-table :deep(thead) {
  position: relative;
  z-index: 10;
}

@media (max-width: 600px) {
  .log-table {
    min-width: 800px;
  }
}

.channel-header-filter {
  display: flex;
  align-items: center;
  gap: 2px;
  min-width: 0;
}

.channel-header-filter > span:first-child {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

@keyframes row-flash {
  0% {
    background-color: rgba(76, 175, 80, 0.4);
  }

  50% {
    background-color: rgba(76, 175, 80, 0.2);
  }

  100% {
    background-color: transparent;
  }
}

@keyframes row-enter {
  0% {
    background-color: rgba(76, 175, 80, 0.4);
    transform: translateY(-20px);
    opacity: 0;
  }

  30% {
    transform: translateY(0);
    opacity: 1;
  }

  50% {
    background-color: rgba(76, 175, 80, 0.2);
  }

  100% {
    background-color: transparent;
    transform: translateY(0);
    opacity: 1;
  }
}
</style>

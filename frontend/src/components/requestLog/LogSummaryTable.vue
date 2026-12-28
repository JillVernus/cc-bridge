<template>
  <div>
    <!-- Three tables, so that only the groups scroll -->
    <div class="summary-table-header-wrapper">
      <table class="summary-table-custom resizable-summary-table" :style="{ width: `${tableWidth}px` }">
        <thead>
          <tr>
            <th
              v-for="column in columns"
              :key="column.key"
              class="resizable-summary-header sortable-header"
              :class="{ 'text-end': column.key !== 'name' }"
              :style="widthOf(column.key)"
              @click="sortBy(column.key)"
            >
              <span class="header-content">
                {{ column.title }}
                <v-icon v-if="sortColumn === column.key" size="14" class="sort-icon">{{
                  sortDirection === 'asc' ? 'mdi-arrow-up' : 'mdi-arrow-down'
                }}</v-icon>
              </span>
              <div class="resize-handle" @pointerdown.stop="startResize($event, column.key)"></div>
            </th>
          </tr>
        </thead>
      </table>
    </div>

    <div class="summary-table-body-wrapper">
      <table class="summary-table-custom" :style="{ width: `${tableWidth}px` }">
        <tbody>
          <tr v-for="[id, values] in sortedGroups" :key="id" :class="{ 'summary-row-flash': changed.has(id) }">
            <td
              class="text-caption font-weight-bold summary-name-cell"
              :style="{ ...widthOf('name'), maxWidth: `${widths.name}px` }"
            >
              <slot name="name" :id="id" />
            </td>
            <LogSummaryCells :values="values" :widths="widths" />
          </tr>
          <tr v-if="sortedGroups.length === 0">
            <td :colspan="columns.length" class="text-center text-caption text-grey">{{ t('common.noData') }}</td>
          </tr>
        </tbody>
      </table>
    </div>

    <div class="summary-table-footer-fixed">
      <table class="summary-table-custom" :style="{ width: `${tableWidth}px` }">
        <tbody>
          <tr class="total-row">
            <td class="text-caption font-weight-bold" :style="widthOf('name')">Total</td>
            <LogSummaryCells :values="total" :widths="widths" class="font-weight-bold" />
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { useColumnWidths } from '../../composables/useColumnWidths'
import {
  sortGroups,
  totalOfGroups,
  type SortDirection,
  type SummaryGroups,
  type SummarySortColumn
} from '../../utils/requestLogSummary'
import LogSummaryCells from './LogSummaryCells.vue'

const props = defineProps<{ groups: SummaryGroups; changed: Set<string>; nameTitle: string }>()

const { t } = useI18n()

const columns = computed<{ key: SummarySortColumn; title: string }[]>(() => [
  { key: 'name', title: props.nameTitle },
  { key: 'requests', title: t('requestLog.requests') },
  { key: 'input', title: t('requestLog.input') },
  { key: 'output', title: t('requestLog.output') },
  { key: 'cacheCreation', title: t('requestLog.cacheCreation') },
  { key: 'cacheHit', title: t('requestLog.cacheHit') },
  { key: 'cacheHitRate', title: t('requestLog.cacheHitRate') },
  { key: 'avgTps', title: t('requestLog.tps') },
  { key: 'cost', title: t('requestLog.cost') }
])

const { widths, startResize } = useColumnWidths({
  storageKey: 'requestlog-summary-column-widths',
  defaults: {
    name: 200,
    requests: 70,
    input: 80,
    output: 80,
    cacheCreation: 80,
    cacheHit: 80,
    cacheHitRate: 60,
    avgTps: 70,
    cost: 80
  },
  minWidth: 50,
  maxWidth: 400
})
const widthOf = (column: string) => ({ width: `${widths.value[column]}px` })
const tableWidth = computed(() => Object.values(widths.value).reduce((sum, width) => sum + width, 0))

const sortColumn = ref<SummarySortColumn>('cost')
const sortDirection = ref<SortDirection>('desc')
const sortBy = (column: SummarySortColumn) => {
  sortDirection.value = sortColumn.value === column && sortDirection.value === 'desc' ? 'asc' : 'desc'
  sortColumn.value = column
}
const sortedGroups = computed(() => sortGroups(props.groups, sortColumn.value, sortDirection.value))
const total = computed(() => totalOfGroups(props.groups))
</script>

<style scoped src="./shared.css"></style>

<style scoped>
/* Fixed footer outside table */
.summary-table-footer-fixed {
  border-top: 2px solid rgb(var(--v-theme-on-surface));
  background: rgba(var(--v-theme-surface-variant), 0.3);
}

.v-theme--dark .summary-table-footer-fixed {
  border-top-color: rgba(255, 255, 255, 0.5);
}

.summary-table-footer-fixed .total-row :deep(td) {
  padding: 6px 8px;
  font-family: 'Courier New', monospace;
}

/* Summary table header wrapper */
.summary-table-header-wrapper {
  overflow: hidden;
}

/* Summary table body wrapper (scrollable) */
.summary-table-body-wrapper {
  max-height: 110px; /* 4 rows (4 × 26px) + 6px buffer */
  overflow-y: auto;
  overflow-x: hidden;
}

/* Custom summary table (replaces v-table) */
.summary-table-custom {
  border-collapse: collapse;
  font-size: 0.75rem;
  font-family: 'Courier New', monospace;
}

.summary-table-custom th {
  font-size: 0.75rem !important;
  font-weight: 700 !important;
  font-family: 'Courier New', monospace !important;
  padding: 6px 8px !important;
  text-align: left;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  position: relative;
}

.summary-table-custom :deep(td) {
  padding: 4px 8px !important;
  font-family: 'Courier New', monospace !important;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

/* Name cell with proper ellipsis */
.summary-name-cell {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* Resizable summary headers */
.resizable-summary-header {
  position: relative;
}

/* Sortable header styles */
.sortable-header {
  cursor: pointer;
  user-select: none;
}

.sortable-header:hover {
  background: rgba(var(--v-theme-primary), 0.08);
}

.sortable-header .header-content {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.sortable-header .sort-icon {
  opacity: 0.7;
}

.resizable-summary-table .resize-handle {
  position: absolute;
  top: 0;
  right: -12px;
  bottom: 0;
  width: 24px;
  cursor: col-resize;
  touch-action: none;
  user-select: none;
  z-index: 100;
  background: transparent;
  transition: all 0.2s ease;
}

.resizable-summary-table .resize-handle::before {
  content: '';
  position: absolute;
  top: 50%;
  left: 50%;
  transform: translate(-50%, -50%);
  width: 2px;
  height: 0;
  background: rgb(var(--v-theme-primary));
  border-radius: 2px;
  transition: height 0.2s ease;
}

.resizable-summary-table .resize-handle:hover {
  background: rgba(var(--v-theme-primary), 0.2);
  width: 24px;
  right: -12px;
}

.resizable-summary-table .resize-handle:hover::before {
  height: 18px;
}

.total-row :deep(td) {
  padding: 6px 8px !important;
}

/* Summary table row flash animation */
.summary-table-custom tr.summary-row-flash {
  animation: row-flash 1s ease-out;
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
</style>

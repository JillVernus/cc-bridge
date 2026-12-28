<template>
  <div ref="container" class="top-panels-container mb-4">
    <div class="panel-wrapper" :style="{ width: `${panels.summaryWidth}%` }">
      <slot />
    </div>

    <div v-if="!panels.collapsed" class="panel-splitter" @pointerdown="panels.startResize">
      <div class="splitter-handle"></div>
    </div>
    <div v-else class="panel-splitter-spacer"></div>

    <div
      class="panel-wrapper date-filter-panel"
      :class="{ collapsed: panels.collapsed }"
      :style="{ width: `${panels.dateFilterWidth}%` }"
    >
      <v-card class="summary-card date-filter-card" density="compact">
        <div v-if="panels.collapsed" class="date-filter-collapsed d-flex align-center justify-center">
          <v-btn icon variant="text" size="small" class="collapse-toggle-btn" @click="panels.toggleCollapsed">
            <v-icon size="20">mdi-chevron-double-left</v-icon>
          </v-btn>
        </div>
        <div v-else class="date-filter d-flex flex-column align-center justify-center pa-2">
          <v-btn
            icon
            variant="text"
            size="x-small"
            class="collapse-toggle-btn date-filter-collapse-btn"
            @click="panels.toggleCollapsed"
          >
            <v-icon size="18">mdi-chevron-double-right</v-icon>
          </v-btn>
          <v-btn-toggle
            :model-value="period.unit"
            mandatory
            density="compact"
            class="unit-toggle mb-2"
            @update:model-value="period.setUnit"
          >
            <v-btn value="day" size="x-small">{{ t('requestLog.unitDay') }}</v-btn>
            <v-btn value="week" size="x-small">{{ t('requestLog.unitWeek') }}</v-btn>
            <v-btn value="month" size="x-small">{{ t('requestLog.unitMonth') }}</v-btn>
          </v-btn-toggle>
          <div class="date-year">{{ period.year }}</div>
          <div class="date-nav d-flex align-center">
            <v-btn icon variant="text" size="small" class="neo-btn" @click="period.previous">
              <v-icon size="20">mdi-chevron-left</v-icon>
            </v-btn>
            <div class="date-month mx-2">{{ period.month }}</div>
            <v-btn icon variant="text" size="small" class="neo-btn" :disabled="period.isCurrent" @click="period.next">
              <v-icon size="20">mdi-chevron-right</v-icon>
            </v-btn>
          </div>
          <div class="date-days">{{ period.days }}</div>
        </div>
      </v-card>
    </div>
  </div>
</template>

<script setup lang="ts">
import { reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { LogDateRange } from '../../composables/useLogDateRange'
import { useLogPanels } from '../../composables/useLogPanels'

defineProps<{ period: LogDateRange }>()

const { t } = useI18n()
const container = ref<HTMLElement | null>(null)
const panels = reactive(useLogPanels(container))
</script>

<style scoped src="./shared.css"></style>

<style scoped>
/* Top panels container with flex layout */
.top-panels-container {
  display: flex;
  align-items: stretch;
  gap: 0;
  width: 100%;
}

.panel-wrapper {
  flex-shrink: 1;
  min-width: 0;
}

.panel-wrapper .summary-card {
  height: 100%;
}

/* Panel splitter */
.panel-splitter {
  width: 24px;
  flex-shrink: 0;
  cursor: col-resize;
  touch-action: none;
  user-select: none;
  display: flex;
  align-items: center;
  justify-content: center;
  position: relative;
  z-index: 10;
}

.panel-splitter-spacer {
  width: 24px;
  flex-shrink: 0;
}

.panel-splitter:hover .splitter-handle,
.panel-splitter:active .splitter-handle {
  background: rgb(var(--v-theme-primary));
  opacity: 1;
}

.splitter-handle {
  width: 4px;
  height: 40px;
  background: rgb(var(--v-theme-on-surface));
  opacity: 0.3;
  border-radius: 2px;
  transition: all 0.2s ease;
}

.v-theme--dark .splitter-handle {
  background: rgba(255, 255, 255, 0.5);
}

@media (max-width: 960px) {
  .top-panels-container {
    flex-direction: column;
    gap: 16px;
  }

  .panel-wrapper {
    width: 100% !important;
  }

  .panel-splitter {
    display: none;
  }
}

.date-filter-card {
  display: flex;
  flex-direction: column;
}

.date-filter {
  flex: 1;
  position: relative;
}

/* Date filter panel collapse/expand */
.date-filter-panel {
  transition: width 0.2s ease-out;
}

.date-filter-panel.collapsed {
  flex-shrink: 0;
  min-width: 40px;
}

.date-filter-collapsed {
  flex: 1;
  height: 100%;
}

.date-filter-collapse-btn {
  position: absolute;
  top: 2px;
  right: 2px;
  opacity: 0.5;
  z-index: 1;
}

.date-filter-collapse-btn:hover {
  opacity: 1;
}

.collapse-toggle-btn {
  opacity: 0.6;
}

.collapse-toggle-btn:hover {
  opacity: 1;
  background: rgba(var(--v-theme-primary), 0.1);
}

.unit-toggle {
  border: 1px solid rgba(var(--v-theme-on-surface), 0.2) !important;
  border-radius: 4px !important;
}

.unit-toggle .v-btn {
  font-size: 0.7rem !important;
  min-width: 40px !important;
  padding: 0 8px !important;
  text-transform: none !important;
  letter-spacing: normal !important;
}

.date-year {
  font-size: 1.1rem;
  font-weight: 700;
  font-family: 'Courier New', monospace;
  color: rgba(var(--v-theme-on-surface), 0.6);
  margin-bottom: 2px;
}

.date-nav {
  display: flex;
  align-items: center;
}

.date-month {
  font-size: 1.5rem;
  font-weight: 700;
  font-family: 'Courier New', monospace;
  min-width: 36px;
  text-align: center;
}

.date-days {
  font-size: 1.25rem;
  font-weight: 700;
  font-family: 'Courier New', monospace;
  color: rgb(var(--v-theme-primary));
  margin-top: 2px;
}

@media (max-width: 600px) {
  /* Date filter - compact layout on mobile */
  .date-filter-card {
    min-height: auto !important;
  }

  .date-filter {
    padding: 8px !important;
  }

  .unit-toggle .v-btn {
    font-size: 0.6rem !important;
    min-width: 32px !important;
    padding: 0 6px !important;
  }

  .date-year {
    font-size: 0.9rem;
  }

  .date-month {
    font-size: 1.2rem;
  }

  .date-days {
    font-size: 1rem;
  }
}
</style>

<template>
  <div class="request-log-container">
    <div v-if="canManageLogAdminSettings" class="d-flex justify-end mb-2">
      <v-btn-toggle v-model="selectedAdminScope" mandatory density="compact" variant="outlined" divided>
        <v-btn value="all" size="small">{{ t('auth.scopeAll') }}</v-btn>
        <v-btn value="admin" size="small">{{ t('auth.scopeAdmin') }}</v-btn>
      </v-btn-toggle>
    </div>

    <div class="top-panels-container mb-4" ref="topPanelsContainer">
      <div class="panel-wrapper" :style="{ width: mainSummaryPanelWidth + '%' }">
        <v-card class="summary-card" density="compact">
          <!-- Group by selector header -->
          <div class="summary-header d-flex align-center px-2 py-1">
            <v-btn-toggle v-model="summaryGroupBy" mandatory density="compact" class="group-by-toggle">
              <v-tooltip v-if="canManageLogAdminSettings" :text="t('requestLog.groupByProvider')" location="top">
                <template v-slot:activator="{ props }">
                  <v-btn v-bind="props" value="provider" size="x-small">
                    <v-icon size="18">mdi-cloud-outline</v-icon>
                  </v-btn>
                </template>
              </v-tooltip>
              <v-tooltip :text="t('requestLog.groupByModel')" location="top">
                <template v-slot:activator="{ props }">
                  <v-btn v-bind="props" value="model" size="x-small">
                    <v-icon size="18">mdi-head-snowflake-outline</v-icon>
                  </v-btn>
                </template>
              </v-tooltip>
              <v-tooltip :text="t('requestLog.groupByClient')" location="top">
                <template v-slot:activator="{ props }">
                  <v-btn v-bind="props" value="client" size="x-small">
                    <v-icon size="18">mdi-laptop</v-icon>
                  </v-btn>
                </template>
              </v-tooltip>
              <v-tooltip :text="t('requestLog.groupBySession')" location="top">
                <template v-slot:activator="{ props }">
                  <v-btn v-bind="props" value="session" size="x-small">
                    <v-icon size="18">mdi-chat-processing-outline</v-icon>
                  </v-btn>
                </template>
              </v-tooltip>
              <v-tooltip :text="t('requestLog.groupByApiKey')" location="top">
                <template v-slot:activator="{ props }">
                  <v-btn v-bind="props" value="apiKey" size="x-small">
                    <v-icon size="18">mdi-key-outline</v-icon>
                  </v-btn>
                </template>
              </v-tooltip>
            </v-btn-toggle>
          </div>

          <!-- Mobile Summary Cards -->
          <div v-if="isMobile" class="mobile-summary-list pa-2">
            <v-card
              v-for="[key, data] in currentSortedData"
              :key="key"
              role="region"
              :aria-label="`${formatSummaryKey(String(key))}: ${data.count} requests, cost ${formatPriceSummary(data.cost)}`"
              variant="outlined"
              class="mobile-summary-card mb-2"
              :class="{ 'summary-row-flash': currentUpdatedSet.has(String(key)) }"
            >
              <div class="pa-2">
                <!-- Name/Title -->
                <div class="text-subtitle-2 mb-1 d-flex align-center justify-space-between">
                  <v-tooltip
                    v-if="
                      (summaryGroupBy === 'client' || summaryGroupBy === 'session') &&
                      String(key) &&
                      String(key) !== '<unknown>'
                    "
                    location="top"
                    max-width="600"
                  >
                    <template v-slot:activator="{ props }">
                      <span
                        v-bind="props"
                        :class="{ 'clickable-id': canManageLogAdminSettings && summaryGroupBy === 'client' }"
                        @click.stop="
                          canManageLogAdminSettings && summaryGroupBy === 'client' && openAliasDialog(String(key))
                        "
                      >
                        {{ formatSummaryKey(String(key)) }}
                      </span>
                    </template>
                    <div v-if="summaryGroupBy === 'client'" class="id-tooltip">
                      <div v-if="getUserAlias(String(key))" class="alias-tooltip-row">
                        <span class="alias-label">{{ t('requestLog.alias') }}:</span> {{ getUserAlias(String(key)) }}
                      </div>
                      <div>
                        <span class="id-label">{{ t('requestLog.clientId') }}:</span>
                        {{ normalizeUserId(String(key)) }}
                      </div>
                    </div>
                    <span v-else class="id-tooltip">{{ String(key) }}</span>
                  </v-tooltip>
                  <span
                    v-else
                    :class="{ 'clickable-id': canManageLogAdminSettings && summaryGroupBy === 'client' }"
                    @click.stop="
                      canManageLogAdminSettings && summaryGroupBy === 'client' && openAliasDialog(String(key))
                    "
                  >
                    {{ formatSummaryKey(String(key)) }}
                  </span>
                  <v-chip size="small" variant="tonal" class="mobile-chip">
                    {{ data.count }} {{ t('requestLog.requests') }}
                  </v-chip>
                </div>

                <!-- Metrics -->
                <div class="text-caption text-grey">
                  <div class="d-flex justify-space-between mb-1">
                    <span>
                      <v-icon size="12" class="mr-1">mdi-arrow-down</v-icon>
                      {{ t('requestLog.input') }}: {{ formatNumber(data.inputTokens) }}
                    </span>
                    <span>
                      <v-icon size="12" class="mr-1">mdi-arrow-up</v-icon>
                      {{ t('requestLog.output') }}: {{ formatNumber(data.outputTokens) }}
                    </span>
                  </div>
                  <div class="d-flex justify-space-between">
                    <span class="text-success">
                      <v-icon size="12" class="mr-1">mdi-database-plus</v-icon>
                      {{ t('requestLog.cacheCreation') }}: {{ formatNumber(data.cacheCreationInputTokens) }}
                    </span>
                    <span class="text-warning">
                      <v-icon size="12" class="mr-1">mdi-database-check</v-icon>
                      {{ t('requestLog.cacheHit') }}: {{ formatNumber(data.cacheReadInputTokens) }}
                    </span>
                  </div>
                  <div class="d-flex justify-space-between mt-1">
                    <span>{{ t('requestLog.cacheHitRate') }}: {{ calcHitRate(data) }}%</span>
                    <span>{{ t('requestLog.tps') }}: {{ formatSummaryTps(data.avgTps) }}</span>
                    <span class="font-weight-bold">{{ formatPriceSummary(data.cost) }}</span>
                  </div>
                </div>
              </div>
            </v-card>

            <!-- Mobile Total Card -->
            <v-card variant="flat" class="mobile-summary-total mt-2 pa-2" color="primary">
              <div class="text-subtitle-2 mb-1 d-flex align-center justify-space-between">
                <span>Total</span>
                <v-chip size="small" variant="flat" color="white" class="mobile-chip">
                  {{ currentTotals.count }} {{ t('requestLog.requests') }}
                </v-chip>
              </div>
              <div class="text-caption">
                <div class="d-flex justify-space-between mb-1">
                  <span>{{ t('requestLog.input') }}: {{ formatNumber(currentTotals.inputTokens) }}</span>
                  <span>{{ t('requestLog.output') }}: {{ formatNumber(currentTotals.outputTokens) }}</span>
                </div>
                <div class="d-flex justify-space-between mb-1">
                  <span
                    >{{ t('requestLog.cacheCreation') }}:
                    {{ formatNumber(currentTotals.cacheCreationInputTokens) }}</span
                  >
                  <span>{{ t('requestLog.cacheHit') }}: {{ formatNumber(currentTotals.cacheReadInputTokens) }}</span>
                </div>
                <div class="d-flex justify-space-between">
                  <span>{{ t('requestLog.cacheHitRate') }}: {{ calcHitRate(currentTotals) }}%</span>
                  <span>{{ t('requestLog.tps') }}: {{ formatSummaryTps(currentTotals.avgTps) }}</span>
                  <span class="font-weight-bold">{{ formatPriceSummary(currentTotals.cost) }}</span>
                </div>
              </div>
            </v-card>

            <div v-if="currentSortedData.length === 0" class="text-center text-caption text-grey pa-4">
              {{ t('common.noData') }}
            </div>
          </div>

          <!-- Desktop Summary Table -->
          <div v-else>
            <!-- Header table -->
            <div class="summary-table-header-wrapper">
              <table class="summary-table-custom resizable-summary-table" :style="{ width: summaryTableWidth + 'px' }">
                <thead>
                  <tr>
                    <th
                      class="resizable-summary-header sortable-header"
                      :style="{ width: summaryColumnWidths.name + 'px' }"
                      @click="toggleSummarySort('name')"
                    >
                      <span class="header-content">
                        {{ summaryNameHeaderTitle }}
                        <v-icon v-if="summarySortColumn === 'name'" size="14" class="sort-icon">{{
                          summarySortDirection === 'asc' ? 'mdi-arrow-up' : 'mdi-arrow-down'
                        }}</v-icon>
                      </span>
                      <div class="resize-handle" @pointerdown.stop="startSummaryResize($event, 'name')"></div>
                    </th>
                    <th
                      class="text-end resizable-summary-header sortable-header"
                      :style="{ width: summaryColumnWidths.requests + 'px' }"
                      @click="toggleSummarySort('requests')"
                    >
                      <span class="header-content">
                        {{ t('requestLog.requests') }}
                        <v-icon v-if="summarySortColumn === 'requests'" size="14" class="sort-icon">{{
                          summarySortDirection === 'asc' ? 'mdi-arrow-up' : 'mdi-arrow-down'
                        }}</v-icon>
                      </span>
                      <div class="resize-handle" @pointerdown.stop="startSummaryResize($event, 'requests')"></div>
                    </th>
                    <th
                      class="text-end resizable-summary-header sortable-header"
                      :style="{ width: summaryColumnWidths.input + 'px' }"
                      @click="toggleSummarySort('input')"
                    >
                      <span class="header-content">
                        {{ t('requestLog.input') }}
                        <v-icon v-if="summarySortColumn === 'input'" size="14" class="sort-icon">{{
                          summarySortDirection === 'asc' ? 'mdi-arrow-up' : 'mdi-arrow-down'
                        }}</v-icon>
                      </span>
                      <div class="resize-handle" @pointerdown.stop="startSummaryResize($event, 'input')"></div>
                    </th>
                    <th
                      class="text-end resizable-summary-header sortable-header"
                      :style="{ width: summaryColumnWidths.output + 'px' }"
                      @click="toggleSummarySort('output')"
                    >
                      <span class="header-content">
                        {{ t('requestLog.output') }}
                        <v-icon v-if="summarySortColumn === 'output'" size="14" class="sort-icon">{{
                          summarySortDirection === 'asc' ? 'mdi-arrow-up' : 'mdi-arrow-down'
                        }}</v-icon>
                      </span>
                      <div class="resize-handle" @pointerdown.stop="startSummaryResize($event, 'output')"></div>
                    </th>
                    <th
                      class="text-end resizable-summary-header sortable-header"
                      :style="{ width: summaryColumnWidths.cacheCreation + 'px' }"
                      @click="toggleSummarySort('cacheCreation')"
                    >
                      <span class="header-content">
                        {{ t('requestLog.cacheCreation') }}
                        <v-icon v-if="summarySortColumn === 'cacheCreation'" size="14" class="sort-icon">{{
                          summarySortDirection === 'asc' ? 'mdi-arrow-up' : 'mdi-arrow-down'
                        }}</v-icon>
                      </span>
                      <div class="resize-handle" @pointerdown.stop="startSummaryResize($event, 'cacheCreation')"></div>
                    </th>
                    <th
                      class="text-end resizable-summary-header sortable-header"
                      :style="{ width: summaryColumnWidths.cacheHit + 'px' }"
                      @click="toggleSummarySort('cacheHit')"
                    >
                      <span class="header-content">
                        {{ t('requestLog.cacheHit') }}
                        <v-icon v-if="summarySortColumn === 'cacheHit'" size="14" class="sort-icon">{{
                          summarySortDirection === 'asc' ? 'mdi-arrow-up' : 'mdi-arrow-down'
                        }}</v-icon>
                      </span>
                      <div class="resize-handle" @pointerdown.stop="startSummaryResize($event, 'cacheHit')"></div>
                    </th>
                    <th
                      class="text-end resizable-summary-header sortable-header"
                      :style="{ width: summaryColumnWidths.cacheHitRate + 'px' }"
                      @click="toggleSummarySort('cacheHitRate')"
                    >
                      <span class="header-content">
                        {{ t('requestLog.cacheHitRate') }}
                        <v-icon v-if="summarySortColumn === 'cacheHitRate'" size="14" class="sort-icon">{{
                          summarySortDirection === 'asc' ? 'mdi-arrow-up' : 'mdi-arrow-down'
                        }}</v-icon>
                      </span>
                      <div class="resize-handle" @pointerdown.stop="startSummaryResize($event, 'cacheHitRate')"></div>
                    </th>
                    <th
                      class="text-end resizable-summary-header sortable-header"
                      :style="{ width: summaryColumnWidths.avgTps + 'px' }"
                      @click="toggleSummarySort('avgTps')"
                    >
                      <span class="header-content">
                        {{ summaryColumnLabels.avgTps }}
                        <v-icon v-if="summarySortColumn === 'avgTps'" size="14" class="sort-icon">{{
                          summarySortDirection === 'asc' ? 'mdi-arrow-up' : 'mdi-arrow-down'
                        }}</v-icon>
                      </span>
                      <div class="resize-handle" @pointerdown.stop="startSummaryResize($event, 'avgTps')"></div>
                    </th>
                    <th
                      class="text-end resizable-summary-header sortable-header"
                      :style="{ width: summaryColumnWidths.cost + 'px' }"
                      @click="toggleSummarySort('cost')"
                    >
                      <span class="header-content">
                        {{ t('requestLog.cost') }}
                        <v-icon v-if="summarySortColumn === 'cost'" size="14" class="sort-icon">{{
                          summarySortDirection === 'asc' ? 'mdi-arrow-up' : 'mdi-arrow-down'
                        }}</v-icon>
                      </span>
                      <div class="resize-handle" @pointerdown.stop="startSummaryResize($event, 'cost')"></div>
                    </th>
                  </tr>
                </thead>
              </table>
            </div>
            <!-- Body table (scrollable) -->
            <div class="summary-table-body-wrapper">
              <table class="summary-table-custom" :style="{ width: summaryTableWidth + 'px' }">
                <tbody>
                  <tr
                    v-for="[key, data] in currentSortedData"
                    :key="key"
                    :class="{ 'summary-row-flash': currentUpdatedSet.has(String(key)) }"
                  >
                    <td
                      class="text-caption font-weight-bold summary-name-cell"
                      :style="{ width: summaryColumnWidths.name + 'px', maxWidth: summaryColumnWidths.name + 'px' }"
                    >
                      <v-tooltip
                        v-if="
                          (summaryGroupBy === 'client' || summaryGroupBy === 'session') &&
                          String(key) &&
                          String(key) !== '<unknown>'
                        "
                        location="top"
                        max-width="600"
                      >
                        <template v-slot:activator="{ props }">
                          <span
                            v-bind="props"
                            :class="{ 'clickable-id': canManageLogAdminSettings && summaryGroupBy === 'client' }"
                            @click.stop="
                              canManageLogAdminSettings && summaryGroupBy === 'client' && openAliasDialog(String(key))
                            "
                          >
                            {{ formatSummaryKey(String(key)) }}
                          </span>
                        </template>
                        <div v-if="summaryGroupBy === 'client'" class="id-tooltip">
                          <div v-if="getUserAlias(String(key))" class="alias-tooltip-row">
                            <span class="alias-label">{{ t('requestLog.alias') }}:</span>
                            {{ getUserAlias(String(key)) }}
                          </div>
                          <div>
                            <span class="id-label">{{ t('requestLog.clientId') }}:</span>
                            {{ normalizeUserId(String(key)) }}
                          </div>
                        </div>
                        <span v-else class="id-tooltip">{{ String(key) }}</span>
                      </v-tooltip>
                      <span v-else>{{ formatSummaryKey(String(key)) }}</span>
                    </td>
                    <td class="text-end text-caption" :style="{ width: summaryColumnWidths.requests + 'px' }">
                      {{ data.count }}
                    </td>
                    <td class="text-end text-caption" :style="{ width: summaryColumnWidths.input + 'px' }">
                      {{ formatNumber(data.inputTokens) }}
                    </td>
                    <td class="text-end text-caption" :style="{ width: summaryColumnWidths.output + 'px' }">
                      {{ formatNumber(data.outputTokens) }}
                    </td>
                    <td
                      class="text-end text-caption text-success"
                      :style="{ width: summaryColumnWidths.cacheCreation + 'px' }"
                    >
                      {{ formatNumber(data.cacheCreationInputTokens) }}
                    </td>
                    <td
                      class="text-end text-caption text-warning"
                      :style="{ width: summaryColumnWidths.cacheHit + 'px' }"
                    >
                      {{ formatNumber(data.cacheReadInputTokens) }}
                    </td>
                    <td class="text-end text-caption" :style="{ width: summaryColumnWidths.cacheHitRate + 'px' }">
                      <v-tooltip :text="t('requestLog.cacheHitRateTooltip')" location="top">
                        <template #activator="{ props }">
                          <span v-bind="props" class="hit-rate-value">{{ calcHitRate(data) }}%</span>
                        </template>
                      </v-tooltip>
                    </td>
                    <td class="text-end text-caption" :style="{ width: summaryColumnWidths.avgTps + 'px' }">
                      {{ formatSummaryTps(data.avgTps) }}
                    </td>
                    <td class="text-end text-caption cost-cell" :style="{ width: summaryColumnWidths.cost + 'px' }">
                      {{ formatPriceSummary(data.cost) }}
                    </td>
                  </tr>
                  <tr v-if="currentSortedData.length === 0">
                    <td colspan="9" class="text-center text-caption text-grey">{{ t('common.noData') }}</td>
                  </tr>
                </tbody>
              </table>
            </div>
            <!-- Footer table -->
            <div class="summary-table-footer-fixed">
              <table class="summary-table-custom" :style="{ width: summaryTableWidth + 'px' }">
                <tbody>
                  <tr class="total-row">
                    <td class="text-caption font-weight-bold" :style="{ width: summaryColumnWidths.name + 'px' }">
                      Total
                    </td>
                    <td
                      class="text-end text-caption font-weight-bold"
                      :style="{ width: summaryColumnWidths.requests + 'px' }"
                    >
                      {{ currentTotals.count }}
                    </td>
                    <td
                      class="text-end text-caption font-weight-bold"
                      :style="{ width: summaryColumnWidths.input + 'px' }"
                    >
                      {{ formatNumber(currentTotals.inputTokens) }}
                    </td>
                    <td
                      class="text-end text-caption font-weight-bold"
                      :style="{ width: summaryColumnWidths.output + 'px' }"
                    >
                      {{ formatNumber(currentTotals.outputTokens) }}
                    </td>
                    <td
                      class="text-end text-caption font-weight-bold text-success"
                      :style="{ width: summaryColumnWidths.cacheCreation + 'px' }"
                    >
                      {{ formatNumber(currentTotals.cacheCreationInputTokens) }}
                    </td>
                    <td
                      class="text-end text-caption font-weight-bold text-warning"
                      :style="{ width: summaryColumnWidths.cacheHit + 'px' }"
                    >
                      {{ formatNumber(currentTotals.cacheReadInputTokens) }}
                    </td>
                    <td
                      class="text-end text-caption font-weight-bold"
                      :style="{ width: summaryColumnWidths.cacheHitRate + 'px' }"
                    >
                      <v-tooltip :text="t('requestLog.cacheHitRateTooltip')" location="top">
                        <template #activator="{ props }">
                          <span v-bind="props" class="hit-rate-value">{{ calcHitRate(currentTotals) }}%</span>
                        </template>
                      </v-tooltip>
                    </td>
                    <td
                      class="text-end text-caption font-weight-bold"
                      :style="{ width: summaryColumnWidths.avgTps + 'px' }"
                    >
                      {{ formatSummaryTps(currentTotals.avgTps) }}
                    </td>
                    <td
                      class="text-end text-caption font-weight-bold cost-cell"
                      :style="{ width: summaryColumnWidths.cost + 'px' }"
                    >
                      {{ formatPriceSummary(currentTotals.cost) }}
                    </td>
                  </tr>
                </tbody>
              </table>
            </div>
          </div>
          <!-- End Desktop Summary Table -->
        </v-card>
      </div>

      <!-- Date filter splitter -->
      <div v-if="!isDateFilterCollapsed" class="panel-splitter" @pointerdown="startPanelResize($event, 'splitter2')">
        <div class="splitter-handle"></div>
      </div>
      <!-- Spacer when collapsed -->
      <div v-else class="panel-splitter-spacer"></div>

      <div
        class="panel-wrapper date-filter-panel"
        :class="{ collapsed: isDateFilterCollapsed }"
        :style="{ width: panelWidths.dateFilter + '%' }"
      >
        <v-card class="summary-card date-filter-card" density="compact">
          <!-- Collapsed state: just the expand button -->
          <div v-if="isDateFilterCollapsed" class="date-filter-collapsed d-flex align-center justify-center">
            <v-btn icon variant="text" size="small" class="collapse-toggle-btn" @click="toggleDateFilterCollapsed">
              <v-icon size="20">mdi-chevron-double-left</v-icon>
            </v-btn>
          </div>
          <!-- Expanded state: full date filter -->
          <div v-else class="date-filter d-flex flex-column align-center justify-center pa-2">
            <!-- Collapse button -->
            <v-btn
              icon
              variant="text"
              size="x-small"
              class="collapse-toggle-btn date-filter-collapse-btn"
              @click="toggleDateFilterCollapsed"
            >
              <v-icon size="18">mdi-chevron-double-right</v-icon>
            </v-btn>
            <!-- Unit selector -->
            <v-btn-toggle v-model="dateUnit" mandatory density="compact" class="unit-toggle mb-2">
              <v-btn value="day" size="x-small">{{ t('requestLog.unitDay') }}</v-btn>
              <v-btn value="week" size="x-small">{{ t('requestLog.unitWeek') }}</v-btn>
              <v-btn value="month" size="x-small">{{ t('requestLog.unitMonth') }}</v-btn>
            </v-btn-toggle>
            <!-- Date display: 3 lines -->
            <div class="date-year">{{ displayYear }}</div>
            <div class="date-nav d-flex align-center">
              <v-btn icon variant="text" size="small" class="neo-btn" @click="prevPeriod">
                <v-icon size="20">mdi-chevron-left</v-icon>
              </v-btn>
              <div class="date-month mx-2">{{ displayMonth }}</div>
              <v-btn icon variant="text" size="small" class="neo-btn" @click="nextPeriod" :disabled="isCurrentPeriod">
                <v-icon size="20">mdi-chevron-right</v-icon>
              </v-btn>
            </div>
            <div class="date-days">{{ displayDays }}</div>
          </div>
        </v-card>
      </div>
    </div>

    <v-dialog v-model="showSettings" max-width="500">
      <v-card class="settings-card modal-card">
        <v-card-title class="d-flex align-center modal-header pa-4">
          <v-icon class="mr-2">mdi-cog</v-icon>
          {{ t('requestLog.settings') }}
          <v-spacer />
          <v-btn icon variant="text" size="small" @click="showSettings = false" class="modal-action-btn">
            <v-icon>mdi-close</v-icon>
          </v-btn>
        </v-card-title>
        <v-card-text class="modal-content">
          <div class="settings-section mb-4">
            <div class="text-subtitle-2 mb-2">{{ t('requestLog.columnVisibility') }}</div>
            <div class="column-visibility-grid">
              <v-checkbox
                v-for="(name, key) in columnDisplayNames"
                :key="key"
                :model-value="columnVisibility[key]"
                :label="name"
                density="compact"
                hide-details
                class="column-visibility-checkbox"
                @update:model-value="toggleColumnVisibility(key)"
              />
            </div>
            <div class="d-flex align-center ga-2 mt-2">
              <v-btn size="small" variant="tonal" @click="resetColumnVisibility">
                <v-icon class="mr-1" size="16">mdi-eye</v-icon>
                {{ t('requestLog.showAllColumns') }}
              </v-btn>
            </div>
            <div class="text-caption text-grey mt-2">{{ t('requestLog.columnVisibilityDesc') }}</div>
          </div>

          <v-divider class="my-4" />

          <!-- Column Stacking Settings -->
          <div class="settings-section mb-4">
            <div class="text-subtitle-2 mb-2 d-flex align-center">
              <v-icon size="18" class="mr-1">mdi-arrow-collapse-vertical</v-icon>
              {{ t('requestLog.columnStacking') }}
            </div>
            <div class="stacking-options">
              <div v-for="config in visibleStackPairConfigs" :key="config.primary" class="stacking-row">
                <span class="text-body-2 stacking-label">{{ getStackPairLabel(config.primary) }}</span>
                <v-btn-toggle
                  v-model="stackModes[config.primary]"
                  mandatory
                  density="compact"
                  variant="outlined"
                  divided
                  class="stacking-toggle"
                  @update:model-value="saveStackingPrefs"
                >
                  <v-btn value="expanded" size="x-small">
                    {{ t('requestLog.stackExpanded') }}
                  </v-btn>
                  <v-btn value="stacked" size="x-small">
                    {{ t('requestLog.stackStacked') }}
                  </v-btn>
                  <v-btn value="responsive" size="x-small">
                    {{ t('requestLog.stackAuto') }}
                  </v-btn>
                </v-btn-toggle>
              </div>
            </div>
            <div class="d-flex align-center ga-2 mt-2">
              <v-btn size="small" variant="tonal" @click="resetStackingPrefs">
                <v-icon size="16" class="mr-1">mdi-restore</v-icon>
                {{ t('requestLog.resetStacking') }}
              </v-btn>
            </div>
            <div class="text-caption text-grey mt-2">{{ t('requestLog.columnStackingDesc') }}</div>
          </div>

          <v-divider class="my-4" />

          <div class="settings-section mb-4">
            <div class="text-subtitle-2 mb-2">{{ t('requestLog.columnWidthSettings') }}</div>
            <v-btn color="primary" variant="tonal" @click="resetColumnWidths">
              <v-icon class="mr-1">mdi-table-refresh</v-icon>
              {{ t('requestLog.resetColumnWidth') }}
            </v-btn>
            <div class="text-caption text-grey mt-2">{{ t('requestLog.resetColumnWidthDesc') }}</div>
          </div>

          <v-divider class="my-4" />

          <div class="settings-section mb-4">
            <div class="text-subtitle-2 mb-2">{{ t('requestLog.autoRefreshInterval') }}</div>
            <div class="d-flex align-center ga-3">
              <v-slider
                v-model="autoRefreshInterval"
                :min="1"
                :max="60"
                :step="1"
                thumb-label
                hide-details
                style="max-width: 300px"
                @update:model-value="saveAutoRefreshInterval"
              />
              <span class="text-body-2" style="min-width: 60px">{{ autoRefreshInterval }}s</span>
            </div>
            <div class="text-caption text-grey mt-2">{{ t('requestLog.autoRefreshIntervalDesc') }}</div>
          </div>

          <template v-if="canManageLogAdminSettings">
            <v-divider class="my-4" />

            <div class="settings-section mb-4">
              <div class="text-subtitle-2 mb-2">{{ t('requestLog.retentionCleanup') }}</div>
              <div class="d-flex align-center ga-2">
                <v-select
                  v-model="retentionDays"
                  :items="retentionOptions"
                  item-title="label"
                  item-value="value"
                  density="compact"
                  variant="outlined"
                  hide-details
                  style="max-width: 180px"
                />
                <v-btn color="warning" variant="tonal" @click="confirmCleanupLogs" :loading="cleaning">
                  <v-icon class="mr-1">mdi-broom</v-icon>
                  {{ t('requestLog.cleanup') }}
                </v-btn>
              </div>
              <div class="text-caption text-grey mt-2">{{ t('requestLog.retentionCleanupDesc') }}</div>
            </div>

            <v-divider class="my-4" />

            <div class="settings-section mb-4">
              <div class="text-subtitle-2 mb-2">{{ t('requestLog.userAliasManagement') }}</div>

              <!-- Alias List -->
              <div v-if="Object.keys(userAliases).length > 0" class="alias-list mb-3">
                <div
                  v-for="(alias, visibleUserId) in userAliases"
                  :key="visibleUserId"
                  class="alias-item d-flex align-center"
                >
                  <span class="alias-name font-weight-medium">{{ alias }}</span>
                  <span class="mx-2 text-grey">→</span>
                  <v-tooltip location="top">
                    <template v-slot:activator="{ props }">
                      <span v-bind="props" class="alias-userid mono-text">
                        {{ formatId(normalizeUserId(String(visibleUserId))) }}
                      </span>
                    </template>
                    <span class="id-tooltip">{{ normalizeUserId(String(visibleUserId)) }}</span>
                  </v-tooltip>
                  <v-spacer />
                  <v-btn icon size="x-small" variant="text" @click="openAliasDialog(String(visibleUserId))">
                    <v-icon size="16">mdi-pencil</v-icon>
                  </v-btn>
                  <v-btn icon size="x-small" variant="text" color="error" @click="removeAlias(String(visibleUserId))">
                    <v-icon size="16">mdi-delete</v-icon>
                  </v-btn>
                </div>
              </div>
              <div v-else class="text-caption text-grey mb-3">
                {{ t('requestLog.noAliases') }}
              </div>

              <div class="text-caption text-grey">{{ t('requestLog.userAliasDesc') }}</div>
            </div>

            <v-divider class="my-4" />

            <div class="settings-section">
              <div class="text-subtitle-2 mb-2">{{ t('requestLog.databaseOps') }}</div>
              <v-btn color="error" variant="tonal" @click="confirmClearLogs" :loading="clearing">
                <v-icon class="mr-1">mdi-delete</v-icon>
                {{ t('requestLog.clearLogs') }}
              </v-btn>
              <div class="text-caption text-grey mt-2">{{ t('requestLog.clearLogsDesc') }}</div>
            </div>
          </template>
        </v-card-text>
      </v-card>
    </v-dialog>

    <v-dialog v-if="canManageLogAdminSettings" v-model="showConfirmClear" max-width="400">
      <v-card class="modal-card">
        <v-card-title class="d-flex align-center modal-header pa-4 text-error">
          {{ t('requestLog.confirmClear') }}
          <v-spacer />
          <v-btn icon variant="text" size="small" @click="showConfirmClear = false" class="modal-action-btn">
            <v-icon>mdi-close</v-icon>
          </v-btn>
          <v-btn
            icon
            variant="flat"
            size="small"
            color="error"
            @click="clearLogs"
            :loading="clearing"
            class="modal-action-btn"
          >
            <v-icon>mdi-check</v-icon>
          </v-btn>
        </v-card-title>
        <v-card-text class="modal-content">
          <div>{{ t('requestLog.confirmClearDesc') }}</div>
          <v-alert type="warning" variant="tonal" density="compact" class="mt-3 text-caption">
            {{ t('requestLog.confirmClearArchiveWarning') }}
          </v-alert>
        </v-card-text>
      </v-card>
    </v-dialog>

    <v-dialog v-if="canManageLogAdminSettings" v-model="showConfirmCleanup" max-width="400">
      <v-card class="modal-card">
        <v-card-title class="d-flex align-center modal-header pa-4 text-warning">
          {{ t('requestLog.confirmCleanup') }}
          <v-spacer />
          <v-btn icon variant="text" size="small" @click="showConfirmCleanup = false" class="modal-action-btn">
            <v-icon>mdi-close</v-icon>
          </v-btn>
          <v-btn
            icon
            variant="flat"
            size="small"
            color="warning"
            @click="cleanupLogs"
            :loading="cleaning"
            class="modal-action-btn"
          >
            <v-icon>mdi-check</v-icon>
          </v-btn>
        </v-card-title>
        <v-card-text class="modal-content">{{
          t('requestLog.confirmCleanupDesc', { days: retentionDays })
        }}</v-card-text>
      </v-card>
    </v-dialog>

    <v-dialog v-if="canManageLogAdminSettings" v-model="showCleanupResult" max-width="400">
      <v-card class="modal-card">
        <v-card-title class="d-flex align-center modal-header pa-4 text-success">
          <v-icon class="mr-2" color="success">mdi-check-circle</v-icon>
          {{ t('requestLog.cleanupComplete') }}
          <v-spacer />
          <v-btn icon variant="text" size="small" @click="showCleanupResult = false" class="modal-action-btn">
            <v-icon>mdi-close</v-icon>
          </v-btn>
        </v-card-title>
        <v-card-text class="modal-content">
          <div class="text-body-1">
            {{ t('requestLog.cleanupResultDesc', { count: cleanupResultCount, days: cleanupResultDays }) }}
          </div>
        </v-card-text>
      </v-card>
    </v-dialog>

    <v-dialog v-if="canManageLogAdminSettings" v-model="showAliasDialog" max-width="450">
      <v-card class="modal-card">
        <v-card-title class="d-flex align-center modal-header pa-4">
          <v-icon class="mr-2">mdi-account-edit</v-icon>
          {{ t('requestLog.assignAlias') }}
          <v-spacer />
          <v-btn icon variant="text" size="small" @click="showAliasDialog = false" class="modal-action-btn">
            <v-icon>mdi-close</v-icon>
          </v-btn>
          <v-btn
            icon
            variant="flat"
            size="small"
            color="primary"
            @click="saveAlias"
            :disabled="!!aliasError || !aliasInput.trim()"
            class="modal-action-btn"
          >
            <v-icon>mdi-check</v-icon>
          </v-btn>
        </v-card-title>
        <v-card-text class="modal-content">
          <!-- Full User ID (read-only) -->
          <div class="text-caption text-grey mb-1">{{ t('requestLog.clientId') }}</div>
          <div class="mono-text text-body-2 mb-4 user-id-display">
            {{ normalizeUserId(editingUserId) }}
          </div>

          <!-- Alias Input -->
          <v-text-field
            v-model="aliasInput"
            :label="t('requestLog.aliasName')"
            :error-messages="aliasError"
            :placeholder="t('requestLog.aliasPlaceholder')"
            density="compact"
            variant="outlined"
            maxlength="30"
            counter
            @input="validateAlias"
          />
          <!-- Remove alias button (only shown if alias exists) -->
          <v-btn
            v-if="getUserAlias(editingUserId)"
            color="error"
            variant="tonal"
            size="small"
            @click="removeAlias()"
            class="mt-2"
          >
            <v-icon class="mr-1" size="16">mdi-delete</v-icon>
            {{ t('requestLog.removeAlias') }}
          </v-btn>
        </v-card-text>
      </v-card>
    </v-dialog>

    <section
      v-if="showSubscriptionUsage"
      class="subscription-usage mb-3"
      :aria-label="t('forwardProxy.subscriptionUsageSection')"
    >
      <div class="d-flex align-center flex-wrap ga-2 mb-2">
        <button
          type="button"
          class="d-flex align-center ga-1 text-body-2 font-weight-medium"
          :aria-expanded="!quotaCompact"
          @click="toggleQuotaLayout"
        >
          {{ t('forwardProxy.subscriptionUsageSection') }}
          <v-icon size="18">{{ quotaCompact ? 'mdi-chevron-down' : 'mdi-chevron-up' }}</v-icon>
        </button>
        <span class="text-caption quota-secondary">{{ t('forwardProxy.quotaRemaining') }}</span>
        <v-spacer />
        <v-btn
          size="x-small"
          variant="text"
          prepend-icon="mdi-crosshairs-gps"
          :disabled="!isSSEConnected"
          @click="subscriptionAccountDialog?.identify()"
          >{{ t('forwardProxy.identifyAccount') }}</v-btn
        >
        <span v-if="!isSSEConnected" class="text-caption text-medium-emphasis">{{
          t('forwardProxy.identifyNeedsLive')
        }}</span>
      </div>
      <div class="quota-grid" :class="{ compact: quotaCompact, 'show-reset-time': showResetTime }">
        <div v-for="account in quotaRows" :key="account.key" class="quota-account">
          <v-tooltip location="top" max-width="520" :open-on-click="!quotaCompact" :open-delay="350">
            <template v-slot:activator="{ props }">
              <div class="quota-body">
                <button
                  type="button"
                  v-bind="props"
                  class="quota-identity"
                  @click="quotaCompact && toggleQuotaLayout()"
                >
                  <v-icon :icon="`custom:${account.provider}`" size="18" />
                  <span class="text-truncate font-weight-medium">{{ account.name }}</span>
                  <span v-if="account.plan" class="quota-plan">{{ account.plan }}</span>
                </button>
                <span v-for="window in account.windows" :key="window.key" class="quota-window">
                  <span>{{ window.duration }}</span>
                  <v-progress-linear
                    :model-value="window.remaining"
                    :aria-label="`${window.duration} ${window.available}`"
                    :color="window.severity"
                    bg-color="on-surface"
                    :bg-opacity="0.09"
                    height="5"
                    rounded
                  />
                  <strong>{{ window.percent }}%</strong>
                  <button
                    v-if="quotaCompact && window.untilReset"
                    type="button"
                    class="quota-reset quota-secondary"
                    :aria-label="`${account.name} · ${window.duration} · ${showResetTime ? window.reset : window.untilReset}`"
                    :aria-pressed="showResetTime"
                    :title="t(showResetTime ? 'forwardProxy.showCountdown' : 'forwardProxy.showResetTime')"
                    @click="showResetTime = !showResetTime"
                  >
                    <v-icon size="13">mdi-clock-outline</v-icon>
                    {{ showResetTime ? window.resetTarget : window.timeLeft }}
                  </button>
                  <span
                    v-else-if="!quotaCompact"
                    class="quota-reset quota-secondary"
                    :aria-hidden="!window.untilReset || undefined"
                  >
                    {{ window.untilReset }}
                  </span>
                </span>
                <span v-if="!quotaCompact" class="quota-footer quota-secondary">
                  <span v-if="account.bankedResets" :class="{ 'text-warning': account.bankedResets.expiringSoon }">
                    {{ t('forwardProxy.codexUsageBankedResets') }} · {{ account.bankedResets.value }}
                    <template v-if="account.bankedResets.expiringSoon">{{ account.bankedResets.countdown }}</template>
                  </span>
                  <span class="ml-auto">{{ account.observedAge }}</span>
                </span>
              </div>
            </template>
            <div class="forward-proxy-override-tooltip codex-usage-tooltip">
              <div>
                {{ t(account.provider === 'codex' ? 'forwardProxy.codexUsageChipTooltip' : 'forwardProxy.claudeUsageChipTooltip') }}
              </div>
              <div class="forward-proxy-override-tooltip-list">
                <div class="forward-proxy-override-tooltip-row">
                  <span class="forward-proxy-override-tooltip-domain codex-usage-tooltip-account">{{
                    account.title
                  }}</span>
                  <span class="forward-proxy-override-tooltip-value">{{ account.observedAge }}</span>
                </div>
                <div v-for="window in account.windows" :key="window.key" class="forward-proxy-override-tooltip-row">
                  <span class="forward-proxy-override-tooltip-domain">{{ window.label }}</span>
                  <span class="forward-proxy-override-tooltip-value">
                    <span class="codex-usage-tooltip-available" :class="`is-${window.severity}`">{{
                      window.available
                    }}</span>
                    <template v-if="window.reset">
                      <span class="codex-usage-tooltip-sep">·</span>
                      <span class="codex-usage-tooltip-reset">{{ window.reset }}</span>
                      <span v-if="window.countdown" class="codex-usage-tooltip-countdown">{{ window.countdown }}</span>
                    </template>
                  </span>
                </div>
                <div v-if="account.bankedResets" class="forward-proxy-override-tooltip-row">
                  <span class="forward-proxy-override-tooltip-domain">
                    {{ t('forwardProxy.codexUsageBankedResets') }}
                  </span>
                  <span class="forward-proxy-override-tooltip-value">
                    <span>{{ account.bankedResets.value }}</span>
                    <template v-if="account.bankedResets.expiry">
                      <span class="codex-usage-tooltip-sep">·</span>
                      <span
                        class="codex-usage-tooltip-reset"
                        :class="{ 'codex-usage-tooltip-expiring': account.bankedResets.expiringSoon }"
                        >{{ account.bankedResets.expiry }}</span
                      >
                      <span v-if="account.bankedResets.countdown" class="codex-usage-tooltip-countdown">{{
                        account.bankedResets.countdown
                      }}</span>
                    </template>
                  </span>
                </div>
                <div
                  v-for="expiry in account.creditsExpiryRows"
                  :key="expiry.key"
                  class="forward-proxy-override-tooltip-row"
                >
                  <span class="forward-proxy-override-tooltip-domain">
                    {{ t('forwardProxy.codexUsageBankedResetsExpiryRow') }}
                  </span>
                  <span class="forward-proxy-override-tooltip-value">
                    <span
                      class="codex-usage-tooltip-reset"
                      :class="{ 'codex-usage-tooltip-expiring': expiry.expiringSoon }"
                      >{{ expiry.value }}</span
                    >
                    <span v-if="expiry.countdown" class="codex-usage-tooltip-countdown">{{ expiry.countdown }}</span>
                  </span>
                </div>
              </div>
            </div>
          </v-tooltip>
          <v-menu location="bottom end">
            <template #activator="{ props }">
              <v-btn
                v-bind="props"
                class="quota-menu"
                variant="text"
                size="small"
                icon="mdi-dots-horizontal"
                :aria-label="t('forwardProxy.quotaActions', { account: account.title })"
                :loading="hidingQuotaAccounts.has(account.key)"
              />
            </template>
            <v-list density="compact">
              <v-list-item
                prepend-icon="mdi-pencil-outline"
                :title="t('forwardProxy.renameAccount')"
                @click="subscriptionAccountDialog?.rename(account.key)"
              />
              <v-list-item
                prepend-icon="mdi-eye-off-outline"
                :title="t('forwardProxy.hideAccount')"
                :subtitle="t('forwardProxy.hideQuotaAccountHint')"
                @click="hideQuotaAccount(account.provider, account.accountId)"
              />
            </v-list>
          </v-menu>
        </div>
      </div>
    </section>

    <SubscriptionAccountDialog
      v-if="showSubscriptionUsage"
      ref="subscriptionAccountDialog"
      :connected="isSSEConnected"
    />

    <div class="action-bar mb-4">
      <!-- Live indicator (clickable to toggle SSE) -->
      <v-tooltip
        :text="sseEnabled ? t('requestLog.clickToDisableSSE') : t('requestLog.clickToEnableSSE')"
        location="top"
      >
        <template v-slot:activator="{ props }">
          <v-chip
            v-if="sseEnabled && isSSEConnected"
            v-bind="props"
            color="success"
            size="small"
            variant="flat"
            class="mr-2 live-indicator clickable-chip"
            @click="toggleSSEEnabled"
          >
            <v-icon size="12" class="mr-1 pulse-icon">mdi-circle</v-icon>
            Live
          </v-chip>
          <v-chip
            v-else-if="sseEnabled && sseConnectionState === 'connecting'"
            v-bind="props"
            color="warning"
            size="small"
            variant="tonal"
            class="mr-2 clickable-chip"
            @click="toggleSSEEnabled"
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
            @click="toggleSSEEnabled"
          >
            <v-icon size="12" class="mr-1">mdi-circle-outline</v-icon>
            {{ t('requestLog.polling') }}
          </v-chip>
        </template>
      </v-tooltip>
      <!-- Auto-refresh toggle: same small clickable chip as the live indicator, so the state reads
           as one icon and the wording moves into the tooltip -->
      <v-tooltip
        :text="autoRefreshEnabled ? t('requestLog.autoRefreshing') : t('requestLog.autoRefreshOff')"
        location="top"
      >
        <template v-slot:activator="{ props }">
          <v-chip
            v-bind="props"
            :color="autoRefreshEnabled ? 'info' : 'grey'"
            size="small"
            :variant="autoRefreshEnabled ? 'flat' : 'tonal'"
            class="mr-2 clickable-chip auto-refresh-chip"
            :aria-label="autoRefreshEnabled ? t('requestLog.autoRefreshing') : t('requestLog.autoRefreshOff')"
            @click="toggleAutoRefresh"
          >
            <v-icon size="14" :class="{ spin: autoRefreshEnabled && !isSSEConnected }">{{
              autoRefreshEnabled ? 'mdi-sync' : 'mdi-sync-off'
            }}</v-icon>
          </v-chip>
        </template>
      </v-tooltip>
      <v-spacer />
      <CheckedSessionChips v-if="canManageLogAdminSettings" />
      <!-- One chip per concurrency-limited channel: slots in use and requests waiting (admin only) -->
      <v-tooltip v-for="channel in concurrencyChips" :key="channel.key" location="top">
        <template v-slot:activator="{ props }">
          <v-chip v-bind="props" class="mr-2" size="small" variant="tonal" :color="channel.color">
            <v-icon size="14" class="mr-1">mdi-traffic-light</v-icon>
            {{ channel.label }}
          </v-chip>
        </template>
        <div>{{ channel.tooltip }}</div>
        <div>{{ channel.queueLine }}</div>
      </v-tooltip>
      <v-chip class="mr-2" size="small" variant="tonal">
        {{ t('requestLog.totalRecords', { count: total }) }}
      </v-chip>
      <v-btn icon variant="text" size="small" class="neo-btn" @click="showSettings = true">
        <v-icon size="20">mdi-cog</v-icon>
      </v-btn>
    </div>

    <v-alert v-if="hideQuotaError" type="error" closable class="mb-2" @click:close="hideQuotaError = false">
      {{ t('forwardProxy.hideQuotaAccountFailed') }}
    </v-alert>

    <v-card class="log-table-card">
      <!-- Mobile Card View -->
      <div v-if="isMobile" class="mobile-log-list">
        <v-progress-linear v-if="loading" indeterminate color="primary" class="mb-2" />

        <div v-if="!loading && logs.length === 0" class="text-center pa-8 text-grey">
          {{ t('requestLog.noData') }}
        </div>

        <v-card
          v-for="item in logs"
          :key="item.id"
          role="article"
          :aria-label="getLogCardAriaLabel(item)"
          variant="outlined"
          class="mobile-log-card mb-3"
          :class="{
            'pending-card': item.status === 'pending',
            'session-check-card': sessionCheckKind(item),
            'card-enter': newIds.has(item.id),
            'card-flash': updatedIds.has(item.id)
          }"
          @click="openDebugModal(item)"
        >
          <!-- Header: Status, Model, Debug Icon -->
          <div class="mobile-card-header d-flex align-center justify-space-between pa-3 pb-2">
            <div class="d-flex align-center ga-2">
              <v-chip
                v-if="item.status !== 'pending'"
                size="small"
                :color="getRequestStatusColor(item.status)"
                variant="flat"
              >
                {{ item.httpStatus || getRequestStatusLabel(item.status) }}
              </v-chip>
              <div v-else class="skeleton-bar" style="width: 52px; height: 24px; border-radius: 12px" />

              <v-icon v-if="item.hasDebugData" size="16" color="info">mdi-bug-outline</v-icon>
            </div>
            <span class="text-caption text-grey">{{ formatTime(item.initialTime) }}</span>
          </div>

          <!-- Model & Channel -->
          <div class="mobile-card-section px-3 pb-2">
            <div class="d-flex align-center justify-space-between">
              <div class="text-body-2">
                <v-icon size="16" class="mr-1">mdi-head-snowflake-outline</v-icon>
                {{ getLogDisplayModel(item) || t('requestLog.unknown') }}
                <v-tooltip v-if="item.reasoningEffort" location="top">
                  <template v-slot:activator="{ props }">
                    <span
                      v-bind="props"
                      class="reasoning-effort-badge"
                      :class="getReasoningEffortClass(item.reasoningEffort)"
                      >{{ getReasoningEffortLabel(item.reasoningEffort) }}</span
                    >
                  </template>
                  <div class="reasoning-effort-tooltip">
                    <span class="effort-label">{{ t('requestLog.reasoningEffort') }}</span>
                    <span class="effort-value" :class="getReasoningEffortClass(item.reasoningEffort)">
                      {{ getReasoningEffortLabel(item.reasoningEffort) }}
                    </span>
                  </div>
                </v-tooltip>
              </div>
              <div v-if="canManageLogAdminSettings" class="text-caption text-grey">
                <v-icon size="14" class="mr-1">mdi-cloud-outline</v-icon>
                {{ getChannelDisplayName(item) }}
              </div>
            </div>
          </div>

          <v-divider />

          <!-- Session & Client -->
          <div class="mobile-card-section px-3 py-2">
            <div class="text-caption">
              <div class="d-flex align-center mb-1">
                <v-icon size="14" class="mr-1">mdi-chat-processing-outline</v-icon>
                <span class="text-grey mr-1">{{ t('requestLog.sessionId') }}:</span>
                <v-tooltip v-if="item.sessionId" location="top" max-width="400">
                  <template v-slot:activator="{ props }">
                    <span v-bind="props" class="text-truncate">{{ item.sessionId }}</span>
                  </template>
                  <span>{{ item.sessionId }}</span>
                </v-tooltip>
                <span v-else class="text-truncate">-</span>
              </div>
              <div class="d-flex align-center">
                <v-icon size="14" class="mr-1">mdi-laptop</v-icon>
                <span class="text-grey mr-1">{{ t('requestLog.client') }}:</span>
                <v-chip v-if="sessionCheckKind(item)" size="x-small" variant="flat" color="info">
                  <v-icon start size="12">mdi-shield-search</v-icon>
                  {{ t(`requestLog.sessionCheck.${sessionCheckKind(item)}`) }}
                </v-chip>
                <v-tooltip v-else-if="item.clientId" location="top" max-width="400">
                  <template v-slot:activator="{ props }">
                    <span v-bind="props" class="text-truncate">{{ item.clientId }}</span>
                  </template>
                  <span>{{ item.clientId }}</span>
                </v-tooltip>
                <span v-else class="text-truncate">-</span>
              </div>
            </div>
          </div>

          <v-divider />

          <!-- Metrics -->
          <div class="mobile-card-section px-3 py-2">
            <div class="d-flex justify-space-between text-caption mb-1">
              <span>
                <v-icon size="14" class="mr-1">mdi-clock-outline</v-icon>
                F: {{ formatTimingMetric(item, 'firstToken') }} | D: {{ formatTimingMetric(item, 'duration') }} | S:
                {{ formatTimingMetric(item, 'streamingDuration') }}
              </span>
            </div>
            <div class="d-flex justify-space-between text-caption">
              <span>
                <v-icon size="14" class="mr-1">mdi-message-outline</v-icon>
                In: {{ formatNumber(item.inputTokens) }} | Out: {{ formatNumber(item.outputTokens) }}
              </span>
              <span v-if="item.price" class="text-success">
                <v-icon size="14" class="mr-1">mdi-currency-usd</v-icon>
                {{ formatPriceDetailed(item.price) }}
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

        <!-- Mobile Pagination -->
        <div class="mobile-pagination d-flex align-center justify-center ga-2 pa-4">
          <v-btn variant="text" size="small" :disabled="offset === 0" @click="prevPage">
            {{ t('requestLog.prevPage') }}
          </v-btn>
          <span class="text-caption text-grey">
            {{ offset + 1 }} - {{ Math.min(offset + pageSize, total) }} / {{ total }}
          </span>
          <v-btn variant="text" size="small" :disabled="!hasMore" @click="nextPage">
            {{ t('requestLog.nextPage') }}
          </v-btn>
        </div>
      </div>

      <!-- Desktop Table View -->
      <v-data-table
        v-else
        ref="logTableRef"
        :headers="headers"
        :items="logs"
        :loading="loading"
        :items-per-page="pageSize"
        density="compact"
        class="log-table resizable-table"
        :row-props="getRowProps"
      >
        <!-- Custom headers with resize handles - using headers slot for proper dynamic binding -->
        <template v-slot:headers="{ columns }">
          <tr>
            <th
              v-for="column in columns"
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
                <template v-if="column.key === 'providerName' && canManageLogAdminSettings">
                  <span :class="getHeaderColorClass(column.key ?? '')">{{ column.title }}</span>
                  <v-tooltip :text="t('requestLog.filterByChannel')" location="top">
                    <template v-slot:activator="{ props: tooltipProps }">
                      <span v-bind="tooltipProps" class="channel-filter-tooltip-wrapper" @click.stop>
                        <v-menu v-model="channelFilterMenuOpen" :close-on-content-click="false" location="bottom start">
                          <template v-slot:activator="{ props: menuProps }">
                            <v-btn
                              v-bind="menuProps"
                              icon
                              variant="text"
                              size="x-small"
                              class="channel-filter-btn"
                              :color="selectedChannelFilter ? 'primary' : undefined"
                              :aria-label="t('requestLog.filterByChannel')"
                            >
                              <v-icon size="16">{{
                                selectedChannelFilter ? 'mdi-filter' : 'mdi-filter-outline'
                              }}</v-icon>
                            </v-btn>
                          </template>
                          <div class="channel-filter-menu" @click.stop>
                            <v-autocomplete
                              v-model="selectedChannelFilter"
                              :items="channelFilterOptions"
                              item-title="label"
                              item-value="value"
                              :label="t('requestLog.filterByChannel')"
                              density="compact"
                              variant="outlined"
                              clearable
                              hide-details
                              autofocus
                              class="channel-filter-select"
                              @update:model-value="onChannelFilterChange"
                            >
                              <template v-slot:prepend-inner>
                                <v-icon size="18">mdi-filter-outline</v-icon>
                              </template>
                            </v-autocomplete>
                          </div>
                        </v-menu>
                      </span>
                    </template>
                  </v-tooltip>
                </template>
                <span v-else :class="getHeaderColorClass(column.key ?? '')">{{ column.title }}</span>
                <div
                  v-if="column.key && column.key !== 'status'"
                  class="resize-handle"
                  @pointerdown="startResize($event, column.key)"
                ></div>
              </div>
            </th>
          </tr>
        </template>

        <template v-slot:item.status="{ item }">
          <div class="d-flex align-center ga-1">
            <div
              v-if="item.status === 'pending'"
              class="skeleton-bar"
              style="width: 52px; height: 20px; border-radius: 10px"
            />
            <v-tooltip v-else-if="item.error || item.upstreamError || item.failoverInfo" location="top" max-width="400">
              <template v-slot:activator="{ props }">
                <v-chip v-bind="props" size="x-small" :color="getRequestStatusColor(item.status)" variant="flat">
                  {{ item.httpStatus || getRequestStatusLabel(item.status) }}
                </v-chip>
              </template>
              <div class="error-tooltip">
                <div v-if="item.failoverInfo" class="failover-info-line">
                  <span class="error-label">{{ t('requestLog.failoverInfo') }}:</span>
                  <span class="failover-info-text">{{ item.failoverInfo }}</span>
                </div>
                <div v-if="item.error" class="error-line">
                  <span class="error-label">{{ t('requestLog.error') }}:</span>
                  <span>{{ item.error }}</span>
                </div>
                <div v-if="item.upstreamError" class="upstream-error-line">
                  <span class="error-label">{{ t('requestLog.upstreamResponse') }}:</span>
                  <span class="upstream-error-text">{{ item.upstreamError }}</span>
                </div>
              </div>
            </v-tooltip>
            <v-chip v-else size="x-small" :color="getRequestStatusColor(item.status)" variant="flat">
              {{ item.httpStatus || getRequestStatusLabel(item.status) }}
            </v-chip>
            <!-- Debug data indicator -->
            <v-tooltip v-if="item.hasDebugData" location="top">
              <template v-slot:activator="{ props }">
                <v-icon v-bind="props" size="14" color="info" class="debug-indicator">mdi-bug-outline</v-icon>
              </template>
              {{ t('requestLog.hasDebugData') }}
            </v-tooltip>
          </div>
        </template>

        <template v-slot:item.initialTime="{ item }">
          <span class="text-caption">{{ formatTime(item.initialTime) }}</span>
        </template>

        <template v-slot:item.firstTokenDurationMs="{ item }">
          <div v-if="item.status === 'pending'" class="skeleton-bar" style="width: 96px; height: 28px" />
          <v-tooltip v-else location="top" max-width="340">
            <template v-slot:activator="{ props }">
              <div v-bind="props" class="timing-stacked">
                <span class="timing-cell">
                  <span
                    class="timing-num"
                    :class="
                      hasFirstTokenMetric(item)
                        ? 'duration-' + getDurationColor(item.firstTokenDurationMs ?? 0)
                        : 'timing-muted'
                    "
                  >
                    {{ formatTimingMetric(item, 'firstToken') }}
                  </span>
                  <span class="timing-sym">F</span>
                </span>
                <span class="timing-cell">
                  <span class="timing-num" :class="'duration-' + getDurationColor(item.durationMs)">{{
                    formatTimingMetric(item, 'duration')
                  }}</span>
                  <span class="timing-sym">D</span>
                </span>
                <span class="timing-cell">
                  <span class="timing-num" :class="getStreamingDurationClass(item)">{{
                    formatTimingMetric(item, 'streamingDuration')
                  }}</span>
                  <span class="timing-sym">S</span>
                </span>
                <span class="timing-cell">
                  <span class="timing-num" :class="getTimingTpsClass(item)">{{ formatTimingMetric(item, 'tps') }}</span>
                  <span class="timing-sym">T</span>
                </span>
              </div>
            </template>
            <div class="timing-tooltip">
              <div class="timing-tooltip-row">
                <span class="timing-tooltip-label">{{ t('requestLog.firstTokenDuration') }}:</span>
                <span class="timing-tooltip-value">{{ formatFirstTokenDuration(item) }}</span>
              </div>
              <div class="timing-tooltip-row">
                <span class="timing-tooltip-label">{{ t('requestLog.duration') }}:</span>
                <span class="timing-tooltip-value">{{ formatDuration(item.durationMs) }}</span>
              </div>
              <div class="timing-tooltip-row">
                <span class="timing-tooltip-label">{{ t('requestLog.streamingDuration') }}:</span>
                <span class="timing-tooltip-value">{{ formatTimingMetric(item, 'streamingDuration') }}</span>
              </div>
              <div class="timing-tooltip-row">
                <span class="timing-tooltip-label">{{ t('requestLog.tps') }}:</span>
                <span class="timing-tooltip-value">{{ formatTimingMetric(item, 'tps') }}</span>
              </div>
            </div>
          </v-tooltip>
        </template>

        <template v-slot:item.providerName="{ item }">
          <div v-if="item.status === 'pending' && !item.subscriptionAccountKey" class="d-flex flex-column ga-1">
            <div class="skeleton-bar" style="width: 80px; height: 12px" />
            <div class="skeleton-bar" style="width: 56px; height: 10px" />
          </div>
          <!-- Stacked: Channel + Model -->
          <v-tooltip v-else-if="isStacked('providerName')" location="top" max-width="400">
            <template v-slot:activator="{ props }">
              <div v-bind="props" class="stacked-cell">
                <v-chip
                  size="x-small"
                  variant="text"
                  class="provider-chip"
                  :class="{ 'subscription-channel': !!item.subscriptionAccountKey }"
                >
                  <v-icon
                    v-if="item.type === 'claude'"
                    start
                    size="14"
                    icon="custom:claude"
                    class="provider-icon mr-1"
                  />
                  <v-icon
                    v-else-if="isOpenAIFamilyType(item.type)"
                    start
                    size="14"
                    icon="custom:codex"
                    class="provider-icon mr-1"
                  />
                  <v-icon
                    v-else-if="item.type === 'gemini'"
                    start
                    size="14"
                    icon="custom:gemini"
                    class="provider-icon mr-1"
                  />
                  <v-icon
                    v-else-if="item.type === 'codeium'"
                    start
                    size="14"
                    icon="mdi-robot-outline"
                    class="provider-icon mr-1"
                  />
                  <span class="subscription-channel-label">{{ getChannelDisplayName(item) }}</span>
                  <v-tooltip v-if="isForwardProxyLog(item)" location="top">
                    <template v-slot:activator="{ props: fwdProps }">
                      <v-icon v-bind="fwdProps" size="12" class="ml-1" color="grey">mdi-shield-lock-outline</v-icon>
                    </template>
                    {{ t('forwardProxy.title') }}
                  </v-tooltip>
                </v-chip>
                <span v-if="item.model || item.responseModel" class="stacked-secondary">
                  {{ getLogDisplayModel(item) }}
                  <span
                    v-if="item.reasoningEffort"
                    class="reasoning-effort-badge"
                    :class="getReasoningEffortClass(item.reasoningEffort)"
                    >{{ getReasoningEffortLabel(item.reasoningEffort) }}</span
                  >
                  <v-icon v-else-if="hasModelMapping(item)" size="10" class="ml-1">mdi-swap-horizontal</v-icon>
                  <v-icon v-if="hasAcceleratedTier(item)" size="12" class="ml-1" color="warning">mdi-flash</v-icon>
                  <v-icon v-if="item.serviceTierOverridden" size="12" class="ml-1" color="info">mdi-auto-fix</v-icon>
                  <v-icon
                    v-if="getXInitiatorIndicator(item)"
                    size="12"
                    class="ml-1"
                    :color="getXInitiatorIconColor(item)"
                  >
                    {{ getXInitiatorIcon(item) }}
                  </v-icon>
                </span>
              </div>
            </template>
            <div class="stacked-tooltip">
              <div>
                <strong>{{ t('requestLog.channel') }}:</strong> {{ getChannelDisplayName(item)
                }}<span v-if="isForwardProxyLog(item)"> ({{ t('forwardProxy.title') }})</span>
              </div>
              <div v-if="item.type">
                <strong>{{ t('requestLog.providerType') }}:</strong> {{ item.type }}
              </div>
              <div v-if="getLegacyProviderName(item)">
                <strong>{{ t('requestLog.legacyProviderName') }}:</strong> {{ getLegacyProviderName(item) }}
              </div>
              <div v-if="getTransportIcon(item)">
                <strong>{{ t('requestLog.transport') }}:</strong> {{ getTransportLabel(item) }}
              </div>
              <div>
                <strong>{{ t('requestLog.model') }}:</strong> {{ getLogDisplayModel(item) }}
              </div>
              <div v-if="item.reasoningEffort">
                <strong>{{ t('requestLog.reasoningEffort') }}</strong> {{ item.reasoningEffort }}
              </div>
              <div v-if="hasModelMapping(item)">
                <strong>{{ t('requestLog.requestedModel') }}:</strong> {{ item.model }} → {{ item.responseModel }}
              </div>
              <div v-if="hasAcceleratedTier(item)">
                <strong>{{ speedLabel(item) }}:</strong> {{ t('common.yes') }}
              </div>
              <div v-if="item.serviceTierOverridden">
                <strong>{{ getServiceTierOverrideLabel(item) }}:</strong> {{ t('common.yes') }}
              </div>
              <div v-if="getXInitiatorIndicator(item)">
                <strong>X-Initiator:</strong> {{ getXInitiatorTooltip(item) }}
              </div>
            </div>
          </v-tooltip>
          <!-- Expanded: Channel only -->
          <v-chip
            v-else
            size="x-small"
            variant="text"
            class="provider-chip"
            :class="{ 'subscription-channel': !!item.subscriptionAccountKey }"
          >
            <v-icon v-if="item.type === 'claude'" start size="14" icon="custom:claude" class="provider-icon mr-1" />
            <v-icon
              v-else-if="isOpenAIFamilyType(item.type)"
              start
              size="14"
              icon="custom:codex"
              class="provider-icon mr-1"
            />
            <v-icon
              v-else-if="item.type === 'gemini'"
              start
              size="14"
              icon="custom:gemini"
              class="provider-icon mr-1"
            />
            <v-icon
              v-else-if="item.type === 'codeium'"
              start
              size="14"
              icon="mdi-robot-outline"
              class="provider-icon mr-1"
            />
            <span class="subscription-channel-label">{{ getChannelDisplayName(item) }}</span>
            <v-tooltip v-if="isForwardProxyLog(item)" location="top">
              <template v-slot:activator="{ props: fwdProps }">
                <v-icon v-bind="fwdProps" size="12" class="ml-1" color="grey">mdi-shield-lock-outline</v-icon>
              </template>
              {{ t('forwardProxy.title') }}
            </v-tooltip>
          </v-chip>
        </template>

        <template v-slot:item.model="{ item }">
          <!-- Model with reasoning effort badge -->
          <v-tooltip v-if="item.reasoningEffort" location="top" max-width="480">
            <template v-slot:activator="{ props }">
              <span v-bind="props" class="text-caption font-weight-medium model-with-effort">
                {{ getLogDisplayModel(item) }}
                <span class="reasoning-effort-badge" :class="getReasoningEffortClass(item.reasoningEffort)">{{
                  getReasoningEffortLabel(item.reasoningEffort)
                }}</span>
                <v-icon v-if="hasModelMapping(item)" size="12" class="ml-1">mdi-swap-horizontal</v-icon>
                <v-icon v-if="hasAcceleratedTier(item)" size="12" class="ml-1" color="warning">mdi-flash</v-icon>
                <v-icon v-if="item.serviceTierOverridden" size="12" class="ml-1" color="info">mdi-auto-fix</v-icon>
                <v-icon
                  v-if="getXInitiatorIndicator(item)"
                  size="12"
                  class="ml-1"
                  :color="getXInitiatorIconColor(item)"
                >
                  {{ getXInitiatorIcon(item) }}
                </v-icon>
              </span>
            </template>
            <div class="reasoning-effort-tooltip">
              <span class="effort-label">{{ t('requestLog.reasoningEffort') }}</span>
              <span class="effort-value" :class="getReasoningEffortClass(item.reasoningEffort)">
                {{ getReasoningEffortLabel(item.reasoningEffort) }}
              </span>
              <template v-if="hasModelMapping(item)">
                <span class="ml-2 effort-label">{{ t('requestLog.requestedModel') }}</span>
                <span>{{ item.model }} → {{ item.responseModel }}</span>
              </template>
              <v-icon v-if="hasAcceleratedTier(item)" size="14" color="warning">mdi-flash</v-icon>
              <span v-if="hasAcceleratedTier(item)" class="effort-label">{{ speedLabel(item) }}</span>
              <v-icon v-if="item.serviceTierOverridden" size="14" class="ml-2" color="info">mdi-auto-fix</v-icon>
              <span v-if="item.serviceTierOverridden" class="ml-1">{{ getServiceTierOverrideLabel(item) }}</span>
              <span v-if="getXInitiatorIndicator(item)" class="ml-2 effort-label">X-Initiator</span>
              <span v-if="getXInitiatorIndicator(item)">{{ getXInitiatorTooltip(item) }}</span>
            </div>
          </v-tooltip>
          <!-- Model with response model mapping tooltip -->
          <v-tooltip v-else-if="hasModelMapping(item)" location="top" max-width="400">
            <template v-slot:activator="{ props }">
              <span v-bind="props" class="text-caption font-weight-medium model-with-mapping">
                {{ getLogDisplayModel(item) }}
                <v-icon size="12" class="ml-1">mdi-swap-horizontal</v-icon>
                <v-icon v-if="hasAcceleratedTier(item)" size="12" class="ml-1" color="warning">mdi-flash</v-icon>
                <v-icon v-if="item.serviceTierOverridden" size="12" class="ml-1" color="info">mdi-auto-fix</v-icon>
                <v-icon
                  v-if="getXInitiatorIndicator(item)"
                  size="12"
                  class="ml-1"
                  :color="getXInitiatorIconColor(item)"
                >
                  {{ getXInitiatorIcon(item) }}
                </v-icon>
              </span>
            </template>
            <div class="model-mapping-tooltip">
              <span class="request-model">{{ item.model }}</span>
              <v-icon size="14" class="mx-1">mdi-arrow-right</v-icon>
              <span class="response-model">{{ item.responseModel }}</span>
              <v-icon v-if="hasAcceleratedTier(item)" size="14" class="ml-2" color="warning">mdi-flash</v-icon>
              <span v-if="hasAcceleratedTier(item)" class="ml-1">{{ speedLabel(item) }}</span>
              <v-icon v-if="item.serviceTierOverridden" size="14" class="ml-2" color="info">mdi-auto-fix</v-icon>
              <span v-if="item.serviceTierOverridden" class="ml-1">{{ getServiceTierOverrideLabel(item) }}</span>
              <span v-if="getXInitiatorIndicator(item)" class="ml-2">- {{ getXInitiatorTooltip(item) }}</span>
            </div>
          </v-tooltip>
          <v-tooltip v-else-if="hasServiceTierIndicator(item)" location="top">
            <template v-slot:activator="{ props }">
              <span v-bind="props" class="text-caption font-weight-medium">
                {{ getLogDisplayModel(item) }}
                <v-icon v-if="hasAcceleratedTier(item)" size="12" class="ml-1" color="warning">mdi-flash</v-icon>
                <v-icon v-if="item.serviceTierOverridden" size="12" class="ml-1" color="info">mdi-auto-fix</v-icon>
                <v-icon
                  v-if="getXInitiatorIndicator(item)"
                  size="12"
                  class="ml-1"
                  :color="getXInitiatorIconColor(item)"
                >
                  {{ getXInitiatorIcon(item) }}
                </v-icon>
              </span>
            </template>
            <span v-if="hasAcceleratedTier(item)">{{ speedLabel(item) }}</span>
            <span v-if="hasAcceleratedTier(item) && item.serviceTierOverridden"> - </span>
            <span v-if="item.serviceTierOverridden">{{ getServiceTierOverrideLabel(item) }}</span>
            <span v-if="getXInitiatorIndicator(item) && hasServiceTierIndicator(item)"> - </span>
            <span v-if="getXInitiatorIndicator(item)">{{ getXInitiatorTooltip(item) }}</span>
          </v-tooltip>
          <v-tooltip v-else-if="getXInitiatorIndicator(item)" location="top">
            <template v-slot:activator="{ props }">
              <span v-bind="props" class="text-caption font-weight-medium">
                {{ getLogDisplayModel(item) }}
                <v-icon size="12" class="ml-1" :color="getXInitiatorIconColor(item)">
                  {{ getXInitiatorIcon(item) }}
                </v-icon>
              </span>
            </template>
            <span>{{ getXInitiatorTooltip(item) }}</span>
          </v-tooltip>
          <span v-else class="text-caption font-weight-medium">{{ getLogDisplayModel(item) }}</span>
        </template>

        <template v-slot:item.apiKeyId="{ item }">
          <v-tooltip
            v-if="item.apiKeyId !== undefined && item.apiKeyId !== null && getAPIKeyName(item.apiKeyId)"
            location="top"
            max-width="300"
          >
            <template v-slot:activator="{ props }">
              <v-chip
                v-bind="props"
                size="x-small"
                variant="tonal"
                :color="item.apiKeyId === 0 ? 'warning' : 'primary'"
              >
                {{ getAPIKeyName(item.apiKeyId) }}
              </v-chip>
            </template>
            <span class="id-tooltip">{{
              item.apiKeyId === 0 ? 'Master Key (from .env)' : `ID: ${item.apiKeyId}`
            }}</span>
          </v-tooltip>
          <span v-else class="text-caption mono-text id-cell">—</span>
        </template>

        <template v-slot:item.clientId="{ item }">
          <!-- Stacked: Client + Session -->
          <v-tooltip v-if="isStacked('clientId')" location="top" max-width="600">
            <template v-slot:activator="{ props }">
              <div v-bind="props" class="stacked-cell">
                <span v-if="item.clientId" class="client-id-with-transport">
                  <v-chip
                    v-if="sessionCheckKind(item)"
                    size="x-small"
                    variant="flat"
                    color="info"
                    class="session-check-chip"
                  >
                    <v-icon start size="12">mdi-shield-search</v-icon>
                    {{ t(`requestLog.sessionCheck.${sessionCheckKind(item)}`) }}
                  </v-chip>
                  <span
                    v-else
                    class="text-caption mono-text id-cell"
                    :class="{ 'clickable-id': canManageLogAdminSettings }"
                    @click.stop="canManageLogAdminSettings && openAliasDialog(item.clientId)"
                  >
                    {{ getDisplayUserId(item.clientId) }}
                  </span>
                  <v-tooltip v-if="getTransportIcon(item)" location="top">
                    <template v-slot:activator="{ props: transportProps }">
                      <v-icon
                        v-bind="transportProps"
                        class="transport-icon"
                        :color="getTransportColor(item)"
                        size="13"
                        @click.stop
                      >
                        {{ getTransportIcon(item) }}
                      </v-icon>
                    </template>
                    <span>{{ getTransportLabel(item) }}</span>
                  </v-tooltip>
                  <v-icon
                    v-if="getContinueThinkingIcon(item)"
                    class="transport-icon"
                    :color="getContinueThinkingColor(item)"
                    size="13"
                    @click.stop
                  >
                    {{ getContinueThinkingIcon(item) }}
                  </v-icon>
                  <v-icon
                    v-if="getDegradeCheckView(item)?.icon"
                    class="transport-icon"
                    :color="getDegradeCheckView(item)?.color"
                    size="13"
                    @click.stop
                  >
                    {{ getDegradeCheckView(item)?.icon }}
                  </v-icon>
                </span>
                <span v-else class="text-caption mono-text id-cell">—</span>
                <span v-if="item.sessionId" class="stacked-secondary mono-text">
                  {{ formatId(item.sessionId) }}
                </span>
              </div>
            </template>
            <div class="id-tooltip">
              <div v-if="item.clientId">
                <div v-if="getUserAlias(item.clientId)" class="alias-tooltip-row">
                  <span class="alias-label">{{ t('requestLog.alias') }}:</span> {{ getUserAlias(item.clientId) }}
                </div>
                <div>
                  <span class="id-label">{{ t('requestLog.clientId') }}:</span> {{ normalizeUserId(item.clientId) }}
                </div>
                <div v-if="getTransportIcon(item)">
                  <span class="id-label">{{ t('requestLog.transport') }}:</span> {{ getTransportLabel(item) }}
                </div>
                <div v-if="getContinueThinkingIcon(item)">
                  <span class="id-label">{{ t('requestLog.continueThinking') }}:</span>
                  {{ getContinueThinkingLabel(item) }}
                </div>
                <div v-if="sessionCheckKind(item)">
                  {{ t(`requestLog.sessionCheckHint.${sessionCheckKind(item)}`) }}
                </div>
                <div v-if="getDegradeCheckView(item)">
                  <span class="id-label">{{ t('requestLog.degradeCheck') }}:</span>
                  {{ getDegradeCheckView(item)?.label }}
                </div>
                <div v-if="item.upstreamAccount">
                  <span class="id-label">{{ t('requestLog.upstreamAccount') }}:</span> {{ item.upstreamAccount }}
                </div>
                <div v-if="item.upstreamSession && item.upstreamSession !== item.sessionId">
                  <span class="id-label">{{ t('requestLog.upstreamSession') }}:</span> {{ item.upstreamSession }}
                </div>
              </div>
              <div v-else>
                <span class="id-label">{{ t('requestLog.clientId') }}:</span> —
              </div>
              <div>
                <span class="id-label">{{ t('requestLog.sessionId') }}:</span> {{ item.sessionId || '—' }}
              </div>
            </div>
          </v-tooltip>
          <!-- Expanded: Client only -->
          <v-tooltip v-else-if="item.clientId" location="top" max-width="600">
            <template v-slot:activator="{ props }">
              <span v-bind="props" class="client-id-with-transport">
                <v-chip
                  v-if="sessionCheckKind(item)"
                  size="x-small"
                  variant="flat"
                  color="info"
                  class="session-check-chip"
                >
                  <v-icon start size="12">mdi-shield-search</v-icon>
                  {{ t(`requestLog.sessionCheck.${sessionCheckKind(item)}`) }}
                </v-chip>
                <span
                  v-else
                  class="text-caption mono-text id-cell"
                  :class="{ 'clickable-id': canManageLogAdminSettings }"
                  @click.stop="canManageLogAdminSettings && openAliasDialog(item.clientId)"
                >
                  {{ getDisplayUserId(item.clientId) }}
                </span>
                <v-tooltip v-if="getTransportIcon(item)" location="top">
                  <template v-slot:activator="{ props: transportProps }">
                    <v-icon
                      v-bind="transportProps"
                      class="transport-icon"
                      :color="getTransportColor(item)"
                      size="13"
                      @click.stop
                    >
                      {{ getTransportIcon(item) }}
                    </v-icon>
                  </template>
                  <span>{{ getTransportLabel(item) }}</span>
                </v-tooltip>
                <v-icon
                  v-if="getContinueThinkingIcon(item)"
                  class="transport-icon"
                  :color="getContinueThinkingColor(item)"
                  size="13"
                  @click.stop
                >
                  {{ getContinueThinkingIcon(item) }}
                </v-icon>
                <v-icon
                  v-if="getDegradeCheckView(item)?.icon"
                  class="transport-icon"
                  :color="getDegradeCheckView(item)?.color"
                  size="13"
                  @click.stop
                >
                  {{ getDegradeCheckView(item)?.icon }}
                </v-icon>
              </span>
            </template>
            <div class="id-tooltip">
              <div v-if="getUserAlias(item.clientId)" class="alias-tooltip-row">
                <span class="alias-label">{{ t('requestLog.alias') }}:</span> {{ getUserAlias(item.clientId) }}
              </div>
              <div>
                <span class="id-label">{{ t('requestLog.clientId') }}:</span> {{ normalizeUserId(item.clientId) }}
              </div>
              <div v-if="getTransportIcon(item)">
                <span class="id-label">{{ t('requestLog.transport') }}:</span> {{ getTransportLabel(item) }}
              </div>
              <div v-if="getContinueThinkingIcon(item)">
                <span class="id-label">{{ t('requestLog.continueThinking') }}:</span>
                {{ getContinueThinkingLabel(item) }}
              </div>
              <div v-if="sessionCheckKind(item)">
                {{ t(`requestLog.sessionCheckHint.${sessionCheckKind(item)}`) }}
              </div>
              <div v-if="getDegradeCheckView(item)">
                <span class="id-label">{{ t('requestLog.degradeCheck') }}:</span>
                {{ getDegradeCheckView(item)?.label }}
              </div>
              <div v-if="item.upstreamAccount">
                <span class="id-label">{{ t('requestLog.upstreamAccount') }}:</span> {{ item.upstreamAccount }}
              </div>
              <div v-if="item.upstreamSession && item.upstreamSession !== item.sessionId">
                <span class="id-label">{{ t('requestLog.upstreamSession') }}:</span> {{ item.upstreamSession }}
              </div>
            </div>
          </v-tooltip>
          <span v-else class="text-caption mono-text id-cell">—</span>
        </template>

        <template v-slot:item.sessionId="{ item }">
          <v-tooltip v-if="item.sessionId" location="top" max-width="600">
            <template v-slot:activator="{ props }">
              <span v-bind="props" class="text-caption mono-text id-cell">
                {{ formatId(item.sessionId) }}
              </span>
            </template>
            <span class="id-tooltip">{{ item.sessionId }}</span>
          </v-tooltip>
          <span v-else class="text-caption mono-text id-cell">—</span>
        </template>

        <template v-slot:item.tokens="{ item }">
          <div v-if="item.status === 'pending'" class="skeleton-bar" style="width: 72px; height: 12px" />
          <v-tooltip v-else location="top" max-width="300">
            <template v-slot:activator="{ props }">
              <div v-bind="props" class="tokens-stacked">
                <span class="token-cell input-color"
                  ><span class="token-num">{{ formatTokensCompact(item.inputTokens) }}</span
                  ><span class="token-sym">↑</span></span
                >
                <span class="token-cell output-color"
                  ><span class="token-num">{{ formatTokensCompact(item.outputTokens) }}</span
                  ><span class="token-sym">↓</span></span
                >
                <span class="token-cell cache-create-color cache-cell"
                  ><span class="token-num">{{ formatTokensCompact(item.cacheCreationInputTokens) }}</span
                  ><span class="token-sym">+</span></span
                >
                <span class="token-cell cache-hit-color cache-cell"
                  ><span class="token-num">{{ formatTokensCompact(item.cacheReadInputTokens) }}</span
                  ><span class="token-sym">⚡</span></span
                >
              </div>
            </template>
            <div class="tokens-tooltip">
              <div class="tooltip-row">
                <span class="tooltip-label">{{ t('requestLog.input') }}:</span>
                <span class="input-color">{{ formatNumber(item.inputTokens) }}</span>
              </div>
              <div class="tooltip-row">
                <span class="tooltip-label">{{ t('requestLog.output') }}:</span>
                <span class="output-color">{{ formatNumber(item.outputTokens) }}</span>
              </div>
              <div class="tooltip-row">
                <span class="tooltip-label">{{ t('requestLog.cacheCreation') }}:</span>
                <span class="cache-create-color">{{ formatNumber(item.cacheCreationInputTokens) }}</span>
              </div>
              <div class="tooltip-row">
                <span class="tooltip-label">{{ t('requestLog.cacheHit') }}:</span>
                <span class="cache-hit-color">{{ formatNumber(item.cacheReadInputTokens) }}</span>
              </div>
            </div>
          </v-tooltip>
        </template>

        <template v-slot:item.price="{ item }">
          <div v-if="item.status === 'pending'" class="skeleton-bar" style="width: 48px; height: 12px" />
          <v-tooltip v-else-if="hasCostBreakdown(item)" location="top" max-width="300">
            <template v-slot:activator="{ props }">
              <span
                v-bind="props"
                class="text-caption price-value price-with-tooltip"
                :class="{ 'price-zero': !item.price }"
              >
                {{ formatPriceDetailed(item.price) }}
                <span v-if="item.pricedByTargetModel" class="priced-by-target-badge" title="Priced by target model"
                  >T</span
                >
              </span>
            </template>
            <div class="cost-breakdown-tooltip">
              <div class="cost-breakdown-title">Cost Breakdown</div>
              <div
                v-if="item.pricedByTargetModel"
                class="cost-breakdown-row"
                style="color: #7c4dff; font-style: italic"
              >
                <span class="cost-label">Priced by target model</span>
              </div>
              <div class="cost-breakdown-row" v-if="item.inputCost">
                <span class="cost-label">Input:</span>
                <span class="cost-value">{{ formatPriceDetailed(item.inputCost) }}</span>
              </div>
              <div class="cost-breakdown-row" v-if="item.outputCost">
                <span class="cost-label">Output:</span>
                <span class="cost-value">{{ formatPriceDetailed(item.outputCost) }}</span>
              </div>
              <div class="cost-breakdown-row cache-create-row" v-if="item.cacheCreationCost">
                <span class="cost-label">Cache Create:</span>
                <span class="cost-value">{{ formatPriceDetailed(item.cacheCreationCost) }}</span>
              </div>
              <div class="cost-breakdown-row cache-hit-row" v-if="item.cacheReadCost">
                <span class="cost-label">Cache Hit:</span>
                <span class="cost-value">{{ formatPriceDetailed(item.cacheReadCost) }}</span>
              </div>
              <div class="cost-breakdown-total">
                <span class="cost-label">Total:</span>
                <span class="cost-value">{{ formatPriceDetailed(item.price) }}</span>
              </div>
            </div>
          </v-tooltip>
          <span v-else class="text-caption price-value" :class="{ 'price-zero': !item.price }">
            {{ formatPriceDetailed(item.price) }}
            <span v-if="item.pricedByTargetModel" class="priced-by-target-badge" title="Priced by target model">T</span>
          </span>
        </template>

        <template v-slot:bottom>
          <div class="d-flex align-center justify-end pa-2">
            <v-btn variant="text" size="small" :disabled="offset === 0" @click="prevPage">
              {{ t('requestLog.prevPage') }}
            </v-btn>
            <span class="mx-2 text-caption">
              {{ offset + 1 }} - {{ Math.min(offset + pageSize, total) }} / {{ total }}
            </span>
            <v-btn variant="text" size="small" :disabled="!hasMore" @click="nextPage">
              {{ t('requestLog.nextPage') }}
            </v-btn>
          </div>
        </template>
      </v-data-table>
    </v-card>

    <!-- Debug Modal -->
    <RequestDebugModal
      v-model="showDebugModal"
      :request-id="selectedRequestId"
      :log-item="selectedLogItem"
      :current-user-role="currentUserRole"
    />
  </div>
</template>

<script setup lang="ts">
import { ref, computed, onMounted, onUnmounted, watch, nextTick } from 'vue'
import { useI18n } from 'vue-i18n'
import { useDisplay } from 'vuetify'
import {
  api,
  type RequestLog,
  type RequestLogStats,
  type RequestLogFilter,
  type GroupStats,
  type ActiveSession,
  type APIKey,
  type ForwardProxyCodexUsageAccount,
  type ForwardProxyClaudeUsageAccount,
  type PortalDataScope,
  type ChannelConcurrencyEntry
} from '../services/api'
import RequestDebugModal from './RequestDebugModal.vue'
import CheckedSessionChips from './CheckedSessionChips.vue'
import SubscriptionAccountDialog from './SubscriptionAccountDialog.vue'
import {
  useLogStream,
  type LogCreatedPayload,
  type LogUpdatedPayload,
  type ConnectionState,
  type LogStreamScope,
  type SubscriptionQuotaPayload
} from '../composables/useLogStream'
import {
  isQuotaAccountHidden,
  mergeHiddenQuotaAccounts,
  mergeSubscriptionQuotaAccounts
} from '../utils/subscriptionQuota'
import {
  calculateRequestLogStreamingDurationMs,
  calculateRequestLogTps,
  formatRequestLogDurationCompact,
  formatRequestLogTps
} from '../utils/requestLogTps'
import { sessionCheckKind } from '../utils/checkedSessions'
import { stripModelEffortSuffix } from '../utils/requestLogModel'
import {
  POINTER_RESIZE_EVENTS,
  calculatePointerResizeWidth,
  capturePointerResize,
  releasePointerResize,
  type PointerCaptureTarget
} from '../utils/pointerResize'
import {
  forwardProxyConfig,
  applyForwardProxyConfig,
  applySubscriptionAliases,
  applySubscriptionAccountProfiles,
  captureSubscriptionMetadata,
  receiveForwardProxyConfig,
  getForwardProxyDomainAlias,
  displaySubscriptionAccount
} from '../composables/useSubscriptionAccounts'
import { canShowSubscriptionUsage, matchesChannelFilter } from '../utils/subscriptionAccounts'
import { canLoadForwardProxyConfig } from '../utils/authNavigation'
import {
  isForwardProxyLogItem,
  resolveProviderGroupKey,
  resolveRequestLogChannelDisplayName
} from '../utils/channelDisplay'
import {
  codexUsageColor,
  formatCodexExpiry,
  formatCodexObservedAge,
  formatCodexPercent,
  formatCodexResetCountdown,
  formatCodexResetTarget,
  formatCodexWindowDuration,
  isCodexCreditExpiringSoon,
  summarizeCodexResetCredits,
  summarizeCodexUsage
} from '../utils/codexQuotaDisplay'

// i18n
const { t } = useI18n()

// Viewport detection for responsive stacking and mobile card view
const { width: viewportWidth } = useDisplay()
// True mobile device detection via userAgent (not viewport width)
const isMobile = computed(() => {
  if (typeof navigator === 'undefined') return false
  return /Android|webOS|iPhone|iPad|iPod|BlackBerry|IEMobile|Opera Mini/i.test(navigator.userAgent)
})

const props = defineProps<{
  currentUserRole?: 'admin' | 'user'
  adminScope?: PortalDataScope
}>()

const canManageLogAdminSettings = computed(() => props.currentUserRole === 'admin')
const canOpenDebugDetails = computed(() => props.currentUserRole === 'admin' || props.currentUserRole === 'user')

const currentLogStreamScope = (): LogStreamScope | undefined =>
  props.currentUserRole === 'admin' ? selectedAdminScope.value : undefined

const connectLogStream = () => {
  connectSSE(currentLogStreamScope())
}

const loadForwardProxyConfig = async () => {
  if (!canLoadForwardProxyConfig(props.currentUserRole)) return null
  const revision = captureSubscriptionMetadata()
  try {
    return { config: await api.getForwardProxyConfig(), revision }
  } catch {
    return null
  }
}

const resizePointerTarget = ref<PointerCaptureTarget | null>(null)
const resizePointerId = ref<number | null>(null)

const beginPointerResize = (e: PointerEvent) => {
  resizePointerTarget.value = capturePointerResize(e)
  resizePointerId.value = e.pointerId
}

const finishPointerResize = () => {
  releasePointerResize(resizePointerTarget.value, resizePointerId.value)
  resizePointerTarget.value = null
  resizePointerId.value = null
}

const emit = defineEmits<{
  (e: 'dateRangeChange', payload: { from: string; to: string }): void
  (e: 'sseStateChange', state: ConnectionState): void
  (e: 'pollingEnabledChange', enabled: boolean): void
  (e: 'update:adminScope', scope: PortalDataScope): void
}>()

const selectedAdminScope = computed({
  get: () => props.adminScope || 'all',
  set: (scope: PortalDataScope) => emit('update:adminScope', scope)
})

let logScopeGeneration = 0
const currentLogScope = (): PortalDataScope | undefined =>
  canManageLogAdminSettings.value ? selectedAdminScope.value : undefined
const isRequestLogRefreshCurrent = (generation: number, scope: PortalDataScope | undefined) =>
  generation === logScopeGeneration && scope === currentLogScope()

const logs = ref<RequestLog[]>([])
const stats = ref<RequestLogStats | null>(null)
const loading = ref(false)
const total = ref(0)
const hasMore = ref(false)
const offset = ref(0)
const pageSize = 50
const updatedIds = ref<Set<string>>(new Set())
// Newly created rows (slide-in + flash); distinct from updatedIds (flash only).
const newIds = ref<Set<string>>(new Set())
const updatedModels = ref<Set<string>>(new Set())
const updatedProviders = ref<Set<string>>(new Set())
const updatedClients = ref<Set<string>>(new Set())
const updatedSessions = ref<Set<string>>(new Set())
const updatedAPIKeys = ref<Set<string>>(new Set())

// Active sessions state
const activeSessions = ref<ActiveSession[]>([])
const updatedActiveSessions = ref<Set<string>>(new Set())

// User alias state
const userAliases = ref<Record<string, string>>({})
const showAliasDialog = ref(false)
const editingUserId = ref<string>('')
const aliasInput = ref<string>('')
const aliasError = ref<string>('')

// Debug modal state
const showDebugModal = ref(false)
const selectedRequestId = ref<string | null>(null)
const selectedLogItem = ref<RequestLog | null>(null)

// API keys state (for displaying key names by ID)
const apiKeys = ref<APIKey[]>([])
const codexUsageAccounts = ref<ForwardProxyCodexUsageAccount[]>([])
const hiddenQuotaAccounts = ref<Record<string, string>>({})
const hidingQuotaAccounts = ref(new Set<string>())
const hideQuotaError = ref(false)
const subscriptionAccountDialog = ref<InstanceType<typeof SubscriptionAccountDialog> | null>(null)

const hideQuotaAccount = async (provider: 'codex' | 'claude', accountId: string) => {
  if (!canLoadForwardProxyConfig(props.currentUserRole)) return
  const key = `${provider}:${accountId}`
  if (hidingQuotaAccounts.value.has(key)) return
  hidingQuotaAccounts.value.add(key)
  hideQuotaError.value = false
  try {
    const result = await api.hideForwardProxySubscriptionAccount(provider, accountId)
    if (!canLoadForwardProxyConfig(props.currentUserRole)) return
    hiddenQuotaAccounts.value = mergeHiddenQuotaAccounts(hiddenQuotaAccounts.value, result.hiddenAccounts)
  } catch (error) {
    console.error('Failed to hide subscription account:', error)
    hideQuotaError.value = true
  } finally {
    hidingQuotaAccounts.value.delete(key)
  }
}

// Concurrency-limited channels, polled while the page is visible. Admin only, like the
// endpoint: the chips name channels, which normal users never see.
const CONCURRENCY_REFRESH_INTERVAL = 3000
const channelConcurrency = ref<ChannelConcurrencyEntry[]>([])
let concurrencyRefreshTimer: ReturnType<typeof setInterval> | null = null

const refreshChannelConcurrency = async () => {
  if (!canManageLogAdminSettings.value || document.visibilityState === 'hidden') return
  try {
    channelConcurrency.value = (await api.getChannelConcurrency()).channels
  } catch (error) {
    console.error('Failed to load channel concurrency:', error)
  }
}

const concurrencyChips = computed(() =>
  channelConcurrency.value.map(channel => {
    const queued = channel.queued > 0 ? ` · ${channel.queued}` : ''
    let color: string | undefined
    if (channel.queued > 0) color = 'warning'
    else if (channel.inFlight >= channel.limit) color = 'info'
    return {
      key: `${channel.pool}:${channel.channelId}`,
      label: `${channel.name} ${channel.inFlight}/${channel.limit}${queued}`,
      color,
      tooltip: t('channelConcurrency.chipTooltip', {
        pool: t(`channelConcurrency.pools.${channel.pool}`),
        inFlight: channel.inFlight,
        limit: channel.limit
      }),
      queueLine: channel.queueEnabled
        ? t('channelConcurrency.chipQueued', { count: channel.queued })
        : t('channelConcurrency.chipNoQueue')
    }
  })
)
const claudeUsageAccounts = ref<ForwardProxyClaudeUsageAccount[]>([])
const overrideClockNow = ref(Date.now())
let overrideClockTimer: ReturnType<typeof setInterval> | null = null
const apiKeyMap = computed(() => {
  const map = new Map<number, string>()
  for (const key of apiKeys.value) {
    map.set(key.id, key.name)
  }
  return map
})

// Channel filter state
const selectedChannelFilter = ref<string | null>(null)
const channelFilterMenuOpen = ref(false)
const addChannelFilterOption = (channels: Set<string>, value?: string | null) => {
  const channel = value?.trim()
  if (channel && channel !== '<unknown>' && channel !== '—') {
    channels.add(channel)
  }
}
const channelFilterOptions = computed(() => {
  const channels = new Set<string>()

  if (stats.value?.byProvider) {
    Object.keys(stats.value.byProvider).forEach(provider => {
      addChannelFilterOption(channels, provider)
    })
  }

  logs.value.forEach(item => {
    if (item.subscriptionAccountKey) addChannelFilterOption(channels, item.subscriptionAccountKey)
    else if (isForwardProxyLog(item)) {
      addChannelFilterOption(channels, resolveProviderGroupKey(item))
    } else {
      addChannelFilterOption(channels, item.channelName)
      addChannelFilterOption(channels, item.providerName)
    }
  })

  const sorted = Array.from(channels).sort((a, b) => a.localeCompare(b))

  return [
    { label: t('requestLog.allChannels'), value: null },
    ...sorted.map(ch => ({ label: getForwardProxyDomainAlias(ch) || displaySubscriptionAccount(ch), value: ch }))
  ]
})

// Summary table group by state
type SummaryGroupBy = 'model' | 'provider' | 'client' | 'session' | 'apiKey'
const summaryGroupBy = ref<SummaryGroupBy>(canManageLogAdminSettings.value ? 'provider' : 'apiKey')
const summaryGroupByOptions = computed(() => {
  const options: { label: string; value: SummaryGroupBy }[] = [
    { label: t('requestLog.groupByModel'), value: 'model' },
    { label: t('requestLog.groupByProvider'), value: 'provider' },
    { label: t('requestLog.groupByClient'), value: 'client' },
    { label: t('requestLog.groupBySession'), value: 'session' },
    { label: t('requestLog.groupByApiKey'), value: 'apiKey' }
  ]
  return canManageLogAdminSettings.value ? options : options.filter(option => option.value !== 'provider')
})

watch([canManageLogAdminSettings, summaryGroupByOptions], () => {
  if (!canManageLogAdminSettings.value && summaryGroupBy.value === 'provider') {
    summaryGroupBy.value = 'apiKey'
    selectedChannelFilter.value = null
    return
  }

  if (!summaryGroupByOptions.value.some(option => option.value === summaryGroupBy.value)) {
    summaryGroupBy.value = summaryGroupByOptions.value[0]?.value ?? 'apiKey'
  }

  if (!canManageLogAdminSettings.value) {
    selectedChannelFilter.value = null
  }
})

watch(selectedAdminScope, () => {
  if (!canManageLogAdminSettings.value) return
  logScopeGeneration += 1
  offset.value = 0
  refreshLogs()
  if (sseEnabled.value) {
    connectLogStream()
  }
})

const summaryColumnLabels = computed(() => ({
  avgTps: t('requestLog.tps')
}))

const summaryNameHeaderTitle = computed(() => {
  switch (summaryGroupBy.value) {
    case 'model':
      return t('requestLog.model')
    case 'provider':
      return t('requestLog.channel')
    case 'client':
      return t('requestLog.clientId')
    case 'session':
      return t('requestLog.sessionId')
    case 'apiKey':
      return t('requestLog.apiKey')
    default:
      return t('requestLog.model')
  }
})

// Summary table sorting state
type SummarySortColumn =
  'name' | 'requests' | 'input' | 'output' | 'avgTps' | 'cacheCreation' | 'cacheHit' | 'cacheHitRate' | 'cost'
type SortDirection = 'asc' | 'desc'
const summarySortColumn = ref<SummarySortColumn>('cost')
const summarySortDirection = ref<SortDirection>('desc')

// Toggle sort when clicking header
const toggleSummarySort = (column: SummarySortColumn) => {
  if (summarySortColumn.value === column) {
    // Toggle direction
    summarySortDirection.value = summarySortDirection.value === 'asc' ? 'desc' : 'asc'
  } else {
    // New column, default to desc
    summarySortColumn.value = column
    summarySortDirection.value = 'desc'
  }
}

// Settings
const showSettings = ref(false)
const showConfirmClear = ref(false)
const clearing = ref(false)

// Cleanup
const showConfirmCleanup = ref(false)
const showCleanupResult = ref(false)
const cleaning = ref(false)
const retentionDays = ref(30)
const cleanupResultCount = ref(0)
const cleanupResultDays = ref(0)
const retentionOptions = computed(() => [
  { label: t('requestLog.retention30'), value: 30 },
  { label: t('requestLog.retention60'), value: 60 },
  { label: t('requestLog.retention90'), value: 90 },
  { label: t('requestLog.retention180'), value: 180 },
  { label: t('requestLog.retention365'), value: 365 }
])

// Date filter - use local date
const getLocalDateString = (date: Date) => {
  const year = date.getFullYear()
  const month = String(date.getMonth() + 1).padStart(2, '0')
  const day = String(date.getDate()).padStart(2, '0')
  return `${year}-${month}-${day}`
}

// Date unit and current reference date
type DateUnit = 'day' | 'week' | 'month'
const dateUnit = ref<DateUnit>('day')
const currentDate = ref(new Date()) // Reference date for navigation

// Display computed values
const displayYear = computed(() => currentDate.value.getFullYear())

// Line 2: Month (with navigation arrows)
const displayMonth = computed(() => {
  const d = currentDate.value
  return String(d.getMonth() + 1).padStart(2, '0')
})

// Line 3: Day or day range
const displayDays = computed(() => {
  const d = currentDate.value
  switch (dateUnit.value) {
    case 'day': {
      return String(d.getDate()).padStart(2, '0')
    }
    case 'week': {
      // Get Monday and Sunday of the week
      const monday = getWeekStart(d)
      const sunday = new Date(monday)
      sunday.setDate(monday.getDate() + 6)
      const mDay = String(monday.getDate()).padStart(2, '0')
      const sDay = String(sunday.getDate()).padStart(2, '0')
      return `${mDay}-${sDay}`
    }
    case 'month': {
      // First to last day of month
      const lastDay = new Date(d.getFullYear(), d.getMonth() + 1, 0).getDate()
      return `01-${lastDay}`
    }
  }
})

// Get Monday of a given week
const getWeekStart = (date: Date): Date => {
  const d = new Date(date)
  const dayOfWeek = d.getDay()
  const diff = dayOfWeek === 0 ? 6 : dayOfWeek - 1
  d.setDate(d.getDate() - diff)
  return d
}

// Check if current period includes today
const isCurrentPeriod = computed(() => {
  const today = new Date()
  const d = currentDate.value
  switch (dateUnit.value) {
    case 'day':
      return getLocalDateString(d) === getLocalDateString(today)
    case 'week': {
      const todayWeekStart = getWeekStart(today)
      const currentWeekStart = getWeekStart(d)
      return getLocalDateString(todayWeekStart) === getLocalDateString(currentWeekStart)
    }
    case 'month':
      return d.getFullYear() === today.getFullYear() && d.getMonth() === today.getMonth()
  }
})

// Navigate to previous period
const prevPeriod = () => {
  const d = new Date(currentDate.value)
  switch (dateUnit.value) {
    case 'day':
      d.setDate(d.getDate() - 1)
      break
    case 'week':
      d.setDate(d.getDate() - 7)
      break
    case 'month':
      d.setMonth(d.getMonth() - 1)
      break
  }
  currentDate.value = d
}

// Navigate to next period
const nextPeriod = () => {
  if (isCurrentPeriod.value) return
  const d = new Date(currentDate.value)
  switch (dateUnit.value) {
    case 'day':
      d.setDate(d.getDate() + 1)
      break
    case 'week':
      d.setDate(d.getDate() + 7)
      break
    case 'month':
      d.setMonth(d.getMonth() + 1)
      break
  }
  currentDate.value = d
}

// Get date range based on current unit and date
const getDateRange = () => {
  const d = currentDate.value
  let from: string
  let to: string

  switch (dateUnit.value) {
    case 'day': {
      const dateStr = getLocalDateString(d)
      from = `${dateStr}T00:00:00+08:00`
      to = `${dateStr}T23:59:59+08:00`
      break
    }
    case 'week': {
      const monday = getWeekStart(d)
      const sunday = new Date(monday)
      sunday.setDate(monday.getDate() + 6)
      from = `${getLocalDateString(monday)}T00:00:00+08:00`
      to = `${getLocalDateString(sunday)}T23:59:59+08:00`
      break
    }
    case 'month': {
      const firstDay = new Date(d.getFullYear(), d.getMonth(), 1)
      const lastDay = new Date(d.getFullYear(), d.getMonth() + 1, 0)
      from = `${getLocalDateString(firstDay)}T00:00:00+08:00`
      to = `${getLocalDateString(lastDay)}T23:59:59+08:00`
      break
    }
  }

  return { from, to }
}

// When unit changes, reset to current period
watch(dateUnit, () => {
  currentDate.value = new Date()
})

// Sorted stats by cost (descending), then by total tokens (descending)
const getTotalTokens = (data: GroupStats) => {
  return data.inputTokens + data.outputTokens + data.cacheCreationInputTokens + data.cacheReadInputTokens
}

const detectUpdatedGroups = (
  oldData: Record<string, GroupStats> | undefined,
  newData: Record<string, GroupStats> | undefined
) => {
  const updated = new Set<string>()
  if (!newData) return updated

  for (const key of Object.keys(newData)) {
    const oldVal = oldData?.[key]
    const newVal = newData[key]
    if (
      !oldVal ||
      oldVal.count !== newVal.count ||
      oldVal.cost !== newVal.cost ||
      getTotalTokens(oldVal) !== getTotalTokens(newVal)
    ) {
      updated.add(key)
    }
  }

  return updated
}

// Detect changes in active sessions
const detectActiveSessionChanges = (oldSessions: ActiveSession[], newSessions: ActiveSession[]) => {
  const updated = new Set<string>()
  if (!newSessions) return updated

  const oldMap = new Map(oldSessions.map(s => [s.sessionId, s]))

  for (const newSession of newSessions) {
    const oldSession = oldMap.get(newSession.sessionId)
    if (
      !oldSession ||
      oldSession.count !== newSession.count ||
      oldSession.cost !== newSession.cost ||
      oldSession.inputTokens !== newSession.inputTokens ||
      oldSession.outputTokens !== newSession.outputTokens
    ) {
      updated.add(newSession.sessionId)
    }
  }

  return updated
}

const sortedByModel = computed(() => {
  if (!stats.value?.byModel) return []
  return Object.entries(stats.value.byModel).sort(([, a], [, b]) => {
    const costDiff = b.cost - a.cost
    if (costDiff !== 0) return costDiff
    return getTotalTokens(b) - getTotalTokens(a)
  })
})

const sortedByProvider = computed(() => {
  if (!stats.value?.byProvider) return []
  return Object.entries(stats.value.byProvider).sort(([, a], [, b]) => {
    const costDiff = b.cost - a.cost
    if (costDiff !== 0) return costDiff
    return getTotalTokens(b) - getTotalTokens(a)
  })
})

const sortedByClient = computed(() => {
  if (!stats.value?.byClient) return []
  return Object.entries(stats.value.byClient).sort(([, a], [, b]) => {
    const costDiff = b.cost - a.cost
    if (costDiff !== 0) return costDiff
    return getTotalTokens(b) - getTotalTokens(a)
  })
})

const sortedBySession = computed(() => {
  if (!stats.value?.bySession) return []
  return Object.entries(stats.value.bySession).sort(([, a], [, b]) => {
    const costDiff = b.cost - a.cost
    if (costDiff !== 0) return costDiff
    return getTotalTokens(b) - getTotalTokens(a)
  })
})

const sortedByAPIKey = computed(() => {
  if (!stats.value?.byApiKey) return []
  return Object.entries(stats.value.byApiKey).sort(([, a], [, b]) => {
    const costDiff = b.cost - a.cost
    if (costDiff !== 0) return costDiff
    return getTotalTokens(b) - getTotalTokens(a)
  })
})

interface SummaryTotals {
  count: number
  inputTokens: number
  outputTokens: number
  cacheCreationInputTokens: number
  cacheReadInputTokens: number
  cost: number
  avgTps: number
  avgTpsSampleCount: number
}

const emptySummaryTotals = (): SummaryTotals => ({
  count: 0,
  inputTokens: 0,
  outputTokens: 0,
  cacheCreationInputTokens: 0,
  cacheReadInputTokens: 0,
  cost: 0,
  avgTps: 0,
  avgTpsSampleCount: 0
})

const averageSummaryTps = (weightedTpsSum: number, sampleCount: number) => {
  if (sampleCount <= 0) return 0
  return weightedTpsSum / sampleCount
}

const getSummaryTotals = (entries: [string, GroupStats][]) => {
  const totals = emptySummaryTotals()
  let weightedTpsSum = 0

  for (const [, data] of entries) {
    totals.count += data.count
    totals.inputTokens += data.inputTokens
    totals.outputTokens += data.outputTokens
    totals.cacheCreationInputTokens += data.cacheCreationInputTokens
    totals.cacheReadInputTokens += data.cacheReadInputTokens
    totals.cost += data.cost
    totals.avgTpsSampleCount += data.avgTpsSampleCount ?? 0
    weightedTpsSum += (data.avgTps ?? 0) * (data.avgTpsSampleCount ?? 0)
  }

  totals.avgTps = averageSummaryTps(weightedTpsSum, totals.avgTpsSampleCount)
  return totals
}

// Totals for summary tables
const modelTotals = computed(() => getSummaryTotals(sortedByModel.value))
const providerTotals = computed(() => getSummaryTotals(sortedByProvider.value))
const clientTotals = computed(() => getSummaryTotals(sortedByClient.value))
const sessionTotals = computed(() => getSummaryTotals(sortedBySession.value))
const apiKeyTotals = computed(() => getSummaryTotals(sortedByAPIKey.value))

// Unified summary computed properties
const currentSortedData = computed(() => {
  // Get raw data based on groupBy
  let rawData: Record<string, GroupStats> | undefined
  switch (summaryGroupBy.value) {
    case 'model':
      rawData = stats.value?.byModel
      break
    case 'provider':
      rawData = stats.value?.byProvider
      break
    case 'client':
      rawData = stats.value?.byClient
      break
    case 'session':
      rawData = stats.value?.bySession
      break
    case 'apiKey':
      rawData = stats.value?.byApiKey
      break
  }
  if (!rawData) return []

  // Convert to array and sort
  const entries = Object.entries(rawData)
  const col = summarySortColumn.value
  const dir = summarySortDirection.value

  return entries.sort(([keyA, a], [keyB, b]) => {
    let diff = 0
    switch (col) {
      case 'name':
        diff = keyA.localeCompare(keyB)
        break
      case 'requests':
        diff = a.count - b.count
        break
      case 'input':
        diff = a.inputTokens - b.inputTokens
        break
      case 'output':
        diff = a.outputTokens - b.outputTokens
        break
      case 'avgTps':
        diff = (a.avgTps ?? 0) - (b.avgTps ?? 0)
        break
      case 'cacheCreation':
        diff = a.cacheCreationInputTokens - b.cacheCreationInputTokens
        break
      case 'cacheHit':
        diff = a.cacheReadInputTokens - b.cacheReadInputTokens
        break
      case 'cacheHitRate':
        diff = calcHitRate(a) - calcHitRate(b)
        break
      case 'cost':
        diff = a.cost - b.cost
        break
    }
    // Apply direction
    return dir === 'asc' ? diff : -diff
  })
})

const currentTotals = computed(() => {
  switch (summaryGroupBy.value) {
    case 'model':
      return modelTotals.value
    case 'provider':
      return providerTotals.value
    case 'client':
      return clientTotals.value
    case 'session':
      return sessionTotals.value
    case 'apiKey':
      return apiKeyTotals.value
    default:
      return modelTotals.value
  }
})

const currentUpdatedSet = computed(() => {
  switch (summaryGroupBy.value) {
    case 'model':
      return updatedModels.value
    case 'provider':
      return updatedProviders.value
    case 'client':
      return updatedClients.value
    case 'session':
      return updatedSessions.value
    case 'apiKey':
      return updatedAPIKeys.value
    default:
      return new Set()
  }
})

// Computed total width for summary table
const summaryTableWidth = computed(() => {
  return (
    summaryColumnWidths.value.name +
    summaryColumnWidths.value.requests +
    summaryColumnWidths.value.input +
    summaryColumnWidths.value.output +
    summaryColumnWidths.value.cacheCreation +
    summaryColumnWidths.value.cacheHit +
    summaryColumnWidths.value.cacheHitRate +
    summaryColumnWidths.value.avgTps +
    summaryColumnWidths.value.cost
  )
})

// Active sessions column widths (resizable)
const defaultActiveSessionColumnWidths: Record<string, number> = {
  session: 140,
  live: 70,
  requests: 50,
  input: 60,
  output: 60,
  cache: 50,
  hit: 50,
  hitRate: 50,
  cost: 60
}

const activeSessionColumnWidths = ref<Record<string, number>>({ ...defaultActiveSessionColumnWidths })

const activeSessionsTableWidth = computed(() => {
  return (
    activeSessionColumnWidths.value.session +
    activeSessionColumnWidths.value.live +
    activeSessionColumnWidths.value.requests +
    activeSessionColumnWidths.value.input +
    activeSessionColumnWidths.value.output +
    activeSessionColumnWidths.value.cache +
    activeSessionColumnWidths.value.hit +
    activeSessionColumnWidths.value.hitRate +
    activeSessionColumnWidths.value.cost
  )
})

// Load active session column widths from localStorage
const loadActiveSessionColumnWidths = () => {
  try {
    const saved = localStorage.getItem('requestlog-active-session-column-widths')
    if (saved) {
      activeSessionColumnWidths.value = { ...defaultActiveSessionColumnWidths, ...JSON.parse(saved) }
    }
  } catch (e) {
    console.error('Failed to load active session column widths:', e)
  }
}

// Save active session column widths to localStorage
const saveActiveSessionColumnWidths = () => {
  try {
    localStorage.setItem('requestlog-active-session-column-widths', JSON.stringify(activeSessionColumnWidths.value))
  } catch (e) {
    console.error('Failed to save active session column widths:', e)
  }
}

// Active session column resize logic
const resizingActiveSessionColumn = ref<string | null>(null)
const activeSessionResizeStartX = ref(0)
const activeSessionResizeStartWidth = ref(0)

const startActiveSessionResize = (e: PointerEvent, column: string) => {
  e.preventDefault()
  beginPointerResize(e)
  resizingActiveSessionColumn.value = column
  activeSessionResizeStartX.value = e.pageX
  activeSessionResizeStartWidth.value = activeSessionColumnWidths.value[column]

  document.addEventListener(POINTER_RESIZE_EVENTS.move, onActiveSessionResize)
  document.addEventListener(POINTER_RESIZE_EVENTS.stop, stopActiveSessionResize)
  document.addEventListener(POINTER_RESIZE_EVENTS.cancel, stopActiveSessionResize)
  document.body.style.cursor = 'col-resize'
  document.body.style.userSelect = 'none'
}

const onActiveSessionResize = (e: PointerEvent) => {
  if (!resizingActiveSessionColumn.value) return

  const newWidth = calculatePointerResizeWidth({
    startX: activeSessionResizeStartX.value,
    startWidth: activeSessionResizeStartWidth.value,
    currentX: e.pageX,
    minWidth: 30
  })
  activeSessionColumnWidths.value[resizingActiveSessionColumn.value] = newWidth
}

const stopActiveSessionResize = () => {
  if (resizingActiveSessionColumn.value) {
    saveActiveSessionColumnWidths()
  }
  resizingActiveSessionColumn.value = null
  document.removeEventListener(POINTER_RESIZE_EVENTS.move, onActiveSessionResize)
  document.removeEventListener(POINTER_RESIZE_EVENTS.stop, stopActiveSessionResize)
  document.removeEventListener(POINTER_RESIZE_EVENTS.cancel, stopActiveSessionResize)
  finishPointerResize()
  document.body.style.cursor = ''
  document.body.style.userSelect = ''
}

// User alias API functions
const loadUserAliases = async () => {
  if (!canManageLogAdminSettings.value) return

  try {
    // First, check if there are aliases in localStorage to migrate
    const localAliases = localStorage.getItem('requestlog-user-aliases')
    if (localAliases) {
      const parsed = JSON.parse(localAliases)
      if (Object.keys(parsed).length > 0) {
        // Migrate to backend
        try {
          await api.importUserAliases(parsed)
          localStorage.removeItem('requestlog-user-aliases')
          console.log('Migrated user aliases from localStorage to backend')
        } catch (e) {
          console.warn('Failed to migrate aliases to backend:', e)
        }
      }
    }

    // Load from backend
    userAliases.value = await api.getUserAliases()
  } catch (e) {
    console.error('Failed to load user aliases:', e)
    // Fallback to localStorage if backend fails
    try {
      const saved = localStorage.getItem('requestlog-user-aliases')
      if (saved) {
        userAliases.value = JSON.parse(saved)
      }
    } catch (e2) {
      console.error('Failed to load user aliases from localStorage:', e2)
    }
  }
}

// Load API keys for displaying names
const loadAPIKeys = async () => {
  try {
    const response = await api.getAPIKeys()
    apiKeys.value = response.keys || []
  } catch (e) {
    console.error('Failed to load API keys:', e)
  }
}

// Get API key name by ID
const getAPIKeyName = (apiKeyId?: number): string | null => {
  if (apiKeyId === undefined || apiKeyId === null) return null
  // apiKeyId = 0 means master key (bootstrap admin from .env)
  if (apiKeyId === 0) return 'master'
  return apiKeyMap.value.get(apiKeyId) || null
}

// User alias helper functions
const getUserAlias = (userId: string): string | null => {
  return userAliases.value[userId] || null
}

const isAliasUnique = (alias: string, excludeUserId?: string): boolean => {
  const lowerAlias = alias.toLowerCase().trim()
  for (const [userId, existingAlias] of Object.entries(userAliases.value)) {
    if (excludeUserId && userId === excludeUserId) continue
    if (existingAlias.toLowerCase().trim() === lowerAlias) return false
  }
  return true
}

const getDisplayUserId = (userId: string): string => {
  const alias = getUserAlias(userId)
  if (alias) return alias
  return formatUserId(userId)
}

const reasoningEffortLevels = new Set(['low', 'medium', 'high', 'xhigh', 'max', 'ultra', 'persistent'])

const getReasoningEffortLabel = (effort: string): string => effort.trim().toLowerCase()

const getReasoningEffortClass = (effort: string): string => {
  const normalized = getReasoningEffortLabel(effort)
  return reasoningEffortLevels.has(normalized) ? `effort-${normalized}` : 'effort-neutral'
}

const hasModelMapping = (item: RequestLog): boolean => !!item.responseModel && item.responseModel !== item.model

/** Model shown in table: upstream/response when mapped, else client request model */
const getLogDisplayModel = (item: RequestLog): string =>
  stripModelEffortSuffix(item, hasModelMapping(item) ? item.responseModel! : item.model || '')

const hasAcceleratedTier = (item: RequestLog): boolean => ['priority', 'fast', 'ultrafast'].includes(item.serviceTier ?? '')

const speedLabel = (item: RequestLog) => item.serviceTier === 'ultrafast' ? 'Ultrafast' : t('requestLog.fastMode')

const hasServiceTierIndicator = (item: RequestLog): boolean =>
  hasAcceleratedTier(item) || !!item.serviceTierOverridden

const getServiceTierOverrideLabel = (item: RequestLog): string => {
  if (!item.serviceTier) {
    return t('requestLog.priorityDisabledByProxy')
  }
  return t('requestLog.serviceTierOverridden')
}

// Summary table column widths
const defaultSummaryColumnWidths: Record<string, number> = {
  name: 200,
  requests: 70,
  input: 80,
  output: 80,
  cacheCreation: 80,
  cacheHit: 80,
  cacheHitRate: 60,
  avgTps: 70,
  cost: 80
}

const summaryColumnWidths = ref<Record<string, number>>({ ...defaultSummaryColumnWidths })

// Load summary column widths from localStorage
const loadSummaryColumnWidths = () => {
  try {
    const saved = localStorage.getItem('requestlog-summary-column-widths')
    if (saved) {
      summaryColumnWidths.value = { ...defaultSummaryColumnWidths, ...JSON.parse(saved) }
    }
  } catch (e) {
    console.error('Failed to load summary column widths:', e)
  }
}

// Save summary column widths to localStorage
const saveSummaryColumnWidths = () => {
  try {
    localStorage.setItem('requestlog-summary-column-widths', JSON.stringify(summaryColumnWidths.value))
  } catch (e) {
    console.error('Failed to save summary column widths:', e)
  }
}

// Summary column resize logic
const resizingSummaryColumn = ref<string | null>(null)
const summaryResizeStartX = ref(0)
const summaryResizeStartWidth = ref(0)

const startSummaryResize = (e: PointerEvent, columnKey: string) => {
  e.preventDefault()
  beginPointerResize(e)
  resizingSummaryColumn.value = columnKey
  summaryResizeStartX.value = e.pageX
  summaryResizeStartWidth.value = summaryColumnWidths.value[columnKey]

  document.addEventListener(POINTER_RESIZE_EVENTS.move, onSummaryResize)
  document.addEventListener(POINTER_RESIZE_EVENTS.stop, stopSummaryResize)
  document.addEventListener(POINTER_RESIZE_EVENTS.cancel, stopSummaryResize)
  document.body.style.cursor = 'col-resize'
  document.body.style.userSelect = 'none'
}

const onSummaryResize = (e: PointerEvent) => {
  if (!resizingSummaryColumn.value) return

  const newWidth = calculatePointerResizeWidth({
    startX: summaryResizeStartX.value,
    startWidth: summaryResizeStartWidth.value,
    currentX: e.pageX,
    minWidth: 50,
    maxWidth: 400
  })
  summaryColumnWidths.value[resizingSummaryColumn.value] = newWidth
}

const stopSummaryResize = () => {
  if (resizingSummaryColumn.value) {
    saveSummaryColumnWidths()
  }
  resizingSummaryColumn.value = null
  document.removeEventListener(POINTER_RESIZE_EVENTS.move, onSummaryResize)
  document.removeEventListener(POINTER_RESIZE_EVENTS.stop, stopSummaryResize)
  document.removeEventListener(POINTER_RESIZE_EVENTS.cancel, stopSummaryResize)
  finishPointerResize()
  document.body.style.cursor = ''
  document.body.style.userSelect = ''
}

// Panel widths (percentages) - default: 42% / 42% / 16%
const defaultPanelWidths = {
  summary: 42,
  reserved: 42,
  dateFilter: 16
}

const panelWidths = ref<{ summary: number; reserved: number; dateFilter: number }>({ ...defaultPanelWidths })
const mainSummaryPanelWidth = computed(() => panelWidths.value.summary + panelWidths.value.reserved)
const topPanelsContainer = ref<HTMLElement | null>(null)

// Date filter collapsed state
const isDateFilterCollapsed = ref(false)
const expandedPanelWidths = ref<{ summary: number; reserved: number; dateFilter: number } | null>(null)

// Load collapsed state and expanded widths from localStorage
const loadDateFilterCollapsed = () => {
  try {
    const saved = localStorage.getItem('requestlog-datefilter-collapsed')
    if (saved === 'true') {
      isDateFilterCollapsed.value = true
    }
    // Load expanded widths separately (these are the widths when expanded)
    const savedExpanded = localStorage.getItem('requestlog-panel-widths-expanded')
    if (savedExpanded) {
      const parsed = JSON.parse(savedExpanded)
      // Validate widths
      if (parsed.summary > 0 && parsed.reserved > 0 && parsed.dateFilter > 0) {
        expandedPanelWidths.value = { ...defaultPanelWidths, ...parsed }
      }
    }
  } catch (e) {
    console.error('Failed to load date filter collapsed state:', e)
  }
}

// Save collapsed state to localStorage
const saveDateFilterCollapsed = () => {
  try {
    localStorage.setItem('requestlog-datefilter-collapsed', String(isDateFilterCollapsed.value))
  } catch (e) {
    console.error('Failed to save date filter collapsed state:', e)
  }
}

// Save expanded widths separately
const saveExpandedPanelWidths = () => {
  try {
    if (expandedPanelWidths.value) {
      localStorage.setItem('requestlog-panel-widths-expanded', JSON.stringify(expandedPanelWidths.value))
    }
  } catch (e) {
    console.error('Failed to save expanded panel widths:', e)
  }
}

// Toggle date filter collapsed state
const toggleDateFilterCollapsed = () => {
  if (isDateFilterCollapsed.value) {
    // Expanding: restore saved widths
    if (expandedPanelWidths.value) {
      panelWidths.value = { ...expandedPanelWidths.value }
    }
    isDateFilterCollapsed.value = false
  } else {
    // Collapsing: save current widths and redistribute
    expandedPanelWidths.value = { ...panelWidths.value }
    saveExpandedPanelWidths()
    const collapsedWidth = 1
    const freedWidth = panelWidths.value.dateFilter - collapsedWidth
    const totalOther = panelWidths.value.summary + panelWidths.value.reserved
    // Guard against division by zero
    if (totalOther > 0) {
      panelWidths.value.summary += freedWidth * (panelWidths.value.summary / totalOther)
      panelWidths.value.reserved += freedWidth * (panelWidths.value.reserved / totalOther)
    } else {
      // Fallback: split evenly
      panelWidths.value.summary = 49
      panelWidths.value.reserved = 49
    }
    panelWidths.value.dateFilter = collapsedWidth
    isDateFilterCollapsed.value = true
  }
  saveDateFilterCollapsed()
}

// Load panel widths from localStorage
const loadPanelWidths = () => {
  try {
    const saved = localStorage.getItem('requestlog-panel-widths')
    if (saved) {
      panelWidths.value = { ...defaultPanelWidths, ...JSON.parse(saved) }
    }
  } catch (e) {
    console.error('Failed to load panel widths:', e)
  }
}

// Save panel widths to localStorage
const savePanelWidths = () => {
  try {
    localStorage.setItem('requestlog-panel-widths', JSON.stringify(panelWidths.value))
  } catch (e) {
    console.error('Failed to save panel widths:', e)
  }
}

// Panel resize logic
const resizingSplitter = ref<string | null>(null)
const panelResizeStartX = ref(0)
const panelResizeStartWidths = ref<{ summary: number; reserved: number; dateFilter: number }>({ ...defaultPanelWidths })

const startPanelResize = (e: PointerEvent, splitter: string) => {
  e.preventDefault()
  beginPointerResize(e)
  resizingSplitter.value = splitter
  panelResizeStartX.value = e.pageX
  panelResizeStartWidths.value = { ...panelWidths.value }

  document.addEventListener(POINTER_RESIZE_EVENTS.move, onPanelResize)
  document.addEventListener(POINTER_RESIZE_EVENTS.stop, stopPanelResize)
  document.addEventListener(POINTER_RESIZE_EVENTS.cancel, stopPanelResize)
  document.body.style.cursor = 'col-resize'
  document.body.style.userSelect = 'none'
}

const onPanelResize = (e: PointerEvent) => {
  if (!resizingSplitter.value || !topPanelsContainer.value) return

  const containerWidth = topPanelsContainer.value.offsetWidth
  const diffPx = e.pageX - panelResizeStartX.value
  const diffPercent = (diffPx / containerWidth) * 100

  const minWidth = 10 // minimum 10% for any panel

  if (resizingSplitter.value === 'splitter1') {
    // Adjust summary and reserved panels
    let newSummary = panelResizeStartWidths.value.summary + diffPercent
    let newReserved = panelResizeStartWidths.value.reserved - diffPercent

    // Enforce minimum widths
    if (newSummary < minWidth) {
      newSummary = minWidth
      newReserved = panelResizeStartWidths.value.summary + panelResizeStartWidths.value.reserved - minWidth
    }
    if (newReserved < minWidth) {
      newReserved = minWidth
      newSummary = panelResizeStartWidths.value.summary + panelResizeStartWidths.value.reserved - minWidth
    }

    panelWidths.value.summary = newSummary
    panelWidths.value.reserved = newReserved
  } else if (resizingSplitter.value === 'splitter2') {
    // Adjust reserved and dateFilter panels
    let newReserved = panelResizeStartWidths.value.reserved + diffPercent
    let newDateFilter = panelResizeStartWidths.value.dateFilter - diffPercent

    // Enforce minimum widths
    if (newReserved < minWidth) {
      newReserved = minWidth
      newDateFilter = panelResizeStartWidths.value.reserved + panelResizeStartWidths.value.dateFilter - minWidth
    }
    if (newDateFilter < minWidth) {
      newDateFilter = minWidth
      newReserved = panelResizeStartWidths.value.reserved + panelResizeStartWidths.value.dateFilter - minWidth
    }

    panelWidths.value.reserved = newReserved
    panelWidths.value.dateFilter = newDateFilter
  }
}

const stopPanelResize = () => {
  if (resizingSplitter.value) {
    if (isDateFilterCollapsed.value && resizingSplitter.value === 'splitter1' && expandedPanelWidths.value) {
      // If collapsed and resizing splitter1, update expanded widths proportionally
      const oldTotal = panelResizeStartWidths.value.summary + panelResizeStartWidths.value.reserved
      const newTotal = panelWidths.value.summary + panelWidths.value.reserved
      if (oldTotal > 0 && newTotal > 0) {
        const summaryRatio = panelWidths.value.summary / newTotal
        const reservedRatio = panelWidths.value.reserved / newTotal
        const expandedOtherTotal = expandedPanelWidths.value.summary + expandedPanelWidths.value.reserved
        expandedPanelWidths.value.summary = expandedOtherTotal * summaryRatio
        expandedPanelWidths.value.reserved = expandedOtherTotal * reservedRatio
        saveExpandedPanelWidths()
      }
    } else if (!isDateFilterCollapsed.value) {
      // If not collapsed, expanded widths = current widths
      expandedPanelWidths.value = { ...panelWidths.value }
      saveExpandedPanelWidths()
    }
    savePanelWidths()
  }
  resizingSplitter.value = null
  document.removeEventListener(POINTER_RESIZE_EVENTS.move, onPanelResize)
  document.removeEventListener(POINTER_RESIZE_EVENTS.stop, stopPanelResize)
  document.removeEventListener(POINTER_RESIZE_EVENTS.cancel, stopPanelResize)
  finishPointerResize()
  document.body.style.cursor = ''
  document.body.style.userSelect = ''
}

// Auto-refresh
// Default: if SSE is enabled (default), start with polling disabled and only fall back after a grace period.
// If user disabled SSE previously, start polling immediately.
const autoRefreshEnabled = ref(localStorage.getItem('requestlog-sse-enabled') === 'false')
const autoRefreshInterval = ref(3) // seconds, persisted to localStorage
let autoRefreshTimer: ReturnType<typeof setInterval> | null = null

// Avoid thrashing between SSE and polling when the SSE connection blips briefly.
const POLLING_FALLBACK_DELAY_MS = 3000
let pollingFallbackTimer: ReturnType<typeof setTimeout> | null = null
const cancelPollingFallback = () => {
  if (pollingFallbackTimer) {
    clearTimeout(pollingFallbackTimer)
    pollingFallbackTimer = null
  }
}
const schedulePollingFallback = () => {
  cancelPollingFallback()
  pollingFallbackTimer = setTimeout(() => {
    // Only enable polling if SSE is still not connected.
    if (!sseEnabled.value) return
    if (sseConnectionState.value === 'connected') return
    autoRefreshEnabled.value = true
    startAutoRefresh()
  }, POLLING_FALLBACK_DELAY_MS)
}

// Stats refresh timer for SSE mode (low-frequency poll for summary tables)
const SSE_STATS_REFRESH_INTERVAL = 15000 // 15 seconds
let sseStatsRefreshTimer: ReturnType<typeof setInterval> | null = null

const loadAutoRefreshInterval = () => {
  const saved = localStorage.getItem('requestlog-auto-refresh-interval')
  if (saved !== null) {
    const val = parseInt(saved, 10)
    if (val >= 1 && val <= 60) {
      autoRefreshInterval.value = val
    }
  }
}
const saveAutoRefreshInterval = () => {
  localStorage.setItem('requestlog-auto-refresh-interval', String(autoRefreshInterval.value))
  // Restart auto-refresh with new interval if enabled
  if (autoRefreshEnabled.value) {
    stopAutoRefresh()
    startAutoRefresh()
  }
}

// SSE enabled setting (persisted to localStorage)
const sseEnabled = ref(true)
const loadSSEEnabled = () => {
  const saved = localStorage.getItem('requestlog-sse-enabled')
  if (saved !== null) {
    sseEnabled.value = saved === 'true'
  }
}
const saveSSEEnabled = () => {
  localStorage.setItem('requestlog-sse-enabled', String(sseEnabled.value))
}
const toggleSSEEnabled = () => {
  sseEnabled.value = !sseEnabled.value
  saveSSEEnabled()
  if (sseEnabled.value) {
    // Enable SSE
    // Prefer SSE: stop time-based polling immediately, then fall back after a short grace period.
    cancelPollingFallback()
    autoRefreshEnabled.value = false
    stopAutoRefresh()
    connectLogStream()
    schedulePollingFallback()
  } else {
    // Disable SSE, fall back to polling
    disconnectSSE()
    sseConnectionState.value = 'disconnected'
    stopSSEStatsRefresh()
    cancelPollingFallback()
    autoRefreshEnabled.value = true
    startAutoRefresh()
  }
}

// SSE connection state
const sseConnectionState = ref<ConnectionState>('disconnected')
const isSSEConnected = computed(() => sseConnectionState.value === 'connected')
let ssePausedByVisibility = false

// SSE event handlers
const handleLogCreated = (payload: LogCreatedPayload) => {
  subscriptionAccountDialog.value?.observe('created', payload)
  const inputTokens = payload.inputTokens ?? 0
  const outputTokens = payload.outputTokens ?? 0
  const cacheCreationInputTokens = payload.cacheCreationInputTokens ?? 0
  const cacheReadInputTokens = payload.cacheReadInputTokens ?? 0
  const totalTokens = payload.totalTokens ?? inputTokens + outputTokens

  // Add new log to the beginning of the list
  const newLog: RequestLog = {
    id: payload.id,
    status: payload.status as 'pending' | 'completed' | 'error' | 'timeout',
    initialTime: payload.initialTime,
    firstTokenTime: payload.firstTokenTime,
    firstTokenDurationMs: payload.firstTokenDurationMs ?? 0,
    completeTime: payload.completeTime || '',
    durationMs: payload.durationMs ?? 0,
    type: payload.type || '',
    providerName: payload.providerName,
    model: payload.model,
    responseModel: payload.responseModel,
    reasoningEffort: payload.reasoningEffort,
    serviceTier: payload.serviceTier,
    serviceTierOverridden: payload.serviceTierOverridden ?? false,
    originalXInitiator: payload.originalXInitiator,
    effectiveXInitiator: payload.effectiveXInitiator,
    inputTokens,
    outputTokens,
    cacheCreationInputTokens,
    cacheReadInputTokens,
    totalTokens,
    price: payload.price ?? 0,
    inputCost: payload.inputCost ?? 0,
    outputCost: payload.outputCost ?? 0,
    cacheCreationCost: payload.cacheCreationCost ?? 0,
    cacheReadCost: payload.cacheReadCost ?? 0,
    pricedByTargetModel: payload.pricedByTargetModel ?? false,
    httpStatus: payload.httpStatus ?? 0,
    stream: payload.stream,
    transport: payload.transport,
    channelId: payload.channelId,
    channelUid: payload.channelUid,
    subscriptionAccountKey: payload.subscriptionAccountKey,
    channelName: payload.channelName,
    domain: payload.domain,
    endpoint: payload.endpoint,
    apiKeyId: payload.apiKeyId,
    hasDebugData: payload.hasDebugData ?? false,
    clientId: payload.clientId,
    sessionId: payload.sessionId,
    error: payload.error,
    upstreamError: payload.upstreamError,
    failoverInfo: payload.failoverInfo,
    createdAt: payload.initialTime
  }

  // Only add if not already in list
  if (matchesChannelFilter(newLog, selectedChannelFilter.value) && !logs.value.find(l => l.id === newLog.id)) {
    // Capture current row positions so existing rows can glide down (FLIP).
    const oldTops = captureRowTops()
    logs.value = [newLog, ...logs.value.slice(0, pageSize - 1)]
    total.value++
    nextTick(() => playRowShift(oldTops))
  }

  // Flash + slide-in the new row
  newIds.value = new Set([payload.id])
  setTimeout(() => {
    newIds.value = new Set()
  }, 1000)

  // Update active sessions incrementally for new request
  if (payload.sessionId) {
    const sessionIndex = activeSessions.value.findIndex(s => s.sessionId === payload.sessionId)
    if (sessionIndex !== -1) {
      // Existing session - increment count and update lastRequestTime
      const session = { ...activeSessions.value[sessionIndex] }
      session.count++
      session.lastRequestTime = payload.initialTime
      activeSessions.value = [
        ...activeSessions.value.slice(0, sessionIndex),
        session,
        ...activeSessions.value.slice(sessionIndex + 1)
      ]
      // Flash the updated session
      updatedActiveSessions.value = new Set([payload.sessionId])
      setTimeout(() => {
        updatedActiveSessions.value = new Set()
      }, 1000)
    } else {
      // New session - add to the list
      const newSession: ActiveSession = {
        sessionId: payload.sessionId,
        type: payload.endpoint?.includes('responses') ? 'codex' : 'claude',
        firstRequestTime: payload.initialTime,
        lastRequestTime: payload.initialTime,
        count: 1,
        inputTokens: 0,
        outputTokens: 0,
        cacheCreationInputTokens: 0,
        cacheReadInputTokens: 0,
        cost: 0
      }
      activeSessions.value = [newSession, ...activeSessions.value]
      // Flash the new session
      updatedActiveSessions.value = new Set([payload.sessionId])
      setTimeout(() => {
        updatedActiveSessions.value = new Set()
      }, 1000)
    }
  }
}

const handleLogUpdated = (payload: LogUpdatedPayload) => {
  subscriptionAccountDialog.value?.observe('updated', payload)
  // Find and update the log
  const index = logs.value.findIndex(l => l.id === payload.id)
  // Claude's organization arrives after creation, so a newly matching pending row may be absent.
  if (
    index === -1 &&
    selectedChannelFilter.value &&
    matchesChannelFilter(
      {
        subscriptionAccountKey: payload.subscriptionAccountKey,
        channelName: payload.channelName,
        providerName: payload.providerName,
        type: payload.type
      },
      selectedChannelFilter.value
    )
  ) {
    void refreshLogs()
  }
  if (index !== -1) {
    const oldLog = logs.value[index]
    const updated = { ...oldLog }
    updated.status = payload.status as 'pending' | 'completed' | 'error' | 'timeout'
    updated.firstTokenTime = payload.firstTokenTime ?? oldLog.firstTokenTime
    updated.firstTokenDurationMs = payload.firstTokenDurationMs ?? oldLog.firstTokenDurationMs ?? 0
    updated.durationMs = payload.durationMs
    updated.httpStatus = payload.httpStatus
    updated.type = payload.type
    updated.providerName = payload.providerName
    updated.transport = payload.transport ?? oldLog.transport
    updated.channelId = payload.channelId
    updated.channelUid = payload.channelUid ?? oldLog.channelUid
    updated.subscriptionAccountKey = payload.subscriptionAccountKey ?? oldLog.subscriptionAccountKey
    updated.channelName = payload.channelName
    updated.domain = payload.domain ?? oldLog.domain
    updated.inputTokens = payload.inputTokens
    updated.outputTokens = payload.outputTokens
    updated.cacheCreationInputTokens = payload.cacheCreationInputTokens
    updated.cacheReadInputTokens = payload.cacheReadInputTokens
    updated.totalTokens = payload.totalTokens
    updated.price = payload.price
    // Cost breakdown
    updated.inputCost = payload.inputCost
    updated.outputCost = payload.outputCost
    updated.cacheCreationCost = payload.cacheCreationCost
    updated.cacheReadCost = payload.cacheReadCost
    updated.pricedByTargetModel = payload.pricedByTargetModel ?? oldLog.pricedByTargetModel ?? false
    // Other fields
    updated.apiKeyId = payload.apiKeyId
    updated.hasDebugData = payload.hasDebugData
    updated.error = payload.error
    updated.upstreamError = payload.upstreamError
    updated.failoverInfo = payload.failoverInfo
    updated.degradeCheck = payload.degradeCheck
    updated.upstreamAccount = payload.upstreamAccount
    updated.upstreamSession = payload.upstreamSession
    updated.responseModel = payload.responseModel
    updated.reasoningEffort = payload.reasoningEffort || oldLog.reasoningEffort
    updated.serviceTier = payload.serviceTier ?? oldLog.serviceTier
    updated.serviceTierOverridden = payload.serviceTierOverridden ?? oldLog.serviceTierOverridden ?? false
    updated.originalXInitiator = payload.originalXInitiator ?? oldLog.originalXInitiator
    updated.effectiveXInitiator = payload.effectiveXInitiator ?? oldLog.effectiveXInitiator
    updated.completeTime = payload.completeTime
    logs.value = [...logs.value.slice(0, index), updated, ...logs.value.slice(index + 1)]

    // Update stats incrementally if request just completed (was pending, now has data)
    if (oldLog.status === 'pending' && payload.status !== 'pending' && stats.value) {
      const model = oldLog.model || payload.responseModel || 'unknown'
      // Mirror providerGroupExpr: subscriptions group by stable account identity, while
      // placeholder forward-proxy rows fall back to domain/provider.
      const provider = resolveProviderGroupKey(updated)
      const client = oldLog.clientId || 'unknown'
      const session = oldLog.sessionId || 'unknown'

      // Helper to update a group stats entry
      const updateGroup = (group: Record<string, GroupStats> | undefined, key: string) => {
        if (!group) return
        if (!group[key]) {
          group[key] = {
            count: 0,
            success: 0,
            failure: 0,
            inputTokens: 0,
            outputTokens: 0,
            cacheCreationInputTokens: 0,
            cacheReadInputTokens: 0,
            cost: 0,
            avgLatencyMs: 0,
            avgTps: 0,
            avgTpsSampleCount: 0
          }
        }
        group[key].count++
        group[key].inputTokens += payload.inputTokens
        group[key].outputTokens += payload.outputTokens
        group[key].cacheCreationInputTokens += payload.cacheCreationInputTokens
        group[key].cacheReadInputTokens += payload.cacheReadInputTokens
        group[key].cost += payload.price
        if (payload.outputTokens > 0 && payload.durationMs > 0) {
          const requestTps = payload.outputTokens / (payload.durationMs / 1000)
          const previousSampleCount = group[key].avgTpsSampleCount ?? 0
          group[key].avgTps = (group[key].avgTps * previousSampleCount + requestTps) / (previousSampleCount + 1)
          group[key].avgTpsSampleCount = previousSampleCount + 1
        }
      }

      // Update all stat groups
      updateGroup(stats.value.byModel, model)
      updateGroup(stats.value.byProvider, provider)
      updateGroup(stats.value.byClient, client)
      updateGroup(stats.value.bySession, session)

      // Update totals
      stats.value.totalRequests++
      stats.value.totalCost += payload.price
      if (stats.value.totalTokens) {
        stats.value.totalTokens.inputTokens += payload.inputTokens
        stats.value.totalTokens.outputTokens += payload.outputTokens
        stats.value.totalTokens.cacheCreationInputTokens += payload.cacheCreationInputTokens
        stats.value.totalTokens.cacheReadInputTokens += payload.cacheReadInputTokens
        stats.value.totalTokens.totalTokens += payload.totalTokens
      }

      // Trigger reactivity by reassigning
      stats.value = { ...stats.value }

      // Flash updated summary groups
      updatedModels.value = new Set([model])
      updatedProviders.value = new Set([provider])
      updatedClients.value = new Set([client])
      updatedSessions.value = new Set([session])
      setTimeout(() => {
        updatedModels.value = new Set()
        updatedProviders.value = new Set()
        updatedClients.value = new Set()
        updatedSessions.value = new Set()
      }, 1000)

      // Update active sessions with token/cost data when request completes
      if (session && session !== 'unknown') {
        const sessionIndex = activeSessions.value.findIndex(s => s.sessionId === session)
        if (sessionIndex !== -1) {
          const activeSession = { ...activeSessions.value[sessionIndex] }
          activeSession.inputTokens += payload.inputTokens
          activeSession.outputTokens += payload.outputTokens
          activeSession.cacheCreationInputTokens += payload.cacheCreationInputTokens
          activeSession.cacheReadInputTokens += payload.cacheReadInputTokens
          activeSession.cost += payload.price
          activeSession.lastRequestTime = payload.completeTime || activeSession.lastRequestTime
          activeSessions.value = [
            ...activeSessions.value.slice(0, sessionIndex),
            activeSession,
            ...activeSessions.value.slice(sessionIndex + 1)
          ]
          // Flash the updated session
          updatedActiveSessions.value = new Set([session])
          setTimeout(() => {
            updatedActiveSessions.value = new Set()
          }, 1000)
        }
      }
    }

    // Flash the updated row
    updatedIds.value = new Set([payload.id])
    setTimeout(() => {
      updatedIds.value = new Set()
    }, 1000)
  }
}

const handleSubscriptionQuota = (payload: SubscriptionQuotaPayload) => {
  if (!canLoadForwardProxyConfig(props.currentUserRole)) return
  applySubscriptionAliases(payload.aliases)
  hiddenQuotaAccounts.value = mergeHiddenQuotaAccounts(hiddenQuotaAccounts.value, payload.hiddenAccounts)
  if (payload.provider === 'codex') {
    applySubscriptionAccountProfiles(payload.accounts)
    codexUsageAccounts.value = mergeSubscriptionQuotaAccounts(
      codexUsageAccounts.value,
      payload.accounts,
      account => account.accountId,
      16 // Match the backend's Codex account cap.
    )
  } else if (payload.provider === 'claude') {
    claudeUsageAccounts.value = mergeSubscriptionQuotaAccounts(
      claudeUsageAccounts.value,
      payload.accounts,
      account => account.organizationId,
      8 // Match the backend's Claude organization cap.
    )
  }
}

const handleLogDebugData = (payload: { id: string; hasDebugData: boolean }) => {
  // Find and update the log's hasDebugData field
  const index = logs.value.findIndex(l => l.id === payload.id)
  if (index !== -1) {
    const updated = { ...logs.value[index] }
    updated.hasDebugData = payload.hasDebugData
    logs.value = [...logs.value.slice(0, index), updated, ...logs.value.slice(index + 1)]
  }
}

const handleSSEConnectionChange = (state: ConnectionState) => {
  sseConnectionState.value = state
  console.log(`📡 SSE connection state: ${state}`)
  emit('sseStateChange', state)

  // If the tab isn't visible, keep everything paused (no polling fallback).
  if (document.visibilityState === 'hidden') {
    stopAutoRefresh()
    stopSSEStatsRefresh()
    cancelPollingFallback()
    return
  }

  if (state === 'connected') {
    // SSE connected - disable row polling, but keep low-frequency side refreshes for
    // runtime state that is not fully carried by log SSE payloads.
    cancelPollingFallback()
    autoRefreshEnabled.value = false
    stopAutoRefresh()
    startSSEStatsRefresh()
    silentRefresh()
    return
  }

  // For brief SSE disconnects/connection blips, delay enabling polling to avoid flapping.
  if (state === 'connecting') {
    cancelPollingFallback()
    autoRefreshEnabled.value = false
    stopAutoRefresh()
    schedulePollingFallback()
    return
  }

  if (state === 'disconnected' || state === 'error') {
    stopSSEStatsRefresh()
    cancelPollingFallback()
    autoRefreshEnabled.value = false
    stopAutoRefresh()
    schedulePollingFallback()
  }
}

// Initialize SSE
const {
  connectionState: sseState,
  isPollingFallback,
  connect: connectSSE,
  disconnect: disconnectSSE
} = useLogStream({
  onLogCreated: handleLogCreated,
  onLogUpdated: handleLogUpdated,
  onLogDebugData: handleLogDebugData,
  onSubscriptionQuota: handleSubscriptionQuota,
  onConnectionChange: handleSSEConnectionChange,
  maxRetries: 5,
  autoConnect: false
})

// Column widths with defaults
const defaultColumnWidths: Record<string, number> = {
  status: 70,
  initialTime: 90,
  firstTokenDurationMs: 156,
  providerName: 220,
  model: 200,
  apiKeyId: 120,
  clientId: 220,
  sessionId: 240,
  tokens: 160,
  price: 80
}

const columnWidths = ref<Record<string, number>>({ ...defaultColumnWidths })

// Column visibility settings
const defaultColumnVisibility: Record<string, boolean> = {
  status: true,
  initialTime: true,
  firstTokenDurationMs: true,
  providerName: true,
  model: true,
  apiKeyId: true,
  clientId: true,
  sessionId: true,
  tokens: true,
  price: true
}

const columnVisibility = ref<Record<string, boolean>>({ ...defaultColumnVisibility })

// === Column Stacking Feature ===
type StackMode = 'expanded' | 'stacked' | 'responsive'

interface StackPairConfig {
  primary: string
  secondary: string
}

const stackPairConfigs: StackPairConfig[] = [
  { primary: 'providerName', secondary: 'model' },
  { primary: 'clientId', secondary: 'sessionId' }
]
const visibleStackPairConfigs = computed(() => stackPairConfigs.filter(config => isColumnAvailable(config.primary)))

// Get label for a stacking pair (computed at render time for i18n reactivity)
const getStackPairLabel = (primary: string): string => {
  switch (primary) {
    case 'providerName':
      return `${t('requestLog.channel')} + ${t('requestLog.model')}`
    case 'clientId':
      return `${t('requestLog.client')} + ${t('requestLog.session')}`
    default:
      return primary
  }
}

const defaultStackModes: Record<string, StackMode> = {
  providerName: 'expanded',
  firstTokenDurationMs: 'expanded',
  clientId: 'expanded'
}

const stackModes = ref<Record<string, StackMode>>({ ...defaultStackModes })

// Returns true if a primary column should render its secondary inline
const isStacked = (primaryKey: string): boolean => {
  const config = stackPairConfigs.find(p => p.primary === primaryKey)
  if (!config) return false
  if (!isColumnAvailable(config.primary)) return false
  // Check if secondary column is visible in settings
  if (!columnVisibility.value[config.secondary]) return false
  const mode = stackModes.value[primaryKey]
  if (mode === 'stacked') return true
  if (mode === 'responsive') return viewportWidth.value <= 960
  return false
}

const OPENAI_FAMILY_TYPES = new Set(['openai', 'openaiold', 'openai_chat', 'openai-oauth', 'codex', 'responses'])

const isOpenAIFamilyType = (type: string): boolean => OPENAI_FAMILY_TYPES.has(type)

const isForwardProxyLog = (item: RequestLog): boolean => isForwardProxyLogItem(item)

const normalizeXInitiator = (value?: string): string => value?.trim().toLowerCase() || ''

const getXInitiatorIndicator = (item: RequestLog): 'user' | 'override' | null => {
  if (!isForwardProxyLog(item)) return null
  if (normalizeXInitiator(item.originalXInitiator) !== 'user') return null
  if (normalizeXInitiator(item.effectiveXInitiator) === 'agent') return 'override'
  return 'user'
}

const getXInitiatorIcon = (item: RequestLog): string => {
  return getXInitiatorIndicator(item) === 'override' ? 'mdi-account-switch-outline' : 'mdi-account-outline'
}

const getXInitiatorIconColor = (item: RequestLog): string => {
  return getXInitiatorIndicator(item) === 'override' ? 'warning' : 'primary'
}

const getXInitiatorTooltip = (item: RequestLog): string => {
  return getXInitiatorIndicator(item) === 'override' ? 'user → agent' : 'user'
}

const getChannelDisplayName = (item: RequestLog): string => {
  return resolveRequestLogChannelDisplayName(item, {
    isForwardProxy: isForwardProxyLog(item),
    displaySubscriptionAccount,
    getDomainAlias: getForwardProxyDomainAlias
  })
}

const getLegacyProviderName = (item: RequestLog): string => {
  const providerName = item.providerName?.trim()
  const channelName = item.channelName?.trim()
  if (!isForwardProxyLog(item) || !providerName || providerName === channelName) return ''
  return providerName
}

// Returns true if a secondary column should be hidden from headers
const isColumnAvailable = (key: string): boolean => {
  if (!columnVisibility.value[key]) return false
  return canManageLogAdminSettings.value || key !== 'providerName'
}

const isSecondaryHidden = (key: string): boolean => {
  const config = stackPairConfigs.find(p => p.secondary === key)
  if (!config) return false
  return isStacked(config.primary)
}

const STACKING_KEY = 'requestlog-column-stacking'

const loadStackingPrefs = () => {
  try {
    const saved = localStorage.getItem(STACKING_KEY)
    if (saved) {
      const parsed = JSON.parse(saved) as Record<string, StackMode>
      if (parsed.initialTime && !parsed.firstTokenDurationMs) {
        parsed.firstTokenDurationMs = parsed.initialTime
      }
      Object.keys(parsed).forEach(key => {
        if (key in stackModes.value) {
          stackModes.value[key] = parsed[key]
        }
      })
    }
  } catch (e) {
    console.error('Failed to load stacking prefs:', e)
  }
}

const saveStackingPrefs = () => {
  try {
    localStorage.setItem(STACKING_KEY, JSON.stringify(stackModes.value))
  } catch (e) {
    console.error('Failed to save stacking prefs:', e)
  }
}

const resetStackingPrefs = () => {
  stackModes.value = { ...defaultStackModes }
  saveStackingPrefs()
}

// Column display names for the settings UI
const columnDisplayNames = computed<Record<string, string>>(() => {
  const names = {
    status: t('requestLog.status'),
    initialTime: t('requestLog.time'),
    firstTokenDurationMs: t('requestLog.timing'),
    providerName: t('requestLog.channel'),
    model: t('requestLog.model'),
    apiKeyId: t('requestLog.apiKey'),
    clientId: t('requestLog.client'),
    sessionId: t('requestLog.session'),
    tokens: t('requestLog.tokens'),
    price: t('requestLog.price')
  }

  return canManageLogAdminSettings.value
    ? names
    : Object.fromEntries(Object.entries(names).filter(([key]) => key !== 'providerName'))
})

// Load column visibility from localStorage
const loadColumnVisibility = () => {
  try {
    const saved = localStorage.getItem('requestlog-column-visibility')
    if (saved) {
      const parsed = JSON.parse(saved)
      // Migration: convert old individual token columns to unified 'tokens' column
      if ('inputTokens' in parsed || 'outputTokens' in parsed || 'cacheCreation' in parsed || 'cacheHit' in parsed) {
        // If any of the old token columns were visible, show the new unified column
        parsed.tokens = parsed.inputTokens || parsed.outputTokens || parsed.cacheCreation || parsed.cacheHit
        delete parsed.inputTokens
        delete parsed.outputTokens
        delete parsed.cacheCreation
        delete parsed.cacheHit
      }
      if ('durationMs' in parsed || 'tps' in parsed) {
        parsed.firstTokenDurationMs = parsed.firstTokenDurationMs || parsed.durationMs || parsed.tps
        delete parsed.durationMs
        delete parsed.tps
      }
      columnVisibility.value = { ...defaultColumnVisibility, ...parsed }
      // Save migrated data
      saveColumnVisibility()
    }
  } catch (e) {
    console.error('Failed to load column visibility:', e)
  }
}

// Save column visibility to localStorage
const saveColumnVisibility = () => {
  try {
    localStorage.setItem('requestlog-column-visibility', JSON.stringify(columnVisibility.value))
  } catch (e) {
    console.error('Failed to save column visibility:', e)
  }
}

// Toggle column visibility
const toggleColumnVisibility = (columnKey: string) => {
  // Ensure at least one column remains visible
  const visibleCount = Object.values(columnVisibility.value).filter(v => v).length
  if (visibleCount <= 1 && columnVisibility.value[columnKey]) {
    return // Don't allow hiding the last visible column
  }
  columnVisibility.value[columnKey] = !columnVisibility.value[columnKey]
  saveColumnVisibility()
}

// Reset column visibility to defaults
const resetColumnVisibility = () => {
  columnVisibility.value = { ...defaultColumnVisibility }
  saveColumnVisibility()
}

// Load column widths from localStorage
const loadColumnWidths = () => {
  try {
    const saved = localStorage.getItem('requestlog-column-widths')
    if (saved) {
      const parsed = JSON.parse(saved)
      // Migration: convert old individual token columns to unified 'tokens' column
      if ('inputTokens' in parsed || 'outputTokens' in parsed || 'cacheCreation' in parsed || 'cacheHit' in parsed) {
        parsed.tokens = 160
        delete parsed.inputTokens
        delete parsed.outputTokens
        delete parsed.cacheCreation
        delete parsed.cacheHit
      }
      if ('durationMs' in parsed || 'tps' in parsed) {
        parsed.firstTokenDurationMs = Math.max(
          parsed.firstTokenDurationMs || 0,
          parsed.durationMs || 0,
          parsed.tps || 0,
          156
        )
        delete parsed.durationMs
        delete parsed.tps
      }
      // Migration: 140 was the default when the time column still showed AM/PM
      if (parsed.initialTime === 140) {
        delete parsed.initialTime
      }
      columnWidths.value = { ...defaultColumnWidths, ...parsed }
      // Save migrated data
      saveColumnWidths()
    }
  } catch (e) {
    console.error('Failed to load column widths:', e)
  }
}

// Save column widths to localStorage
const saveColumnWidths = () => {
  try {
    localStorage.setItem('requestlog-column-widths', JSON.stringify(columnWidths.value))
  } catch (e) {
    console.error('Failed to save column widths:', e)
  }
}

// Reset column widths to defaults
const resetColumnWidths = () => {
  columnWidths.value = { ...defaultColumnWidths }
  saveColumnWidths()
}

const allHeaders = [
  { title: () => t('requestLog.time'), key: 'initialTime', sortable: false },
  { title: () => t('requestLog.timing'), key: 'firstTokenDurationMs', sortable: false },
  { title: () => t('requestLog.channel'), key: 'providerName', sortable: false },
  { title: () => t('requestLog.model'), key: 'model', sortable: false },
  { title: () => t('requestLog.apiKey'), key: 'apiKeyId', sortable: false },
  { title: () => t('requestLog.client'), key: 'clientId', sortable: false },
  { title: () => t('requestLog.session'), key: 'sessionId', sortable: false },
  { title: () => t('requestLog.tokens'), key: 'tokens', sortable: false },
  { title: () => t('requestLog.price'), key: 'price', sortable: false },
  { title: () => t('requestLog.status'), key: 'status', sortable: false }
]

const headers = computed(() =>
  allHeaders
    .filter(h => columnVisibility.value[h.key])
    .filter(h => canManageLogAdminSettings.value || h.key !== 'providerName')
    .filter(h => !isSecondaryHidden(h.key))
    .map(h => ({
      ...h,
      title: h.title(),
      width: `${columnWidths.value[h.key]}px`
    }))
)

// Column resize logic
const resizingColumn = ref<string | null>(null)
const resizeStartX = ref(0)
const resizeStartWidth = ref(0)

const startResize = (e: PointerEvent, columnKey: string) => {
  e.preventDefault()
  beginPointerResize(e)
  resizingColumn.value = columnKey
  resizeStartX.value = e.pageX
  resizeStartWidth.value = columnWidths.value[columnKey]

  document.addEventListener(POINTER_RESIZE_EVENTS.move, onResize)
  document.addEventListener(POINTER_RESIZE_EVENTS.stop, stopResize)
  document.addEventListener(POINTER_RESIZE_EVENTS.cancel, stopResize)
  document.body.style.cursor = 'col-resize'
  document.body.style.userSelect = 'none'
}

const onResize = (e: PointerEvent) => {
  if (!resizingColumn.value) return

  const newWidth = calculatePointerResizeWidth({
    startX: resizeStartX.value,
    startWidth: resizeStartWidth.value,
    currentX: e.pageX,
    minWidth: 50,
    maxWidth: 500
  })
  columnWidths.value[resizingColumn.value] = newWidth
}

const stopResize = () => {
  if (resizingColumn.value) {
    saveColumnWidths()
  }
  resizingColumn.value = null
  document.removeEventListener(POINTER_RESIZE_EVENTS.move, onResize)
  document.removeEventListener(POINTER_RESIZE_EVENTS.stop, stopResize)
  document.removeEventListener(POINTER_RESIZE_EVENTS.cancel, stopResize)
  finishPointerResize()
  document.body.style.cursor = ''
  document.body.style.userSelect = ''
}

// Initial load, reconnect and polling fallback sync; live quota arrives directly over SSE.
const refreshForwardProxyCodexUsage = async () => {
  if (!canLoadForwardProxyConfig(props.currentUserRole)) {
    // Drop anything fetched before the role changed, so a demoted session keeps no copy.
    codexUsageAccounts.value = []
    claudeUsageAccounts.value = []
    hiddenQuotaAccounts.value = {}
    applyForwardProxyConfig(null)
    return
  }
  const revision = captureSubscriptionMetadata()
  try {
    const usage = await api.getForwardProxyCodexUsage()
    if (!canLoadForwardProxyConfig(props.currentUserRole)) return
    applySubscriptionAliases(usage.aliases, revision.aliases)
    handleSubscriptionQuota({
      provider: 'codex',
      accounts: usage.accounts ?? [],
      hiddenAccounts: usage.hiddenAccounts
    })
    handleSubscriptionQuota({ provider: 'claude', accounts: usage.claudeAccounts ?? [] })
  } catch (error) {
    console.warn('Failed to load forward proxy subscription usage:', error)
  }
}

// Admin-only, like the endpoint behind it: these are a whole subscription's limits, not the
// caller's own traffic, so a normal user has no business seeing them even though their requests
// contribute to the numbers.
const canViewCodexUsage = computed(() => canLoadForwardProxyConfig(props.currentUserRole))

const showResetTime = ref(false)
const quotaLayoutKey = 'requestlog-subscription-compact'
const quotaCompact = ref(localStorage.getItem(quotaLayoutKey) === 'true')
const toggleQuotaLayout = () => {
  quotaCompact.value = !quotaCompact.value
  localStorage.setItem(quotaLayoutKey, String(quotaCompact.value))
}

const quotaRows = computed(() => {
  if (!canViewCodexUsage.value) return []
  const accounts = [
    ...codexUsageAccounts.value.map(account => ({
      ...account,
      provider: 'codex' as const,
      plan: account.planType || account.quota?.plan_type
    })),
    ...claudeUsageAccounts.value.map(account => ({
      ...account,
      provider: 'claude' as const,
      accountId: account.organizationId,
      maskedAccountId: account.maskedOrganizationId,
      plan: undefined
    }))
  ]
  return accounts
    .filter(
      account =>
        account.quota &&
        !isQuotaAccountHidden(account.updatedAt, hiddenQuotaAccounts.value[`${account.provider}:${account.accountId}`])
    )
    .sort((a, b) => b.provider.localeCompare(a.provider) || a.accountId.localeCompare(b.accountId))
    .map(account => {
      const key = `${account.provider}:${account.accountId}`
      const name = displaySubscriptionAccount(key, account.provider === 'claude')
      const summary = summarizeCodexUsage(account.quota, overrideClockNow.value)
      const windowRow = (key: 'primary' | 'secondary', labelKey: string) => {
        const window = summary[key]
        const label = t(labelKey)
        const duration = formatCodexWindowDuration(window.windowMinutes)
        const percent = formatCodexPercent(window.availablePercent)
        const countdown = formatCodexResetCountdown(window.resetAt, overrideClockNow.value)
        const resetTarget = formatCodexResetTarget(window.resetAt, overrideClockNow.value)
        return {
          key: `${account.accountId}-${key}`,
          label: duration ? t('forwardProxy.codexUsageWindowLabel', { label, window: duration }) : label,
          duration: duration || (key === 'primary' ? '5h' : '7d'),
          remaining: window.availablePercent,
          percent,
          available: t('forwardProxy.codexUsageAvailablePercent', { percent }),
          resetTarget,
          timeLeft: countdown,
          untilReset: countdown ? t('forwardProxy.quotaResetsIn', { countdown }) : '',
          severity: codexUsageColor(window.usedPercent),
          reset: resetTarget ? t('forwardProxy.codexUsageResetsAt', { time: resetTarget }) : '',
          countdown: resetTarget && countdown ? t('forwardProxy.codexUsageResetCountdown', { countdown }) : ''
        }
      }

      const maskedID = account.maskedAccountId || account.accountId
      // Banked resets only exist once a usage endpoint has been observed, so the row is omitted
      // rather than shown as zero when nothing has reported them.
      const credits = summarizeCodexResetCredits(account.quota)
      // How long a credit has left, not only the date it lapses: a banked reset is
      // use-it-or-lose-it, and "Oct 4" answers a different question than "in 15d" does.
      const expiryCountdown = (expiresAt?: string) => {
        const countdown = formatCodexResetCountdown(expiresAt, overrideClockNow.value)
        return countdown ? t('forwardProxy.codexUsageResetCountdown', { countdown }) : ''
      }
      // ChatGPT dates each credit separately, so the remaining expiries get their own rows rather
      // than being collapsed into the soonest one.
      const creditsExpiryRows = (credits?.expiries ?? []).slice(1).map((expiry, index) => ({
        key: `${account.accountId}-expiry-${index}`,
        value: formatCodexExpiry(expiry),
        countdown: expiryCountdown(expiry),
        expiringSoon: isCodexCreditExpiringSoon(expiry, overrideClockNow.value)
      }))
      // Kept as fields rather than one joined string, for the same reason the window rows were
      // split in v1.5.97: the count, the date it lapses and the time left are three facts of
      // unequal weight, and joined they all arrive in the same grey.
      const bankedResets = credits
        ? {
            value: t('forwardProxy.codexUsageBankedResetsValue', {
              available: credits.availableCount,
              total: credits.totalEarnedCount
            }),
            expiry: credits.expiresAt
              ? t('forwardProxy.codexUsageBankedResetsExpiry', { time: formatCodexExpiry(credits.expiresAt) })
              : '',
            countdown: expiryCountdown(credits.expiresAt),
            expiringSoon: isCodexCreditExpiringSoon(credits.expiresAt, overrideClockNow.value)
          }
        : null

      return {
        accountId: account.accountId,
        key,
        provider: account.provider,
        name,
        plan: account.plan,
        bankedResets,
        creditsExpiryRows,
        title: `${name}${account.plan ? ` [${account.plan}]` : ''} · ${maskedID}`,
        observedAge: t('forwardProxy.codexUsageObservedAge', {
          age: formatCodexObservedAge(account.updatedAt, overrideClockNow.value)
        }),
        windows: [
          windowRow('primary', 'forwardProxy.codexUsagePrimaryWindow'),
          windowRow('secondary', 'forwardProxy.codexUsageSecondaryWindow')
        ]
      }
    })
})

const showSubscriptionUsage = computed(() =>
  canShowSubscriptionUsage(forwardProxyConfig.value, canViewCodexUsage.value, quotaRows.value.length)
)

const refreshLogs = async () => {
  const generation = logScopeGeneration
  const scope = currentLogScope()
  loading.value = true
  try {
    const { from, to } = getDateRange()
    const filter: RequestLogFilter = {
      limit: pageSize,
      offset: offset.value,
      from,
      to
    }

    if (canManageLogAdminSettings.value && selectedChannelFilter.value) {
      filter.channel = selectedChannelFilter.value
    }
    if (scope) {
      filter.scope = scope
    }

    const [logsRes, statsRes, proxyCfg, activeSessionsRes] = await Promise.all([
      api.getRequestLogs(filter),
      api.getRequestLogStats({
        from,
        to,
        scope
      }),
      loadForwardProxyConfig(),
      api.getActiveSessions(undefined, scope).catch(e => {
        console.warn('Failed to fetch active sessions:', e)
        return [] as ActiveSession[]
      }),
      refreshForwardProxyCodexUsage()
    ])

    if (!isRequestLogRefreshCurrent(generation, scope)) return

    logs.value = logsRes.requests || []
    total.value = logsRes.total
    hasMore.value = logsRes.hasMore
    stats.value = statsRes
    activeSessions.value = activeSessionsRes
    if (proxyCfg) {
      receiveForwardProxyConfig(proxyCfg.config, proxyCfg.revision)
    }
  } catch (error) {
    if (isRequestLogRefreshCurrent(generation, scope)) {
      console.error('Failed to load logs:', error)
    }
  } finally {
    if (isRequestLogRefreshCurrent(generation, scope)) {
      loading.value = false
    }
  }
}

// Watch date/unit changes - debounced to avoid rapid re-fetches
let dateChangeTimeout: ReturnType<typeof setTimeout> | null = null
watch(
  [currentDate, dateUnit],
  () => {
    if (dateChangeTimeout) clearTimeout(dateChangeTimeout)
    dateChangeTimeout = setTimeout(() => {
      offset.value = 0
      emit('dateRangeChange', getDateRange())
      refreshLogs()
    }, 100)
  },
  { immediate: false }
)

// Channel filter change handler
const onChannelFilterChange = () => {
  if (!canManageLogAdminSettings.value) return

  channelFilterMenuOpen.value = false
  offset.value = 0
  refreshLogs()
}

const prevPage = () => {
  if (offset.value > 0) {
    offset.value = Math.max(0, offset.value - pageSize)
    refreshLogs()
  }
}

const nextPage = () => {
  if (hasMore.value) {
    offset.value += pageSize
    refreshLogs()
  }
}

const formatTime = (time: string) => {
  const d = new Date(time)
  return d.toLocaleString('en', {
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hourCycle: 'h23'
  })
}

const formatNumber = (n: number) => {
  if (n >= 1000000) return (n / 1000000).toFixed(1) + 'M'
  if (n >= 1000) return (n / 1000).toFixed(1) + 'K'
  return String(n)
}

// Format duration: 7-digit left-padded number + space + "ms" + trailing spacer.
// Max 9999999ms = ~2.7 hours, sufficient for most requests.
const formatDuration = (ms: number) => {
  const numStr = String(ms).slice(0, 7)
  return numStr.padStart(7, '\u00A0') + '\u00A0ms\u00A0\u00A0'
}

const hasFirstTokenMetric = (item: RequestLog) => {
  return !!item.firstTokenTime
}

const formatFirstTokenDuration = (item: RequestLog) => {
  if (!hasFirstTokenMetric(item)) return '—\u00A0\u00A0'
  return formatDuration(item.firstTokenDurationMs ?? 0)
}

const getTransportKey = (item: RequestLog) => {
  const transport = item.transport?.trim().toLowerCase()
  if (transport === 'ws' || transport === 'websocket') return 'ws'
  if (transport === 'sse') return 'sse'
  if (transport === 'connect') return 'connect'
  if (transport === 'http' || transport === 'https') return 'http'
  return ''
}

const getTransportIcon = (item: RequestLog) => {
  switch (getTransportKey(item)) {
    case 'ws':
      return 'mdi-lan-connect'
    case 'sse':
      return 'mdi-broadcast'
    case 'connect':
      return 'mdi-connection'
    case 'http':
      return 'mdi-web'
    default:
      return ''
  }
}

const getTransportColor = (item: RequestLog) => {
  switch (getTransportKey(item)) {
    case 'ws':
      return 'info'
    case 'sse':
      return 'success'
    case 'http':
      return 'grey'
    default:
      return 'grey'
  }
}

const getTransportLabel = (item: RequestLog) => {
  switch (getTransportKey(item)) {
    case 'ws':
      return t('requestLog.transportWebSocket')
    case 'sse':
      return t('requestLog.transportSSE')
    case 'connect':
      return t('requestLog.transportConnect')
    case 'http':
      return t('requestLog.transportHTTP')
    default:
      return item.transport || ''
  }
}

const getContinueThinkingRole = (item: RequestLog) => {
  const info = item.failoverInfo?.trim() ?? ''
  if (info.startsWith('continue_thinking hold round ')) return 'hold'
  if (info.startsWith('continue_thinking folded_return round ')) return 'folded_return'
  return ''
}

const getContinueThinkingRound = (item: RequestLog) => {
  const match = item.failoverInfo?.match(/continue_thinking (?:hold|folded_return) round (\d+)/)
  return match?.[1] ?? ''
}

const getContinueThinkingIcon = (item: RequestLog) => {
  switch (getContinueThinkingRole(item)) {
    case 'hold':
      return 'mdi-pause-circle-outline'
    case 'folded_return':
      return 'mdi-call-merge'
    default:
      return ''
  }
}

const getContinueThinkingColor = (item: RequestLog) => {
  switch (getContinueThinkingRole(item)) {
    case 'hold':
      return 'warning'
    case 'folded_return':
      return 'success'
    default:
      return 'grey'
  }
}

const getContinueThinkingLabel = (item: RequestLog) => {
  const round = getContinueThinkingRound(item)
  switch (getContinueThinkingRole(item)) {
    case 'hold':
      return t('requestLog.continueThinkingHeld', { round })
    case 'folded_return':
      return t('requestLog.continueThinkingFoldedReturn', { round })
    default:
      return ''
  }
}

// Results written by the backend. wrong:<answer>, none and skipped are from versions up to v1.5.168.
const getDegradeCheckView = (item: RequestLog) => {
  const result = item.degradeCheck
  if (!result) return null
  if (result === 'pass') return { icon: 'mdi-shield-check', color: 'success', label: t('requestLog.degradePass') }
  // No icon: every request of a channel with detection has this, and it would look like a check.
  if (result === 'routed') return { icon: '', color: '', label: t('requestLog.degradeRouted') }
  if (result === 'fail') return { icon: 'mdi-shield-alert', color: 'error', label: t('requestLog.degradeFail') }
  if (result === 'blocked') return { icon: 'mdi-shield-alert', color: 'error', label: t('requestLog.degradeBlocked') }
  if (result === 'none') return { icon: 'mdi-shield-alert', color: 'error', label: t('requestLog.degradeNoAnswer') }
  if (result.startsWith('wrong:')) {
    const answer = result.slice('wrong:'.length)
    return { icon: 'mdi-shield-alert', color: 'error', label: t('requestLog.degradeWrong', { answer }) }
  }
  const label = result === 'skipped' ? t('requestLog.degradeSkipped') : t('requestLog.degradeInconclusive')
  return { icon: 'mdi-shield-outline', color: 'grey', label }
}

const formatTimingMetric = (item: RequestLog, metric: 'firstToken' | 'duration' | 'streamingDuration' | 'tps') => {
  switch (metric) {
    case 'firstToken':
      if (!hasFirstTokenMetric(item)) return '-'
      return formatRequestLogDurationCompact(item.firstTokenDurationMs ?? 0)
    case 'duration':
      return formatRequestLogDurationCompact(item.durationMs)
    case 'streamingDuration':
      return formatRequestLogDurationCompact(calculateRequestLogStreamingDurationMs(item))
    case 'tps':
      return formatRequestLogTps(calculateRequestLogTps(item))
  }
}

const formatRequestTps = (item: RequestLog) => {
  return formatRequestLogTps(calculateRequestLogTps(item))
}

const getStreamingDurationClass = (item: RequestLog) => {
  const streamingDurationMs = calculateRequestLogStreamingDurationMs(item)
  if (streamingDurationMs === null) return 'timing-muted'
  return 'duration-' + getDurationColor(streamingDurationMs)
}

const getTimingTpsClass = (item: RequestLog) => {
  return calculateRequestLogTps(item) === null ? 'timing-muted' : ''
}

// Format tokens: 6-char left-padded abbreviated number + space + symbol (e.g., " 1.2K (↑)")
// Uses K/M abbreviations for readability
const formatTokens = (tokens: number, symbol: string) => {
  let numStr: string
  if (tokens >= 1000000) {
    numStr = (tokens / 1000000).toFixed(1) + 'M'
  } else if (tokens >= 1000) {
    numStr = (tokens / 1000).toFixed(1) + 'K'
  } else {
    numStr = String(tokens)
  }
  return numStr.padStart(6, '\u00A0') + '\u00A0' + symbol
}

// Compact token format for stacked display (2 decimals for precision)
const formatTokensCompact = (tokens: number) => {
  if (tokens >= 1000000) return (tokens / 1000000).toFixed(2) + 'M'
  if (tokens >= 1000) return (tokens / 1000).toFixed(2) + 'K'
  return String(tokens)
}

const formatPrice = (price: number) => {
  if (!price || price === 0) return '-'
  if (price < 0.0001) return '<$0.0001'
  if (price < 0.01) return '$' + price.toFixed(4)
  if (price < 1) return '$' + price.toFixed(3)
  return '$' + price.toFixed(2)
}

// Format price with 6 decimal places for detailed view
const formatPriceDetailed = (price: number) => {
  if (!price || price === 0) return '$0.000000'
  return '$' + price.toFixed(6)
}

// Format price with 2 decimal places for summary tables
const formatPriceSummary = (price: number) => {
  if (!price || price === 0) return '$0.00'
  return '$' + price.toFixed(2)
}

const formatSummaryTps = (tps?: number) => {
  if (!tps || !Number.isFinite(tps) || tps <= 0) return '-'
  return tps.toFixed(1)
}

// Check if a request log has cost breakdown details
const hasCostBreakdown = (item: RequestLog) => {
  return (
    (item.inputCost && item.inputCost > 0) ||
    (item.outputCost && item.outputCost > 0) ||
    (item.cacheCreationCost && item.cacheCreationCost > 0) ||
    (item.cacheReadCost && item.cacheReadCost > 0)
  )
}

const truncateModel = (model: string) => {
  if (model.length > 25) return model.slice(0, 22) + '...'
  return model
}

const formatId = (value?: string) => {
  if (!value) return '—'
  const trimmed = value.trim()
  if (trimmed.length <= 8) return trimmed
  return `${trimmed.slice(0, 4)}...${trimmed.slice(-4)}`
}

// Format live time: 56s / 10m:45s (no hours, so 70m:0s instead of 1h10m0s)
const formatLiveTime = (firstRequestTime: string): string => {
  if (!firstRequestTime) return '0s'

  // Parse the time - handle both ISO format and other formats
  const start = new Date(firstRequestTime).getTime()

  // Check if parsing failed
  if (isNaN(start)) return '0s'

  const now = Date.now()
  const diffSec = Math.floor((now - start) / 1000)

  if (diffSec < 0) return '0s'
  if (diffSec < 60) return `${diffSec}s`
  const minutes = Math.floor(diffSec / 60)
  const seconds = diffSec % 60
  return `${minutes}m:${seconds}s`
}

const normalizeUserId = (userID?: string) => {
  if (!userID) return ''
  const trimmed = userID.trim()
  if (trimmed.startsWith('user_')) return trimmed.slice('user_'.length)
  return trimmed
}

const formatUserId = (userID?: string) => {
  const normalized = normalizeUserId(userID)
  if (!normalized) return '—'
  return formatId(normalized)
}

const formatSummaryKey = (key: string) => {
  if (key === '<unknown>') return key
  switch (summaryGroupBy.value) {
    case 'provider':
      return getForwardProxyDomainAlias(key) || displaySubscriptionAccount(key)
    case 'client':
      return getUserAlias(key) || formatUserId(key)
    case 'session':
      return formatId(key)
    case 'apiKey':
      // key is 'master' or numeric ID string
      if (key === 'master') return 'master'
      const numId = parseInt(key, 10)
      if (!isNaN(numId)) {
        return apiKeyMap.value.get(numId) || key
      }
      return key
    default:
      return key
  }
}

// Cache hit rate formula (Option A):
// cache_read / (input + cache_read + cache_creation)
// This includes cache_creation in denominator because frequent cache creation
// indicates cache mechanism issues (expiry, poor prefix consistency, etc.)
interface TokenStats {
  inputTokens: number
  cacheReadInputTokens: number
  cacheCreationInputTokens: number
}
const calcHitRate = (data: TokenStats) => {
  const total = data.inputTokens + data.cacheReadInputTokens + data.cacheCreationInputTokens
  if (total === 0) return 0
  return Math.round((data.cacheReadInputTokens / total) * 100)
}

const getDurationColor = (ms: number) => {
  if (ms <= 5000) return 'success'
  if (ms <= 15000) return 'warning'
  return 'error'
}

const getProviderColor = (provider: string) => {
  const colors: Record<string, string> = {
    claude: 'deep-purple',
    openai: 'green',
    gemini: 'blue'
  }
  return colors[provider] || 'grey'
}

const getRequestStatusColor = (status: string) => {
  const colors: Record<string, string> = {
    pending: 'warning',
    completed: 'success',
    error: 'error',
    timeout: 'grey',
    failover: 'orange'
  }
  return colors[status] || 'grey'
}

const getRequestStatusLabel = (status: string) => {
  const labels: Record<string, string> = {
    pending: t('requestLog.pending'),
    completed: t('requestLog.completed'),
    error: t('requestLog.error'),
    timeout: t('requestLog.timeout'),
    failover: t('requestLog.failover')
  }
  return labels[status] || status
}

// Get color class for header based on column key
const getHeaderColorClass = (key: string): string => {
  // Previously used for individual token columns, now tokens are combined
  // Keep the function for potential future use
  return ''
}

const logTableRef = ref<{ $el?: HTMLElement } | null>(null)

// FLIP animation: smoothly slide existing rows down when a new row is prepended.
// 1. captureRowTops() records each row's vertical position (keyed by log id) BEFORE
//    the DOM mutation. 2. playRowShift() runs AFTER Vue patches the DOM: it measures
//    the new positions, applies an inverted transform so each row visually stays put,
//    then transitions the transform back to 0 — the rows appear to glide into place.
const getLogRowEls = (): HTMLElement[] => {
  const root = logTableRef.value?.$el
  if (!root) return []
  return Array.from(root.querySelectorAll<HTMLElement>('tbody > tr.v-data-table__tr'))
}

const captureRowTops = (): Map<string, number> => {
  const tops = new Map<string, number>()
  const els = getLogRowEls()
  // Rows render in the same order as logs.value, so pair them up by index.
  els.forEach((el, i) => {
    const log = logs.value[i]
    if (log) tops.set(log.id, el.getBoundingClientRect().top)
  })
  return tops
}

const ROW_SHIFT_MS = 300
const playRowShift = (oldTops: Map<string, number>) => {
  const els = getLogRowEls()
  els.forEach((el, i) => {
    const log = logs.value[i]
    if (!log) return
    const oldTop = oldTops.get(log.id)
    if (oldTop === undefined) return // newly inserted row — handled by row-enter
    const delta = oldTop - el.getBoundingClientRect().top
    if (!delta) return
    // Invert: jump the row back to where it was, with no transition...
    el.style.transition = 'none'
    el.style.transform = `translateY(${delta}px)`
    // ...then play: release to its real position on the next frame.
    requestAnimationFrame(() => {
      el.style.transition = `transform ${ROW_SHIFT_MS}ms ease-out`
      el.style.transform = ''
    })
    window.setTimeout(() => {
      el.style.transition = ''
      el.style.transform = ''
    }, ROW_SHIFT_MS + 50)
  })
}

const getRowProps = ({ item }: { item: RequestLog }) => {
  const animationClass = newIds.value.has(item.id) ? 'row-enter' : updatedIds.value.has(item.id) ? 'row-flash' : ''
  const classes = [
    animationClass,
    canOpenDebugDetails.value ? 'clickable-row' : '',
    sessionCheckKind(item) ? 'session-check-row' : ''
  ]
    .filter(Boolean)
    .join(' ')
  return {
    class: classes,
    onClick: () => {
      if (canOpenDebugDetails.value) openDebugModal(item)
    }
  }
}

const getLogCardAriaLabel = (item: RequestLog) => {
  const base = `Request log: ${item.status} status, ${getLogDisplayModel(item) || item.model} model`
  if (!canManageLogAdminSettings.value) return base
  return `${base}, ${item.channelName} channel`
}

const openDebugModal = (item: RequestLog) => {
  if (!canOpenDebugDetails.value) return
  selectedRequestId.value = item.id
  selectedLogItem.value = item
  showDebugModal.value = true
}

const confirmClearLogs = () => {
  if (!canManageLogAdminSettings.value) return
  showConfirmClear.value = true
}

const clearLogs = async () => {
  if (!canManageLogAdminSettings.value) return

  clearing.value = true
  try {
    await api.clearRequestLogs()
    showConfirmClear.value = false
    showSettings.value = false
    refreshLogs()
  } catch (error) {
    console.error('Failed to clear logs:', error)
  } finally {
    clearing.value = false
  }
}

const confirmCleanupLogs = () => {
  if (!canManageLogAdminSettings.value) return
  showConfirmCleanup.value = true
}

const cleanupLogs = async () => {
  if (!canManageLogAdminSettings.value) return

  cleaning.value = true
  try {
    const result = await api.cleanupRequestLogs(retentionDays.value)
    showConfirmCleanup.value = false
    cleanupResultCount.value = result.deletedCount
    cleanupResultDays.value = result.retentionDays
    showCleanupResult.value = true
    refreshLogs()
  } catch (error) {
    console.error('Failed to cleanup logs:', error)
  } finally {
    cleaning.value = false
  }
}

// User alias dialog functions
const openAliasDialog = (userId: string) => {
  if (!canManageLogAdminSettings.value) return

  editingUserId.value = userId
  aliasInput.value = getUserAlias(userId) || ''
  aliasError.value = ''
  showAliasDialog.value = true
}

const validateAlias = () => {
  if (!canManageLogAdminSettings.value) return

  const alias = aliasInput.value.trim()
  if (!alias) {
    aliasError.value = ''
    return
  }
  if (!isAliasUnique(alias, editingUserId.value)) {
    aliasError.value = t('requestLog.aliasNotUnique')
  } else {
    aliasError.value = ''
  }
}

const saveAlias = async () => {
  if (!canManageLogAdminSettings.value) return

  const alias = aliasInput.value.trim()
  if (!alias || aliasError.value) return

  try {
    await api.setUserAlias(editingUserId.value, alias)
    userAliases.value[editingUserId.value] = alias
    showAliasDialog.value = false
  } catch (e: unknown) {
    const error = e as Error
    if (error.message?.includes('already in use')) {
      aliasError.value = t('requestLog.aliasNotUnique')
    } else {
      console.error('Failed to save alias:', e)
      aliasError.value = 'Failed to save alias'
    }
  }
}

const removeAlias = async (userId?: string) => {
  if (!canManageLogAdminSettings.value) return

  const targetId = userId || editingUserId.value
  try {
    await api.deleteUserAlias(targetId)
    delete userAliases.value[targetId]
    if (!userId) {
      showAliasDialog.value = false
    }
  } catch (e) {
    console.error('Failed to remove alias:', e)
  }
}

onMounted(() => {
  loadColumnWidths()
  loadColumnVisibility()
  loadStackingPrefs()
  loadSummaryColumnWidths()
  loadActiveSessionColumnWidths()
  loadPanelWidths()
  loadDateFilterCollapsed()
  // Apply collapsed state after loading panel widths
  if (isDateFilterCollapsed.value) {
    // Use persisted expanded widths if available, otherwise use loaded panel widths
    if (!expandedPanelWidths.value) {
      expandedPanelWidths.value = { ...panelWidths.value }
    }
    const collapsedWidth = 1
    const freedWidth = expandedPanelWidths.value.dateFilter - collapsedWidth
    const totalOther = expandedPanelWidths.value.summary + expandedPanelWidths.value.reserved
    if (totalOther > 0) {
      panelWidths.value.summary =
        expandedPanelWidths.value.summary + freedWidth * (expandedPanelWidths.value.summary / totalOther)
      panelWidths.value.reserved =
        expandedPanelWidths.value.reserved + freedWidth * (expandedPanelWidths.value.reserved / totalOther)
    } else {
      panelWidths.value.summary = 49
      panelWidths.value.reserved = 49
    }
    panelWidths.value.dateFilter = collapsedWidth
  }
  if (canManageLogAdminSettings.value) {
    loadUserAliases()
  }
  loadAPIKeys()
  loadSSEEnabled()
  loadAutoRefreshInterval()
  emit('dateRangeChange', getDateRange())
  refreshLogs()
  if (sseEnabled.value) {
    // Try SSE first, fall back to polling if it fails
    connectLogStream()
    // Start polling as backup only if SSE doesn't connect quickly.
    autoRefreshEnabled.value = false
    stopAutoRefresh()
    schedulePollingFallback()
  } else {
    // SSE disabled, use polling only
    startAutoRefresh()
  }
  overrideClockTimer = setInterval(() => {
    overrideClockNow.value = Date.now()
  }, 1000)
  if (canManageLogAdminSettings.value) {
    refreshChannelConcurrency()
    concurrencyRefreshTimer = setInterval(refreshChannelConcurrency, CONCURRENCY_REFRESH_INTERVAL)
  }
  document.addEventListener('visibilitychange', handleVisibilityChange)
})

onUnmounted(() => {
  stopResize()
  stopSummaryResize()
  stopActiveSessionResize()
  stopPanelResize()
  stopAutoRefresh()
  stopSSEStatsRefresh()
  disconnectSSE()
  cancelPollingFallback()
  if (overrideClockTimer) {
    clearInterval(overrideClockTimer)
    overrideClockTimer = null
  }
  if (concurrencyRefreshTimer) {
    clearInterval(concurrencyRefreshTimer)
    concurrencyRefreshTimer = null
  }
  document.removeEventListener('visibilitychange', handleVisibilityChange)
})

// Let parent components (e.g. charts) follow the same "effective polling" state.
watch(
  autoRefreshEnabled,
  enabled => {
    emit('pollingEnabledChange', enabled)
  },
  { immediate: true }
)

const startAutoRefresh = () => {
  if (autoRefreshTimer) {
    clearInterval(autoRefreshTimer)
  }
  if (autoRefreshEnabled.value) {
    autoRefreshTimer = setInterval(() => {
      if (document.visibilityState === 'hidden') return
      if (autoRefreshEnabled.value) {
        silentRefresh()
      }
    }, autoRefreshInterval.value * 1000)
  }
}

const stopAutoRefresh = () => {
  if (autoRefreshTimer) {
    clearInterval(autoRefreshTimer)
    autoRefreshTimer = null
  }
}

const handleVisibilityChange = () => {
  if (document.visibilityState === 'hidden') {
    stopAutoRefresh()
    cancelPollingFallback()
    // Disconnect SSE to avoid keeping a live connection open when user isn't watching.
    // We'll reconnect when the tab becomes visible again.
    if (sseEnabled.value && sseConnectionState.value !== 'disconnected') {
      ssePausedByVisibility = true
      disconnectSSE()
      sseConnectionState.value = 'disconnected'
      stopSSEStatsRefresh()
    }
    return
  }

  // Visible again: follow the same effective rules as the SSE/polling state machine.
  if (sseEnabled.value) {
    // Prefer SSE, only poll if SSE stays down past the grace period.
    stopAutoRefresh()
    cancelPollingFallback()
    if (ssePausedByVisibility) {
      ssePausedByVisibility = false
      connectLogStream()
    }
    if (sseConnectionState.value !== 'connected') {
      schedulePollingFallback()
    }
    return
  }

  // SSE disabled: resume polling only if user left auto-refresh enabled.
  if (autoRefreshEnabled.value) {
    startAutoRefresh()
  }
}

const toggleAutoRefresh = () => {
  autoRefreshEnabled.value = !autoRefreshEnabled.value
  if (autoRefreshEnabled.value) {
    // Disable SSE when enabling auto-refresh (mutual exclusivity)
    if (sseEnabled.value) {
      sseEnabled.value = false
      saveSSEEnabled()
      disconnectSSE()
      sseConnectionState.value = 'disconnected'
      stopSSEStatsRefresh()
    }
    startAutoRefresh()
  } else {
    stopAutoRefresh()
  }
}

// Stats-only refresh for SSE mode (summary tables)
const refreshStatsOnly = async () => {
  const generation = logScopeGeneration
  const scope = currentLogScope()
  try {
    const { from, to } = getDateRange()
    const [statsRes, activeSessionsRes, proxyCfg] = await Promise.all([
      api.getRequestLogStats({ from, to, scope }),
      api.getActiveSessions(undefined, scope).catch(() => [] as ActiveSession[]),
      loadForwardProxyConfig()
    ])

    if (!isRequestLogRefreshCurrent(generation, scope)) return

    // Detect updated groups in stats
    const newUpdatedModels = detectUpdatedGroups(stats.value?.byModel, statsRes?.byModel)
    const newUpdatedProviders = detectUpdatedGroups(stats.value?.byProvider, statsRes?.byProvider)
    const newUpdatedClients = detectUpdatedGroups(stats.value?.byClient, statsRes?.byClient)
    const newUpdatedSessions = detectUpdatedGroups(stats.value?.bySession, statsRes?.bySession)
    const newUpdatedAPIKeys = detectUpdatedGroups(stats.value?.byApiKey, statsRes?.byApiKey)

    // Detect active session changes before updating
    const newUpdatedActive = detectActiveSessionChanges(activeSessions.value, activeSessionsRes)

    stats.value = statsRes
    activeSessions.value = activeSessionsRes
    if (proxyCfg) {
      receiveForwardProxyConfig(proxyCfg.config, proxyCfg.revision)
    }

    // Flash updated summary groups
    if (newUpdatedModels.size > 0) {
      updatedModels.value = newUpdatedModels
      setTimeout(() => {
        updatedModels.value = new Set()
      }, 1000)
    }
    if (newUpdatedProviders.size > 0) {
      updatedProviders.value = newUpdatedProviders
      setTimeout(() => {
        updatedProviders.value = new Set()
      }, 1000)
    }
    if (newUpdatedClients.size > 0) {
      updatedClients.value = newUpdatedClients
      setTimeout(() => {
        updatedClients.value = new Set()
      }, 1000)
    }
    if (newUpdatedSessions.size > 0) {
      updatedSessions.value = newUpdatedSessions
      setTimeout(() => {
        updatedSessions.value = new Set()
      }, 1000)
    }
    if (newUpdatedAPIKeys.size > 0) {
      updatedAPIKeys.value = newUpdatedAPIKeys
      setTimeout(() => {
        updatedAPIKeys.value = new Set()
      }, 1000)
    }
    // Flash updated active sessions
    if (newUpdatedActive.size > 0) {
      updatedActiveSessions.value = newUpdatedActive
      setTimeout(() => {
        updatedActiveSessions.value = new Set()
      }, 1000)
    }
  } catch (e) {
    console.warn('Failed to refresh stats:', e)
  }
}

const startSSEStatsRefresh = () => {
  if (sseStatsRefreshTimer) {
    clearInterval(sseStatsRefreshTimer)
  }
  sseStatsRefreshTimer = setInterval(refreshStatsOnly, SSE_STATS_REFRESH_INTERVAL)
}

const stopSSEStatsRefresh = () => {
  if (sseStatsRefreshTimer) {
    clearInterval(sseStatsRefreshTimer)
    sseStatsRefreshTimer = null
  }
}

// Silent refresh without loading indicator
const silentRefresh = async () => {
  const generation = logScopeGeneration
  const scope = currentLogScope()
  try {
    const { from, to } = getDateRange()
    const [logsRes, statsRes, proxyCfg] = await Promise.all([
      api.getRequestLogs({ limit: pageSize, offset: offset.value, from, to, scope }),
      api.getRequestLogStats({ from, to, scope }),
      loadForwardProxyConfig(),
      refreshForwardProxyCodexUsage()
    ])

    // Fetch active sessions separately to avoid breaking main data on error
    let activeSessionsRes: ActiveSession[] = []
    try {
      activeSessionsRes = await api.getActiveSessions(undefined, scope)
    } catch (e) {
      console.warn('Failed to fetch active sessions:', e)
    }

    if (!isRequestLogRefreshCurrent(generation, scope)) return

    // When SSE is connected, skip flash animations.
    // SSE event handlers already flash rows/groups for real changes.
    // The silentRefresh here only syncs authoritative data from the server
    // (e.g. after reconnect), so flashing would be misleading.
    const skipFlash = isSSEConnected.value

    if (!skipFlash) {
      // Detect updated/new records
      const oldLogsMap = new Map(logs.value.map(l => [l.id, l]))
      const newUpdatedIds = new Set<string>()
      const newNewIds = new Set<string>()

      for (const newLog of logsRes.requests || []) {
        const oldLog = oldLogsMap.get(newLog.id)
        if (!oldLog) {
          // Genuinely new row: slide-in + flash.
          newNewIds.add(newLog.id)
        } else if (oldLog.status !== newLog.status) {
          // Existing row changed: flash only.
          newUpdatedIds.add(newLog.id)
        }
      }

      // Detect updated groups in stats
      const newUpdatedModels = detectUpdatedGroups(stats.value?.byModel, statsRes?.byModel)
      const newUpdatedProviders = detectUpdatedGroups(stats.value?.byProvider, statsRes?.byProvider)
      const newUpdatedClients = detectUpdatedGroups(stats.value?.byClient, statsRes?.byClient)
      const newUpdatedSessions = detectUpdatedGroups(stats.value?.bySession, statsRes?.bySession)
      const newUpdatedAPIKeys = detectUpdatedGroups(stats.value?.byApiKey, statsRes?.byApiKey)

      if (newUpdatedIds.size > 0) {
        updatedIds.value = newUpdatedIds
        setTimeout(() => {
          updatedIds.value = new Set()
        }, 1000)
      }
      if (newNewIds.size > 0) {
        newIds.value = newNewIds
        setTimeout(() => {
          newIds.value = new Set()
        }, 1000)
      }
      if (newUpdatedModels.size > 0) {
        updatedModels.value = newUpdatedModels
        setTimeout(() => {
          updatedModels.value = new Set()
        }, 1000)
      }
      if (newUpdatedProviders.size > 0) {
        updatedProviders.value = newUpdatedProviders
        setTimeout(() => {
          updatedProviders.value = new Set()
        }, 1000)
      }
      if (newUpdatedClients.size > 0) {
        updatedClients.value = newUpdatedClients
        setTimeout(() => {
          updatedClients.value = new Set()
        }, 1000)
      }
      if (newUpdatedSessions.size > 0) {
        updatedSessions.value = newUpdatedSessions
        setTimeout(() => {
          updatedSessions.value = new Set()
        }, 1000)
      }
      if (newUpdatedAPIKeys.size > 0) {
        updatedAPIKeys.value = newUpdatedAPIKeys
        setTimeout(() => {
          updatedAPIKeys.value = new Set()
        }, 1000)
      }

      // Detect updated active sessions
      const newUpdatedActive = detectActiveSessionChanges(activeSessions.value, activeSessionsRes)
      if (newUpdatedActive.size > 0) {
        updatedActiveSessions.value = newUpdatedActive
        setTimeout(() => {
          updatedActiveSessions.value = new Set()
        }, 1000)
      }
    }

    // Always update the data (authoritative sync from server)
    logs.value = logsRes.requests || []
    total.value = logsRes.total
    hasMore.value = logsRes.hasMore
    stats.value = statsRes
    activeSessions.value = activeSessionsRes || []
    if (proxyCfg) {
      receiveForwardProxyConfig(proxyCfg.config, proxyCfg.revision)
    }
  } catch (error) {
    console.error('Failed to refresh logs:', error)
  }
}
</script>

<style scoped>
.request-log-container {
  padding: 0;
}

/* Modal card structure */
.modal-card {
  display: flex;
  flex-direction: column;
  max-height: 85vh;
}

.modal-header {
  flex-shrink: 0;
  border-bottom: 1px solid rgba(var(--v-theme-on-surface), 0.12);
}

.modal-content {
  flex: 1;
  overflow-y: auto;
  min-height: 0;
  padding: 16px;
}

/* iOS-style action buttons */
.modal-action-btn {
  width: 36px;
  height: 36px;
}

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

@keyframes pulse {
  0%,
  100% {
    opacity: 1;
  }
  50% {
    opacity: 0.4;
  }
}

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

/* Mobile: stack panels vertically */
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

/* Provider chip with custom icon */
.quota-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(100%, 320px), 1fr));
  gap: 10px;
  container-type: inline-size;
  font-size: 13px;
  font-family: var(--v-font-family, system-ui, sans-serif);
  font-variant-numeric: tabular-nums;
}

.quota-account {
  position: relative;
  border: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  border-radius: 10px;
  background: rgb(var(--v-theme-surface));
  min-width: 0;
}

.quota-body {
  display: grid;
  width: 100%;
  padding: 12px 14px 9px;
  gap: 9px;
  text-align: left;
  border-radius: inherit;
}

/* Keep the whole card clickable, with the reset buttons above its hit area. */
.quota-identity::after {
  content: '';
  position: absolute;
  inset: 0;
}

.quota-menu {
  position: absolute;
  top: 4px;
  right: 5px;
}

.quota-identity,
.quota-footer {
  display: flex;
  gap: 7px;
  align-items: center;
  min-width: 0;
}

.quota-identity {
  padding-right: 30px;
  font-size: 14px;
}

.quota-plan {
  background: rgba(var(--v-theme-on-surface), 0.06);
  border-radius: 5px;
  padding: 1px 6px;
  font-size: 11px;
  text-transform: capitalize;
}

.quota-window {
  display: grid;
  align-items: center;
  grid-template-columns: 2em minmax(0, 1fr) 4.5em;
  column-gap: 5px;
}

.quota-window :deep(.v-progress-linear) {
  pointer-events: none;
}

.quota-window strong {
  text-align: right;
  font-weight: 600;
}

.quota-secondary {
  color: rgba(var(--v-theme-on-surface), 0.73);
}

.quota-reset {
  grid-column: 2 / -1;
  font-size: 12px;
  line-height: 1.5;
  min-height: 1.5em;
}

.quota-footer {
  flex-wrap: wrap;
  border-top: 1px solid rgba(var(--v-border-color), var(--v-border-opacity));
  padding-top: 7px;
  font-size: 12px;
}

.quota-grid.compact {
  grid-template-columns: repeat(auto-fit, minmax(min(100%, 650px), 1fr));
  row-gap: 0;
}

.compact .quota-account {
  container-type: inline-size;
  border-width: 0 0 1px;
  border-radius: 0;
  background: transparent;
}

.compact .quota-body {
  grid-template-columns: minmax(0, 1fr) repeat(2, minmax(0, 32%));
  padding: 8px 48px 8px 8px;
  gap: 16px;
}

.compact .quota-identity {
  padding-right: 0;
}

.compact .quota-window {
  align-content: start;
}

button.quota-reset {
  position: relative;
  display: flex;
  align-items: center;
  gap: 4px;
  min-height: 26px;
  text-align: left;
}

button.quota-reset:hover,
button.quota-reset:focus-visible {
  color: rgb(var(--v-theme-primary));
  text-decoration: underline;
}

@container (min-width: 980px) {
  .compact .quota-window {
    align-content: center;
    grid-template-columns: 2em minmax(0, 1fr) 4em var(--quota-reset-width, 6.5em);
  }

  .compact.show-reset-time .quota-window {
    --quota-reset-width: 13em;
  }

  button.quota-reset {
    grid-column: 4;
    margin-left: 6px;
  }
}

@container (max-width: 650px) {
  .compact .quota-body {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 6px 14px;
    padding-right: 8px;
  }

  .compact .quota-identity {
    grid-column: 1 / -1;
    padding-right: 32px;
  }

  button.quota-reset {
    grid-column: 1 / -1;
  }

  .compact .quota-window {
    font-size: 12px;
    grid-template-columns: 1.6em minmax(0, 1fr) auto;
  }
}

.subscription-channel .subscription-channel-label {
  min-width: 0;
  white-space: normal;
  overflow-wrap: anywhere;
}

.subscription-channel {
  max-width: 100%;
  height: auto;
  min-height: 20px;
}

.subscription-channel :deep(.v-chip__content) {
  min-width: 0;
  white-space: normal;
  line-height: 1.35;
}

.provider-chip :deep(.custom-icon) {
  margin-right: 4px;
}

.provider-chip :deep(.custom-icon svg) {
  width: 14px;
  height: 14px;
}

.mono-text {
  font-family: 'Courier New', monospace;
}

.id-tooltip {
  font-family: 'Courier New', monospace;
  font-size: 12px;
  white-space: nowrap;
  color: #fff;
}

.forward-proxy-override-tooltip {
  font-size: 12px;
  line-height: 1.45;
}

.forward-proxy-override-tooltip-list {
  margin-top: 8px;
  padding-top: 8px;
  border-top: 1px solid rgba(255, 255, 255, 0.18);
}

.forward-proxy-override-tooltip-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
}

.forward-proxy-override-tooltip-row + .forward-proxy-override-tooltip-row {
  margin-top: 4px;
}

.forward-proxy-override-tooltip-domain {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.forward-proxy-override-tooltip-value {
  flex-shrink: 0;
  color: rgba(255, 255, 255, 0.72);
  white-space: nowrap;
}

.codex-usage-tooltip {
  max-width: calc(100vw - 56px);
  overflow-wrap: anywhere;
}

@media (max-width: 560px) {
  .codex-usage-tooltip .forward-proxy-override-tooltip-row {
    flex-direction: column;
    align-items: flex-start;
    gap: 0;
  }

  .codex-usage-tooltip .forward-proxy-override-tooltip-row .forward-proxy-override-tooltip-value {
    text-align: left;
  }
}

.codex-usage-tooltip .forward-proxy-override-tooltip-domain {
  overflow: visible;
  white-space: normal;
  color: rgba(255, 255, 255, 0.6);
}

/* Except the first row, which is not a label but the tooltip's header: which subscription all of
   this is about. Two accounts commonly share one proxy, so it stays legible at a glance. */
.codex-usage-tooltip .codex-usage-tooltip-account {
  color: rgba(255, 255, 255, 0.95);
  font-weight: 500;
}

/* The reading is now long enough that "when it resets" can wrap rather than push the row wide,
   and the wrapped remainder still belongs to the right-hand column. */
.codex-usage-tooltip .forward-proxy-override-tooltip-value {
  flex-shrink: 1;
  white-space: normal;
  text-align: right;
}

.codex-usage-tooltip .codex-usage-tooltip-reset {
  color: rgba(255, 255, 255, 0.98);
  font-weight: 500;
}

.codex-usage-tooltip .codex-usage-tooltip-available.is-success {
  color: #4caf50;
}

.codex-usage-tooltip .codex-usage-tooltip-available.is-warning {
  color: #ffb74d;
}

.codex-usage-tooltip .codex-usage-tooltip-available.is-error {
  color: #ef5350;
}

.codex-usage-tooltip .codex-usage-tooltip-countdown {
  color: rgba(255, 255, 255, 0.55);
  margin-left: 4px;
}

.codex-usage-tooltip .codex-usage-tooltip-sep {
  color: rgba(255, 255, 255, 0.38);
  margin: 0 4px;
}

.codex-usage-tooltip .codex-usage-tooltip-expiring {
  color: #ffb74d;
}

.id-cell {
  display: inline-block;
  max-width: 220px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.client-id-with-transport {
  display: inline-flex;
  align-items: center;
  min-width: 0;
  max-width: 240px;
  vertical-align: middle;
}

.client-id-with-transport .id-cell {
  min-width: 0;
}

.transport-icon {
  flex: 0 0 auto;
  margin-left: 3px;
  opacity: 0.9;
}

/* Spinning animation for sync icon */
.spin {
  animation: spin 1.5s linear infinite;
}

@keyframes spin {
  from {
    transform: rotate(0deg);
  }
  to {
    transform: rotate(360deg);
  }
}

/* Skeleton shimmer for pending rows */
@keyframes shimmer {
  0% {
    transform: translateX(-100%);
  }
  100% {
    transform: translateX(100%);
  }
}

.skeleton-bar {
  position: relative;
  display: inline-block;
  border-radius: 4px;
  overflow: hidden;
  background: rgba(var(--v-theme-on-surface), 0.08);
}

.skeleton-bar::after {
  content: '';
  position: absolute;
  inset: 0;
  background: linear-gradient(90deg, transparent 0%, rgba(var(--v-theme-on-surface), 0.15) 50%, transparent 100%);
  animation: shimmer 1.4s ease-in-out infinite;
}

.summary-card {
  border: 2px solid rgb(var(--v-theme-on-surface));
  box-shadow: 4px 4px 0 0 rgb(var(--v-theme-on-surface));
  border-radius: 0 !important;
  height: 100%;
  display: flex;
  flex-direction: column;
}

.v-theme--dark .summary-card {
  border-color: rgba(255, 255, 255, 0.7);
  box-shadow: 4px 4px 0 0 rgba(255, 255, 255, 0.7);
}

.summary-table-wrapper {
  flex: 1;
  overflow: hidden;
  display: flex;
  flex-direction: column;
}

.summary-table {
  font-size: 0.75rem;
  font-family: 'Courier New', monospace;
  flex: 1;
  display: flex;
  flex-direction: column;
}

.summary-table th {
  font-size: 0.75rem !important;
  font-weight: 700 !important;
  font-family: 'Courier New', monospace !important;
  padding: 6px 8px !important;
}

.summary-table td {
  padding: 4px 8px !important;
  font-family: 'Courier New', monospace !important;
}

/* Scrollable tbody for summary tables - 4 rows max */
.summary-table-body {
  display: block;
  max-height: 110px; /* 4 rows (4 × 26px) + 6px buffer */
  overflow-y: auto;
}

.summary-table-body tr {
  display: table;
  width: 100%;
  table-layout: fixed;
}

.summary-table thead {
  display: table;
  width: 100%;
  table-layout: fixed;
}

/* Fixed footer outside table */
.summary-table-footer-fixed {
  border-top: 2px solid rgb(var(--v-theme-on-surface));
  background: rgba(var(--v-theme-surface-variant), 0.3);
}

.v-theme--dark .summary-table-footer-fixed {
  border-top-color: rgba(255, 255, 255, 0.5);
}

.summary-table-footer-fixed .total-table {
  width: 100%;
  table-layout: fixed;
  border-collapse: collapse;
}

.summary-table-footer-fixed .total-row td {
  padding: 6px 8px;
  font-family: 'Courier New', monospace;
}

/* Summary header with group by select - moved to end of file for theme styling */

.group-by-select {
  max-width: 220px;
}

.group-by-select :deep(.v-field) {
  font-size: 0.8rem;
}

.group-by-select :deep(.v-field__input) {
  padding: 4px 8px;
  min-height: 28px;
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

.summary-table-custom td {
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
.resizable-summary-header,
.resizable-summary-header-last {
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

/* Hit rate value with tooltip indicator */
.hit-rate-value {
  cursor: help;
  border-bottom: 1px dotted currentColor;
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

/* Old tfoot styles - kept for backward compatibility */
.summary-table-footer {
  border-top: 2px solid rgb(var(--v-theme-on-surface));
  background: rgba(var(--v-theme-surface-variant), 0.3);
}

.v-theme--dark .summary-table-footer {
  border-top-color: rgba(255, 255, 255, 0.5);
}

.total-row td {
  padding: 6px 8px !important;
}

/* Column widths for summary tables */
.col-model {
  width: 35%;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.col-small {
  width: 10%;
  white-space: nowrap;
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

.log-table-card {
  border: 2px solid rgb(var(--v-theme-on-surface)) !important;
  box-shadow: 4px 4px 0 0 rgb(var(--v-theme-on-surface)) !important;
  border-radius: 0 !important;
}

.v-theme--dark .log-table-card {
  border-color: rgba(255, 255, 255, 0.7) !important;
  box-shadow: 4px 4px 0 0 rgba(255, 255, 255, 0.7) !important;
}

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

/* Row flash animation for updated records */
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

.log-table :deep(tr.row-flash) {
  animation: row-flash 1s ease-out;
}

/* New-row slide-in: combines the green flash with a translate + fade reveal */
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

.session-check-chip {
  flex-shrink: 0;
}

/* Summary table row flash animation */
.summary-table tr.summary-row-flash,
.summary-table-custom tr.summary-row-flash {
  animation: row-flash 1s ease-out;
}

/* Neo-brutalist button style */
.neo-btn {
  border: 2px solid rgb(var(--v-theme-on-surface)) !important;
  box-shadow: 2px 2px 0 0 rgb(var(--v-theme-on-surface)) !important;
  transition: all 0.1s ease !important;
}

.v-theme--dark .neo-btn {
  border-color: rgba(255, 255, 255, 0.6) !important;
  box-shadow: 2px 2px 0 0 rgba(255, 255, 255, 0.6) !important;
}

.neo-btn:hover {
  background: rgba(var(--v-theme-primary), 0.1);
  transform: translate(-1px, -1px);
  box-shadow: 3px 3px 0 0 rgb(var(--v-theme-on-surface)) !important;
}

.neo-btn:active {
  transform: translate(2px, 2px) !important;
  box-shadow: none !important;
}

.neo-btn:disabled {
  opacity: 0.5;
}

.neo-btn-active {
  background-color: rgba(76, 175, 80, 0.2) !important;
  color: #4caf50 !important;
}

.v-theme--dark .neo-btn-active {
  background-color: rgba(76, 175, 80, 0.3) !important;
}

/* Resize handle styles */
.resizable-header,
.resizable-header-last {
  position: relative;
  display: block;
  width: 100%;
}

.resize-handle {
  position: absolute;
  top: -8px;
  right: -12px;
  bottom: -8px;
  width: 24px;
  cursor: col-resize;
  touch-action: none;
  user-select: none;
  z-index: 200;
  background: transparent;
  transition: all 0.2s ease;
}

.resize-handle::before {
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

.resize-handle:hover {
  background: rgba(var(--v-theme-primary), 0.2);
  width: 24px;
  right: -12px;
}

.resize-handle:hover::before {
  height: 24px;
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

/* Token column styles */
.token-text {
  font-family: 'Courier New', monospace;
  font-weight: 500;
  font-size: 0.85rem;
  white-space: pre;
}

/* Token color coding */
.input-color {
  color: #4caf50 !important; /* Green for input */
}

.output-color {
  color: #2196f3 !important; /* Blue for output */
}

.cache-create-color {
  color: rgb(var(--v-theme-success)) !important; /* Same as text-success */
}

.cache-hit-color {
  color: rgb(var(--v-theme-warning)) !important; /* Same as text-warning */
}

.v-theme--dark .input-color {
  color: #81c784 !important;
}

.v-theme--dark .output-color {
  color: #64b5f6 !important;
}

.v-theme--dark .cache-create-color {
  color: rgb(var(--v-theme-success)) !important;
}

.v-theme--dark .cache-hit-color {
  color: rgb(var(--v-theme-warning)) !important;
}

/* Stacked tokens display - using inline-grid for alignment */
.tokens-stacked {
  display: inline-grid;
  grid-template-columns: auto auto;
  gap: 2px 6px;
  line-height: 1.3;
}

.token-cell {
  display: inline-flex;
  min-width: 58px;
  font-family: 'JetBrains Mono', 'Fira Code', 'SF Mono', Consolas, 'Courier New', monospace;
  font-size: 0.75rem;
  font-weight: 500;
  font-variant-numeric: tabular-nums;
}

.token-num {
  flex: 1;
  text-align: right;
  letter-spacing: -0.02em;
}

.token-sym {
  width: 12px;
  text-align: center;
  flex-shrink: 0;
}

.cache-cell {
  font-size: 0.7rem;
  opacity: 0.85;
}

/* Tokens tooltip styles */
.tokens-tooltip {
  font-size: 0.85rem;
  line-height: 1.5;
}

.tokens-tooltip .tooltip-row {
  display: flex;
  justify-content: space-between;
  gap: 12px;
}

.tokens-tooltip .tooltip-label {
  color: rgba(255, 255, 255, 0.7);
}

.timing-tooltip {
  font-size: 0.85rem;
  line-height: 1.5;
}

.timing-tooltip-row {
  display: grid;
  grid-template-columns: max-content minmax(72px, 1fr);
  gap: 12px;
  align-items: baseline;
}

.timing-tooltip-label {
  color: rgba(255, 255, 255, 0.7);
}

.timing-tooltip-value {
  text-align: right;
  font-family: 'Courier New', monospace;
  font-variant-numeric: tabular-nums;
}

/* Error tooltip styles */
.error-tooltip {
  font-size: 0.85rem;
  line-height: 1.4;
  color: #fff;
}

.failover-info-line {
  margin-bottom: 8px;
  color: #fff;
}

.failover-info-text {
  font-family: 'Courier New', monospace;
  font-size: 0.85rem;
  color: #90caf9;
}

.error-line {
  margin-bottom: 8px;
  color: #fff;
}

.upstream-error-line {
  padding-top: 8px;
  border-top: 1px solid rgba(255, 255, 255, 0.2);
  color: #fff;
}

.error-label {
  font-weight: 600;
  margin-right: 4px;
  color: #ff9800;
}

.upstream-error-text {
  font-family: 'Courier New', monospace;
  font-size: 0.8rem;
  word-break: break-all;
  white-space: pre-wrap;
  display: block;
  margin-top: 4px;
  max-height: 200px;
  overflow-y: auto;
  color: rgba(255, 255, 255, 0.9);
}

/* Price column styles */
.price-value {
  font-family: 'Courier New', monospace;
  font-weight: 600;
  color: #4caf50;
}

.price-zero {
  color: #9e9e9e;
  font-weight: 400;
}

.priced-by-target-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 14px;
  height: 14px;
  margin-left: 3px;
  font-size: 9px;
  font-weight: 700;
  font-style: normal;
  line-height: 1;
  color: #fff;
  background: #7c4dff;
  border-radius: 3px;
  vertical-align: middle;
  cursor: help;
}

.price-with-tooltip {
  cursor: pointer;
  text-decoration: underline dotted;
  text-underline-offset: 3px;
}

.v-theme--dark .price-value {
  color: #81c784;
}

.v-theme--dark .price-zero {
  color: #757575;
}

/* Cost breakdown tooltip */
.cost-breakdown-tooltip {
  padding: 4px 0;
  font-family: 'Courier New', monospace;
  font-size: 12px;
  color: #fff;
}

.cost-breakdown-title {
  font-weight: 600;
  margin-bottom: 6px;
  padding-bottom: 4px;
  border-bottom: 1px solid rgba(255, 255, 255, 0.2);
  color: #fff;
}

.cost-breakdown-row {
  display: flex;
  justify-content: space-between;
  margin: 2px 0;
  gap: 16px;
}

.cost-breakdown-row .cost-label {
  color: rgba(255, 255, 255, 0.7);
}

.cost-breakdown-row .cost-value {
  font-weight: 500;
  color: #fff;
}

.cost-breakdown-row.cache-create-row .cost-value {
  color: rgb(var(--v-theme-success));
}

.cost-breakdown-row.cache-hit-row .cost-value {
  color: rgb(var(--v-theme-warning));
}

.cost-breakdown-total {
  display: flex;
  justify-content: space-between;
  margin-top: 6px;
  padding-top: 4px;
  border-top: 1px solid rgba(255, 255, 255, 0.2);
  font-weight: 600;
  gap: 16px;
  color: #fff;
}

.cost-breakdown-total .cost-label {
  color: rgba(255, 255, 255, 0.9);
}

.cost-breakdown-total .cost-value {
  color: #81c784;
}

/* Cost cell in summary tables */
.cost-cell {
  font-family: 'Courier New', monospace;
  font-weight: 600;
  color: #4caf50 !important;
}

.v-theme--dark .cost-cell {
  color: #81c784 !important;
}

/* Model mapping tooltip styles */
.model-with-mapping,
.model-with-effort {
  cursor: pointer;
  text-decoration: underline dotted;
  text-underline-offset: 3px;
}

.model-mapping-tooltip {
  display: flex;
  align-items: center;
  font-family: 'Courier New', monospace;
  font-size: 12px;
  white-space: nowrap;
  color: #fff;
}

.model-mapping-tooltip .request-model {
  color: #64b5f6;
  font-weight: 500;
}

.model-mapping-tooltip .v-icon {
  color: rgba(255, 255, 255, 0.7);
}

.model-mapping-tooltip .response-model {
  color: #81c784;
  font-weight: 500;
}

/* Reasoning effort tooltip styles */
.reasoning-effort-badge {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 38px;
  max-width: 84px;
  height: 20px;
  padding: 0 6px;
  margin-left: 6px;
  overflow: hidden;
  border: 1px solid currentColor;
  border-radius: 6px;
  font-size: 11px;
  font-weight: 600;
  line-height: 1;
  letter-spacing: 0;
  text-overflow: ellipsis;
  text-transform: lowercase;
  vertical-align: middle;
  white-space: nowrap;
}

.reasoning-effort-badge.effort-low {
  color: #2e7d32;
  background: rgba(46, 125, 50, 0.1);
}

.reasoning-effort-badge.effort-medium {
  color: #0277bd;
  background: rgba(2, 119, 189, 0.1);
}

.reasoning-effort-badge.effort-high {
  color: #a65f00;
  background: rgba(166, 95, 0, 0.1);
}

.reasoning-effort-badge.effort-xhigh {
  color: #c62828;
  background: rgba(198, 40, 40, 0.1);
}

.reasoning-effort-badge.effort-max {
  color: #ad1457;
  background: rgba(173, 20, 87, 0.1);
}

.reasoning-effort-badge.effort-ultra {
  color: #6a1b9a;
  background: rgba(106, 27, 154, 0.1);
}

.reasoning-effort-badge.effort-persistent {
  color: #00695c;
  background: rgba(0, 105, 92, 0.1);
}

.reasoning-effort-badge.effort-neutral {
  color: #616161;
  background: rgba(97, 97, 97, 0.1);
}

.reasoning-effort-tooltip {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
  font-family: 'Courier New', monospace;
  font-size: 12px;
  color: #fff;
}

.reasoning-effort-tooltip .effort-label {
  color: rgba(255, 255, 255, 0.7);
}

.reasoning-effort-tooltip .effort-value {
  font-weight: 600;
  letter-spacing: 0;
  text-transform: lowercase;
}

.reasoning-effort-tooltip .effort-value.effort-low {
  color: #4caf50;
}

.reasoning-effort-tooltip .effort-value.effort-medium {
  color: #64b5f6;
}

.reasoning-effort-tooltip .effort-value.effort-high {
  color: #ffb74d;
}

.reasoning-effort-tooltip .effort-value.effort-xhigh {
  color: #ef5350;
}

.reasoning-effort-tooltip .effort-value.effort-max {
  color: #ec407a;
}

.reasoning-effort-tooltip .effort-value.effort-ultra {
  color: #ce93d8;
}

.reasoning-effort-tooltip .effort-value.effort-persistent {
  color: #4db6ac;
}

.reasoning-effort-tooltip .effort-value.effort-neutral {
  color: #bdbdbd;
}

.settings-card {
  max-height: 80vh;
  overflow-y: auto;
}

/* =========================================
   Mobile Responsive Styles (≤600px)
   ========================================= */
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

  /* Summary tables - hide some columns on mobile */
  .summary-table .col-small:nth-child(n + 4) {
    display: none;
  }

  .summary-table-footer-fixed .col-small:nth-child(n + 4) {
    display: none;
  }

  .col-model {
    width: 50%;
  }

  .col-small {
    width: 25%;
  }

  /* Action bar - stack elements */
  .action-bar {
    flex-wrap: wrap;
    gap: 8px;
    padding: 8px !important;
  }

  /* Touch-friendly buttons - minimum 44x44px */
  .neo-btn {
    min-width: 44px !important;
    min-height: 44px !important;
  }

  /* Log table - horizontal scroll */
  .log-table-card {
    overflow-x: auto;
  }

  .log-table {
    min-width: 800px;
  }

  /* Pagination - stack on mobile */
  .pagination-container {
    flex-direction: column;
    gap: 8px;
    align-items: stretch !important;
  }

  .pagination-container > * {
    justify-content: center;
  }
}

/* =========================================
   Global Tooltip Theme Styles
   Note: Tooltip styles are in src/assets/style.css
   because tooltips are teleported to body.
   ========================================= */

/* Summary header alignment - ensure consistent height across all panels */
.summary-header {
  height: 36px;
  min-height: 36px;
  max-height: 36px;
  border-bottom: 1px solid rgba(var(--v-theme-on-surface), 0.1);
  box-sizing: border-box;
}

/* Group by toggle styling */
.group-by-toggle {
  height: 28px;
}

.group-by-toggle .v-btn {
  height: 28px !important;
  min-width: 36px !important;
}

/* Duration column - right alignment and color coding */
.duration-text {
  font-family: 'Courier New', monospace;
  font-weight: 500;
  font-size: 0.85rem;
}

.timing-stacked {
  display: inline-grid;
  grid-template-columns: auto auto;
  gap: 2px 6px;
  line-height: 1.3;
}

.timing-cell {
  display: inline-flex;
  min-width: 58px;
  font-family: 'JetBrains Mono', 'Fira Code', 'SF Mono', Consolas, 'Courier New', monospace;
  font-size: 0.75rem;
  font-weight: 500;
  font-variant-numeric: tabular-nums;
}

.timing-num {
  flex: 1;
  text-align: right;
  letter-spacing: -0.02em;
}

.timing-sym {
  width: 12px;
  text-align: center;
  flex-shrink: 0;
  opacity: 0.85;
}

.timing-muted {
  color: rgba(var(--v-theme-on-surface), 0.6);
}

.duration-success {
  color: rgb(var(--v-theme-success));
}

.duration-warning {
  color: rgb(var(--v-theme-warning));
}

.duration-error {
  color: rgb(var(--v-theme-error));
}

/* Clickable ID style */
.clickable-id {
  cursor: pointer;
  transition: all 0.15s ease;
}

.clickable-id:hover {
  color: rgb(var(--v-theme-primary));
  text-decoration: underline;
}

/* Alias tooltip labels */
.alias-label,
.id-label {
  color: rgba(255, 255, 255, 0.7);
  margin-right: 4px;
}

.alias-tooltip-row {
  margin-bottom: 4px;
}

/* User ID display in dialog */
.user-id-display {
  background: rgba(var(--v-theme-on-surface), 0.05);
  padding: 8px 12px;
  border-radius: 4px;
  word-break: break-all;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.1);
}

/* Alias list in settings */
.alias-list {
  max-height: 200px;
  overflow-y: auto;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.1);
  border-radius: 4px;
}

.alias-item {
  padding: 8px 12px;
  border-bottom: 1px solid rgba(var(--v-theme-on-surface), 0.1);
}

.alias-item:last-child {
  border-bottom: none;
}

.alias-name {
  min-width: 80px;
  color: rgb(var(--v-theme-primary));
}

.alias-userid {
  font-size: 0.8rem;
  color: rgba(var(--v-theme-on-surface), 0.7);
}

/* Column visibility grid */
.column-visibility-grid {
  display: grid;
  grid-template-columns: repeat(2, 1fr);
  gap: 0;
}

.column-visibility-checkbox {
  margin: 0;
}

.column-visibility-checkbox :deep(.v-label) {
  font-size: 0.875rem;
}

/* =========================================
   Stacked Column Styles
   ========================================= */

/* Stacked column cells */
.stacked-cell {
  display: flex;
  flex-direction: column;
  gap: 1px;
  line-height: 1.3;
  padding: 2px 0;
}

.stacked-duration-cell {
  align-items: flex-end;
}

.stacked-duration-value {
  display: inline-flex;
  align-items: center;
  justify-content: flex-end;
  min-width: 10ch;
  line-height: 1.2;
}

.duration-muted {
  opacity: 0.7;
}

.stacked-secondary {
  font-size: 0.7rem;
  opacity: 0.7;
  line-height: 1.2;
  max-width: 180px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* Stacked tooltip */
.stacked-tooltip {
  font-size: 0.85rem;
  line-height: 1.5;
}

.stacked-tooltip div {
  margin-bottom: 2px;
}

.stacked-tooltip strong {
  color: rgba(255, 255, 255, 0.7);
  margin-right: 4px;
}

/* Settings stacking rows */
.stacking-options {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.stacking-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: 4px 8px;
  border-radius: 6px;
  transition: background-color 200ms;
}

.stacking-row:hover {
  background-color: rgba(var(--v-theme-on-surface), 0.04);
}

.stacking-label {
  font-weight: 500;
  min-width: 140px;
}

.stacking-toggle {
  height: 28px;
}

.stacking-toggle .v-btn {
  font-size: 0.7rem !important;
  padding: 0 8px !important;
}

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

/* Updated card flash animation */
.mobile-log-card.card-flash {
  animation: card-flash 2s ease-out;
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

.mobile-card-header {
  background-color: rgba(var(--v-theme-primary), 0.05);
}

.mobile-card-section {
  font-size: 0.875rem;
}

.mobile-pagination {
  border-top: 1px solid rgba(var(--v-theme-on-surface), 0.12);
}

/* Mobile Summary Cards */
.mobile-summary-list {
  max-height: 400px;
  overflow-y: auto;
}

.mobile-summary-card {
  border: 2px solid rgb(var(--v-theme-on-surface));
  box-shadow: 2px 2px 0 0 rgb(var(--v-theme-on-surface));
  border-radius: 0 !important;
  transition: all 0.2s ease;
}

.v-theme--dark .mobile-summary-card {
  border-color: rgba(255, 255, 255, 0.7);
  box-shadow: 2px 2px 0 0 rgba(255, 255, 255, 0.7);
}

.mobile-summary-card.clickable-id {
  cursor: pointer;
}

.mobile-summary-card.clickable-id:active {
  transform: translate(1px, 1px);
  box-shadow: 1px 1px 0 0 rgb(var(--v-theme-on-surface));
}

.mobile-summary-total {
  border: 2px solid rgb(var(--v-theme-primary));
  box-shadow: 3px 3px 0 0 rgb(var(--v-theme-primary));
  border-radius: 0 !important;
}

.v-theme--dark .mobile-summary-total {
  border-color: rgb(var(--v-theme-primary));
  box-shadow: 3px 3px 0 0 rgb(var(--v-theme-primary));
}

/* Mobile chip - better touch targets */
.mobile-chip {
  min-height: 28px;
  padding: 0 12px;
}

/* Hide table on mobile - ensure data table is hidden */
@media (max-width: 960px) {
  .log-table-card .v-data-table {
    display: none;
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

.channel-filter-tooltip-wrapper {
  display: inline-flex;
  align-items: center;
  flex: 0 0 auto;
}

.channel-filter-btn {
  width: 24px !important;
  height: 24px !important;
  margin-left: 2px;
}

.channel-filter-menu {
  width: min(320px, calc(100vw - 32px));
  padding: 8px;
  background: rgb(var(--v-theme-surface));
  border: 1px solid rgba(var(--v-theme-on-surface), 0.16);
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.18);
}

.channel-filter-select {
  width: 100%;
}
</style>

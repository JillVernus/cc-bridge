<template>
  <div class="request-log-container">
    <div v-if="canManageLogAdminSettings" class="d-flex justify-end mb-2">
      <v-btn-toggle v-model="selectedAdminScope" mandatory density="compact" variant="outlined" divided>
        <v-btn value="all" size="small">{{ t('auth.scopeAll') }}</v-btn>
        <v-btn value="admin" size="small">{{ t('auth.scopeAdmin') }}</v-btn>
      </v-btn-toggle>
    </div>

    <LogTopPanels :period="period">
      <LogSummary
        :stats="stats"
        :changed-groups="updatedGroups"
        :names="names"
        :is-admin="canManageLogAdminSettings"
        :is-mobile="isMobile"
        @edit-alias="openAliasDialog"
      />
    </LogTopPanels>

    <LogSettingsDialog
      v-model="showSettings"
      :is-admin="canManageLogAdminSettings"
      :columns="columns"
      :polling-interval="pollingInterval"
      :aliases="aliases"
      @update:polling-interval="setPollingInterval"
      @edit-alias="openAliasDialog"
      @logs-removed="refreshLogs"
    />
    <LogAliasDialog v-if="canManageLogAdminSettings" ref="aliasDialog" :aliases="aliases" />

    <SubscriptionUsage
      v-if="showSubscriptionUsage"
      ref="subscriptionUsage"
      :accounts="quotaAccounts"
      :hiding="hidingQuotaAccounts"
      :connected="isLive"
      @hide="hideQuotaAccount"
    />

    <LogActionBar
      :stream-enabled="streamEnabled"
      :stream-state="streamState"
      :polling-enabled="pollingEnabled"
      :total="total"
      @toggle-stream="toggleStream"
      @toggle-polling="togglePolling"
      @open-settings="showSettings = true"
    >
      <template v-if="canManageLogAdminSettings">
        <CheckedSessionChips />
        <ConcurrencyChips />
      </template>
    </LogActionBar>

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
                {{ getLogDisplayModel(item) || t('common.unknown') }}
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
        :headers="columns.headers"
        :items="logs"
        :loading="loading"
        :items-per-page="pageSize"
        density="compact"
        class="log-table resizable-table"
        :row-props="getRowProps"
      >
        <!-- Custom headers with resize handles - using headers slot for proper dynamic binding -->
        <template v-slot:headers="{ columns: headerCells }">
          <tr>
            <th
              v-for="column in headerCells"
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
                  <span>{{ column.title }}</span>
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
                              :model-value="selectedChannelFilter"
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
                <span v-else>{{ column.title }}</span>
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
          <v-tooltip v-else-if="columns.isStacked('providerName')" location="top" max-width="400">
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
          <v-tooltip v-if="columns.isStacked('clientId')" location="top" max-width="600">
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
                  ><span class="token-num">{{ formatNumber(item.inputTokens, 2) }}</span
                  ><span class="token-sym">↑</span></span
                >
                <span class="token-cell output-color"
                  ><span class="token-num">{{ formatNumber(item.outputTokens, 2) }}</span
                  ><span class="token-sym">↓</span></span
                >
                <span class="token-cell cache-create-color cache-cell"
                  ><span class="token-num">{{ formatNumber(item.cacheCreationInputTokens, 2) }}</span
                  ><span class="token-sym">+</span></span
                >
                <span class="token-cell cache-hit-color cache-cell"
                  ><span class="token-num">{{ formatNumber(item.cacheReadInputTokens, 2) }}</span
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
import { ref, computed, reactive, onMounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useDisplay } from 'vuetify'
import {
  api,
  type RequestLog,
  type PortalDataScope
} from '../services/api'
import { useLogColumns } from '../composables/useLogColumns'
import { useLogDateRange } from '../composables/useLogDateRange'
import { useRequestLogs } from '../composables/useRequestLogs'
import { useSubscriptionQuota } from '../composables/useSubscriptionQuota'
import { useUserAliases } from '../composables/useUserAliases'
import RequestDebugModal from './RequestDebugModal.vue'
import CheckedSessionChips from './CheckedSessionChips.vue'
import ConcurrencyChips from './requestLog/ConcurrencyChips.vue'
import LogActionBar from './requestLog/LogActionBar.vue'
import LogAliasDialog from './requestLog/LogAliasDialog.vue'
import LogSettingsDialog from './requestLog/LogSettingsDialog.vue'
import LogSummary from './requestLog/LogSummary.vue'
import LogTopPanels from './requestLog/LogTopPanels.vue'
import SubscriptionUsage from './requestLog/SubscriptionUsage.vue'
import {
  calculateRequestLogStreamingDurationMs,
  calculateRequestLogTps,
  formatRequestLogDurationCompact,
  formatRequestLogTps
} from '../utils/requestLogTps'
import { sessionCheckKind } from '../utils/checkedSessions'
import { stripModelEffortSuffix } from '../utils/requestLogModel'
import {
  forwardProxyConfig,
  getForwardProxyDomainAlias,
  displaySubscriptionAccount
} from '../composables/useSubscriptionAccounts'
import { canShowSubscriptionUsage } from '../utils/subscriptionAccounts'
import { isForwardProxyLogItem, resolveRequestLogChannelDisplayName } from '../utils/channelDisplay'
import { formatNumber } from '../utils/format'
import type { LogNames } from '../utils/requestLogDisplay'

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

const emit = defineEmits<{
  (e: 'dateRangeChange', payload: { from: string; to: string }): void
  (e: 'pollingEnabledChange', enabled: boolean): void
  (e: 'update:adminScope', scope: PortalDataScope): void
}>()

const selectedAdminScope = computed({
  get: () => props.adminScope || 'all',
  set: (scope: PortalDataScope) => emit('update:adminScope', scope)
})

const logScope = computed(() => (canManageLogAdminSettings.value ? selectedAdminScope.value : undefined))

const period = reactive(useLogDateRange())
const dateRange = computed(() => period.range)

const {
  accounts: quotaAccounts,
  hiding: hidingQuotaAccounts,
  hideFailed: hideQuotaError,
  receive: receiveSubscriptionQuota,
  refresh: refreshSubscriptionQuota,
  hide: hideQuotaAccount
} = useSubscriptionQuota(canManageLogAdminSettings)
const subscriptionUsage = ref<InstanceType<typeof SubscriptionUsage> | null>(null)

const {
  logs,
  stats,
  loading,
  total,
  offset,
  pageSize,
  hasMore,
  newIds,
  updatedIds,
  updatedGroups,
  channelFilter: selectedChannelFilter,
  channels,
  refresh: refreshLogs,
  openFirstPage,
  previousPage: prevPage,
  nextPage,
  filterByChannel,
  streamEnabled,
  streamState,
  isLive,
  pollingEnabled,
  pollingInterval,
  toggleStream,
  togglePolling,
  setPollingInterval
} = useRequestLogs({
  scope: logScope,
  range: dateRange,
  refreshQuota: refreshSubscriptionQuota,
  onSubscriptionQuota: receiveSubscriptionQuota,
  onLogEvent: (kind, payload) => subscriptionUsage.value?.observe(kind, payload),
  beforeRowInsert: () => trackRowShift()
})

const aliases = reactive(useUserAliases(canManageLogAdminSettings))
const aliasDialog = ref<InstanceType<typeof LogAliasDialog> | null>(null)
const openAliasDialog = (userId: string) => aliasDialog.value?.open(userId)
const getUserAlias = (userId: string) => aliases.names[userId]

// Debug modal state
const showDebugModal = ref(false)
const selectedRequestId = ref<string | null>(null)
const selectedLogItem = ref<RequestLog | null>(null)

// The master key has no entry of its own.
const apiKeyNames = ref<Record<string, string>>({ 0: 'master' })
const names = computed<LogNames>(() => ({ clients: aliases.names, apiKeys: apiKeyNames.value }))

// Channel filter state
const channelFilterMenuOpen = ref(false)
const channelFilterOptions = computed(() => [
  { label: t('requestLog.allChannels'), value: null },
  ...channels.value.map(channel => ({
    label: getForwardProxyDomainAlias(channel) || displaySubscriptionAccount(channel),
    value: channel
  }))
])
const onChannelFilterChange = (channel: string | null) => {
  channelFilterMenuOpen.value = false
  filterByChannel(channel)
}

const showSettings = ref(false)

// Load API keys for displaying names
const loadAPIKeys = async () => {
  try {
    const { keys } = await api.getAPIKeys()
    for (const { id, name } of keys ?? []) apiKeyNames.value[id] = name
  } catch (e) {
    console.error('Failed to load API keys:', e)
  }
}
const getAPIKeyName = (id: number) => apiKeyNames.value[id]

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

const columns = reactive(useLogColumns({ showChannel: canManageLogAdminSettings, viewportWidth }))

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

const showSubscriptionUsage = computed(() =>
  canShowSubscriptionUsage(forwardProxyConfig.value, canManageLogAdminSettings.value, quotaAccounts.value.length)
)

// The parent follows the shown period and the polling, for example for its charts.
onMounted(() => emit('dateRangeChange', dateRange.value))
watch(dateRange, (range, _previous, onCleanup) => {
  const timer = setTimeout(() => {
    emit('dateRangeChange', range)
    openFirstPage()
  }, 100)
  onCleanup(() => clearTimeout(timer))
})
watch(pollingEnabled, enabled => emit('pollingEnabledChange', enabled), { immediate: true })

const formatTime = (time: string) => {
  const d = new Date(time)
  return d.toLocaleString('en', {
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    hourCycle: 'h23'
  })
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

const getStreamingDurationClass = (item: RequestLog) => {
  const streamingDurationMs = calculateRequestLogStreamingDurationMs(item)
  if (streamingDurationMs === null) return 'timing-muted'
  return 'duration-' + getDurationColor(streamingDurationMs)
}

const getTimingTpsClass = (item: RequestLog) => {
  return calculateRequestLogTps(item) === null ? 'timing-muted' : ''
}

// Format price with 6 decimal places for detailed view
const formatPriceDetailed = (price: number) => {
  if (!price || price === 0) return '$0.000000'
  return '$' + price.toFixed(6)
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

const formatId = (value?: string) => {
  if (!value) return '—'
  const trimmed = value.trim()
  if (trimmed.length <= 8) return trimmed
  return `${trimmed.slice(0, 4)}...${trimmed.slice(-4)}`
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

const getDurationColor = (ms: number) => {
  if (ms <= 5000) return 'success'
  if (ms <= 15000) return 'warning'
  return 'error'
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

const logTableRef = ref<{ $el?: HTMLElement } | null>(null)

// Existing rows glide down when a new one is added: they are first moved back to where they were, then released.
const getLogRowEls = (): HTMLElement[] => {
  const root = logTableRef.value?.$el
  if (!root) return []
  return Array.from(root.querySelectorAll<HTMLElement>('tbody > tr.v-data-table__tr'))
}

const ROW_SHIFT_MS = 300
const trackRowShift = () => {
  // Rows render in the same order as the logs.
  const oldTops = new Map(getLogRowEls().map((el, i) => [logs.value[i]?.id, el.getBoundingClientRect().top]))
  return () => {
    getLogRowEls().forEach((el, i) => {
      const oldTop = oldTops.get(logs.value[i]?.id)
      if (oldTop === undefined) return // the new row, which has an animation of its own
      const delta = oldTop - el.getBoundingClientRect().top
      if (!delta) return
      el.style.transition = 'none'
      el.style.transform = `translateY(${delta}px)`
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

onMounted(loadAPIKeys)
</script>

<style scoped src="./requestLog/shared.css"></style>

<style scoped>
.request-log-container {
  padding: 0;
}

/* Mobile: stack panels vertically */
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

/* =========================================
   Mobile Responsive Styles (≤600px)
   ========================================= */
@media (max-width: 600px) {
  /* Log table - horizontal scroll */
  .log-table-card {
    overflow-x: auto;
  }

  .log-table {
    min-width: 800px;
  }
}

/* Duration column - right alignment and color coding */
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

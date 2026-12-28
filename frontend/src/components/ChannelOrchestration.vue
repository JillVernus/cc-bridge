<template>
  <v-card elevation="2" rounded="lg" class="channel-orchestration">
    <v-card-title class="d-flex align-center justify-space-between py-3 px-0">
      <div class="d-flex align-center">
        <v-icon class="mr-2" color="primary">mdi-swap-vertical-bold</v-icon>
        <span class="text-h6">{{ t('orchestration.title') }}</span>
        <v-chip v-if="isMultiChannelMode" size="small" color="success" variant="tonal" class="ml-3">
          {{ t('orchestration.multiChannelMode') }}
        </v-chip>
        <v-chip v-else size="small" color="warning" variant="tonal" class="ml-3">
          {{ t('orchestration.singleChannelMode') }}
        </v-chip>
      </div>
      <div class="d-flex align-center ga-2">
        <v-progress-circular v-if="isLoadingMetrics" indeterminate size="16" width="2" color="primary" />
      </div>
    </v-card-title>

    <v-divider />

    <!-- Channels being routed around after a substituted model. Hidden entirely when
         nothing is cooling, so it only appears when it has something to say. -->
    <v-alert
      v-if="modelCooldowns.length > 0"
      type="warning"
      variant="tonal"
      density="compact"
      rounded="lg"
      class="mt-3"
    >
      <div class="d-flex align-center justify-space-between flex-wrap ga-2 mb-2">
        <span class="text-body-2 font-weight-medium">{{ t('orchestration.modelCooldownTitle') }}</span>
        <v-btn size="x-small" variant="text" :loading="isClearingCooldown" @click="clearModelCooldown()">
          {{ t('orchestration.modelCooldownClearAll') }}
        </v-btn>
      </div>
      <div class="text-caption text-medium-emphasis mb-2">{{ t('orchestration.modelCooldownHint') }}</div>
      <div v-for="entry in modelCooldowns" :key="`${entry.channelId}:${entry.model}`" class="cooldown-row">
        <span class="cooldown-channel text-body-2">{{ cooldownChannelName(entry.channelId) }}</span>
        <span class="cooldown-model text-caption">{{ entry.model }}</span>
        <span class="cooldown-remaining text-caption text-medium-emphasis">
          {{ t('orchestration.modelCooldownRemaining', { time: formatCooldownRemaining(entry.remainingSeconds) }) }}
        </span>
        <v-btn
          size="x-small"
          variant="text"
          :disabled="isClearingCooldown"
          @click="clearModelCooldown(entry.channelId, entry.model)"
        >
          {{ t('orchestration.modelCooldownResume') }}
        </v-btn>
      </div>
    </v-alert>

    <div class="pt-3 pb-2">
      <div class="d-flex align-center justify-space-between mb-2">
        <div class="text-subtitle-2 text-medium-emphasis d-flex align-center">
          <v-icon size="small" class="mr-1" color="success">mdi-play-circle</v-icon>
          {{ t('orchestration.failoverSequence') }}
          <v-chip size="x-small" class="ml-2">{{ activeChannels.length }}</v-chip>
        </div>
        <div class="d-flex align-center ga-2">
          <span class="text-caption text-medium-emphasis">{{ t('orchestration.dragToReorder') }}</span>
          <v-progress-circular v-if="isSavingOrder" indeterminate size="16" width="2" color="primary" />
        </div>
      </div>

      <draggable
        v-model="activeChannels"
        :item-key="getChannelItemKey"
        handle=".drag-handle"
        ghost-class="ghost"
        @change="saveOrder"
        class="channel-list"
      >
        <template #item="{ element, index }">
          <div class="channel-item-wrapper">
            <div
              class="channel-row"
              :class="{ 'is-suspended': element.status === 'suspended', 'has-quota-column': true }"
            >
              <div class="drag-handle">
                <v-icon size="small" color="grey">mdi-drag-vertical</v-icon>
              </div>

              <div class="priority-number">
                <span class="text-caption font-weight-bold">{{ index + 1 }}</span>
              </div>

              <ChannelStatusBadge :status="element.status || 'active'" :metrics="getChannelMetrics(element)" />

              <div class="channel-name">
                <span class="font-weight-medium">{{ element.name }}</span>
                <v-btn
                  :href="getWebsiteUrl(element)"
                  target="_blank"
                  rel="noopener"
                  icon
                  size="x-small"
                  variant="text"
                  color="primary"
                  class="ml-1"
                  :title="t('orchestration.openWebsite')"
                >
                  <v-icon size="14">mdi-open-in-new</v-icon>
                </v-btn>
                <v-icon
                  v-if="
                    element.serviceType === 'claude' ||
                    (element.serviceType === 'composite' && channelType === 'messages')
                  "
                  size="14"
                  icon="custom:claude"
                  class="ml-2"
                />
                <v-icon v-else-if="element.serviceType === 'gemini'" size="14" icon="custom:gemini" class="ml-2" />
                <v-icon v-else size="14" icon="custom:codex" class="ml-2" />
                <span class="text-caption text-medium-emphasis ml-1">{{ element.serviceType }}</span>
                <span v-if="element.description" class="text-caption text-disabled ml-3">{{
                  element.description
                }}</span>
              </div>

              <div class="channel-metrics">
                <div class="recent-calls-display">
                  <div class="recent-calls-blocks">
                    <template
                      v-for="(call, callIndex) in getRecentCalls(element)"
                      :key="`${element.index}-${callIndex}`"
                    >
                      <v-tooltip location="top" :open-delay="120">
                        <template #activator="{ props: tooltipProps }">
                          <span
                            v-bind="tooltipProps"
                            class="recent-call-block"
                            :class="{
                              'is-success': call.state === 'success',
                              'is-failure': call.state === 'failure',
                              'is-unused': call.state === 'unused'
                            }"
                          />
                        </template>
                        <div class="text-caption recent-call-tooltip">
                          <div
                            v-for="(line, lineIndex) in getRecentCallTooltipLines(
                              call,
                              element.serviceType === 'composite'
                            )"
                            :key="`${element.index}-${callIndex}-${lineIndex}`"
                          >
                            {{ line }}
                          </div>
                        </div>
                      </v-tooltip>
                    </template>
                  </div>
                  <span class="recent-calls-rate">{{ getRecentSuccessRate(element) }}</span>
                </div>
              </div>

              <!-- Inline Quota Bar (usage quota or OAuth quota) -->
              <div class="channel-quota">
                <!-- User-configured usage quota (requests/credit) -->
                <template v-if="hasUsageQuota(element)">
                  <v-menu location="top" :close-on-content-click="false">
                    <template #activator="{ props: menuProps }">
                      <v-tooltip location="top" :open-delay="300">
                        <template #activator="{ props: tooltipProps }">
                          <div v-bind="{ ...menuProps, ...tooltipProps }" class="quota-bar-container">
                            <template v-if="usageQuotaOf(element)">
                              <div class="quota-bar-wrapper">
                                <div
                                  class="quota-bar"
                                  :style="{
                                    width: `${usageQuotaOf(element)!.remainingPercent}%`,
                                    backgroundColor: getUsageQuotaBarColor(
                                      usageQuotaOf(element)!.remainingPercent
                                    )
                                  }"
                                />
                              </div>
                              <span class="quota-text"
                                >{{ usageQuotaOf(element)!.remainingPercent.toFixed(0) }}%</span
                              >
                            </template>
                            <span v-else class="text-caption text-medium-emphasis">--</span>
                          </div>
                        </template>
                        <!-- Hover tooltip (no reset button) -->
                        <div class="quota-tooltip">
                          <template v-if="usageQuotaOf(element)">
                            <div class="text-caption font-weight-bold mb-1">
                              {{ element.quotaType === 'credit' ? t('quota.creditQuota') : t('quota.requestQuota') }}
                            </div>
                            <div class="quota-tooltip-row">
                              <span>{{ t('quota.used') }}:</span>
                              <span>{{
                                formatQuotaValue(usageQuotaOf(element)!.used, element.quotaType || '')
                              }}</span>
                            </div>
                            <div class="quota-tooltip-row">
                              <span>{{ t('quota.remaining') }}:</span>
                              <span
                                >{{
                                  formatQuotaValue(usageQuotaOf(element)!.remaining, element.quotaType || '')
                                }}
                                ({{ usageQuotaOf(element)!.remainingPercent.toFixed(0) }}%)</span
                              >
                            </div>
                            <div class="quota-tooltip-row">
                              <span>{{ t('quota.limit') }}:</span>
                              <span>{{
                                formatQuotaValue(usageQuotaOf(element)!.limit, element.quotaType || '')
                              }}</span>
                            </div>
                            <div
                              v-if="usageQuotaOf(element)!.nextResetAt"
                              class="text-caption text-medium-emphasis mt-1"
                            >
                              {{ t('quota.nextReset') }}:
                              {{ new Date(usageQuotaOf(element)!.nextResetAt!).toLocaleString() }}
                            </div>
                            <div
                              v-if="element.quotaModels && element.quotaModels.length > 0"
                              class="text-caption text-medium-emphasis mt-1"
                            >
                              {{ t('quota.quotaModelsApplied') }}: {{ element.quotaModels.join(', ') }}
                            </div>
                          </template>
                        </div>
                      </v-tooltip>
                    </template>
                    <!-- Click menu (with reset button) -->
                    <v-card min-width="200" class="pa-3">
                      <template v-if="usageQuotaOf(element)">
                        <div class="text-caption font-weight-bold mb-1">
                          {{ element.quotaType === 'credit' ? t('quota.creditQuota') : t('quota.requestQuota') }}
                        </div>
                        <div class="quota-tooltip-row">
                          <span>{{ t('quota.used') }}:</span>
                          <span>{{
                            formatQuotaValue(usageQuotaOf(element)!.used, element.quotaType || '')
                          }}</span>
                        </div>
                        <div class="quota-tooltip-row">
                          <span>{{ t('quota.remaining') }}:</span>
                          <span
                            >{{
                              formatQuotaValue(usageQuotaOf(element)!.remaining, element.quotaType || '')
                            }}
                            ({{ usageQuotaOf(element)!.remainingPercent.toFixed(0) }}%)</span
                          >
                        </div>
                        <div class="quota-tooltip-row">
                          <span>{{ t('quota.limit') }}:</span>
                          <span>{{
                            formatQuotaValue(usageQuotaOf(element)!.limit, element.quotaType || '')
                          }}</span>
                        </div>
                        <div
                          v-if="usageQuotaOf(element)!.nextResetAt"
                          class="text-caption text-medium-emphasis mt-1"
                        >
                          {{ t('quota.nextReset') }}:
                          {{ new Date(usageQuotaOf(element)!.nextResetAt!).toLocaleString() }}
                        </div>
                        <div
                          v-if="element.quotaModels && element.quotaModels.length > 0"
                          class="text-caption text-medium-emphasis mt-1"
                        >
                          {{ t('quota.quotaModelsApplied') }}: {{ element.quotaModels.join(', ') }}
                        </div>
                        <v-btn
                          size="x-small"
                          variant="tonal"
                          color="warning"
                          class="mt-2"
                          @click="resetUsageQuota(element)"
                        >
                          <v-icon start size="small">mdi-refresh</v-icon>
                          {{ t('quota.manualReset') }}
                        </v-btn>
                        <!-- Activate/Suspend button -->
                        <v-btn
                          v-if="element.status === 'suspended'"
                          size="x-small"
                          variant="tonal"
                          color="success"
                          class="mt-2 ml-2"
                          @click="resume(element)"
                        >
                          <v-icon start size="small">mdi-play-circle</v-icon>
                          {{ t('quota.activate') }}
                        </v-btn>
                        <v-btn
                          v-else
                          size="x-small"
                          variant="tonal"
                          color="warning"
                          class="mt-2 ml-2"
                          @click="setStatus(element, 'suspended')"
                        >
                          <v-icon start size="small">mdi-pause-circle</v-icon>
                          {{ t('quota.suspend') }}
                        </v-btn>
                      </template>
                      <template v-else>
                        <div class="text-caption">{{ t('quota.noData') }}</div>
                      </template>
                    </v-card>
                  </v-menu>
                </template>
                <!-- OAuth quota for openai-oauth channels in responses tab -->
                <template v-else-if="element.serviceType === 'openai-oauth' && channelType === 'responses'">
                  <div class="oauth-quota-control">
                    <v-tooltip location="top" :open-delay="200">
                      <template #activator="{ props: tooltipProps }">
                        <div v-bind="tooltipProps" class="oauth-quota-dual-bar" @click="openOAuthStatus(element)">
                          <template v-if="accountQuotaOf(element)">
                            <!-- 5h quota bar -->
                            <div class="oauth-quota-row">
                              <span class="oauth-quota-label">5h</span>
                              <div class="quota-bar-wrapper">
                                <div
                                  class="quota-bar"
                                  :style="{
                                    width: `${getOAuthWindowRemainingPercent(element, 'primary')}%`,
                                    backgroundColor: getQuotaBarColor(getOAuthWindowUsedPercent(element, 'primary'))
                                  }"
                                />
                              </div>
                              <span class="quota-text">{{
                                formatPercent(getOAuthWindowRemainingPercent(element, 'primary'))
                              }}</span>
                            </div>
                            <!-- 7d quota bar -->
                            <div class="oauth-quota-row">
                              <span class="oauth-quota-label">7d</span>
                              <div class="quota-bar-wrapper">
                                <div
                                  class="quota-bar"
                                  :style="{
                                    width: `${getOAuthWindowRemainingPercent(element, 'secondary')}%`,
                                    backgroundColor: getQuotaBarColor(getOAuthWindowUsedPercent(element, 'secondary'))
                                  }"
                                />
                              </div>
                              <span class="quota-text">{{
                                formatPercent(getOAuthWindowRemainingPercent(element, 'secondary'))
                              }}</span>
                            </div>
                          </template>
                          <span v-else class="text-caption text-medium-emphasis">--</span>
                        </div>
                      </template>
                      <div class="quota-tooltip">
                        <template v-if="accountQuotaOf(element)">
                          <div class="text-caption font-weight-bold mb-1">{{ t('oauth.usageQuota') }}</div>
                          <div class="quota-tooltip-row">
                            <span>{{ t('oauth.primaryWindow') }}:</span>
                            <span
                              >{{ formatPercent(getOAuthWindowRemainingPercent(element, 'primary')) }}
                              {{ t('orchestration.quotaRemaining') }}</span
                            >
                          </div>
                          <div class="quota-tooltip-row">
                            <span>{{ t('oauth.secondaryWindow') }}:</span>
                            <span
                              >{{ formatPercent(getOAuthWindowRemainingPercent(element, 'secondary')) }}
                              {{ t('orchestration.quotaRemaining') }}</span
                            >
                          </div>
                          <template v-if="getDetailedOAuthLimits(element).length > 0">
                            <v-divider class="my-1" />
                            <div
                              v-for="limit in getDetailedOAuthLimits(element)"
                              :key="limit.limit_id"
                              class="oauth-detailed-tooltip"
                            >
                              <div class="text-caption font-weight-medium">{{ getOAuthLimitDisplayName(limit) }}</div>
                              <div class="quota-tooltip-row">
                                <span>{{ t('oauth.primaryWindow') }}:</span>
                                <span
                                  >{{ formatPercent(getOAuthLimitRemainingPercent(limit, 'primary')) }}
                                  {{ t('orchestration.quotaRemaining') }}</span
                                >
                              </div>
                              <div class="quota-tooltip-row">
                                <span>{{ t('oauth.secondaryWindow') }}:</span>
                                <span
                                  >{{ formatPercent(getOAuthLimitRemainingPercent(limit, 'secondary')) }}
                                  {{ t('orchestration.quotaRemaining') }}</span
                                >
                              </div>
                            </div>
                          </template>
                          <template v-if="getOAuthResetCredits(element)">
                            <v-divider class="my-1" />
                            <div class="quota-tooltip-row">
                              <span>{{ t('oauth.resetCredits') }}:</span>
                              <span>{{ formatOAuthResetCreditCount(element) }}</span>
                            </div>
                            <template v-if="getOAuthResetCreditItems(element).length > 0">
                              <div
                                v-for="(credit, creditIndex) in getOAuthResetCreditItems(element)"
                                :key="credit.id || `${creditIndex}-${credit.expires_at || credit.granted_at || ''}`"
                                class="quota-tooltip-row"
                              >
                                <span>#{{ creditIndex + 1 }} {{ t('oauth.expiresAt') }}:</span>
                                <span>{{ formatDateTime(credit.expires_at) }}</span>
                              </div>
                            </template>
                            <template v-else>
                              <div v-if="getOAuthResetCreditCreatedAt(element)" class="quota-tooltip-row">
                                <span>{{ t('oauth.createdAt') }}:</span>
                                <span>{{ formatDateTime(getOAuthResetCreditCreatedAt(element)) }}</span>
                              </div>
                              <div v-if="getOAuthResetCreditExpiresAt(element)" class="quota-tooltip-row">
                                <span>{{ t('oauth.expiresAt') }}:</span>
                                <span>{{ formatDateTime(getOAuthResetCreditExpiresAt(element)) }}</span>
                              </div>
                            </template>
                          </template>
                          <div class="text-caption text-medium-emphasis mt-1">
                            {{ t('orchestration.clickForDetails') }}
                          </div>
                        </template>
                        <template v-else>
                          <div class="text-caption">{{ t('oauth.noQuotaData') }}</div>
                        </template>
                      </div>
                    </v-tooltip>
                    <v-tooltip location="top" :open-delay="200">
                      <template #activator="{ props: refreshTooltipProps }">
                        <v-btn
                          v-bind="refreshTooltipProps"
                          icon
                          size="x-small"
                          variant="text"
                          color="primary"
                          class="oauth-quota-refresh-btn"
                          :loading="isOAuthQuotaRefreshing(element)"
                          :disabled="isOAuthQuotaRefreshing(element)"
                          @click.stop="refreshOAuthQuota(element)"
                        >
                          <v-icon size="14">mdi-refresh</v-icon>
                        </v-btn>
                      </template>
                      <span>{{ t('oauth.refreshQuota') }}</span>
                    </v-tooltip>
                    <v-tooltip location="top" :open-delay="200">
                      <template #activator="{ props: resetTooltipProps }">
                        <v-btn
                          v-bind="resetTooltipProps"
                          icon
                          size="x-small"
                          variant="text"
                          color="warning"
                          class="oauth-quota-refresh-btn"
                          :loading="isOAuthQuotaResetting(element)"
                          :disabled="!canResetOAuthQuotaCredit(element) || isOAuthQuotaResetting(element)"
                          @click.stop="openResetCreditConfirm(element)"
                        >
                          <v-icon size="14">mdi-backup-restore</v-icon>
                        </v-btn>
                      </template>
                      <span>{{ t('oauth.resetNow') }}</span>
                    </v-tooltip>
                  </div>
                </template>
                <!-- No quota configured -->
                <span v-else class="text-caption text-medium-emphasis">--</span>
              </div>

              <div class="channel-keys">
                <v-chip size="x-small" variant="outlined" class="keys-chip" @click="$emit('edit', element)">
                  <v-icon start size="x-small">mdi-key</v-icon>
                  {{ element.apiKeyCount ?? element.apiKeys?.length ?? 0 }}
                </v-chip>
              </div>

              <div class="channel-actions">
                <v-btn
                  icon
                  size="small"
                  variant="text"
                  :color="expandedChartChannelId === element.index ? 'primary' : 'default'"
                  @click="toggleChannelChart(element.index)"
                  :title="t('chart.view.traffic')"
                  class="chart-toggle-btn"
                >
                  <v-icon size="18">{{
                    expandedChartChannelId === element.index ? 'mdi-chart-line' : 'mdi-chart-line-variant'
                  }}</v-icon>
                </v-btn>

                <div class="inline-actions">
                  <v-btn
                    icon
                    size="small"
                    variant="text"
                    color="primary"
                    @click="$emit('edit', element)"
                    :title="t('common.edit')"
                  >
                    <v-icon size="18">mdi-pencil</v-icon>
                  </v-btn>

                  <v-btn
                    v-if="element.status === 'suspended'"
                    icon
                    size="small"
                    variant="text"
                    color="success"
                    @click="resume(element)"
                    :title="t('orchestration.resume')"
                  >
                    <v-icon size="18">mdi-play-circle</v-icon>
                  </v-btn>
                  <v-btn
                    v-else
                    icon
                    size="small"
                    variant="text"
                    color="warning"
                    @click="setStatus(element, 'suspended')"
                    :title="t('orchestration.pause')"
                  >
                    <v-icon size="18">mdi-pause-circle</v-icon>
                  </v-btn>

                  <v-btn
                    icon
                    size="small"
                    variant="text"
                    color="error"
                    @click="setStatus(element, 'disabled')"
                    :title="t('orchestration.moveToPool')"
                  >
                    <v-icon size="18">mdi-stop-circle</v-icon>
                  </v-btn>
                </div>

                <v-menu>
                  <template #activator="{ props }">
                    <v-btn icon size="small" variant="text" v-bind="props">
                      <v-icon size="18">mdi-dots-vertical</v-icon>
                    </v-btn>
                  </template>
                  <v-list density="compact">
                    <v-list-item class="menu-item-narrow" @click="$emit('edit', element)">
                      <template #prepend>
                        <v-icon size="small">mdi-pencil</v-icon>
                      </template>
                      <v-list-item-title>{{ t('common.edit') }}</v-list-item-title>
                    </v-list-item>
                    <!-- OAuth Status (only for openai-oauth channels in responses mode) -->
                    <v-list-item
                      v-if="element.serviceType === 'openai-oauth' && channelType === 'responses'"
                      @click="openOAuthStatus(element)"
                    >
                      <template #prepend>
                        <v-icon size="small" color="info">mdi-shield-account</v-icon>
                      </template>
                      <v-list-item-title>{{ t('oauth.viewStatus') }}</v-list-item-title>
                    </v-list-item>
                    <v-list-item
                      v-if="element.status === 'suspended'"
                      class="menu-item-narrow"
                      @click="resume(element)"
                    >
                      <template #prepend>
                        <v-icon size="small" color="success">mdi-play-circle</v-icon>
                      </template>
                      <v-list-item-title>{{ t('orchestration.resumeReset') }}</v-list-item-title>
                    </v-list-item>
                    <v-list-item
                      v-if="element.status !== 'suspended'"
                      class="menu-item-narrow"
                      @click="setStatus(element, 'suspended')"
                    >
                      <template #prepend>
                        <v-icon size="small" color="warning">mdi-pause-circle</v-icon>
                      </template>
                      <v-list-item-title>{{ t('orchestration.pause') }}</v-list-item-title>
                    </v-list-item>
                    <v-list-item class="menu-item-narrow" @click="setStatus(element, 'disabled')">
                      <template #prepend>
                        <v-icon size="small" color="error">mdi-stop-circle</v-icon>
                      </template>
                      <v-list-item-title>{{ t('orchestration.moveToPool') }}</v-list-item-title>
                    </v-list-item>
                    <v-divider class="menu-item-narrow" />
                    <v-list-item @click="boost(element)">
                      <template #prepend>
                        <v-icon size="small" color="info">mdi-rocket-launch</v-icon>
                      </template>
                      <v-list-item-title>{{ t('orchestration.boostPriority') }}</v-list-item-title>
                    </v-list-item>
                    <v-divider />
                    <v-list-item @click="handleDeleteChannel(element)" :disabled="!canDelete(element)">
                      <template #prepend>
                        <v-icon size="small" :color="canDelete(element) ? 'error' : 'grey'">mdi-delete</v-icon>
                      </template>
                      <v-list-item-title>
                        {{ t('common.delete') }}
                        <span v-if="!canDelete(element)" class="text-caption text-disabled ml-1">
                          {{ t('orchestration.keepAtLeastOne') }}
                        </span>
                      </v-list-item-title>
                    </v-list-item>
                  </v-list>
                </v-menu>
              </div>
            </div>
            <ChannelStatsChart
              v-if="expandedChartChannelId === element.index"
              :channel-id="element.index"
              :channel-type="channelType"
              @close="expandedChartChannelId = null"
            />
          </div>
        </template>
      </draggable>

      <div v-if="activeChannels.length === 0" class="text-center py-6 text-medium-emphasis">
        <v-icon size="48" color="grey-lighten-1">mdi-playlist-remove</v-icon>
        <div class="mt-2">{{ t('orchestration.noActiveChannels') }}</div>
        <div class="text-caption">{{ t('orchestration.enableFromPool') }}</div>
      </div>
    </div>

    <v-divider class="my-2" />

    <div v-if="disabledCompositeChannels.length > 0" class="pt-2 pb-3">
      <div class="inactive-pool-header">
        <div class="text-subtitle-2 text-medium-emphasis d-flex align-center">
          <v-icon size="small" class="mr-1" color="purple">mdi-layers-triple</v-icon>
          {{ t('orchestration.compositePool') }}
          <v-chip size="x-small" class="ml-2" color="purple" variant="tonal">{{
            disabledCompositeChannels.length
          }}</v-chip>
        </div>
        <span class="text-caption text-medium-emphasis">{{ t('orchestration.compositePoolDesc') }}</span>
      </div>

      <div class="inactive-pool composite-pool">
        <div
          v-for="channel in disabledCompositeChannels"
          :key="getChannelItemKey(channel)"
          class="inactive-channel-row composite-channel-row"
        >
          <div class="channel-info">
            <div class="channel-info-main">
              <span class="font-weight-medium">{{ channel.name }}</span>
            </div>
            <div v-if="channel.description" class="channel-info-desc text-caption text-disabled">
              {{ channel.description }}
            </div>
          </div>

          <div class="channel-actions">
            <v-btn size="small" color="success" variant="tonal" @click="setStatus(channel, 'active')">
              <v-icon start size="18">mdi-play-circle</v-icon>
              {{ t('common.enable') }}
            </v-btn>

            <v-menu>
              <template #activator="{ props }">
                <v-btn icon size="small" variant="text" v-bind="props">
                  <v-icon size="18">mdi-dots-vertical</v-icon>
                </v-btn>
              </template>
              <v-list density="compact">
                <v-list-item @click="$emit('edit', channel)">
                  <template #prepend>
                    <v-icon size="small">mdi-pencil</v-icon>
                  </template>
                  <v-list-item-title>{{ t('common.edit') }}</v-list-item-title>
                </v-list-item>
                <v-divider />
                <v-list-item @click="setStatus(channel, 'active')">
                  <template #prepend>
                    <v-icon size="small" color="success">mdi-play-circle</v-icon>
                  </template>
                  <v-list-item-title>{{ t('common.enable') }}</v-list-item-title>
                </v-list-item>
                <v-list-item @click="$emit('delete', channel)">
                  <template #prepend>
                    <v-icon size="small" color="error">mdi-delete</v-icon>
                  </template>
                  <v-list-item-title>{{ t('common.delete') }}</v-list-item-title>
                </v-list-item>
              </v-list>
            </v-menu>
          </div>
        </div>
      </div>
    </div>

    <div class="pt-2 pb-3">
      <div class="inactive-pool-header">
        <div class="text-subtitle-2 text-medium-emphasis d-flex align-center">
          <v-icon size="small" class="mr-1" color="grey">mdi-archive-outline</v-icon>
          {{ t('orchestration.reservePool') }}
          <v-chip size="x-small" class="ml-2">{{ inactiveChannels.length }}</v-chip>
        </div>
        <span class="text-caption text-medium-emphasis">{{ t('orchestration.enableToAppend') }}</span>
      </div>

      <div v-if="inactiveChannels.length > 0" class="inactive-pool">
        <div v-for="channel in inactiveChannels" :key="getChannelItemKey(channel)" class="inactive-channel-row">
          <div class="channel-info">
            <div class="channel-info-main">
              <span class="font-weight-medium">{{ channel.name }}</span>
            </div>
            <div v-if="channel.description" class="channel-info-desc text-caption text-disabled">
              {{ channel.description }}
            </div>
          </div>

          <div class="channel-keys">
            <v-chip size="x-small" variant="outlined" color="grey" class="keys-chip" @click="$emit('edit', channel)">
              <v-icon start size="x-small">mdi-key</v-icon>
              {{ channel.apiKeyCount ?? channel.apiKeys?.length ?? 0 }}
            </v-chip>
          </div>

          <div class="channel-actions">
            <v-btn size="small" color="success" variant="tonal" @click="setStatus(channel, 'active')">
              <v-icon start size="18">mdi-play-circle</v-icon>
              {{ t('common.enable') }}
            </v-btn>

            <v-menu>
              <template #activator="{ props }">
                <v-btn icon size="small" variant="text" v-bind="props">
                  <v-icon size="18">mdi-dots-vertical</v-icon>
                </v-btn>
              </template>
              <v-list density="compact">
                <v-list-item @click="$emit('edit', channel)">
                  <template #prepend>
                    <v-icon size="small">mdi-pencil</v-icon>
                  </template>
                  <v-list-item-title>{{ t('common.edit') }}</v-list-item-title>
                </v-list-item>
                <v-divider />
                <v-list-item @click="setStatus(channel, 'active')">
                  <template #prepend>
                    <v-icon size="small" color="success">mdi-play-circle</v-icon>
                  </template>
                  <v-list-item-title>{{ t('common.enable') }}</v-list-item-title>
                </v-list-item>
                <v-list-item @click="$emit('delete', channel)">
                  <template #prepend>
                    <v-icon size="small" color="error">mdi-delete</v-icon>
                  </template>
                  <v-list-item-title>{{ t('common.delete') }}</v-list-item-title>
                </v-list-item>
              </v-list>
            </v-menu>
          </div>
        </div>
      </div>

      <div v-else class="text-center py-4 text-medium-emphasis text-caption">{{ t('orchestration.allActive') }}</div>
    </div>

    <!-- OAuth Status Dialog -->
    <OAuthStatusDialog
      v-model="showOAuthStatusDialog"
      :channel-id="oauthStatusChannelId"
      :channel-index="oauthStatusChannelIndex"
    />

    <v-dialog v-model="showResetCreditConfirmDialog" max-width="420">
      <v-card class="modal-card">
        <v-card-title class="d-flex align-center modal-header pa-4">
          {{ t('oauth.confirmResetCredit') }}
          <v-spacer />
          <v-btn icon variant="text" size="small" class="modal-action-btn" @click="closeResetCreditConfirm">
            <v-icon>mdi-close</v-icon>
          </v-btn>
          <v-btn
            icon
            variant="flat"
            size="small"
            color="warning"
            class="modal-action-btn"
            :loading="pendingResetCreditChannel ? isOAuthQuotaResetting(pendingResetCreditChannel) : false"
            :disabled="!pendingResetCreditChannel || !canResetOAuthQuotaCredit(pendingResetCreditChannel)"
            @click="confirmResetOAuthQuotaCredit"
          >
            <v-icon>mdi-check</v-icon>
          </v-btn>
        </v-card-title>
        <v-card-text class="modal-content">
          <v-alert type="warning" variant="tonal" density="compact" class="mb-3">
            {{ t('oauth.resetCreditConfirmWarning') }}
          </v-alert>
          <p class="mb-0">
            {{ t('oauth.resetCreditConfirmDesc', { count: pendingResetCreditCount }) }}
          </p>
        </v-card-text>
      </v-card>
    </v-dialog>
  </v-card>
</template>

<script setup lang="ts">
import { computed, ref, toRef } from 'vue'
import { useI18n } from 'vue-i18n'
import draggable from 'vuedraggable'
import { useChannelMetrics } from '../composables/useChannelMetrics'
import { useChannelQuotas } from '../composables/useChannelQuotas'
import { useChannelSequence } from '../composables/useChannelSequence'
import type { Channel, CodexQuotaLimitInfo, RecentCallStat } from '../services/api'
import { formatCodexPercent } from '../utils/codexQuotaDisplay'
import { formatDateTime } from '../utils/format'
import ChannelStatsChart from './ChannelStatsChart.vue'
import ChannelStatusBadge from './ChannelStatusBadge.vue'
import OAuthStatusDialog from './OAuthStatusDialog.vue'

const { t } = useI18n()

const props = defineProps<{
  channels: Channel[]
  currentChannelIndex: number
  channelType: 'messages' | 'responses' | 'gemini' | 'chat'
}>()

const emit = defineEmits<{
  (e: 'edit', channel: Channel): void
  (e: 'delete', channel: Channel): void
  (e: 'refresh'): void
  (e: 'error', message: string): void
  (e: 'success', message: string): void
}>()

const pool = toRef(props, 'channelType')
const channels = toRef(props, 'channels')
const notify = (message: string, type: 'success' | 'error') =>
  type === 'success' ? emit('success', message) : emit('error', message)

const {
  modelCooldowns,
  isLoading: isLoadingMetrics,
  isLoaded: hasMetrics,
  refresh: refreshMetrics,
  metricsOf: getChannelMetrics,
  isClearingCooldown,
  clearModelCooldown
} = useChannelMetrics({ pool, onError: message => emit('error', message) })
const {
  loadAccountQuotas,
  accountQuotaOf,
  usedPercent: getEffectiveUsedPercent,
  refreshAccountQuota: refreshOAuthQuota,
  isRefreshing: isOAuthQuotaRefreshing,
  resetAccountQuota,
  isResetting: isOAuthQuotaResetting,
  resetCreditsOf,
  usageQuotaOf,
  resetUsageQuota
} = useChannelQuotas({ pool, channels, notify })
const {
  inUse: activeChannels,
  reserve,
  isSavingOrder,
  saveOrder,
  setStatus,
  resume,
  boost,
  canDelete
} = useChannelSequence({ pool, channels, refresh: () => emit('refresh'), notify })

const cooldownChannelName = (channelId: string): string =>
  props.channels.find(channel => channel.id === channelId)?.name || channelId

const formatCooldownRemaining = (seconds: number): string => {
  if (seconds < 60) return `${seconds}s`
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `${minutes}m`
  return `${Math.floor(minutes / 60)}h ${minutes % 60}m`
}

const expandedChartChannelId = ref<number | null>(null)

const showOAuthStatusDialog = ref(false)
const oauthStatusChannelId = ref<string | null>(null)
const oauthStatusChannelIndex = ref<number | null>(null)

const formatPercent = (percent: number): string => `${formatCodexPercent(percent)}%`

const getChannelItemKey = (channel: Channel) => (channel.id?.trim() ? `id:${channel.id}` : `idx:${channel.index}`)

const getOAuthWindowUsedPercent = (channel: Channel, window: 'primary' | 'secondary'): number => {
  const quota = accountQuotaOf(channel)
  if (!quota) return 0
  return window === 'primary'
    ? getEffectiveUsedPercent(quota.primary_used_percent, quota.primary_reset_at)
    : getEffectiveUsedPercent(quota.secondary_used_percent, quota.secondary_reset_at)
}

const getOAuthWindowRemainingPercent = (channel: Channel, window: 'primary' | 'secondary'): number =>
  100 - getOAuthWindowUsedPercent(channel, window)

const getDetailedOAuthLimits = (channel: Channel): CodexQuotaLimitInfo[] => accountQuotaOf(channel)?.detailed_limits ?? []

const getOAuthResetCredits = (channel: Channel) => accountQuotaOf(channel)?.rate_limit_reset_credits

const getOAuthResetCreditItems = (channel: Channel) => getOAuthResetCredits(channel)?.credits ?? []

const getOAuthResetCreditCreatedAt = (channel: Channel): string | undefined => {
  const credits = getOAuthResetCredits(channel)
  return (
    credits?.granted_at ||
    credits?.created_at ||
    credits?.credits?.find(credit => credit.granted_at || credit.created_at)?.granted_at ||
    credits?.credits?.find(credit => credit.granted_at || credit.created_at)?.created_at
  )
}

const getOAuthResetCreditExpiresAt = (channel: Channel): string | undefined => {
  const credits = getOAuthResetCredits(channel)
  return credits?.expires_at || credits?.credits?.find(credit => credit.expires_at)?.expires_at
}

const getOAuthLimitDisplayName = (limit: CodexQuotaLimitInfo): string => {
  return limit.limit_name || limit.limit_id
}

const getOAuthLimitUsedPercent = (limit: CodexQuotaLimitInfo, window: 'primary' | 'secondary'): number => {
  if (window === 'primary') {
    return getEffectiveUsedPercent(limit.primary_used_percent, limit.primary_reset_at)
  }
  return getEffectiveUsedPercent(limit.secondary_used_percent, limit.secondary_reset_at)
}

const getOAuthLimitRemainingPercent = (limit: CodexQuotaLimitInfo, window: 'primary' | 'secondary'): number => {
  return 100 - getOAuthLimitUsedPercent(limit, window)
}

const formatOAuthResetCreditCount = (channel: Channel): string => {
  const credits = getOAuthResetCredits(channel)
  if (!credits) return '0'
  const total = credits.total_earned_count ?? credits.credits?.length ?? 0
  if (total > 0) {
    return `${credits.available_count} / ${total}`
  }
  return String(credits.available_count)
}

const canResetOAuthQuotaCredit = (channel: Channel): boolean => resetCreditsOf(channel) > 0

const showResetCreditConfirmDialog = ref(false)
const pendingResetCreditChannel = ref<Channel | null>(null)
const pendingResetCreditCount = computed(() =>
  pendingResetCreditChannel.value ? resetCreditsOf(pendingResetCreditChannel.value) : 0
)

const openResetCreditConfirm = (channel: Channel) => {
  if (!canResetOAuthQuotaCredit(channel) || isOAuthQuotaResetting(channel)) return
  pendingResetCreditChannel.value = channel
  showResetCreditConfirmDialog.value = true
}

const closeResetCreditConfirm = () => {
  showResetCreditConfirmDialog.value = false
  pendingResetCreditChannel.value = null
}

const confirmResetOAuthQuotaCredit = async () => {
  const channel = pendingResetCreditChannel.value
  if (channel && canResetOAuthQuotaCredit(channel) && (await resetAccountQuota(channel))) closeResetCreditConfirm()
}

const hasUsageQuota = (channel: Channel): boolean => {
  return channel.quotaType === 'requests' || channel.quotaType === 'credit'
}

const getUsageQuotaBarColor = (remainingPercent: number): string => {
  if (remainingPercent >= 50) return 'rgb(76, 175, 80)' // success - green
  if (remainingPercent >= 20) return 'rgb(255, 193, 7)' // warning - yellow
  return 'rgb(244, 67, 54)' // error - red
}

const formatQuotaValue = (value: number, quotaType: string): string => {
  if (quotaType === 'credit') {
    return `$${value.toFixed(2)}`
  }
  return Math.round(value).toString()
}

const openOAuthStatus = (channel: Channel) => {
  oauthStatusChannelId.value = channel.id?.trim() || null
  oauthStatusChannelIndex.value = channel.index
  showOAuthStatusDialog.value = true
}

const toggleChannelChart = (channelId: number) => {
  if (expandedChartChannelId.value === channelId) {
    expandedChartChannelId.value = null
  } else {
    expandedChartChannelId.value = channelId
  }
}

const disabledCompositeChannels = computed(() => reserve.value.filter(channel => channel.serviceType === 'composite'))
const inactiveChannels = computed(() => reserve.value.filter(channel => channel.serviceType !== 'composite'))

const isMultiChannelMode = computed(() => {
  const activeCount = props.channels.filter(ch => ch.status === 'active' || ch.status === undefined).length
  return activeCount > 1
})

const recentCallsLimit = 20

type RecentCallSlot = {
  state: 'unused' | 'success' | 'failure'
  statusCode?: number
  timestamp?: string
  model?: string
  channelName?: string
  routedChannelName?: string
}

const getRecentCalls = (channel: Channel): RecentCallSlot[] => {
  if (!hasMetrics.value) {
    return Array.from({ length: recentCallsLimit }, () => ({
      state: 'unused' as const
    }))
  }

  const recentCalls = getChannelMetrics(channel)?.recentCalls ?? []
  const normalizedCalls: RecentCallSlot[] = recentCalls.slice(-recentCallsLimit).map((call: RecentCallStat) => ({
    state: call.success ? 'success' : 'failure',
    statusCode: call.statusCode,
    timestamp: call.timestamp,
    model: call.model,
    channelName: call.channelName,
    routedChannelName: call.routedChannelName
  }))

  if (normalizedCalls.length >= recentCallsLimit) {
    return normalizedCalls
  }

  const leadingUnused = Array.from({ length: recentCallsLimit - normalizedCalls.length }, () => ({
    state: 'unused' as const
  }))
  return [...leadingUnused, ...normalizedCalls]
}

const getRecentSuccessRate = (channel: Channel): string => {
  const recentCalls = getChannelMetrics(channel)?.recentCalls?.slice(-recentCallsLimit) ?? []
  if (recentCalls.length === 0) return '0%'

  const successCount = recentCalls.filter(call => call.success).length
  return `${Math.round((successCount / recentCalls.length) * 100)}%`
}

const formatRecentCallTime = (timestamp?: string): string => {
  if (!timestamp) return 'Time unavailable'
  const parsed = new Date(timestamp)
  if (Number.isNaN(parsed.getTime())) return 'Time unavailable'
  return parsed.toLocaleString()
}

const getRecentCallStatusText = (call: RecentCallSlot): string => {
  if (call.state === 'unused') {
    return 'Not used yet'
  }

  if (call.state === 'failure') {
    if (call.statusCode && call.statusCode > 0) {
      return `Failed (HTTP ${call.statusCode})`
    }
    return 'Failed (HTTP error)'
  }

  return 'Success'
}

const getRecentCallTooltipLines = (call: RecentCallSlot, isCompositeChannel: boolean): string[] => {
  const lines = [
    `Status: ${getRecentCallStatusText(call)}`,
    `Time: ${formatRecentCallTime(call.timestamp)}`,
    `Model: ${call.model?.trim() ? call.model : 'N/A'}`
  ]

  if (isCompositeChannel) {
    const compositeTarget = call.routedChannelName?.trim() || call.channelName?.trim() || 'N/A'
    lines.push(`Channel: ${compositeTarget}`)
  }

  return lines
}

const getQuotaBarColor = (usedPercent: number): string => {
  const remaining = 100 - usedPercent
  if (remaining >= 50) return 'rgb(var(--v-theme-success))'
  if (remaining >= 20) return 'rgb(var(--v-theme-warning))'
  return 'rgb(var(--v-theme-error))'
}

const getWebsiteUrl = (channel: Channel): string => {
  if (channel.website) return channel.website
  try {
    const url = new URL(channel.baseUrl)
    return `${url.protocol}//${url.host}`
  } catch {
    return channel.baseUrl
  }
}

const handleDeleteChannel = (channel: Channel) => {
  if (!canDelete(channel)) {
    emit('error', t('orchestration.cannotDelete'))
    return
  }
  emit('delete', channel)
}

defineExpose({ refreshMetrics, fetchOAuthQuotas: loadAccountQuotas })
</script>

<style scoped>
/* =====================================================
   Channel styles - Retro Pixel theme
   Neo-Brutalism: square corners, thick black borders, hard shadows
   ===================================================== */

.channel-orchestration {
  overflow: hidden;
  background: transparent;
  border: none;
}

.channel-list {
  display: flex;
  flex-direction: column;
  gap: 8px;
}

.channel-item-wrapper {
  display: flex;
  flex-direction: column;
}

.channel-row {
  display: grid;
  grid-template-columns: 36px 36px 110px 1fr 230px 90px 140px;
  align-items: center;
  gap: 10px;
  padding: 12px 16px;
  margin: 2px;
  background: rgb(var(--v-theme-surface));
  border: 2px solid rgb(var(--v-theme-on-surface));
  box-shadow: 4px 4px 0 0 rgb(var(--v-theme-on-surface));
  min-height: 56px;
  transition: all 0.1s ease;
}

/* Responses tab has an extra quota column */
.channel-row.has-quota-column {
  grid-template-columns: 36px 36px 110px 1fr 230px 160px 90px 140px;
}

.channel-row:hover {
  background: rgba(var(--v-theme-primary), 0.08);
  transform: translate(-2px, -2px);
  box-shadow: 6px 6px 0 0 rgb(var(--v-theme-on-surface));
  border: 2px solid rgb(var(--v-theme-on-surface));
}

.channel-row:active {
  transform: translate(2px, 2px);
  box-shadow: none;
}

.v-theme--dark .channel-row {
  background: rgb(var(--v-theme-surface));
  border-color: rgba(255, 255, 255, 0.7);
  box-shadow: 4px 4px 0 0 rgba(255, 255, 255, 0.7);
}
.v-theme--dark .channel-row:hover {
  background: rgba(var(--v-theme-primary), 0.12);
  box-shadow: 6px 6px 0 0 rgba(255, 255, 255, 0.7);
  border-color: rgba(255, 255, 255, 0.7);
}

.channel-row.is-suspended {
  background: rgba(var(--v-theme-warning), 0.1);
  border-color: rgb(var(--v-theme-warning));
  box-shadow: 4px 4px 0 0 rgb(var(--v-theme-on-surface));
}
.channel-row.is-suspended:hover {
  background: rgba(var(--v-theme-warning), 0.15);
  box-shadow: 6px 6px 0 0 rgb(var(--v-theme-on-surface));
}

.v-theme--dark .channel-row.is-suspended {
  box-shadow: 4px 4px 0 0 rgba(255, 255, 255, 0.7);
}

.v-theme--dark .channel-row.is-suspended:hover {
  box-shadow: 6px 6px 0 0 rgba(255, 255, 255, 0.7);
}

.channel-row.ghost {
  opacity: 0.6;
  background: rgba(var(--v-theme-primary), 0.15);
  border: 2px dashed rgb(var(--v-theme-primary));
  box-shadow: none;
}

.drag-handle {
  cursor: grab;
  display: flex;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  transition: all 0.1s ease;
}

.drag-handle:hover {
  background: rgba(var(--v-theme-on-surface), 0.1);
}

.drag-handle:active {
  cursor: grabbing;
  background: rgba(var(--v-theme-primary), 0.2);
}

.priority-number {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 28px;
  height: 28px;
  background: rgb(var(--v-theme-primary));
  color: white;
  font-size: 12px;
  font-weight: 700;
  border: 2px solid rgb(var(--v-theme-on-surface));
  text-transform: uppercase;
}

.v-theme--dark .priority-number {
  border-color: rgba(255, 255, 255, 0.6);
}

.channel-name {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.channel-name .font-weight-medium {
  font-size: 0.95rem;
}

.channel-metrics {
  display: flex;
  align-items: center;
}

.recent-calls-display {
  display: flex;
  align-items: center;
  gap: 8px;
}

.recent-calls-blocks {
  display: flex;
  align-items: center;
  gap: 2px;
}

.recent-call-block {
  display: inline-block;
  width: 6px;
  height: 6px;
  border-radius: 1px;
  background: rgba(var(--v-theme-on-surface), 0.22);
  cursor: help;
}

.recent-call-block.is-unused {
  background: rgba(var(--v-theme-on-surface), 0.2);
}

.recent-call-block.is-success {
  background: rgb(var(--v-theme-success));
}

.recent-call-block.is-failure {
  background: rgb(var(--v-theme-error));
}

.recent-calls-rate {
  font-size: 12px;
  font-weight: 600;
  min-width: 36px;
  text-align: right;
  color: rgba(var(--v-theme-on-surface), 0.8);
}

.recent-call-tooltip {
  display: flex;
  flex-direction: column;
  gap: 2px;
  white-space: nowrap;
}

/* Inline Quota Bar */
.channel-quota {
  display: flex;
  align-items: center;
  min-width: 0;
}

.quota-bar-container {
  display: flex;
  align-items: center;
  gap: 6px;
  cursor: pointer;
  padding: 2px 4px;
  border-radius: 4px;
  transition: background-color 0.15s ease;
}

.quota-bar-container:hover {
  background: rgba(var(--v-theme-primary), 0.1);
}

/* OAuth dual quota bars (5h and 7d) */
.oauth-quota-control {
  display: flex;
  align-items: center;
  gap: 4px;
  width: 156px;
}

.oauth-quota-dual-bar {
  display: flex;
  flex-direction: column;
  gap: 3px;
  cursor: pointer;
  padding: 2px 4px;
  border-radius: 4px;
  transition: background-color 0.15s ease;
}

.oauth-quota-dual-bar:hover {
  background: rgba(var(--v-theme-primary), 0.1);
}

.oauth-quota-refresh-btn {
  flex: 0 0 24px;
  width: 24px;
  height: 24px;
}

.oauth-quota-row {
  display: flex;
  align-items: center;
  gap: 4px;
}

.oauth-quota-label {
  font-size: 9px;
  font-weight: 600;
  color: rgba(var(--v-theme-on-surface), 0.6);
  min-width: 14px;
}

.quota-bar-wrapper {
  width: 40px;
  height: 6px;
  background: rgba(var(--v-theme-on-surface), 0.15);
  border-radius: 3px;
  overflow: hidden;
}

.quota-bar {
  height: 100%;
  border-radius: 3px;
  transition:
    width 0.3s ease,
    background-color 0.3s ease;
}

.quota-text {
  font-size: 11px;
  font-weight: 600;
  min-width: 28px;
  text-align: right;
}

/* Quota tooltip */
.quota-tooltip {
  font-size: 12px;
  line-height: 1.5;
}

.quota-tooltip-row {
  display: flex;
  justify-content: space-between;
  gap: 12px;
  padding: 2px 0;
}

.quota-tooltip-row span:first-child {
  color: rgba(var(--v-theme-on-surface), 0.7);
}

.quota-tooltip-row span:last-child {
  font-weight: 500;
}

.channel-keys {
  display: flex;
  align-items: center;
}

.channel-keys .keys-chip {
  cursor: pointer;
  transition: all 0.1s ease;
}

.channel-keys .keys-chip:hover {
  background: rgba(var(--v-theme-primary), 0.1);
  border-color: rgb(var(--v-theme-primary));
  color: rgb(var(--v-theme-primary));
}

.channel-actions {
  display: flex;
  align-items: center;
  gap: 2px;
  justify-content: flex-end;
}

.chart-toggle-btn {
  transition: all 0.2s ease;
}

.chart-toggle-btn:hover {
  background-color: rgba(var(--v-theme-primary), 0.15) !important;
}

.inline-actions {
  display: flex;
  align-items: center;
  gap: 2px;
}

.inline-actions :deep(.v-btn:hover) {
  background-color: rgba(var(--v-theme-on-surface), 0.15) !important;
}

.inline-actions :deep(.v-btn[color='primary']:hover) {
  background-color: rgba(var(--v-theme-primary), 0.2) !important;
}

.inline-actions :deep(.v-btn[color='info']:hover) {
  background-color: rgba(var(--v-theme-info), 0.2) !important;
}

.inline-actions :deep(.v-btn[color='warning']:hover) {
  background-color: rgba(var(--v-theme-warning), 0.2) !important;
}

.inline-actions :deep(.v-btn[color='success']:hover) {
  background-color: rgba(var(--v-theme-success), 0.2) !important;
}

.inline-actions :deep(.v-btn[color='error']:hover) {
  background-color: rgba(var(--v-theme-error), 0.2) !important;
}

.menu-item-narrow {
  display: none !important;
}

.inactive-pool-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 8px;
}

.inactive-pool {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(336px, 1fr));
  gap: 10px;
  background: rgb(var(--v-theme-surface));
  padding: 16px;
  border: 2px dashed rgb(var(--v-theme-on-surface));
}

.v-theme--dark .inactive-pool {
  background: rgb(var(--v-theme-surface));
  border-color: rgba(255, 255, 255, 0.5);
}

.composite-pool {
  border-color: rgba(156, 39, 176, 0.5);
}

.v-theme--dark .composite-pool {
  border-color: rgba(186, 104, 200, 0.6);
}

.composite-channel-row {
  border-color: rgba(156, 39, 176, 0.6);
  box-shadow: 3px 3px 0 0 rgba(156, 39, 176, 0.4);
}

.composite-channel-row:hover {
  background: rgba(156, 39, 176, 0.08);
  box-shadow: 4px 4px 0 0 rgba(156, 39, 176, 0.5);
}

.v-theme--dark .composite-channel-row {
  border-color: rgba(186, 104, 200, 0.7);
  box-shadow: 3px 3px 0 0 rgba(186, 104, 200, 0.5);
}

.v-theme--dark .composite-channel-row:hover {
  background: rgba(186, 104, 200, 0.12);
  box-shadow: 4px 4px 0 0 rgba(186, 104, 200, 0.6);
}

.inactive-channel-row {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 10px 14px;
  background: rgb(var(--v-theme-surface));
  border: 2px solid rgb(var(--v-theme-on-surface));
  box-shadow: 3px 3px 0 0 rgb(var(--v-theme-on-surface));
  transition: all 0.1s ease;
}

.inactive-channel-row:hover {
  background: rgba(var(--v-theme-primary), 0.08);
  transform: translate(-1px, -1px);
  box-shadow: 4px 4px 0 0 rgb(var(--v-theme-on-surface));
}

.inactive-channel-row:active {
  transform: translate(2px, 2px);
  box-shadow: none;
}

.v-theme--dark .inactive-channel-row {
  background: rgb(var(--v-theme-surface));
  border-color: rgba(255, 255, 255, 0.6);
  box-shadow: 3px 3px 0 0 rgba(255, 255, 255, 0.6);
}

.v-theme--dark .inactive-channel-row:hover {
  background: rgba(var(--v-theme-primary), 0.12);
  box-shadow: 4px 4px 0 0 rgba(255, 255, 255, 0.6);
}

.inactive-channel-row .channel-info {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.inactive-channel-row .channel-info-main {
  font-size: 0.7rem;
  font-weight: 600;
  line-height: 1.3;
  display: -webkit-box;
  -webkit-line-clamp: 2;
  -webkit-box-orient: vertical;
  overflow: hidden;
  text-overflow: ellipsis;
  word-break: break-word;
}

.inactive-channel-row .channel-info-desc {
  display: none;
}

.inactive-channel-row .channel-actions {
  display: flex;
  align-items: center;
  gap: 4px;
}

@media (max-width: 1280px) {
  .channel-row {
    grid-template-columns: 36px 36px 110px minmax(160px, 1fr) 128px 90px 140px;
  }

  .channel-row.has-quota-column {
    grid-template-columns: 36px 36px 110px minmax(160px, 1fr) 128px 160px 90px 140px;
  }

  .recent-calls-display {
    gap: 6px;
  }

  .recent-calls-blocks {
    display: grid;
    grid-template-columns: repeat(10, 6px);
    grid-auto-rows: 6px;
    gap: 2px;
  }

  .recent-calls-rate {
    min-width: 30px;
  }
}

@media (max-width: 960px) {
  .channel-row {
    grid-template-columns: 32px 32px 90px 1fr 70px;
    padding: 10px 12px;
  }

  .channel-metrics,
  .channel-keys,
  .channel-quota {
    display: none;
  }

  .inline-actions {
    display: none;
  }

  .menu-item-narrow {
    display: flex !important;
  }
}

@media (max-width: 600px) {
  .channel-row {
    grid-template-columns: 28px 1fr 60px;
    padding: 10px;
    gap: 8px;
    box-shadow: 3px 3px 0 0 rgb(var(--v-theme-on-surface));
  }

  .v-theme--dark .channel-row {
    box-shadow: 3px 3px 0 0 rgba(255, 255, 255, 0.6);
  }

  .priority-number,
  .drag-handle {
    display: none;
  }

  .inactive-pool {
    grid-template-columns: 1fr;
    padding: 12px;
  }

  .inactive-pool-header {
    flex-wrap: wrap;
    gap: 4px;
  }

  .inactive-channel-row {
    flex-wrap: wrap;
    padding: 10px;
    box-shadow: 2px 2px 0 0 rgb(var(--v-theme-on-surface));
  }

  .v-theme--dark .inactive-channel-row {
    box-shadow: 2px 2px 0 0 rgba(255, 255, 255, 0.5);
  }

  .inactive-channel-row .channel-info {
    flex: 1 1 100%;
    margin-bottom: 8px;
  }

  .inactive-channel-row .channel-keys {
    display: none;
  }

  .inactive-channel-row .channel-actions {
    flex: 1;
    justify-content: flex-end;
  }
}

/* =========================================
   Minimal Dark Theme Overrides
   ========================================= */
[data-theme='minimal'] .channel-row {
  border: none !important;
  box-shadow: none !important;
  border-radius: 12px !important;
  transition: all 0.2s ease !important;
}

[data-theme='minimal'] .channel-row:hover {
  background: rgba(255, 255, 255, 0.12) !important;
  transform: none !important;
  box-shadow: none !important;
}

[data-theme='minimal'] .channel-row:active {
  transform: none !important;
  box-shadow: none !important;
  background: rgba(255, 255, 255, 0.15) !important;
}

[data-theme='minimal'] .channel-row.is-suspended {
  border: none !important;
  box-shadow: none !important;
}

[data-theme='minimal'] .channel-row.is-suspended:hover {
  box-shadow: none !important;
}

[data-theme='minimal'] .channel-row.ghost {
  border: 2px dashed rgb(var(--v-theme-primary)) !important;
  box-shadow: none !important;
  border-radius: 12px !important;
}

[data-theme='minimal'] .inactive-pool {
  border: 1px dashed rgba(255, 255, 255, 0.15) !important;
  border-radius: 12px !important;
  background: rgba(255, 255, 255, 0.02) !important;
}

[data-theme='minimal'] .inactive-channel-row {
  border: none !important;
  box-shadow: none !important;
  border-radius: 10px !important;
  transition: all 0.2s ease !important;
}

[data-theme='minimal'] .inactive-channel-row:hover {
  background: rgba(255, 255, 255, 0.12) !important;
  transform: none !important;
  box-shadow: none !important;
}

[data-theme='minimal'] .inactive-channel-row:active {
  transform: none !important;
  box-shadow: none !important;
}

.cooldown-row {
  display: grid;
  grid-template-columns: minmax(0, 1fr) minmax(0, 1fr) auto auto;
  gap: 8px;
  align-items: center;
  padding: 2px 0;
}

.cooldown-channel,
.cooldown-model {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.cooldown-model {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
}

/* Narrow screens: the countdown and action stay together under the pair */
@media (max-width: 720px) {
  .cooldown-row {
    grid-template-columns: minmax(0, 1fr) auto;
  }
}
</style>

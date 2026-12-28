<template>
  <div class="request-log-container">
    <div v-if="isAdmin" class="d-flex justify-end mb-2">
      <v-btn-toggle
        :model-value="adminScope || 'all'"
        mandatory
        density="compact"
        variant="outlined"
        divided
        @update:model-value="emit('update:adminScope', $event)"
      >
        <v-btn value="all" size="small">{{ t('auth.scopeAll') }}</v-btn>
        <v-btn value="admin" size="small">{{ t('auth.scopeAdmin') }}</v-btn>
      </v-btn-toggle>
    </div>

    <LogTopPanels :period="period">
      <LogSummary
        :stats="requests.stats"
        :changed-groups="requests.updatedGroups"
        :names="names"
        :is-admin="isAdmin"
        :is-mobile="isMobile"
        @edit-alias="editAlias"
      />
    </LogTopPanels>

    <LogSettingsDialog
      v-model="showSettings"
      :is-admin="isAdmin"
      :columns="columns"
      :polling-interval="requests.pollingInterval"
      :aliases="aliases"
      @update:polling-interval="requests.setPollingInterval"
      @edit-alias="editAlias"
      @logs-removed="requests.refresh"
    />
    <LogAliasDialog v-if="isAdmin" ref="aliasDialog" :aliases="aliases" />

    <SubscriptionUsage
      v-if="showSubscriptionUsage"
      ref="subscriptionUsage"
      :accounts="quota.accounts"
      :hiding="quota.hiding"
      :connected="requests.isLive"
      @hide="quota.hide"
    />

    <LogActionBar
      :stream-enabled="requests.streamEnabled"
      :stream-state="requests.streamState"
      :polling-enabled="requests.pollingEnabled"
      :total="requests.total"
      @toggle-stream="requests.toggleStream"
      @toggle-polling="requests.togglePolling"
      @open-settings="showSettings = true"
    >
      <template v-if="isAdmin">
        <CheckedSessionChips :api-key-names="apiKeyNames" />
        <ConcurrencyChips />
      </template>
    </LogActionBar>

    <v-alert v-if="quota.hideFailed" type="error" closable class="mb-2" @click:close="quota.hideFailed = false">
      {{ t('forwardProxy.hideQuotaAccountFailed') }}
    </v-alert>

    <v-card class="log-table-card">
      <LogCards v-if="isMobile" :requests="requests" :is-admin="isAdmin" @open="openRequest" />
      <LogTable
        v-else
        ref="logTable"
        :requests="requests"
        :columns="columns"
        :names="names"
        :is-admin="isAdmin"
        :can-open="canOpenRequests"
        @open="openRequest"
        @edit-alias="editAlias"
      />
    </v-card>

    <RequestDebugModal
      v-model="showRequest"
      :request-id="openedRequest?.id ?? null"
      :log-item="openedRequest"
      :current-user-role="currentUserRole"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { useDisplay } from 'vuetify'
import { useLogColumns } from '../composables/useLogColumns'
import { useLogDateRange } from '../composables/useLogDateRange'
import { useRequestLogs } from '../composables/useRequestLogs'
import { forwardProxyConfig } from '../composables/useSubscriptionAccounts'
import { useSubscriptionQuota } from '../composables/useSubscriptionQuota'
import { useUserAliases } from '../composables/useUserAliases'
import { api, type PortalDataScope, type RequestLog } from '../services/api'
import type { LogNames } from '../utils/requestLogDisplay'
import { canShowSubscriptionUsage } from '../utils/subscriptionAccounts'
import CheckedSessionChips from './CheckedSessionChips.vue'
import RequestDebugModal from './RequestDebugModal.vue'
import ConcurrencyChips from './requestLog/ConcurrencyChips.vue'
import LogActionBar from './requestLog/LogActionBar.vue'
import LogAliasDialog from './requestLog/LogAliasDialog.vue'
import LogCards from './requestLog/LogCards.vue'
import LogSettingsDialog from './requestLog/LogSettingsDialog.vue'
import LogSummary from './requestLog/LogSummary.vue'
import LogTable from './requestLog/LogTable.vue'
import LogTopPanels from './requestLog/LogTopPanels.vue'
import SubscriptionUsage from './requestLog/SubscriptionUsage.vue'

const props = defineProps<{
  currentUserRole?: 'admin' | 'user'
  adminScope?: PortalDataScope
}>()
const emit = defineEmits<{
  dateRangeChange: [range: { from: string; to: string }]
  pollingEnabledChange: [enabled: boolean]
  'update:adminScope': [scope: PortalDataScope]
}>()

const { t } = useI18n()
const isAdmin = computed(() => props.currentUserRole === 'admin')
// By device and not by width: phones get cards instead of tables.
const isMobile = /Android|webOS|iPhone|iPad|iPod|BlackBerry|IEMobile|Opera Mini/i.test(navigator.userAgent)

const period = reactive(useLogDateRange())
const quota = reactive(useSubscriptionQuota(isAdmin))
const subscriptionUsage = ref<InstanceType<typeof SubscriptionUsage> | null>(null)
const showSubscriptionUsage = computed(() =>
  canShowSubscriptionUsage(forwardProxyConfig.value, isAdmin.value, quota.accounts.length)
)

const logTable = ref<InstanceType<typeof LogTable> | null>(null)
const requests = reactive(
  useRequestLogs({
    scope: computed(() => (isAdmin.value ? props.adminScope || 'all' : undefined)),
    range: computed(() => period.range),
    showsNow: computed(() => period.isCurrent),
    refreshQuota: quota.refresh,
    onSubscriptionQuota: quota.receive,
    onLogEvent: (kind, payload) => subscriptionUsage.value?.observe(kind, payload),
    beforeRowInsert: () => logTable.value?.trackRowShift()
  })
)

// The parent follows the shown period and the polling, for example for its charts.
onMounted(() => emit('dateRangeChange', period.range))
watch(
  () => period.range,
  (range, _previous, onCleanup) => {
    const timer = setTimeout(() => {
      emit('dateRangeChange', range)
      requests.openFirstPage()
    }, 100)
    onCleanup(() => clearTimeout(timer))
  }
)
watch(
  () => requests.pollingEnabled,
  enabled => emit('pollingEnabledChange', enabled),
  { immediate: true }
)

const { width: viewportWidth } = useDisplay()
const columns = reactive(useLogColumns({ showChannel: isAdmin, viewportWidth }))
const showSettings = ref(false)

const aliases = reactive(useUserAliases(isAdmin))
const aliasDialog = ref<InstanceType<typeof LogAliasDialog> | null>(null)
const editAlias = (userId: string) => aliasDialog.value?.open(userId)

const apiKeyNames = ref<Record<string, string>>({ 0: 'master' })
onMounted(async () => {
  try {
    const { keys } = await api.getAPIKeys()
    for (const { id, name } of keys ?? []) apiKeyNames.value[id] = name
  } catch (e) {
    console.error('Failed to load API keys:', e)
  }
})
const names = computed<LogNames>(() => ({ clients: aliases.names, apiKeys: apiKeyNames.value }))

const showRequest = ref(false)
const openedRequest = ref<RequestLog | null>(null)
const canOpenRequests = computed(() => props.currentUserRole === 'admin' || props.currentUserRole === 'user')
const openRequest = (item: RequestLog) => {
  if (!canOpenRequests.value) return
  openedRequest.value = item
  showRequest.value = true
}
</script>

<style scoped>
.request-log-container {
  padding: 0;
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

@media (max-width: 600px) {
  .log-table-card {
    overflow-x: auto;
  }
}

@media (max-width: 960px) {
  .log-table-card .v-data-table {
    display: none;
  }
}
</style>

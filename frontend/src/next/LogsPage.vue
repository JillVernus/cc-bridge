<template>
  <PageHeader :title="t('next.logs')">
    <button
      type="button"
      class="live"
      :class="requests.streamEnabled && requests.streamState"
      :aria-pressed="requests.streamEnabled"
      :title="t(requests.streamEnabled ? 'requestLog.clickToDisableSSE' : 'requestLog.clickToEnableSSE')"
      @click="requests.toggleStream"
    >
      <i />{{ liveLabel }}
    </button>
    <button
      v-if="!requests.streamEnabled || requests.pollingEnabled"
      type="button"
      class="live"
      :class="{ connected: requests.pollingEnabled }"
      :aria-pressed="requests.pollingEnabled"
      @click="requests.togglePolling"
    >
      <v-icon size="16">{{ requests.pollingEnabled ? 'mdi-sync' : 'mdi-sync-off' }}</v-icon>
      {{
        t(requests.pollingEnabled ? 'nextLogs.refreshes' : 'nextLogs.refreshOff', { seconds: requests.pollingInterval })
      }}
    </button>
    <span v-if="running > 0" class="running">{{ t('nextLogs.runningCount', { count: running }) }}</span>
    <span class="space" />
    <SegmentedButtons
      :model-value="period.unit"
      :label="t('nextLogs.period')"
      :options="units"
      @update:model-value="period.setUnit"
    />
    <div class="date">
      <button type="button" class="icon-button" :aria-label="t('nextLogs.earlier')" @click="period.previous">
        <v-icon size="20">mdi-chevron-left</v-icon>
      </button>
      <b>{{ periodName(period.range, period.unit) }}</b>
      <button
        type="button"
        class="icon-button"
        :disabled="period.isCurrent"
        :aria-label="t('nextLogs.later')"
        @click="period.next"
      >
        <v-icon size="20">mdi-chevron-right</v-icon>
      </button>
    </div>
    <SegmentedButtons v-model="scope" class="scope" :label="t('nextLogs.whose')" :options="scopes" />
  </PageHeader>

  <div class="overview" :class="{ stale: requests.loading }">
    <div class="panels" :class="{ single: !showQuota }">
      <TrafficPanel :stats="requests.stats" :bars="bars" :unit="period.unit">
        <button type="button" class="link-button" :aria-expanded="showBreakdown" @click="toggleBreakdown">
          <v-icon size="16">mdi-table-large</v-icon>
          {{ t(showBreakdown ? 'nextLogs.hideBreakdown' : 'nextLogs.showBreakdown') }}
        </button>
      </TrafficPanel>
      <QuotaPanel
        v-if="showQuota"
        ref="quotaPanel"
        class="quota"
        :accounts="quota.accounts"
        :hiding="quota.hiding"
        :connected="requests.isLive"
        @hide="quota.hide"
      />
    </div>
    <BreakdownPanel
      v-if="showBreakdown"
      :stats="requests.stats"
      :bars="bars"
      :unit="period.unit"
      :names="names"
      @edit-alias="editAlias"
    />
  </div>

  <LogFilterBar
    :requests="requests"
    :names="names"
    :column-choices="shownColumns.choices"
    @toggle-column="shownColumns.toggle"
    @open-settings="showSettings = true"
  >
    <CheckedSessionChips :api-key-names="apiKeyNames" />
    <ConcurrencyChips />
  </LogFilterBar>

  <div ref="tableTop" />
  <LogTable
    v-model:open-id="openId"
    :requests="requests"
    :columns="shownColumns.columns"
    :names="names"
    :with-date="period.unit !== 'day'"
    @open-request="openRequest"
    @edit-alias="editAlias"
    @show-waiting="showWaiting"
  />

  <RequestDebugModal
    v-model="showRequest"
    :request-id="openedRequest?.id ?? null"
    :log-item="openedRequest"
    current-user-role="admin"
  />
  <LogSettingsDialog
    v-model="showSettings"
    is-admin
    :polling-interval="requests.pollingInterval"
    :aliases="aliases"
    @update:polling-interval="requests.setPollingInterval"
    @edit-alias="editAlias"
    @logs-removed="requests.refresh"
  />
  <LogAliasDialog ref="aliasDialog" :aliases="aliases" />
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import CheckedSessionChips from '../components/CheckedSessionChips.vue'
import RequestDebugModal from '../components/RequestDebugModal.vue'
import ConcurrencyChips from '../components/requestLog/ConcurrencyChips.vue'
import LogAliasDialog from '../components/requestLog/LogAliasDialog.vue'
import LogSettingsDialog from '../components/requestLog/LogSettingsDialog.vue'
import { useLogDateRange } from '../composables/useLogDateRange'
import { useRequestLogs } from '../composables/useRequestLogs'
import { forwardProxyConfig } from '../composables/useSubscriptionAccounts'
import { useSubscriptionQuota } from '../composables/useSubscriptionQuota'
import { useToasts } from '../composables/useToasts'
import { useTrafficBars } from '../composables/useTrafficBars'
import { useUserAliases } from '../composables/useUserAliases'
import { api, type PortalDataScope, type RequestLog } from '../services/api'
import type { LogNames } from '../utils/requestLogDisplay'
import { loadStored, saveStored } from '../utils/storage'
import { canShowSubscriptionUsage } from '../utils/subscriptionAccounts'
import { periodName } from '../utils/trafficBars'
import BreakdownPanel from './requestLog/BreakdownPanel.vue'
import { useShownColumns } from './requestLog/columns'
import LogFilterBar from './requestLog/LogFilterBar.vue'
import LogTable from './requestLog/LogTable.vue'
import QuotaPanel from './requestLog/QuotaPanel.vue'
import TrafficPanel from './requestLog/TrafficPanel.vue'
import PageHeader from './PageHeader.vue'
import SegmentedButtons from './SegmentedButtons.vue'

const BREAKDOWN_KEY = 'newLogBreakdown'
const HEADER_HEIGHT = 40

const scope = defineModel<PortalDataScope>('scope', { required: true })

const { t } = useI18n()
const isAdmin = ref(true) // only they get the new UI

const units = computed(() =>
  (['day', 'week', 'month'] as const).map(value => ({ value, label: t(`nextLogs.${value}`) }))
)
const scopes = computed(() => [
  { value: 'all' as const, label: t('auth.scopeAll') },
  { value: 'admin' as const, label: t('auth.scopeAdmin') }
])
const period = reactive(useLogDateRange())

const quota = reactive(useSubscriptionQuota(isAdmin))
const quotaPanel = ref<InstanceType<typeof QuotaPanel> | null>(null)
const showQuota = computed(() => canShowSubscriptionUsage(forwardProxyConfig.value, true, quota.accounts.length))
const { showToast } = useToasts()
watch(
  () => quota.hideFailed,
  failed => {
    if (failed) showToast(t('forwardProxy.hideQuotaAccountFailed'), 'error')
  }
)

// New requests do not move the table while its rows are being read.
const openId = ref<string | null>(null)
const tableTop = ref<HTMLElement | null>(null)
const isScrolledDown = ref(false)
const followScroll = () => {
  isScrolledDown.value = !!tableTop.value && tableTop.value.getBoundingClientRect().top < HEADER_HEIGHT
}
onMounted(() => window.addEventListener('scroll', followScroll, { passive: true }))
onUnmounted(() => window.removeEventListener('scroll', followScroll))

const requests = reactive(
  useRequestLogs({
    scope,
    range: computed(() => period.range),
    showsNow: computed(() => period.isCurrent),
    refreshQuota: quota.refresh,
    onSubscriptionQuota: quota.receive,
    onLogEvent: (kind, payload) => quotaPanel.value?.observe(kind, payload),
    withViews: true,
    isReading: computed(() => openId.value !== null || isScrolledDown.value)
  })
)
watch(
  () => period.range,
  (_range, _previous, onCleanup) => {
    const timer = setTimeout(requests.openFirstPage, 100)
    onCleanup(() => clearTimeout(timer))
  }
)
watch([() => period.range, scope, () => requests.filters, () => requests.offset], () => {
  openId.value = null
})
const showWaiting = () => {
  openId.value = null
  requests.showWaitingRows()
  const isCalm = matchMedia('(prefers-reduced-motion: reduce)').matches
  window.scrollTo({ top: 0, behavior: isCalm ? 'auto' : 'smooth' })
}
const closeDetails = (event: KeyboardEvent) => {
  if (event.key === 'Escape' && !showRequest.value && !showSettings.value) openId.value = null
}
onMounted(() => window.addEventListener('keydown', closeDetails))
onUnmounted(() => window.removeEventListener('keydown', closeDetails))

const liveLabel = computed(() => {
  if (!requests.streamEnabled) return t('nextLogs.liveOff')
  return t(requests.isLive ? 'nextLogs.live' : 'nextLogs.connecting')
})
// Only the newest rows are known, so there is no number for later pages, past periods or filtered lists.
const running = computed(() => {
  const { channel, model, search, view } = requests.filters
  if (!period.isCurrent || requests.offset > 0 || channel || model || search || view !== 'all') return 0
  return [...requests.waitingRows, ...requests.logs].filter(({ status }) => status === 'pending').length
})

const bars = useTrafficBars({
  totalRequests: computed(() => requests.stats?.totalRequests),
  finished: computed(() => requests.finished),
  range: computed(() => period.range),
  unit: computed(() => period.unit),
  scope,
  showsNow: computed(() => period.isCurrent)
})
const showBreakdown = ref(loadStored<boolean>(BREAKDOWN_KEY) === true)
const toggleBreakdown = () => {
  showBreakdown.value = !showBreakdown.value
  saveStored(BREAKDOWN_KEY, showBreakdown.value)
}

const shownColumns = reactive(useShownColumns())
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
const openRequest = (item: RequestLog) => {
  openedRequest.value = item
  showRequest.value = true
}
</script>

<style scoped>
.live {
  display: flex;
  align-items: center;
  gap: 7px;
  height: 32px;
  padding: 0 8px;
  border-radius: 3px;
  color: var(--soft);
}

.live:hover {
  background: var(--panel);
}

.live i {
  width: 8px;
  height: 8px;
  background: var(--faint);
}

.live.connecting i {
  background: var(--warn);
}

.live.connected {
  color: var(--text);
}

.live.connected i {
  background: var(--good);
}

.running {
  color: var(--brand);
  font-variant-numeric: tabular-nums;
  font-weight: 600;
}

.space {
  flex: 1;
}

.date {
  display: flex;
  align-items: center;
}

.date b {
  min-width: 96px;
  font-weight: 600;
  text-align: center;
}

.overview {
  border: 1px solid var(--line);
  border-radius: 4px;
  background: var(--panel);
}

/* The numbers of the previous period, until those of the new one arrive. */
.stale :deep(:is(.sums, .bars, .breakdown)) {
  opacity: 0.45;
}

.panels {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
}

.panels.single {
  grid-template-columns: minmax(0, 1fr);
}

.quota {
  border-left: 1px solid var(--line);
}

@media (max-width: 1000px) {
  .panels {
    grid-template-columns: minmax(0, 1fr);
  }

  .quota {
    border-top: 1px solid var(--line);
    border-left: 0;
  }
}

@media (max-width: 760px) {
  .running,
  .space {
    display: none;
  }

  .date {
    margin-left: auto;
  }

  .scope {
    flex: 1;
  }
}
</style>

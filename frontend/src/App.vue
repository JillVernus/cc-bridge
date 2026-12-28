<template>
  <v-app :class="themeClass">
    <v-overlay
      :model-value="isAutoAuthenticating && !isInitialized"
      persistent
      class="align-center justify-center"
      scrim="black"
    >
      <v-card class="pa-6 text-center" max-width="400" rounded="lg">
        <v-progress-circular indeterminate :size="64" :width="6" color="primary" class="mb-4" />
        <div class="text-h6 mb-2">{{ t('app.verifyingSession') }}</div>
        <div class="text-body-2 text-medium-emphasis">{{ t('app.checkingPortalSession') }}</div>
      </v-card>
    </v-overlay>

    <LoginDialog v-if="showLoginDialog" :model-value="true" :loading="authLoading" :error="authError" @submit="handleLogin" />

    <v-app-bar elevation="0" :height="$vuetify.display.mobile ? 56 : 72" class="app-header">
      <template v-if="isAdmin" #prepend>
        <v-menu>
          <template #activator="{ props }">
            <div class="app-logo" v-bind="props" style="cursor: pointer" :title="t('common.settings')">
              <v-icon :size="$vuetify.display.mobile ? 22 : 32" color="white"> mdi-cog </v-icon>
            </div>
          </template>
          <v-list density="compact">
            <v-list-item @click="showPricingSettings = true">
              <template #prepend>
                <v-icon size="small">mdi-currency-usd</v-icon>
              </template>
              <v-list-item-title>{{ t('app.pricingSettings') }}</v-list-item-title>
            </v-list-item>
            <v-list-item @click="showModelAliasSettings = true">
              <template #prepend>
                <v-icon size="small">mdi-tag-multiple</v-icon>
              </template>
              <v-list-item-title>{{ t('modelAliases.title') }}</v-list-item-title>
            </v-list-item>
            <v-list-item @click="showRateLimitSettings = true">
              <template #prepend>
                <v-icon size="small">mdi-speedometer</v-icon>
              </template>
              <v-list-item-title>{{ t('app.rateLimitSettings') }}</v-list-item-title>
            </v-list-item>
            <v-list-item @click="showDebugLogSettings = true">
              <template #prepend>
                <v-icon size="small">mdi-bug</v-icon>
              </template>
              <v-list-item-title>{{ t('app.debugLogSettings') }}</v-list-item-title>
            </v-list-item>
            <v-list-item @click="showUserAgentSettings = true">
              <template #prepend>
                <v-icon size="small">mdi-account-box-outline</v-icon>
              </template>
              <v-list-item-title>{{ t('app.userAgentSettings') }}</v-list-item-title>
            </v-list-item>
            <v-list-item @click="showOutboundHeaderSettings = true">
              <template #prepend>
                <v-icon size="small">mdi-filter-remove-outline</v-icon>
              </template>
              <v-list-item-title>{{ t('app.outboundHeaderSettings') }}</v-list-item-title>
            </v-list-item>
            <v-list-item @click="showFailoverSettings = true">
              <template #prepend>
                <v-icon size="small">mdi-swap-horizontal</v-icon>
              </template>
              <v-list-item-title>{{ t('app.failoverSettings') }}</v-list-item-title>
            </v-list-item>
            <v-list-item @click="showForwardProxySettings = true">
              <template #prepend>
                <v-icon size="small">mdi-shield-lock-outline</v-icon>
              </template>
              <v-list-item-title>{{ t('forwardProxy.title') }}</v-list-item-title>
            </v-list-item>
            <v-list-item @click="showInvoiceSettings = true">
              <template #prepend>
                <v-icon size="small">mdi-file-document-edit-outline</v-icon>
              </template>
              <v-list-item-title>{{ t('app.invoiceSettings') }}</v-list-item-title>
            </v-list-item>
            <v-list-item @click="showBackupRestore = true">
              <template #prepend>
                <v-icon size="small">mdi-backup-restore</v-icon>
              </template>
              <v-list-item-title>{{ t('backup.title') }}</v-list-item-title>
            </v-list-item>
          </v-list>
        </v-menu>
      </template>

      <div class="header-title">
        <v-btn-toggle v-model="activeTab" mandatory class="nav-toggle">
          <v-btn
            v-if="canAccessTab('logs')"
            value="logs"
            class="nav-btn"
            :size="$vuetify.display.mobile ? 'small' : 'default'"
          >
            <v-icon start :size="$vuetify.display.mobile ? 16 : 20">mdi-format-list-bulleted</v-icon>
            <span class="nav-label">Logs</span>
          </v-btn>
          <v-btn
            v-if="canAccessTab('responses')"
            value="responses"
            class="nav-btn"
            :size="$vuetify.display.mobile ? 'small' : 'default'"
          >
            <v-icon start :size="$vuetify.display.mobile ? 16 : 20" icon="custom:codex" />
            <span class="nav-label">Codex</span>
          </v-btn>
          <v-btn
            v-if="canAccessTab('messages')"
            value="messages"
            class="nav-btn"
            :size="$vuetify.display.mobile ? 'small' : 'default'"
          >
            <v-icon start :size="$vuetify.display.mobile ? 16 : 20" icon="custom:claude" />
            <span class="nav-label">Claude</span>
          </v-btn>
          <v-btn
            v-if="canAccessTab('gemini')"
            value="gemini"
            class="nav-btn"
            :size="$vuetify.display.mobile ? 'small' : 'default'"
          >
            <v-icon start :size="$vuetify.display.mobile ? 16 : 20" icon="custom:gemini" />
            <span class="nav-label">Gemini</span>
          </v-btn>
          <v-btn
            v-if="canAccessTab('chat')"
            value="chat"
            class="nav-btn"
            :size="$vuetify.display.mobile ? 'small' : 'default'"
          >
            <v-icon start :size="$vuetify.display.mobile ? 16 : 20" icon="custom:openai" />
            <span class="nav-label">Chat</span>
          </v-btn>
          <v-btn
            v-if="canAccessTab('apikeys')"
            value="apikeys"
            class="nav-btn"
            :size="$vuetify.display.mobile ? 'small' : 'default'"
          >
            <v-icon start :size="$vuetify.display.mobile ? 16 : 20">mdi-key-variant</v-icon>
            <span class="nav-label">{{ t('apiKeys.tabTitle') }}</span>
          </v-btn>
          <v-btn
            v-if="canAccessTab('report')"
            value="report"
            class="nav-btn"
            :size="$vuetify.display.mobile ? 'small' : 'default'"
          >
            <v-icon start :size="$vuetify.display.mobile ? 16 : 20">mdi-chart-box-outline</v-icon>
            <span class="nav-label">{{ t('report.tabTitle') }}</span>
          </v-btn>
          <v-btn
            v-if="canAccessTab('credits')"
            value="credits"
            class="nav-btn"
            :size="$vuetify.display.mobile ? 'small' : 'default'"
          >
            <v-icon start :size="$vuetify.display.mobile ? 16 : 20">mdi-wallet-outline</v-icon>
            <span class="nav-label">{{ t('credits.title') }}</span>
          </v-btn>
          <v-btn
            v-if="canAccessTab('models')"
            value="models"
            class="nav-btn"
            :size="$vuetify.display.mobile ? 'small' : 'default'"
          >
            <v-icon start :size="$vuetify.display.mobile ? 16 : 20">mdi-tag-text-outline</v-icon>
            <span class="nav-label">{{ t('modelCatalog.tabTitle') }}</span>
          </v-btn>
          <v-btn
            v-if="canAccessTab('forward-proxy-discovery')"
            value="forward-proxy-discovery"
            class="nav-btn"
            :size="$vuetify.display.mobile ? 'small' : 'default'"
          >
            <v-icon start :size="$vuetify.display.mobile ? 16 : 20">mdi-radar</v-icon>
            <span class="nav-label">{{ t('forwardProxy.discoveryTabTitle') }}</span>
          </v-btn>
        </v-btn-toggle>
      </div>

      <v-spacer></v-spacer>

      <span v-if="appVersion" class="version-badge mr-2">{{ appVersion }}</span>

      <v-menu>
        <template #activator="{ props }">
          <v-btn icon variant="text" size="small" class="header-btn" v-bind="props" :title="t('theme.title')">
            <v-icon size="20">{{ currentTheme === 'minimal-dark' ? 'mdi-palette-outline' : 'mdi-palette' }}</v-icon>
          </v-btn>
        </template>
        <v-list density="compact" class="theme-menu">
          <v-list-subheader>{{ t('theme.title') }}</v-list-subheader>
          <v-list-item @click="setTheme('retro-light')" :active="currentTheme === 'retro-light'">
            <template #prepend>
              <v-icon size="small">mdi-white-balance-sunny</v-icon>
            </template>
            <v-list-item-title>{{ t('theme.retroLight') }}</v-list-item-title>
          </v-list-item>
          <v-list-item @click="setTheme('retro-dark')" :active="currentTheme === 'retro-dark'">
            <template #prepend>
              <v-icon size="small">mdi-weather-night</v-icon>
            </template>
            <v-list-item-title>{{ t('theme.retroDark') }}</v-list-item-title>
          </v-list-item>
          <v-list-item @click="setTheme('retro-deep-dark')" :active="currentTheme === 'retro-deep-dark'">
            <template #prepend>
              <v-icon size="small">mdi-weather-night-partly-cloudy</v-icon>
            </template>
            <v-list-item-title>{{ t('theme.retroDeepDark') }}</v-list-item-title>
          </v-list-item>
          <v-divider class="my-1" />
          <v-list-item @click="setTheme('minimal-dark')" :active="currentTheme === 'minimal-dark'">
            <template #prepend>
              <v-icon size="small">mdi-moon-waning-crescent</v-icon>
            </template>
            <v-list-item-title>{{ t('theme.minimalDark') }}</v-list-item-title>
          </v-list-item>
        </v-list>
      </v-menu>

      <v-btn
        icon
        variant="text"
        size="small"
        class="header-btn"
        @click="handleLogout"
        v-if="isAuthenticated"
        :title="t('app.logout')"
      >
        <v-icon size="20">mdi-logout</v-icon>
      </v-btn>
    </v-app-bar>

    <v-main>
      <v-container v-if="isAuthenticated" fluid class="pa-4 pa-md-6">
        <template v-if="activeTab === 'logs'">
          <v-card v-if="showGlobalStatsChart" elevation="0" class="global-chart-card mb-6">
            <GlobalStatsChart
              ref="globalStatsChartRef"
              :from="logsDateRange?.from"
              :to="logsDateRange?.to"
              :auto-refresh="logsPollingEnabled"
              :current-user-role="currentUser?.role"
              :admin-scope="logsAdminScope"
            />
            <div class="chart-collapse-btn">
              <v-btn
                icon
                size="x-small"
                variant="text"
                @click="showGlobalStatsChart = false"
                :title="t('common.close')"
              >
                <v-icon size="small">mdi-chevron-up</v-icon>
              </v-btn>
            </div>
          </v-card>
          <div v-else class="chart-expand-bar mb-4">
            <v-btn
              variant="text"
              size="small"
              @click="showGlobalStatsChart = true"
              prepend-icon="mdi-chart-line"
              class="expand-chart-btn"
            >
              {{ t('chart.view.traffic') }}
            </v-btn>
          </div>

          <RequestLogTable
            :current-user-role="currentUser?.role"
            v-model:admin-scope="logsAdminScope"
            @date-range-change="onLogsDateRangeChange"
            @polling-enabled-change="logsPollingEnabled = $event"
          />
        </template>

        <APIKeyManagement
          v-if="activeTab === 'apikeys'"
          :current-user-role="currentUser?.role"
          :current-user-id="currentUser?.id"
        />

        <CreditHistory v-if="activeTab === 'credits'" :current-user="currentUser" />

        <ReportView v-if="activeTab === 'report'" :current-user-role="currentUser?.role" />

        <ModelCatalog v-if="activeTab === 'models'" />

        <!-- Forward Proxy Discovery -->
        <ForwardProxyDiscoveryView v-if="activeTab === 'forward-proxy-discovery'" />

        <template
          v-if="
            activeTab !== 'logs' &&
            activeTab !== 'apikeys' &&
            activeTab !== 'credits' &&
            activeTab !== 'report' &&
            activeTab !== 'models' &&
            activeTab !== 'forward-proxy-discovery'
          "
        >
          <div class="stats-container mb-6">
            <v-row class="stat-cards-row">
              <v-col cols="6" sm="4">
                <div class="stat-card stat-card-info">
                  <div class="stat-card-icon">
                    <v-icon size="28">mdi-server-network</v-icon>
                  </div>
                  <div class="stat-card-content">
                    <div class="stat-card-value">{{ currentChannels.channels?.length || 0 }}</div>
                    <div class="stat-card-label">{{ t('stats.totalChannels') }}</div>
                    <div class="stat-card-desc">{{ t('stats.configuredChannels') }}</div>
                  </div>
                  <div class="stat-card-glow"></div>
                </div>
              </v-col>

              <v-col cols="6" sm="4">
                <div class="stat-card stat-card-success">
                  <div class="stat-card-icon">
                    <v-icon size="28">mdi-check-circle</v-icon>
                  </div>
                  <div class="stat-card-content">
                    <div class="stat-card-value">
                      {{ activeChannelCount }}<span class="stat-card-total">/{{ failoverChannelCount }}</span>
                    </div>
                    <div class="stat-card-label">{{ t('stats.activeChannels') }}</div>
                    <div class="stat-card-desc">{{ t('stats.failoverScheduling') }}</div>
                  </div>
                  <div class="stat-card-glow"></div>
                </div>
              </v-col>

              <v-col cols="6" sm="4">
                <div class="stat-card stat-card-emerald">
                  <div class="stat-card-icon">
                    <v-icon size="28">mdi-chart-line</v-icon>
                  </div>
                  <div class="stat-card-content">
                    <div class="stat-card-value">--</div>
                    <div class="stat-card-label">--</div>
                    <div class="stat-card-desc">--</div>
                  </div>
                  <div class="stat-card-glow"></div>
                </div>
              </v-col>
            </v-row>
          </div>

          <div class="action-bar mb-6">
            <div class="action-bar-left">
              <v-btn
                color="primary"
                size="large"
                @click="openAddChannelModal"
                prepend-icon="mdi-plus"
                class="action-btn action-btn-primary"
              >
                {{ t('actions.addChannel') }}
              </v-btn>
            </div>

            <div class="action-bar-right">
              <v-menu>
                <template v-slot:activator="{ props }">
                  <v-btn
                    v-bind="props"
                    variant="tonal"
                    size="large"
                    append-icon="mdi-chevron-down"
                    class="action-btn load-balance-btn"
                  >
                    <v-icon start size="20">mdi-tune</v-icon>
                    {{ currentChannels.loadBalance }}
                  </v-btn>
                </template>
                <v-list class="load-balance-menu" rounded="lg" elevation="8">
                  <v-list-subheader>{{ t('loadBalance.title') }}</v-list-subheader>
                  <v-list-item
                    @click="setLoadBalance('round-robin')"
                    :active="currentChannels.loadBalance === 'round-robin'"
                    rounded="lg"
                  >
                    <template v-slot:prepend>
                      <v-avatar color="info" size="36" variant="tonal">
                        <v-icon size="20">mdi-rotate-right</v-icon>
                      </v-avatar>
                    </template>
                    <v-list-item-title class="font-weight-medium">{{ t('loadBalance.roundRobin') }}</v-list-item-title>
                    <v-list-item-subtitle>{{ t('loadBalance.roundRobinDesc') }}</v-list-item-subtitle>
                  </v-list-item>
                  <v-list-item
                    @click="setLoadBalance('random')"
                    :active="currentChannels.loadBalance === 'random'"
                    rounded="lg"
                  >
                    <template v-slot:prepend>
                      <v-avatar color="secondary" size="36" variant="tonal">
                        <v-icon size="20">mdi-dice-6</v-icon>
                      </v-avatar>
                    </template>
                    <v-list-item-title class="font-weight-medium">{{ t('loadBalance.random') }}</v-list-item-title>
                    <v-list-item-subtitle>{{ t('loadBalance.randomDesc') }}</v-list-item-subtitle>
                  </v-list-item>
                  <v-list-item
                    @click="setLoadBalance('failover')"
                    :active="currentChannels.loadBalance === 'failover'"
                    rounded="lg"
                  >
                    <template v-slot:prepend>
                      <v-avatar color="warning" size="36" variant="tonal">
                        <v-icon size="20">mdi-backup-restore</v-icon>
                      </v-avatar>
                    </template>
                    <v-list-item-title class="font-weight-medium">{{ t('loadBalance.failover') }}</v-list-item-title>
                    <v-list-item-subtitle>{{ t('loadBalance.failoverDesc') }}</v-list-item-subtitle>
                  </v-list-item>
                </v-list>
              </v-menu>
            </div>
          </div>

          <ChannelOrchestration
            v-if="currentChannels.channels?.length"
            ref="channelOrchestrationRef"
            :channels="currentChannels.channels"
            :current-channel-index="currentChannels.current"
            :channel-type="currentPool"
            @edit="editChannel"
            @delete="deleteChannel"
            @refresh="refreshChannels"
            @error="showErrorToast"
            @success="showSuccessToast"
            class="mb-6"
          />

          <v-card v-if="!currentChannels.channels?.length" elevation="2" class="text-center pa-12" rounded="lg">
            <v-avatar size="120" color="primary" class="mb-6">
              <v-icon size="60" color="white">mdi-rocket-launch</v-icon>
            </v-avatar>
            <div class="text-h4 mb-4 font-weight-bold">{{ t('channel.noChannels') }}</div>
            <div class="text-subtitle-1 text-medium-emphasis mb-8">
              {{ t('channel.noChannelsDesc') }}
            </div>
            <v-btn
              color="primary"
              size="x-large"
              @click="openAddChannelModal"
              prepend-icon="mdi-plus"
              variant="elevated"
            >
              {{ t('actions.addFirstChannel') }}
            </v-btn>
          </v-card>
        </template>
      </v-container>
    </v-main>

    <AddChannelModal
      v-model:show="showAddChannelModal"
      :channel="editingChannel"
      :channel-type="currentPool"
      :all-channels="channelsByPool.messages.channels"
      :responses-channels="channelsByPool.responses.channels"
      :saving="isSavingChannel"
      @save="saveChannel"
    />

    <v-dialog v-model="showDeleteChannelConfirm" max-width="400">
      <v-card>
        <v-card-title class="text-error d-flex align-center">
          <v-icon class="mr-2" color="error">mdi-alert-circle</v-icon>
          {{ t('confirm.deleteChannel') }}
        </v-card-title>
        <v-card-text>{{ t('channel.deleteConfirm') }}</v-card-text>
        <v-card-actions>
          <v-spacer />
          <v-btn variant="text" @click="showDeleteChannelConfirm = false" :disabled="isDeleting">{{
            t('common.cancel')
          }}</v-btn>
          <v-btn color="error" variant="flat" @click="confirmDeleteChannel" :loading="isDeleting">{{
            t('common.delete')
          }}</v-btn>
        </v-card-actions>
      </v-card>
    </v-dialog>

    <PricingSettings v-model="showPricingSettings" />

    <ModelAliasSettings v-model="showModelAliasSettings" />

    <RateLimitSettings v-model="showRateLimitSettings" />

    <DebugLogSettings v-model="showDebugLogSettings" />

    <UserAgentSettings v-model="showUserAgentSettings" />

    <OutboundHeaderSettings v-model="showOutboundHeaderSettings" />

    <FailoverSettings v-model="showFailoverSettings" />

    <ForwardProxySettings v-model="showForwardProxySettings" />

    <InvoiceSettings v-model="showInvoiceSettings" />

    <BackupRestoreDialog v-model="showBackupRestore" @notify="showToast" @restored="refreshChannels" />

    <v-snackbar
      v-for="toast in toasts"
      :key="toast.id"
      v-model="toast.show"
      :color="getToastColor(toast.type)"
      :timeout="3000"
      location="top right"
      variant="elevated"
    >
      <div class="d-flex align-center">
        <v-icon class="mr-3">{{ getToastIcon(toast.type) }}</v-icon>
        {{ toast.message }}
      </div>
    </v-snackbar>
  </v-app>
</template>

<script setup lang="ts">
import { ref, onMounted, onUnmounted, computed, watch } from 'vue'
import { useTheme } from 'vuetify'
import { useI18n } from 'vue-i18n'
import {
  api,
  ApiError,
  isChannelPool,
  type Channel,
  type ChannelPool,
  type CurrentUser,
  type PortalDataScope
} from './services/api'
import AddChannelModal from './components/AddChannelModal.vue'
import ChannelOrchestration from './components/ChannelOrchestration.vue'
import RequestLogTable from './components/RequestLogTable.vue'
import APIKeyManagement from './components/APIKeyManagement.vue'
import LoginDialog from './components/LoginDialog.vue'
import ModelCatalog from './components/ModelCatalog.vue'
import PricingSettings from './components/PricingSettings.vue'
import ModelAliasSettings from './components/ModelAliasSettings.vue'
import RateLimitSettings from './components/RateLimitSettings.vue'
import DebugLogSettings from './components/DebugLogSettings.vue'
import UserAgentSettings from './components/UserAgentSettings.vue'
import OutboundHeaderSettings from './components/OutboundHeaderSettings.vue'
import FailoverSettings from './components/FailoverSettings.vue'
import ForwardProxySettings from './components/ForwardProxySettings.vue'
import InvoiceSettings from './components/InvoiceSettings.vue'
import ForwardProxyDiscoveryView from './components/ForwardProxyDiscoveryView.vue'
import GlobalStatsChart from './components/GlobalStatsChart.vue'
import ReportView from './components/ReportView.vue'
import BackupRestoreDialog from './components/BackupRestoreDialog.vue'
import CreditHistory from './components/CreditHistory.vue'
import { useAppTheme } from './composables/useTheme'
import { useChannels, type NewChannel, type SaveChannelOptions } from './composables/useChannels'
import { canAccessTab as canUserAccessTab, type NavTab } from './utils/authNavigation'

// i18n
const { t } = useI18n()

const theme = useTheme()

const { init: initTheme } = useAppTheme()

const channelOrchestrationRef = ref<InstanceType<typeof ChannelOrchestration> | null>(null)

// The old 2s "refresh everything" loop was too chatty. We split it:
// - channel list refresh: moderate frequency
// - metrics refresh: lower frequency (since it can be heavier)
let channelsRefreshTimer: ReturnType<typeof setInterval> | null = null
let metricsRefreshTimer: ReturnType<typeof setInterval> | null = null
const CHANNELS_REFRESH_INTERVAL_MS = 5000
const METRICS_REFRESH_INTERVAL_MS = 15000

let channelsRefreshInFlight = false
let metricsRefreshInFlight = false

const activeTab = ref<
  | 'messages'
  | 'responses'
  | 'gemini'
  | 'chat'
  | 'logs'
  | 'apikeys'
  | 'credits'
  | 'report'
  | 'models'
  | 'forward-proxy-discovery'
>('logs')
const showAddChannelModal = ref(false)
const editingChannel = ref<Channel | null>(null)
const appVersion = ref('')
const showPricingSettings = ref(false)
const showModelAliasSettings = ref(false)
const showRateLimitSettings = ref(false)
const showDebugLogSettings = ref(false)
const showUserAgentSettings = ref(false)
const showOutboundHeaderSettings = ref(false)
const showFailoverSettings = ref(false)
const showForwardProxySettings = ref(false)
const showInvoiceSettings = ref(false)
const showBackupRestore = ref(false)
const showGlobalStatsChart = ref(false)

const globalStatsChartRef = ref<InstanceType<typeof GlobalStatsChart> | null>(null)

type LogDateRange = { from: string; to: string }
const logsDateRange = ref<LogDateRange | null>(null)
const logsAdminScope = ref<PortalDataScope>('all')
const onLogsDateRangeChange = (range: LogDateRange) => {
  logsDateRange.value = range
}

// Logs view: whether time-based polling is currently enabled.
// When SSE is active, RequestLogTable will emit polling-enabled-change=false,
// and the GlobalStatsChart will stop its own polling timer.
// Default: if user disabled SSE previously, start with polling enabled.
const logsPollingEnabled = ref<boolean>(localStorage.getItem('requestlog-sse-enabled') === 'false')

const showDeleteChannelConfirm = ref(false)
const pendingDelete = ref<{ pool: ChannelPool; channel: Channel } | null>(null)
const isDeleting = ref(false)

interface Toast {
  id: number
  message: string
  type: 'success' | 'error' | 'warning' | 'info'
  show?: boolean
}
const toasts = ref<Toast[]>([])
let toastId = 0

const currentChannelPool = computed<ChannelPool | null>(() => (isChannelPool(activeTab.value) ? activeTab.value : null))
const {
  channelsByPool,
  currentPool,
  currentChannels,
  activeCount: activeChannelCount,
  failoverCount: failoverChannelCount,
  isSaving: isSavingChannel,
  reset: resetAllChannels,
  refresh: refreshChannels,
  ensureResponsesLoaded,
  save,
  remove,
  setLoadBalance
} = useChannels({
  pool: currentChannelPool,
  notify: (message, type) => showToast(message, type),
  onError: error => handleAuthError(error)
})

const getToastColor = (type: string) => {
  const colorMap: Record<string, string> = {
    success: 'success',
    error: 'error',
    warning: 'warning',
    info: 'info'
  }
  return colorMap[type] || 'info'
}

const getToastIcon = (type: string) => {
  const iconMap: Record<string, string> = {
    success: 'mdi-check-circle',
    error: 'mdi-alert-circle',
    warning: 'mdi-alert',
    info: 'mdi-information'
  }
  return iconMap[type] || 'mdi-information'
}

const showToast = (message: string, type: 'success' | 'error' | 'warning' | 'info' = 'info') => {
  const toast: Toast = { id: ++toastId, message, type, show: true }
  toasts.value.push(toast)
  setTimeout(() => {
    const index = toasts.value.findIndex(t => t.id === toast.id)
    if (index > -1) toasts.value.splice(index, 1)
  }, 3000)
}

const showErrorToast = (message: string) => {
  showToast(message, 'error')
}

const showSuccessToast = (message: string) => {
  showToast(message, 'info')
}

const closeChannelForm = () => {
  showAddChannelModal.value = false
  editingChannel.value = null
}

const saveChannel = (channel: NewChannel, options?: SaveChannelOptions) => {
  const edited = editingChannel.value
  return save(channel, edited, {
    ...options,
    onSaved: () => {
      // The form can have been closed and opened for another channel in the meantime.
      if (editingChannel.value === edited) closeChannelForm()
    }
  })
}

const editChannel = async (channel: Channel) => {
  editingChannel.value = channel
  if (activeTab.value === 'messages') {
    await ensureResponsesLoaded()
    if (!isAuthenticated.value) return // the session ended meanwhile
  }
  showAddChannelModal.value = true
}

const deleteChannel = (channel: Channel) => {
  pendingDelete.value = { pool: currentPool.value, channel }
  showDeleteChannelConfirm.value = true
}

const closeDeleteConfirm = () => {
  showDeleteChannelConfirm.value = false
  pendingDelete.value = null
}

const confirmDeleteChannel = async () => {
  if (!pendingDelete.value) return

  isDeleting.value = true
  await remove(pendingDelete.value.pool, pendingDelete.value.channel)
  isDeleting.value = false
  closeDeleteConfirm()
}

const openAddChannelModal = async () => {
  editingChannel.value = null
  if (activeTab.value === 'messages') {
    await ensureResponsesLoaded()
    if (!isAuthenticated.value) return // the session ended meanwhile
  }
  showAddChannelModal.value = true
}

type ThemeOption = 'retro-light' | 'retro-dark' | 'retro-deep-dark' | 'minimal-dark'
const currentTheme = ref<ThemeOption>('retro-dark')

// Computed class for theme-specific scoped styles
const themeClass = computed(() => {
  return currentTheme.value === 'minimal-dark' ? 'theme-minimal' : 'theme-retro'
})

const setTheme = (themeName: ThemeOption) => {
  currentTheme.value = themeName

  // Set Vuetify theme and data-theme attribute
  if (themeName === 'retro-light') {
    theme.global.name.value = 'light'
    document.documentElement.dataset.theme = 'retro'
  } else if (themeName === 'retro-dark') {
    theme.global.name.value = 'dark'
    document.documentElement.dataset.theme = 'retro'
  } else if (themeName === 'retro-deep-dark') {
    theme.global.name.value = 'retroDeepDark'
    document.documentElement.dataset.theme = 'retro'
  } else if (themeName === 'minimal-dark') {
    theme.global.name.value = 'minimalDark'
    document.documentElement.dataset.theme = 'minimal'
  }

  localStorage.setItem('themeOption', themeName)
}

const currentUser = ref<CurrentUser | null>(null)
const isAuthenticated = computed(() => currentUser.value !== null)
const isAdmin = computed(() => currentUser.value?.role === 'admin')
const canAccessTab = (tab: NavTab) => canUserAccessTab(currentUser.value, tab)
const authError = ref('')
const authLoading = ref(false)
const isAutoAuthenticating = ref(true)
const isInitialized = ref(false)

const showLoginDialog = computed(() => isInitialized.value && !isAuthenticated.value && !isAutoAuthenticating.value)
let unsubscribeAuthInvalidated: (() => void) | null = null

const clearAuthenticatedSession = (message = t('auth.sessionExpired')) => {
  currentUser.value = null
  authError.value = message
  showInvoiceSettings.value = false
  // After the next login these would act on the pool of another page.
  closeChannelForm()
  closeDeleteConfirm()
  resetAllChannels()
  appVersion.value = ''
  activeTab.value = 'logs'
}

const autoAuthenticate = async () => {
  try {
    currentUser.value = await api.getMe()
    authError.value = ''
    return true
  } catch {
    currentUser.value = null
    authError.value = t('auth.enterCredentialsToContinue')
    return false
  } finally {
    isAutoAuthenticating.value = false
    isInitialized.value = true
  }
}

const handleLogin = async (credentials: { username: string; password: string }) => {
  authLoading.value = true
  authError.value = ''

  try {
    currentUser.value = await api.login(credentials.username, credentials.password)
    if (!canAccessTab(activeTab.value)) {
      activeTab.value = 'logs'
    }
    if (isAdmin.value && currentChannelPool.value) {
      await refreshChannels()
    }
    await loadVersion()
  } catch {
    currentUser.value = null
    resetAllChannels()
    authError.value = t('auth.invalidCredentials')
  } finally {
    authLoading.value = false
  }
}

const handleLogout = async () => {
  try {
    await api.logout()
  } catch (error) {
    console.warn('Logout failed:', error)
  }
  clearAuthenticatedSession(t('auth.enterCredentialsToContinue'))
  showToast(t('app.loggedOut'), 'info')
}

const handleAuthError = (error: any) => {
  const authFailure =
    error instanceof ApiError &&
    (error.status === 401 || (error.status === 403 && JSON.stringify(error.payload).toLowerCase().includes('csrf')))
  if (authFailure) {
    clearAuthenticatedSession()
  } else {
    showToast(`${t('common.error')}: ${error instanceof Error ? error.message : t('common.unknown')}`, 'error')
  }
}

const loadVersion = async () => {
  if (!isAdmin.value) return
  try {
    const versionInfo = await api.getVersion()
    appVersion.value = versionInfo.version
  } catch (e) {
    console.warn('Failed to fetch version:', e)
  }
}

const handleKeydown = (event: KeyboardEvent) => {
  const target = event.target as HTMLElement
  if (target.tagName === 'INPUT' || target.tagName === 'TEXTAREA' || target.isContentEditable) {
    return
  }

  if (event.key === 'Escape') {
    showAddChannelModal.value = false
    showDeleteChannelConfirm.value = false
    showPricingSettings.value = false
    showModelAliasSettings.value = false
    showRateLimitSettings.value = false
    showDebugLogSettings.value = false
    showUserAgentSettings.value = false
    showOutboundHeaderSettings.value = false
    showFailoverSettings.value = false
    showForwardProxySettings.value = false
    showInvoiceSettings.value = false
    showBackupRestore.value = false
    return
  }
}

onMounted(async () => {
  window.addEventListener('keydown', handleKeydown)
  document.addEventListener('visibilitychange', handleVisibilityChange)
  unsubscribeAuthInvalidated = api.onAuthInvalidated(() => {
    clearAuthenticatedSession()
  })

  initTheme()
  document.documentElement.lang = 'en'

  const savedTheme = localStorage.getItem('themeOption') as ThemeOption | null
  if (savedTheme && ['retro-light', 'retro-dark', 'retro-deep-dark', 'minimal-dark'].includes(savedTheme)) {
    setTheme(savedTheme)
  } else {
    setTheme('retro-dark')
  }

  const authenticated = await autoAuthenticate()

  if (authenticated) {
    if (isAdmin.value && currentChannelPool.value) {
      await refreshChannels()
    }
    startAutoRefresh()
    await loadVersion()
  }
})

const autoRefreshChannels = async () => {
  if (!isAuthenticated.value) return
  if (document.visibilityState === 'hidden') return
  if (!currentChannelPool.value) return
  if (channelsRefreshInFlight) return
  channelsRefreshInFlight = true
  try {
    await refreshChannels()
  } catch (error) {
    console.warn('auto-refresh channels failed:', error)
  } finally {
    channelsRefreshInFlight = false
  }
}

const autoRefreshMetrics = async () => {
  if (!isAuthenticated.value) return
  if (document.visibilityState === 'hidden') return
  if (!currentChannelPool.value) return
  const orchestration = channelOrchestrationRef.value
  if (!orchestration) return
  if (metricsRefreshInFlight) return
  metricsRefreshInFlight = true
  try {
    await Promise.all([orchestration.refreshMetrics(), orchestration.fetchOAuthQuotas()])
  } catch (error) {
    console.warn('auto-refresh metrics failed:', error)
  } finally {
    metricsRefreshInFlight = false
  }
}

const startAutoRefresh = () => {
  stopAutoRefresh()
  channelsRefreshTimer = setInterval(() => {
    void autoRefreshChannels()
  }, CHANNELS_REFRESH_INTERVAL_MS)
  metricsRefreshTimer = setInterval(() => {
    void autoRefreshMetrics()
  }, METRICS_REFRESH_INTERVAL_MS)
}

const stopAutoRefresh = () => {
  if (channelsRefreshTimer) {
    clearInterval(channelsRefreshTimer)
    channelsRefreshTimer = null
  }
  if (metricsRefreshTimer) {
    clearInterval(metricsRefreshTimer)
    metricsRefreshTimer = null
  }
}

watch(activeTab, async () => {
  if (isAuthenticated.value && !canAccessTab(activeTab.value)) {
    activeTab.value = 'logs'
    return
  }
  if (isAuthenticated.value && isAdmin.value) {
    await autoRefreshChannels()
    await autoRefreshMetrics()
  }
})

watch(isAuthenticated, newValue => {
  if (newValue) {
    startAutoRefresh()
  } else {
    stopAutoRefresh()
  }
})

const handleVisibilityChange = () => {
  if (document.visibilityState === 'hidden') {
    stopAutoRefresh()
    return
  }
  if (isAuthenticated.value) {
    startAutoRefresh()
    // Refresh once after returning to the tab so the UI isn't stale.
    void autoRefreshChannels()
    void autoRefreshMetrics()
  }
}

onUnmounted(() => {
  stopAutoRefresh()
  unsubscribeAuthInvalidated?.()
  unsubscribeAuthInvalidated = null
  window.removeEventListener('keydown', handleKeydown)
  document.removeEventListener('visibilitychange', handleVisibilityChange)
})
</script>

<style scoped>
/* =====================================================
   .theme-retro 🎮 Retro Pixel (Retro Pixel) theme style system
   Neo-Brutalism: square corners, thick black borders, hard shadows, monospace fonts
   ===================================================== */

.theme-retro .app-header {
  background: rgb(var(--v-theme-surface)) !important;
  border-bottom: 2px solid rgb(var(--v-theme-on-surface));
  transition: none;
  padding: 0 16px !important;
}

.theme-retro .v-theme--dark .app-header {
  background: rgb(var(--v-theme-surface)) !important;
  border-bottom: 2px solid rgba(255, 255, 255, 0.8);
}

.theme-retro .app-header :deep(.v-toolbar__prepend) {
  margin-inline-end: 4px !important;
}

.theme-retro .app-header .v-toolbar-title {
  overflow: hidden !important;
  min-width: 0 !important;
  flex: 1 !important;
}

.theme-retro .app-header :deep(.v-toolbar__content) {
  overflow: visible !important;
}

.theme-retro .app-header :deep(.v-toolbar__content > .v-toolbar-title) {
  min-width: 0 !important;
  margin-inline-start: 0 !important;
  margin-inline-end: auto !important;
}

.theme-retro .app-header :deep(.v-toolbar-title__placeholder) {
  width: 100%;
  overflow: hidden;
  white-space: nowrap;
  text-overflow: ellipsis;
}

.theme-retro .app-logo {
  width: 42px;
  height: 42px;
  display: flex;
  align-items: center;
  justify-content: center;
  background: rgb(var(--v-theme-primary));
  border: 2px solid rgb(var(--v-theme-on-surface));
  box-shadow: 3px 3px 0 0 rgb(var(--v-theme-on-surface));
  margin-right: 8px;
  transition: all 0.1s ease;
}

.theme-retro .app-logo:hover {
  transform: translate(-1px, -1px);
  box-shadow: 4px 4px 0 0 rgb(var(--v-theme-on-surface));
}

.theme-retro .app-logo:active {
  transform: translate(2px, 2px);
  box-shadow: none;
}

.theme-retro .v-theme--dark .app-logo {
  border-color: rgba(255, 255, 255, 0.8);
  box-shadow: 3px 3px 0 0 rgba(255, 255, 255, 0.8);
}

.theme-retro .v-theme--dark .app-logo:hover {
  box-shadow: 4px 4px 0 0 rgba(255, 255, 255, 0.8);
}

.theme-retro .v-theme--dark .app-logo:active {
  box-shadow: none;
}

.theme-retro .header-title {
  display: flex;
  align-items: center;
}

.theme-retro .nav-toggle {
  border: 2px solid rgb(var(--v-theme-on-surface)) !important;
  box-shadow: 3px 3px 0 0 rgb(var(--v-theme-on-surface)) !important;
  border-radius: 0 !important;
  background: rgb(var(--v-theme-surface)) !important;
}

.theme-retro .v-theme--dark .nav-toggle {
  border-color: rgba(255, 255, 255, 0.7) !important;
  box-shadow: 3px 3px 0 0 rgba(255, 255, 255, 0.7) !important;
}

.theme-retro .nav-btn {
  border-radius: 0 !important;
  text-transform: none !important;
  font-weight: 600 !important;
  letter-spacing: 0 !important;
  border: none !important;
  min-width: 0 !important;
}

.theme-retro .nav-btn:not(:last-child) {
  border-right: 2px solid rgb(var(--v-theme-on-surface)) !important;
}

.theme-retro .v-theme--dark .nav-btn:not(:last-child) {
  border-right-color: rgba(255, 255, 255, 0.5) !important;
}

.theme-retro .nav-toggle .nav-btn.v-btn--active {
  background: rgb(var(--v-theme-primary)) !important;
  color: white !important;
}

.theme-retro .nav-toggle .nav-btn:not(.v-btn--active):hover {
  background: rgba(var(--v-theme-primary), 0.1) !important;
}

/* The tabs scroll when they do not fit, so that the theme and logout buttons stay on the screen. */
.header-title {
  min-width: 0;
}

.header-title .nav-toggle {
  max-width: 100%;
  overflow-x: auto;
  scrollbar-width: none;
}

/* Nav tabs read as icons only and unfurl their label on hover, so nine tabs stop eating the
   header. The label is clipped rather than removed, so screen readers still announce it. */
.nav-toggle .nav-btn {
  flex-shrink: 0;
  min-width: 0;
  padding-inline: 12px;
}

/* Named rather than matched as a bare span: the custom vendor icons render as spans too, and
   VIcon makes them its own root, so they carry this component's scope attribute as well. */
.nav-toggle .nav-btn .nav-label {
  display: inline-block;
  max-width: 0;
  overflow: hidden;
  opacity: 0;
  white-space: nowrap;
  transition:
    max-width 0.2s ease,
    opacity 0.2s ease;
}

.nav-toggle .nav-btn:hover .nav-label,
.nav-toggle .nav-btn:focus-visible .nav-label {
  max-width: 140px;
  opacity: 1;
}

/* The icon's trailing gap belongs to the label, so it appears with it */
.nav-toggle .nav-btn :deep(.v-icon--start) {
  margin-inline-end: 0;
  transition: margin-inline-end 0.2s ease;
}

.nav-toggle .nav-btn:hover :deep(.v-icon--start),
.nav-toggle .nav-btn:focus-visible :deep(.v-icon--start) {
  margin-inline-end: 8px;
}

.theme-retro .version-badge {
  font-size: 12px;
  font-weight: 600;
  color: rgba(var(--v-theme-on-surface), 0.6);
  background: rgba(var(--v-theme-on-surface), 0.08);
  padding: 2px 8px;
  border: 1px solid rgba(var(--v-theme-on-surface), 0.2);
  font-family: 'Courier New', monospace;
}

.theme-retro .header-btn {
  border: 2px solid rgb(var(--v-theme-on-surface)) !important;
  box-shadow: 2px 2px 0 0 rgb(var(--v-theme-on-surface)) !important;
  margin-left: 4px;
  transition: all 0.1s ease !important;
}

.theme-retro .v-theme--dark .header-btn {
  border-color: rgba(255, 255, 255, 0.6) !important;
  box-shadow: 2px 2px 0 0 rgba(255, 255, 255, 0.6) !important;
}

.theme-retro .header-btn:hover {
  background: rgba(var(--v-theme-primary), 0.1);
  transform: translate(-1px, -1px);
  box-shadow: 3px 3px 0 0 rgb(var(--v-theme-on-surface)) !important;
}

.theme-retro .header-btn:active {
  transform: translate(2px, 2px) !important;
  box-shadow: none !important;
}

.theme-retro .stat-cards-row {
  margin-top: -8px;
}

.theme-retro .global-chart-card {
  position: relative;
  background: rgb(var(--v-theme-surface));
  border: 2px solid rgb(var(--v-theme-on-surface));
  box-shadow: 6px 6px 0 0 rgb(var(--v-theme-on-surface));
}

.theme-retro .v-theme--dark .global-chart-card {
  border-color: rgba(255, 255, 255, 0.8);
  box-shadow: 6px 6px 0 0 rgba(255, 255, 255, 0.8);
}

.theme-retro .chart-collapse-btn {
  position: absolute;
  top: 4px;
  right: 4px;
  z-index: 2;
}

.theme-retro .chart-expand-bar {
  display: flex;
  justify-content: center;
  padding: 4px;
  background: rgba(var(--v-theme-surface-variant), 0.3);
  border: 2px dashed rgb(var(--v-theme-on-surface));
  border-radius: 0;
  opacity: 0.7;
  transition: all 0.2s ease;
}

.theme-retro .chart-expand-bar:hover {
  opacity: 1;
  background: rgba(var(--v-theme-surface-variant), 0.5);
}

.theme-retro .v-theme--dark .chart-expand-bar {
  border-color: rgba(255, 255, 255, 0.5);
}

.theme-retro .expand-chart-btn {
  text-transform: none !important;
  font-weight: 500 !important;
  letter-spacing: 0 !important;
}

.theme-retro .stat-card {
  position: relative;
  display: flex;
  align-items: center;
  gap: 16px;
  padding: 20px;
  margin: 2px;
  background: rgb(var(--v-theme-surface));
  border: 2px solid rgb(var(--v-theme-on-surface));
  box-shadow: 6px 6px 0 0 rgb(var(--v-theme-on-surface));
  transition: all 0.1s ease;
  overflow: hidden;
  min-height: 100px;
}
.theme-retro .stat-card:hover {
  transform: translate(-2px, -2px);
  box-shadow: 8px 8px 0 0 rgb(var(--v-theme-on-surface));
  border: 2px solid rgb(var(--v-theme-on-surface));
}

.theme-retro .stat-card:active {
  transform: translate(2px, 2px);
  box-shadow: 2px 2px 0 0 rgb(var(--v-theme-on-surface));
}

.theme-retro .v-theme--dark .stat-card {
  background: rgb(var(--v-theme-surface));
  border-color: rgba(255, 255, 255, 0.8);
  box-shadow: 6px 6px 0 0 rgba(255, 255, 255, 0.8);
}
.theme-retro .v-theme--dark .stat-card:hover {
  box-shadow: 8px 8px 0 0 rgba(255, 255, 255, 0.8);
  border-color: rgba(255, 255, 255, 0.8);
}

.theme-retro .v-theme--dark .stat-card:active {
  box-shadow: 2px 2px 0 0 rgba(255, 255, 255, 0.8);
}

.theme-retro .stat-card-icon {
  width: 56px;
  height: 56px;
  display: flex;
  align-items: center;
  justify-content: center;
  flex-shrink: 0;
  border: 2px solid rgb(var(--v-theme-on-surface));
  background: rgba(var(--v-theme-primary), 0.15);
  transition: transform 0.1s ease;
}

.theme-retro .v-theme--dark .stat-card-icon {
  border-color: rgba(255, 255, 255, 0.6);
}

.theme-retro .stat-card:hover .stat-card-icon {
  transform: scale(1.05);
}

.theme-retro .stat-card-content {
  flex: 1;
  min-width: 0;
}

.theme-retro .stat-card-value {
  font-size: 1.75rem;
  font-weight: 700;
  line-height: 1.2;
  letter-spacing: -0.5px;
}

.theme-retro .stat-card-total {
  font-size: 1rem;
  font-weight: 500;
  opacity: 0.6;
}

.theme-retro .stat-card-label {
  font-size: 0.875rem;
  font-weight: 600;
  margin-top: 2px;
  opacity: 0.85;
  text-transform: uppercase;
}

.theme-retro .stat-card-desc {
  font-size: 0.75rem;
  opacity: 0.6;
  margin-top: 2px;
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.theme-retro .stat-card-glow {
  display: none;
}

.theme-retro .stat-card-info .stat-card-icon {
  background: #3b82f6;
  color: white;
}
.theme-retro .stat-card-info .stat-card-value {
  color: #3b82f6;
}
.theme-retro .v-theme--dark .stat-card-info .stat-card-value {
  color: #60a5fa;
}

.theme-retro .stat-card-success .stat-card-icon {
  background: #10b981;
  color: white;
}
.theme-retro .stat-card-success .stat-card-value {
  color: #10b981;
}
.theme-retro .v-theme--dark .stat-card-success .stat-card-value {
  color: #34d399;
}

.theme-retro .stat-card-primary .stat-card-icon {
  background: #6366f1;
  color: white;
}
.theme-retro .stat-card-primary .stat-card-value {
  color: #6366f1;
}
.theme-retro .v-theme--dark .stat-card-primary .stat-card-value {
  color: #818cf8;
}

.theme-retro .stat-card-emerald .stat-card-icon {
  background: #059669;
  color: white;
}
.theme-retro .stat-card-emerald .stat-card-value {
  color: #059669;
}
.theme-retro .v-theme--dark .stat-card-emerald .stat-card-value {
  color: #34d399;
}

/* =========================================
   .theme-retro Retro Pixel theme - global style overrides
   ========================================= */

.theme-retro.v-theme--light {
  background-color: #fffbeb !important;
  font-family: 'Courier New', Consolas, monospace !important;
}

.theme-retro.v-theme--light .v-main {
  background-color: #fffbeb !important;
}

/* Retro Dark themes - use Vuetify theme background */
.theme-retro.v-theme--dark {
  font-family: 'Courier New', Consolas, monospace !important;
}

.theme-retro.v-theme--dark .v-main {
  background-color: rgb(var(--v-theme-background)) !important;
}

.theme-retro .stat-card-icon .v-icon {
  color: white !important;
}

.theme-retro .stat-card-emerald .stat-card-icon .v-icon {
  color: white !important;
}

.theme-retro .action-btn-primary {
  background: rgb(var(--v-theme-primary)) !important;
  border: 2px solid rgb(var(--v-theme-on-surface)) !important;
  box-shadow: 4px 4px 0 0 rgb(var(--v-theme-on-surface)) !important;
  color: white !important;
}

.theme-retro .action-btn-primary:hover {
  transform: translate(-1px, -1px);
  box-shadow: 5px 5px 0 0 rgb(var(--v-theme-on-surface)) !important;
}

.theme-retro .action-btn-primary:active {
  transform: translate(2px, 2px) !important;
  box-shadow: none !important;
}

.theme-retro .v-theme--dark .action-btn-primary {
  border-color: rgba(255, 255, 255, 0.8) !important;
  box-shadow: 4px 4px 0 0 rgba(255, 255, 255, 0.8) !important;
}

.theme-retro .channel-orchestration {
  background: transparent !important;
  box-shadow: none !important;
  border: none !important;
}

.theme-retro .channel-list .channel-row {
  background: rgb(var(--v-theme-surface)) !important;
  margin-bottom: 0;
  padding: 14px 12px 14px 28px !important;
  border: 2px solid rgb(var(--v-theme-on-surface)) !important;
  box-shadow: 4px 4px 0 0 rgb(var(--v-theme-on-surface)) !important;
  min-height: 48px !important;
  position: relative;
}

.theme-retro .v-theme--dark .channel-list .channel-row {
  border-color: rgba(255, 255, 255, 0.7) !important;
  box-shadow: 4px 4px 0 0 rgba(255, 255, 255, 0.7) !important;
}

.theme-retro .channel-list .channel-row:active {
  transform: translate(2px, 2px);
  box-shadow: none !important;
  transition: transform 0.1s;
}

.theme-retro .channel-row .priority-number {
  position: absolute !important;
  top: -1px !important;
  left: -1px !important;
  background: rgb(var(--v-theme-surface)) !important;
  color: rgb(var(--v-theme-on-surface)) !important;
  font-size: 10px !important;
  font-weight: 700 !important;
  padding: 2px 8px !important;
  border: 1px solid rgb(var(--v-theme-on-surface)) !important;
  border-top: none !important;
  border-left: none !important;
  width: auto !important;
  height: auto !important;
  margin: 0 !important;
  box-shadow: none !important;
  text-transform: uppercase;
}

.theme-retro .v-theme--dark .channel-row .priority-number {
  border-color: rgba(255, 255, 255, 0.5) !important;
}

.theme-retro .drag-handle {
  opacity: 0.3;
  padding: 8px;
  margin-left: -8px;
}

.theme-retro .channel-name {
  font-size: 14px !important;
  font-weight: 700 !important;
  color: rgb(var(--v-theme-on-surface));
}

.theme-retro .channel-name .text-caption.text-medium-emphasis {
  background: rgb(var(--v-theme-surface-variant));
  padding: 2px 6px;
  font-size: 10px !important;
  font-weight: 600;
  color: rgb(var(--v-theme-on-surface)) !important;
  border: 1px solid rgb(var(--v-theme-on-surface));
  text-transform: uppercase;
}

.theme-retro .v-theme--dark .channel-name .text-caption.text-medium-emphasis {
  border-color: rgba(255, 255, 255, 0.5);
}

.theme-retro .channel-name .text-disabled {
  display: none !important;
}

.theme-retro .channel-metrics,
.theme-retro .channel-keys {
  display: none !important;
}

.theme-retro .inactive-pool {
  background: rgb(var(--v-theme-surface)) !important;
  border: 2px dashed rgb(var(--v-theme-on-surface)) !important;
  padding: 8px !important;
  margin-top: 12px;
}

.theme-retro .v-theme--dark .inactive-pool {
  border-color: rgba(255, 255, 255, 0.5) !important;
}

.theme-retro .inactive-channel-row {
  background: rgb(var(--v-theme-surface)) !important;
  margin: 6px !important;
  padding: 12px !important;
  border: 2px solid rgb(var(--v-theme-on-surface)) !important;
  box-shadow: 3px 3px 0 0 rgb(var(--v-theme-on-surface)) !important;
}

.theme-retro .v-theme--dark .inactive-channel-row {
  border-color: rgba(255, 255, 255, 0.6) !important;
  box-shadow: 3px 3px 0 0 rgba(255, 255, 255, 0.6) !important;
}

.theme-retro .inactive-channel-row .channel-info-main {
  color: rgb(var(--v-theme-on-surface)) !important;
  font-weight: 600;
}

.theme-retro .action-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  padding: 16px 20px;
  background: rgb(var(--v-theme-surface));
  border: 2px solid rgb(var(--v-theme-on-surface));
  box-shadow: 6px 6px 0 0 rgb(var(--v-theme-on-surface));
}

.theme-retro .v-theme--dark .action-bar {
  background: rgb(var(--v-theme-surface));
  border-color: rgba(255, 255, 255, 0.8);
  box-shadow: 6px 6px 0 0 rgba(255, 255, 255, 0.8);
}

.theme-retro .action-bar-left {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px;
}

.theme-retro .action-bar-right {
  display: flex;
  align-items: center;
}

.theme-retro .action-btn {
  font-weight: 600;
  letter-spacing: 0.3px;
  text-transform: uppercase;
  transition: all 0.1s ease;
  border: 2px solid rgb(var(--v-theme-on-surface)) !important;
  box-shadow: 4px 4px 0 0 rgb(var(--v-theme-on-surface)) !important;
}

.theme-retro .v-theme--dark .action-btn {
  border-color: rgba(255, 255, 255, 0.7) !important;
  box-shadow: 4px 4px 0 0 rgba(255, 255, 255, 0.7) !important;
}

.theme-retro .action-btn:hover {
  transform: translate(-1px, -1px);
  box-shadow: 5px 5px 0 0 rgb(var(--v-theme-on-surface)) !important;
}

.theme-retro .action-btn:active {
  transform: translate(2px, 2px) !important;
  box-shadow: none !important;
}

.theme-retro .load-balance-btn {
  text-transform: uppercase;
}

.theme-retro .load-balance-menu {
  min-width: 300px;
  padding: 8px;
  border: 2px solid rgb(var(--v-theme-on-surface)) !important;
  box-shadow: 4px 4px 0 0 rgb(var(--v-theme-on-surface)) !important;
}

.theme-retro .v-theme--dark .load-balance-menu {
  border-color: rgba(255, 255, 255, 0.7) !important;
  box-shadow: 4px 4px 0 0 rgba(255, 255, 255, 0.7) !important;
}

.theme-retro .load-balance-menu .v-list-item {
  margin-bottom: 4px;
  padding: 12px 16px;
}

.theme-retro .load-balance-menu .v-list-item:last-child {
  margin-bottom: 0;
}

/* =========================================
   .theme-retro mobile-only styles (≤600px)
   ========================================= */
@media (max-width: 600px) {
  .theme-retro .app-header {
    padding: 0 12px !important;
    background: rgb(var(--v-theme-surface)) !important;
    border-bottom: 2px solid rgb(var(--v-theme-on-surface)) !important;
    box-shadow: none !important;
  }

  .theme-retro .v-theme--dark .app-header {
    border-bottom-color: rgba(255, 255, 255, 0.7) !important;
  }

  .theme-retro .app-logo {
    width: 32px;
    height: 32px;
    margin-right: 8px;
    box-shadow: 2px 2px 0 0 rgb(var(--v-theme-on-surface));
  }

  .theme-retro .v-theme--dark .app-logo {
    box-shadow: 2px 2px 0 0 rgba(255, 255, 255, 0.7);
  }

  .theme-retro .nav-toggle {
    box-shadow: 2px 2px 0 0 rgb(var(--v-theme-on-surface)) !important;
  }

  .theme-retro .v-theme--dark .nav-toggle {
    box-shadow: 2px 2px 0 0 rgba(255, 255, 255, 0.7) !important;
  }

  .theme-retro .nav-btn {
    min-width: 0 !important;
    padding: 0 8px !important;
    min-height: 44px !important; /* Touch-friendly */
  }

  /* Touch-friendly header buttons */
  .theme-retro .header-btn {
    min-width: 44px !important;
    min-height: 44px !important;
  }

  .theme-retro .stat-card {
    padding: 14px 12px;
    gap: 10px;
    min-height: auto;
    background: rgb(var(--v-theme-surface)) !important;
    box-shadow: 4px 4px 0 0 rgb(var(--v-theme-on-surface)) !important;
    border: 2px solid rgb(var(--v-theme-on-surface)) !important;
  }

  .theme-retro .v-theme--dark .stat-card {
    box-shadow: 4px 4px 0 0 rgba(255, 255, 255, 0.7) !important;
    border-color: rgba(255, 255, 255, 0.7) !important;
  }

  .theme-retro .stat-card-icon {
    width: 36px;
    height: 36px;
  }

  .theme-retro .stat-card-icon .v-icon {
    font-size: 18px !important;
  }

  .theme-retro .stat-card-value {
    font-size: 1.35rem;
    font-weight: 800 !important;
    line-height: 1.2;
    color: rgb(var(--v-theme-on-surface));
    letter-spacing: -0.5px;
  }

  .theme-retro .stat-card-label {
    font-size: 0.7rem;
    color: rgba(var(--v-theme-on-surface), 0.6);
    font-weight: 500;
    text-transform: uppercase;
  }

  .theme-retro .stat-card-desc {
    display: none;
  }

  .theme-retro .stat-cards-row {
    margin-bottom: 12px !important;
  }

  .theme-retro .stat-cards-row .v-col {
    padding: 4px !important;
  }

  .theme-retro .action-bar {
    flex-direction: column;
    gap: 10px;
    padding: 12px !important;
    box-shadow: 4px 4px 0 0 rgb(var(--v-theme-on-surface)) !important;
  }

  .theme-retro .v-theme--dark .action-bar {
    box-shadow: 4px 4px 0 0 rgba(255, 255, 255, 0.7) !important;
  }

  .theme-retro .action-bar-left {
    width: 100%;
    display: grid;
    grid-template-columns: 1fr 1fr;
    gap: 8px;
  }

  .theme-retro .action-bar-left .action-btn {
    width: 100%;
    justify-content: center;
    min-height: 44px !important; /* Touch-friendly */
  }

  .theme-retro .action-bar-left .action-btn:nth-child(3) {
    grid-column: 1 / -1;
  }

  .theme-retro .action-bar-right {
    width: 100%;
  }

  .theme-retro .action-bar-right .load-balance-btn {
    width: 100%;
    justify-content: center;
  }

  .theme-retro .channel-orchestration .v-card-title {
    display: none !important;
  }

  .theme-retro .channel-orchestration > .v-divider {
    display: none !important;
  }

  .theme-retro .channel-orchestration .px-4.pt-3.pb-2 > .d-flex.mb-2 {
    display: none !important;
  }

  .theme-retro .channel-list .channel-row:active {
    transform: translate(2px, 2px);
    box-shadow: none !important;
    transition: transform 0.1s;
  }

  .theme-retro .v-chip {
    font-weight: 600;
    border: 1px solid rgb(var(--v-theme-on-surface));
    text-transform: uppercase;
  }

  .theme-retro .v-theme--dark .v-chip {
    border-color: rgba(255, 255, 255, 0.5);
  }

  .theme-retro .channel-orchestration .v-divider {
    display: none !important;
  }
}

@media (max-width: 600px) {
  .version-badge {
    display: none;
  }
}

.theme-retro .pulse-animation {
  animation: pixel-blink 1s step-end infinite;
}

@keyframes pixel-blink {
  0%,
  100% {
    opacity: 1;
  }
  50% {
    opacity: 0.7;
  }
}

@media (min-width: 768px) {
  .theme-retro .app-header {
    padding: 0 24px !important;
  }
}

@media (min-width: 1024px) {
  .theme-retro .app-header {
    padding: 0 32px !important;
  }
}

.theme-retro .d-contents {
  display: contents;
}

.theme-retro .channel-col {
  transition: all 0.2s ease;
  max-width: 640px;
}

.theme-retro .channel-list-enter-active,
.theme-retro .channel-list-leave-active {
  transition: all 0.2s ease;
}

.theme-retro .channel-list-enter-from {
  opacity: 0;
  transform: translateY(10px);
}

.theme-retro .channel-list-leave-to {
  opacity: 0;
  transform: translateY(-10px);
}

.theme-retro .channel-list-move {
  transition: transform 0.2s ease;
}

/* =====================================================
   🌙 Minimal theme (Minimal Theme) text
   Clean, modern styling - overrides retro defaults
   ===================================================== */

/* Header - minimal clean style */
.theme-minimal .app-header {
  border-bottom: 1px solid rgba(255, 255, 255, 0.1) !important;
  backdrop-filter: blur(10px);
}

.theme-minimal .app-logo {
  border: none !important;
  box-shadow: none !important;
  border-radius: 10px !important;
}

.theme-minimal .app-logo:hover {
  transform: scale(1.05) !important;
  box-shadow: none !important;
}

.theme-minimal .app-logo:active {
  transform: scale(0.95) !important;
}

/* Nav toggle - minimal */
.theme-minimal .nav-toggle {
  border: 1px solid rgba(255, 255, 255, 0.1) !important;
  box-shadow: none !important;
  border-radius: 10px !important;
  background: rgba(255, 255, 255, 0.05) !important;
}

.theme-minimal .nav-btn {
  border-radius: 8px !important;
  border: none !important;
}

.theme-minimal .nav-btn:not(:last-child) {
  border-right: none !important;
}

/* Header buttons - minimal */
.theme-minimal .header-btn {
  border: none !important;
  box-shadow: none !important;
  border-radius: 8px !important;
}

.theme-minimal .header-btn:hover {
  transform: none !important;
  box-shadow: none !important;
  background: rgba(255, 255, 255, 0.1) !important;
}

.theme-minimal .header-btn:active {
  transform: none !important;
}

/* Version badge - minimal */
.theme-minimal .version-badge {
  font-family: system-ui, sans-serif !important;
  border-radius: 6px !important;
  border: none !important;
  background: rgba(255, 255, 255, 0.1) !important;
}

/* Stat cards - minimal with soft shadows */
.theme-minimal .stat-card {
  border: none !important;
  box-shadow:
    0 4px 6px -1px rgba(0, 0, 0, 0.1),
    0 2px 4px -1px rgba(0, 0, 0, 0.06) !important;
  border-radius: 12px !important;
  transition: all 0.2s ease !important;
  padding: 20px 24px !important;
}

.theme-minimal .stat-card:hover {
  transform: translateY(-2px) !important;
  box-shadow:
    0 10px 15px -3px rgba(0, 0, 0, 0.1),
    0 4px 6px -2px rgba(0, 0, 0, 0.05) !important;
}

.theme-minimal .stat-card:active {
  transform: translateY(0) !important;
}

.theme-minimal .stat-card-icon {
  border: none !important;
  border-radius: 10px !important;
}

/* Global chart card - minimal */
.theme-minimal .global-chart-card {
  border: none !important;
  box-shadow: 0 4px 6px -1px rgba(0, 0, 0, 0.1) !important;
  border-radius: 12px !important;
}

.theme-minimal .chart-expand-bar {
  border: 1px dashed rgba(255, 255, 255, 0.2) !important;
  border-radius: 8px !important;
}

/* Action bar - minimal */
.theme-minimal .action-bar {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  border: none !important;
  box-shadow: 0 4px 6px -1px rgba(0, 0, 0, 0.1) !important;
  border-radius: 12px !important;
  padding: 16px;
  background: rgb(var(--v-theme-surface));
}

.theme-minimal .action-bar-left {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 12px;
}

.theme-minimal .action-bar-right {
  display: flex;
  align-items: center;
}

.theme-minimal .action-btn {
  border: none !important;
  box-shadow: none !important;
  border-radius: 8px !important;
  text-transform: none !important;
}

.theme-minimal .action-btn:hover {
  transform: none !important;
  box-shadow: none !important;
}

.theme-minimal .action-btn:active {
  transform: none !important;
}

.theme-minimal .action-btn-primary {
  border: none !important;
  box-shadow: none !important;
}

.theme-minimal .action-btn-primary:hover {
  box-shadow: 0 4px 6px -1px rgba(0, 0, 0, 0.1) !important;
}

/* Load balance menu - minimal */
.theme-minimal .load-balance-menu {
  border: 1px solid rgba(255, 255, 255, 0.1) !important;
  box-shadow: 0 10px 40px rgba(0, 0, 0, 0.3) !important;
  border-radius: 12px !important;
}

/* Stats container - minimal theme wrapper */
.theme-minimal .stats-container {
  background: rgb(var(--v-theme-surface));
  border-radius: 16px;
  padding: 16px;
  box-shadow:
    0 4px 6px -1px rgba(0, 0, 0, 0.1),
    0 2px 4px -1px rgba(0, 0, 0, 0.06);
}

.theme-minimal .stats-container .stat-cards-row {
  margin: 0;
}

.theme-minimal .stats-container .stat-card {
  background: rgba(255, 255, 255, 0.03);
}

/* Channel list - minimal theme */
.theme-minimal .channel-list .channel-row {
  background: rgb(var(--v-theme-surface)) !important;
  border: none !important;
  box-shadow: none !important;
  border-radius: 12px !important;
  margin-bottom: 8px !important;
  padding: 16px 20px !important;
  transition: all 0.2s ease !important;
}

.theme-minimal .channel-list .channel-row:hover {
  background: rgba(255, 255, 255, 0.06) !important;
  box-shadow: none !important;
  transform: none !important;
}

.theme-minimal .channel-list .channel-row:active {
  transform: none !important;
  box-shadow: none !important;
  background: rgba(255, 255, 255, 0.08) !important;
}

/* Priority number badge - minimal */
.theme-minimal .channel-row .priority-number {
  border-radius: 6px !important;
  border: none !important;
  background: rgba(255, 255, 255, 0.1) !important;
  color: rgb(var(--v-theme-on-surface)) !important;
  font-size: 11px !important;
  padding: 4px 10px !important;
}

/* Drag handle - minimal */
.theme-minimal .drag-handle {
  opacity: 0.4;
  padding: 8px;
  margin-left: -8px;
}

.theme-minimal .drag-handle:hover {
  opacity: 0.7;
}

/* Channel name - minimal */
.theme-minimal .channel-name {
  font-size: 15px !important;
  font-weight: 600 !important;
  color: rgb(var(--v-theme-on-surface));
}

.theme-minimal .channel-name .text-caption.text-medium-emphasis {
  background: rgba(255, 255, 255, 0.08);
  padding: 3px 8px;
  font-size: 11px !important;
  font-weight: 500;
  color: rgb(var(--v-theme-on-surface)) !important;
  border: none !important;
  border-radius: 6px;
}

/* --- Inactive pool --- */
.theme-minimal .inactive-pool {
  background: rgba(255, 255, 255, 0.03) !important;
  border: 1px dashed rgba(255, 255, 255, 0.15) !important;
  padding: 12px !important;
  margin-top: 16px;
  border-radius: 12px;
}

.theme-minimal .inactive-channel-row {
  background: rgb(var(--v-theme-surface)) !important;
  margin: 6px !important;
  padding: 14px 16px !important;
  border: none !important;
  box-shadow: none !important;
  border-radius: 10px !important;
  transition: all 0.2s ease !important;
}

.theme-minimal .inactive-channel-row:hover {
  background: rgba(255, 255, 255, 0.06) !important;
  box-shadow: none !important;
}

.theme-minimal .inactive-channel-row .channel-info-main {
  color: rgb(var(--v-theme-on-surface)) !important;
  font-weight: 500;
}

/* Utility classes for minimal theme */
.theme-minimal .d-contents {
  display: contents;
}

.theme-minimal .channel-col {
  transition: all 0.2s ease;
  max-width: 640px;
}

.theme-minimal .channel-list-enter-active,
.theme-minimal .channel-list-leave-active {
  transition: all 0.2s ease;
}

.theme-minimal .channel-list-enter-from {
  opacity: 0;
  transform: translateY(10px);
}

.theme-minimal .channel-list-leave-to {
  opacity: 0;
  transform: translateY(-10px);
}

.theme-minimal .channel-list-move {
  transition: transform 0.2s ease;
}
</style>

<style>
/* =========================================
   Retro Pixel Theme - global style overrides
   Only applied when data-theme="retro"
   ========================================= */
[data-theme='retro'] .v-application {
  font-family: 'Courier New', Consolas, 'Liberation Mono', monospace !important;
}

/* Retro Light - cream background */
[data-theme='retro'] .v-theme--light .v-main {
  background-color: #fffbeb !important;
}

[data-theme='retro'] .v-btn:not(.v-btn--icon) {
  border-radius: 0 !important;
  text-transform: uppercase !important;
  font-weight: 600 !important;
}

[data-theme='retro'] .v-card {
  border-radius: 0 !important;
}

[data-theme='retro'] .v-chip {
  border-radius: 0 !important;
  font-weight: 600;
  text-transform: uppercase;
}

[data-theme='retro'] .v-text-field .v-field {
  border-radius: 0 !important;
}

[data-theme='retro'] .v-dialog .v-card {
  border: 2px solid currentColor !important;
  box-shadow: 6px 6px 0 0 currentColor !important;
}

[data-theme='retro'] .v-menu > .v-overlay__content > .v-list {
  border-radius: 0 !important;
  border: 2px solid rgb(var(--v-theme-on-surface)) !important;
  box-shadow: 4px 4px 0 0 rgb(var(--v-theme-on-surface)) !important;
}

[data-theme='retro'] .v-theme--dark .v-menu > .v-overlay__content > .v-list {
  border-color: rgba(255, 255, 255, 0.7) !important;
  box-shadow: 4px 4px 0 0 rgba(255, 255, 255, 0.7) !important;
}

[data-theme='retro'] .v-snackbar__wrapper {
  border-radius: 0 !important;
  border: 2px solid currentColor !important;
  box-shadow: 4px 4px 0 0 currentColor !important;
}

[data-theme='retro'] .status-badge .badge-content {
  border-radius: 0 !important;
  border: 1px solid rgb(var(--v-theme-on-surface));
}

[data-theme='retro'] .v-theme--dark .status-badge .badge-content {
  border-color: rgba(255, 255, 255, 0.6);
}

[data-theme='retro'] .v-dialog .backup-list {
  background: transparent !important;
}

[data-theme='retro'] .v-dialog .backup-list .v-list-item {
  border: 2px solid rgb(var(--v-theme-on-surface)) !important;
  box-shadow: 3px 3px 0 0 rgb(var(--v-theme-on-surface)) !important;
  border-radius: 0 !important;
  margin-bottom: 8px !important;
  font-family: 'Courier New', Consolas, monospace !important;
}

[data-theme='retro'] .v-theme--dark .v-dialog .backup-list .v-list-item {
  border-color: rgba(255, 255, 255, 0.7) !important;
  box-shadow: 3px 3px 0 0 rgba(255, 255, 255, 0.7) !important;
}

[data-theme='retro'] .v-dialog .backup-list .v-list-item:hover {
  transform: translate(-1px, -1px);
  box-shadow: 4px 4px 0 0 rgb(var(--v-theme-on-surface)) !important;
}

[data-theme='retro'] .v-theme--dark .v-dialog .backup-list .v-list-item:hover {
  box-shadow: 4px 4px 0 0 rgba(255, 255, 255, 0.7) !important;
}

[data-theme='retro'] .v-dialog .backup-list .v-list-item-title,
[data-theme='retro'] .v-dialog .backup-list .v-list-item-subtitle {
  font-family: 'Courier New', Consolas, monospace !important;
}

[data-theme='retro'] .v-menu > .v-overlay__content > .v-list .v-list-item-title {
  font-family: 'Courier New', Consolas, monospace !important;
  font-weight: 600 !important;
  text-transform: uppercase !important;
  font-size: 0.85rem !important;
}

[data-theme='retro'] .v-dialog .v-card-title {
  font-family: 'Courier New', Consolas, monospace !important;
  font-weight: 700 !important;
  text-transform: uppercase !important;
  letter-spacing: 0.5px !important;
}

/* =========================================
   Minimal Theme - Minimal theme
   Clean, modern styling with soft shadows
   ========================================= */
[data-theme='minimal'] .v-application {
  font-family:
    system-ui,
    -apple-system,
    BlinkMacSystemFont,
    'Segoe UI',
    Roboto,
    sans-serif !important;
}

[data-theme='minimal'] .v-card {
  border-radius: 12px !important;
  border: none !important;
  box-shadow:
    0 4px 6px -1px rgba(0, 0, 0, 0.1),
    0 2px 4px -1px rgba(0, 0, 0, 0.06) !important;
}

[data-theme='minimal'] .v-btn:not(.v-btn--icon) {
  border-radius: 8px !important;
  text-transform: none !important;
  font-weight: 500 !important;
  border: none !important;
  box-shadow: none !important;
}

[data-theme='minimal'] .v-chip {
  border-radius: 16px !important;
  font-weight: 500;
  text-transform: none;
  border: none !important;
}

[data-theme='minimal'] .v-text-field .v-field {
  border-radius: 8px !important;
}

[data-theme='minimal'] .v-dialog .v-card {
  border: none !important;
  box-shadow: 0 25px 50px -12px rgba(0, 0, 0, 0.25) !important;
  border-radius: 16px !important;
}

[data-theme='minimal'] .v-menu > .v-overlay__content > .v-list {
  border-radius: 12px !important;
  border: 1px solid rgba(255, 255, 255, 0.1) !important;
  box-shadow: 0 10px 40px rgba(0, 0, 0, 0.3) !important;
}

[data-theme='minimal'] .v-snackbar__wrapper {
  border-radius: 12px !important;
  border: none !important;
  box-shadow: 0 10px 40px rgba(0, 0, 0, 0.3) !important;
}

[data-theme='minimal'] .v-dialog .backup-list .v-list-item {
  border: 1px solid rgba(255, 255, 255, 0.1) !important;
  box-shadow: none !important;
  border-radius: 8px !important;
  margin-bottom: 8px !important;
}

[data-theme='minimal'] .v-dialog .backup-list .v-list-item:hover {
  transform: none !important;
  background: rgba(255, 255, 255, 0.05) !important;
}
</style>

<template>
  <v-dialog :model-value="modelValue" @update:model-value="$emit('update:modelValue', $event)" max-width="600">
    <v-card class="settings-card modal-card">
      <v-card-title class="d-flex align-center modal-header pa-4">
        <v-icon class="mr-2">mdi-shield-lock-outline</v-icon>
        {{ t('forwardProxy.title') }}
        <v-spacer />
        <v-btn icon variant="text" size="small" @click="$emit('update:modelValue', false)" class="modal-action-btn">
          <v-icon>mdi-close</v-icon>
        </v-btn>
        <v-btn
          icon
          variant="flat"
          size="small"
          color="primary"
          @click="saveConfig"
          :loading="saving"
          class="modal-action-btn"
        >
          <v-icon>mdi-check</v-icon>
        </v-btn>
      </v-card-title>
      <v-card-text class="modal-content">
        <div v-if="loading" class="text-center pa-4">
          <v-progress-circular indeterminate size="24" />
        </div>
        <div v-else-if="config">
          <!-- Server status. Three distinct reasons the proxy may not be listening, and only one
               of them is fixable from here. -->
          <v-alert v-if="!config.available" type="warning" variant="tonal" density="compact" class="mb-4">
            {{ t('forwardProxy.notRunning') }}
          </v-alert>
          <v-alert v-else-if="!config.forwardingEnabled" type="info" variant="tonal" density="compact" class="mb-4">
            {{ t('forwardProxy.forwardingOff') }}
          </v-alert>
          <v-alert v-else-if="!config.running" type="warning" variant="tonal" density="compact" class="mb-4">
            {{ t('forwardProxy.notListening') }}
          </v-alert>

          <!-- Master switch: off closes the listener, so it must stay usable while not running -->
          <v-card variant="outlined" class="mb-4 pa-3">
            <v-switch
              v-model="config.forwardingEnabled"
              :label="
                config.forwardingEnabled ? t('forwardProxy.forwardingEnabled') : t('forwardProxy.forwardingDisabled')
              "
              color="primary"
              density="compact"
              hide-details
              :disabled="!config.available"
            />
            <div class="text-caption text-grey mt-2">{{ t('forwardProxy.forwardingDescription') }}</div>
          </v-card>

          <!-- Intercept toggle -->
          <v-card variant="outlined" class="mb-4 pa-3">
            <v-switch
              v-model="config.enabled"
              :label="config.enabled ? t('forwardProxy.interceptEnabled') : t('forwardProxy.interceptDisabled')"
              color="primary"
              density="compact"
              hide-details
              :disabled="!config.running || !config.forwardingEnabled"
            />
            <div class="text-caption text-grey mt-2">{{ t('forwardProxy.enableDescription') }}</div>
          </v-card>

          <!-- Codex subscription usage observed on intercepted traffic -->
          <div class="d-flex align-center mb-2">
            <div class="section-title">{{ t('forwardProxy.codexUsageSection') }}</div>
            <v-spacer />
            <v-btn
              variant="text"
              size="x-small"
              prepend-icon="mdi-refresh"
              :loading="codexUsageLoading"
              @click="loadCodexUsage"
            >
              {{ t('forwardProxy.codexUsageRefresh') }}
            </v-btn>
          </div>
          <v-card variant="outlined" class="mb-4 pa-3">
            <div class="text-caption text-grey mb-3">{{ t('forwardProxy.codexUsageDescription') }}</div>
            <div class="text-caption text-grey mb-3">{{ t('forwardProxy.codexUsageAliasDescription') }}</div>
            <div v-if="codexUsageAccounts.length === 0" class="text-caption text-medium-emphasis">
              {{ t('forwardProxy.codexUsageEmpty') }}
            </div>
            <div
              v-for="(account, index) in codexUsageAccounts"
              :key="account.accountId"
              :class="index > 0 ? 'mt-4' : ''"
            >
              <div class="d-flex align-center flex-wrap ga-2 mb-2">
                <span class="text-body-2 font-weight-medium">{{
                  displaySubscriptionAccount(`codex:${account.accountId}`, false)
                }}</span>
                <v-chip v-if="account.maskedEmail" size="x-small" variant="text" class="px-0">
                  {{ account.maskedEmail }}
                </v-chip>
                <v-chip v-if="account.planType" size="x-small" color="primary" variant="tonal">
                  {{ account.planType }}
                </v-chip>
                <v-chip v-if="account.source" size="x-small" variant="tonal">
                  {{ codexUsageSourceLabel(account.source) }}
                </v-chip>
                <v-spacer />
                <span class="text-caption text-medium-emphasis">
                  {{
                    t('forwardProxy.codexUsageObservedAge', {
                      age: formatCodexObservedAge(account.updatedAt, quotaClock)
                    })
                  }}
                </span>
              </div>

              <div class="d-flex align-center ga-2 mb-2 flex-wrap">
                <v-text-field
                  :model-value="codexAccountAliasDraft(account.accountId)"
                  @update:model-value="setCodexAccountAlias(account.accountId, $event)"
                  density="compact"
                  variant="outlined"
                  hide-details
                  max-width="220"
                  :label="t('forwardProxy.codexUsageAliasLabel')"
                  :placeholder="t('forwardProxy.codexUsageAliasPlaceholder')"
                  maxlength="64"
                />
                <v-btn
                  size="small"
                  variant="tonal"
                  :loading="savingAccountLabels.has(`codex:${account.accountId}`)"
                  @click="saveAccountLabel('codex', account.accountId)"
                  >{{ t('forwardProxy.saveAccountLabel') }}</v-btn
                >
                <span class="text-caption text-medium-emphasis">
                  {{ t('forwardProxy.codexUsageAccount', { id: account.maskedAccountId || account.accountId }) }}
                </span>
              </div>

              <div v-for="window in codexUsageWindows(account)" :key="window.key" class="mb-2">
                <div class="d-flex justify-space-between text-caption mb-1">
                  <span>{{ window.label }}</span>
                  <span>
                    {{
                      t('forwardProxy.codexUsageAvailablePercent', {
                        percent: formatCodexPercent(100 - window.usedPercent)
                      })
                    }}
                  </span>
                </div>
                <v-progress-linear
                  :model-value="100 - window.usedPercent"
                  :color="codexUsageColor(window.usedPercent)"
                  height="8"
                  rounded
                />
                <div class="text-caption text-medium-emphasis mt-1">{{ window.resetText }}</div>
              </div>

              <!-- Banked rate-limit resets, which only the ChatGPT usage endpoints report -->
              <div class="d-flex justify-space-between text-caption">
                <span>{{ t('forwardProxy.codexUsageBankedResets') }}</span>
                <span v-if="codexResetCredits(account)">
                  {{
                    t('forwardProxy.codexUsageBankedResetsValue', {
                      available: codexResetCredits(account)!.availableCount,
                      total: codexResetCredits(account)!.totalEarnedCount
                    })
                  }}
                  <span
                    v-if="codexResetCreditsExpiry(account)"
                    :class="
                      codexExpiringSoon(codexResetCredits(account)?.expiresAt)
                        ? 'codex-expiring-soon'
                        : 'text-medium-emphasis'
                    "
                  >
                    · {{ codexResetCreditsExpiry(account) }}
                  </span>
                </span>
                <span v-else class="text-medium-emphasis">{{ t('forwardProxy.codexUsageBankedResetsUnknown') }}</span>
              </div>
              <!-- ChatGPT dates each banked reset separately, so the rest get a line each -->
              <div
                v-for="expiry in codexResetCreditsExtraExpiries(account)"
                :key="expiry"
                class="d-flex justify-space-between text-caption text-medium-emphasis"
              >
                <span>{{ t('forwardProxy.codexUsageBankedResetsExpiryRow') }}</span>
                <span :class="{ 'codex-expiring-soon': codexExpiringSoon(expiry) }">{{
                  codexExpiryRowText(expiry)
                }}</span>
              </div>
              <div v-if="codexResetCreditsMissingExpiry(account)" class="text-caption text-medium-emphasis">
                {{ t('forwardProxy.codexUsageBankedResetsNoExpiry') }}
              </div>
            </div>
          </v-card>

          <template v-if="claudeLabelAccounts.length">
            <div class="section-title mb-2">{{ t('forwardProxy.claudeAccountLabels') }}</div>
            <v-card variant="outlined" class="mb-4 pa-3">
              <div v-for="organizationId in claudeLabelAccounts" :key="organizationId" class="mb-3">
                <div class="text-body-2 mb-2">
                  {{ displaySubscriptionAccount(`claude:${organizationId}`) }}
                </div>
                <div class="d-flex align-center flex-wrap ga-2">
                  <v-text-field
                    v-model="claudeAccountAliasDrafts[organizationId]"
                    density="compact"
                    variant="outlined"
                    hide-details
                    max-width="220"
                    maxlength="64"
                    :label="t('forwardProxy.codexUsageAliasLabel')"
                  />
                  <v-btn
                    size="small"
                    variant="tonal"
                    :loading="savingAccountLabels.has(`claude:${organizationId}`)"
                    @click="saveAccountLabel('claude', organizationId)"
                    >{{ t('forwardProxy.saveAccountLabel') }}</v-btn
                  >
                </div>
              </div>
            </v-card>
          </template>

          <!-- Intercept Domains -->
          <div class="section-title mb-2">{{ t('forwardProxy.interceptDomains') }}</div>
          <v-card variant="outlined" class="mb-4 pa-3">
            <div
              v-for="(row, index) in interceptDomainRows"
              :key="`intercept-domain-${index}`"
              class="d-flex align-center ga-2 mb-2 flex-wrap"
            >
              <v-text-field
                v-model="row.domain"
                density="compact"
                variant="outlined"
                hide-details
                :placeholder="t('forwardProxy.domainPlaceholder')"
                :disabled="!config.running"
              />
              <v-text-field
                v-model="row.alias"
                density="compact"
                variant="outlined"
                hide-details
                :placeholder="t('forwardProxy.domainAliasPlaceholder')"
                :disabled="!config.running"
              />
              <v-btn
                icon
                variant="text"
                size="small"
                color="error"
                @click="removeInterceptDomainRow(index)"
                :disabled="!config.running"
              >
                <v-icon size="small">mdi-close</v-icon>
              </v-btn>
            </div>
            <v-btn
              size="small"
              variant="tonal"
              color="primary"
              prepend-icon="mdi-plus"
              @click="addInterceptDomainRow"
              :disabled="!config.running"
            >
              {{ t('forwardProxy.addDomain') }}
            </v-btn>
            <div class="text-caption text-grey mt-2">{{ t('forwardProxy.domainsDescription') }}</div>
          </v-card>

          <!-- X-Initiator Override -->
          <div class="section-title mb-2">{{ t('forwardProxy.xInitiatorOverrideSection') }}</div>
          <v-card variant="outlined" class="mb-4 pa-3">
            <v-switch
              v-model="config.xInitiatorOverride.enabled"
              :label="
                config.xInitiatorOverride.enabled
                  ? t('forwardProxy.xInitiatorOverrideEnabled')
                  : t('forwardProxy.xInitiatorOverrideDisabled')
              "
              color="primary"
              density="compact"
              hide-details
              :disabled="!config.running"
            />
            <div class="text-caption text-grey mt-2 mb-3">{{ t('forwardProxy.xInitiatorOverrideDescription') }}</div>

            <v-select
              v-model="config.xInitiatorOverride.mode"
              :items="xInitiatorModeOptions"
              item-title="title"
              item-value="value"
              density="compact"
              variant="outlined"
              :label="t('forwardProxy.xInitiatorOverrideMode')"
              hide-details
              class="mb-3"
              :disabled="!config.running || !config.xInitiatorOverride.enabled"
            />

            <v-text-field
              v-model.number="config.xInitiatorOverride.durationSeconds"
              type="number"
              min="1"
              density="compact"
              variant="outlined"
              :label="t('forwardProxy.xInitiatorOverrideDuration')"
              hide-details
              class="mb-2"
              :disabled="!config.running || !config.xInitiatorOverride.enabled"
            />
            <v-text-field
              v-if="showOverrideTimesField"
              v-model.number="config.xInitiatorOverride.overrideTimes"
              type="number"
              min="1"
              density="compact"
              variant="outlined"
              :label="t('forwardProxy.xInitiatorOverrideOverrideTimes')"
              hide-details
              class="mb-2"
              :disabled="!config.running || !config.xInitiatorOverride.enabled"
            />
            <v-text-field
              v-if="showTotalCostField"
              v-model.number="config.xInitiatorOverride.totalCost"
              type="number"
              min="0.01"
              step="0.01"
              density="compact"
              variant="outlined"
              :label="t('forwardProxy.xInitiatorOverrideTotalCost')"
              hide-details
              class="mb-2"
              :disabled="!config.running || !config.xInitiatorOverride.enabled"
            />
            <div class="text-caption text-grey">{{ xInitiatorOverrideModeHint }}</div>
          </v-card>

          <!-- CA Certificate Download -->
          <div class="section-title mb-2">{{ t('forwardProxy.caCertSection') }}</div>
          <v-card variant="outlined" class="pa-3">
            <div class="text-caption text-grey mb-3">{{ t('forwardProxy.caCertDescription') }}</div>
            <v-btn
              color="primary"
              variant="elevated"
              size="small"
              prepend-icon="mdi-certificate"
              @click="downloadCACert"
              :loading="downloading"
              :disabled="!config.running"
            >
              {{ t('forwardProxy.downloadCACert') }}
            </v-btn>
          </v-card>

          <!-- Usage instructions -->
          <v-card variant="outlined" class="mt-4 pa-3">
            <div class="section-title mb-2">{{ t('forwardProxy.usageTitle') }}</div>
            <div class="text-caption text-grey">
              <div class="mb-1">{{ t('forwardProxy.usageBasicLabel') }}</div>
              <code class="d-block mb-2" style="white-space: pre-wrap; font-size: 0.8rem"
                >HTTPS_PROXY=http://localhost:{{ proxyPort }} claude</code
              >
              <div class="mb-1">{{ t('forwardProxy.usageRecommendedLabel') }}</div>
              <code class="d-block mb-2" style="white-space: pre-wrap; font-size: 0.8rem"
                >HTTPS_PROXY=http://localhost:{{ proxyPort }} NO_PROXY=127.0.0.1,localhost,::1,.local claude</code
              >
              <div class="mb-1">{{ t('forwardProxy.usageExportLabel') }}</div>
              <code class="d-block mb-2" style="white-space: pre-wrap; font-size: 0.8rem"
                >export HTTPS_PROXY=http://localhost:{{ proxyPort }} export NO_PROXY=127.0.0.1,localhost,::1,.local
                claude</code
              >
              <div>{{ t('forwardProxy.usageNote') }}</div>
              <div class="mt-2">{{ t('forwardProxy.noProxyNote') }}</div>
            </div>
          </v-card>
        </div>
        <div v-else class="text-center pa-4 text-grey">
          {{ t('forwardProxy.loadFailed') }}
        </div>
      </v-card-text>
    </v-card>
  </v-dialog>

  <!-- Snackbar for notifications -->
  <v-snackbar v-model="snackbar.show" :color="snackbar.color" :timeout="3000">
    {{ snackbar.text }}
  </v-snackbar>
</template>

<script setup lang="ts">
import { ref, watch, computed, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  forwardProxyConfig,
  subscriptionAliases,
  applyForwardProxyConfig,
  applySubscriptionAliases,
  applySubscriptionAccountProfiles,
  displaySubscriptionAccount,
  captureSubscriptionMetadata,
  receiveForwardProxyConfig
} from '../composables/useSubscriptionAccounts'
import { seedSubscriptionAliasDrafts } from '../utils/subscriptionAccounts'
import {
  api,
  type ForwardProxyCodexUsageAccount,
  type ForwardProxyClaudeUsageAccount,
  type ForwardProxyConfig
} from '../services/api'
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
  summarizeCodexUsage,
  type CodexUsageWindowSummary
} from '../utils/codexQuotaDisplay'

const { t } = useI18n()

const props = defineProps<{
  modelValue: boolean
}>()

const emit = defineEmits<{
  (e: 'update:modelValue', value: boolean): void
}>()

const config = ref<ForwardProxyConfig | null>(null)
const interceptDomainRows = ref<Array<{ domain: string; alias: string }>>([])
const loading = ref(false)
const saving = ref(false)
const downloading = ref(false)
const proxyPort = computed(() => config.value?.port ?? 3001)
const xInitiatorModeOptions = computed(() => [
  { title: t('forwardProxy.xInitiatorOverrideModeFixedWindow'), value: 'fixed_window' },
  { title: t('forwardProxy.xInitiatorOverrideModeRelativeCountdown'), value: 'relative_countdown' },
  { title: t('forwardProxy.xInitiatorOverrideModeWindowedQuota'), value: 'windowed_quota' },
  { title: t('forwardProxy.xInitiatorOverrideModeWindowedCost'), value: 'windowed_cost' }
])
const showOverrideTimesField = computed(
  () => config.value?.xInitiatorOverride.enabled && config.value.xInitiatorOverride.mode === 'windowed_quota'
)
const showTotalCostField = computed(
  () => config.value?.xInitiatorOverride.enabled && config.value.xInitiatorOverride.mode === 'windowed_cost'
)
const xInitiatorOverrideModeHint = computed(() => {
  const mode = config.value?.xInitiatorOverride.mode
  if (mode === 'relative_countdown') {
    return t('forwardProxy.xInitiatorOverrideHintRelativeCountdown')
  }
  if (mode === 'windowed_quota') {
    return t('forwardProxy.xInitiatorOverrideHintWindowedQuota')
  }
  if (mode === 'windowed_cost') {
    return t('forwardProxy.xInitiatorOverrideHintWindowedCost')
  }
  return t('forwardProxy.xInitiatorOverrideHintFixedWindow')
})

const codexUsageAccounts = ref<ForwardProxyCodexUsageAccount[]>([])
const claudeUsageAccounts = ref<ForwardProxyClaudeUsageAccount[]>([])
const claudeAccountAliasDrafts = ref<Record<string, string>>({})
const savingAccountLabels = ref(new Set<string>())
const claudeLabelAccounts = computed(() =>
  [
    ...new Set([
      ...claudeUsageAccounts.value.map(account => account.organizationId),
      ...Object.keys(subscriptionAliases.value)
        .filter(key => key.startsWith('claude:'))
        .map(key => key.slice(7))
    ])
  ].sort()
)
const codexUsageLoading = ref(false)

// Label drafts have their own Save action; proxy switches are saved separately.
const codexAccountAliasDrafts = ref<Record<string, string>>({})

const codexAccountAliasDraft = (accountId: string) => codexAccountAliasDrafts.value[accountId] ?? ''

const setCodexAccountAlias = (accountId: string, alias: string) => {
  codexAccountAliasDrafts.value = { ...codexAccountAliasDrafts.value, [accountId]: alias }
}

const saveAccountLabel = async (provider: 'codex' | 'claude', accountId: string) => {
  const key = `${provider}:${accountId}`
  if (savingAccountLabels.value.has(key)) return
  savingAccountLabels.value.add(key)
  try {
    const drafts = provider === 'codex' ? codexAccountAliasDrafts.value : claudeAccountAliasDrafts.value
    const result = await api.setForwardProxySubscriptionAlias(provider, accountId, drafts[accountId] ?? '')
    drafts[accountId] = result.aliases[key] ?? ''
    applySubscriptionAliases(result.aliases)
    showSnackbar(t('common.success'), 'success')
  } catch (error) {
    console.error('Failed to save account label:', error)
    showSnackbar(t('forwardProxy.saveAccountLabelFailed'), 'error')
  } finally {
    savingAccountLabels.value.delete(key)
  }
}

// Countdowns and observation ages need to tick while the dialog is open; the snapshots
// themselves never change on their own, so only the clock is refreshed.
const quotaClock = ref(Date.now())
let quotaClockTimer: ReturnType<typeof setInterval> | null = null

const startQuotaClock = () => {
  if (quotaClockTimer !== null) return
  quotaClock.value = Date.now()
  quotaClockTimer = setInterval(() => {
    quotaClock.value = Date.now()
  }, 1000)
}

const stopQuotaClock = () => {
  if (quotaClockTimer === null) return
  clearInterval(quotaClockTimer)
  quotaClockTimer = null
}

onUnmounted(stopQuotaClock)

const codexUsageSourceLabel = (source: string) => {
  if (source === 'websocket') return t('forwardProxy.codexUsageSourceWebSocket')
  // Added in v1.5.90: a quota endpoint read, which is the only source of banked resets.
  if (source === 'usage-endpoint') return t('forwardProxy.codexUsageSourceUsageEndpoint')
  return t('forwardProxy.codexUsageSourceHeaders')
}

type CodexUsageWindowRow = {
  key: string
  label: string
  usedPercent: number
  resetText: string
}

const codexUsageResetText = (resetAt?: string) => {
  if (!resetAt) return t('forwardProxy.codexUsageResetUnknown')
  // Same helper and same wording as the log table's tooltip: one reading of one snapshot should
  // not be phrased two ways depending on which view it is read in.
  const time = formatCodexResetTarget(resetAt, quotaClock.value)
  if (!time) return t('forwardProxy.codexUsageResetUnknown')
  const countdown = formatCodexResetCountdown(resetAt, quotaClock.value)
  if (!countdown) return t('forwardProxy.codexUsageResetsAt', { time })
  return t('forwardProxy.codexUsageResetsAtIn', { time, countdown })
}

// Banked resets are absent until Codex asks the usage endpoint for them, so the card
// distinguishes "none banked" from "not reported yet".
const codexResetCredits = (account: ForwardProxyCodexUsageAccount) => summarizeCodexResetCredits(account.quota)

const codexResetCreditsExpiry = (account: ForwardProxyCodexUsageAccount) => {
  const expiresAt = codexResetCredits(account)?.expiresAt
  if (!expiresAt) return ''
  return codexExpiryText(expiresAt)
}

// Same reading as the log table's tooltip, so the card does not state a lapse date while the
// tooltip states a lapse date and the time left: a banked reset is use-it-or-lose-it, and how
// long is left is the part that decides whether to spend it.
const codexExpiryText = (expiresAt: string) => {
  const expiry = t('forwardProxy.codexUsageBankedResetsExpiry', { time: formatCodexExpiry(expiresAt) })
  const countdown = formatCodexResetCountdown(expiresAt, quotaClock.value)
  if (!countdown) return expiry
  return `${expiry} ${t('forwardProxy.codexUsageResetCountdown', { countdown })}`
}

const codexExpiryRowText = (expiresAt: string) => {
  const countdown = formatCodexResetCountdown(expiresAt, quotaClock.value)
  const time = formatCodexExpiry(expiresAt)
  if (!countdown) return time
  return `${time} ${t('forwardProxy.codexUsageResetCountdown', { countdown })}`
}

const codexExpiringSoon = (expiresAt?: string) => isCodexCreditExpiringSoon(expiresAt, quotaClock.value)

// The soonest expiry rides on the count line; the remaining ones get a row each.
const codexResetCreditsExtraExpiries = (account: ForwardProxyCodexUsageAccount) =>
  codexResetCredits(account)?.expiries.slice(1) ?? []

// Banked resets with no date at all is a distinct state from none banked, and worth saying out
// loud: it means ChatGPT reported the count without an expiry rather than that we dropped it.
const codexResetCreditsMissingExpiry = (account: ForwardProxyCodexUsageAccount) => {
  const credits = codexResetCredits(account)
  return credits !== null && credits.availableCount > 0 && credits.expiries.length === 0
}

const codexUsageWindows = (account: ForwardProxyCodexUsageAccount): CodexUsageWindowRow[] => {
  if (!account.quota) return []

  const summary = summarizeCodexUsage(account.quota, quotaClock.value)
  const row = (
    key: 'primary' | 'secondary',
    labelKey: string,
    window: CodexUsageWindowSummary
  ): CodexUsageWindowRow => {
    const label = t(labelKey)
    const duration = formatCodexWindowDuration(window.windowMinutes)
    return {
      key: `${account.accountId}-${key}`,
      label: duration ? t('forwardProxy.codexUsageWindowLabel', { label, window: duration }) : label,
      usedPercent: window.usedPercent,
      resetText: codexUsageResetText(window.resetAt)
    }
  }

  return [
    row('primary', 'forwardProxy.codexUsagePrimaryWindow', summary.primary),
    row('secondary', 'forwardProxy.codexUsageSecondaryWindow', summary.secondary)
  ]
}

// Refresh adds missing drafts; only reopening the dialog discards edits in progress.
const syncAccountAliasDrafts = () => {
  codexAccountAliasDrafts.value = seedSubscriptionAliasDrafts(
    codexAccountAliasDrafts.value,
    subscriptionAliases.value,
    'codex',
    codexUsageAccounts.value.map(account => account.accountId)
  )
  claudeAccountAliasDrafts.value = seedSubscriptionAliasDrafts(
    claudeAccountAliasDrafts.value,
    subscriptionAliases.value,
    'claude',
    claudeLabelAccounts.value
  )
}

const loadCodexUsage = async () => {
  codexUsageLoading.value = true
  const revision = captureSubscriptionMetadata()
  try {
    const response = await api.getForwardProxyCodexUsage()
    codexUsageAccounts.value = response.accounts ?? []
    applySubscriptionAccountProfiles(codexUsageAccounts.value)
    claudeUsageAccounts.value = response.claudeAccounts ?? []
    applySubscriptionAliases(response.aliases, revision.aliases)
    syncAccountAliasDrafts()
  } catch (error) {
    console.error('Failed to load forward proxy Codex usage:', error)
    showSnackbar(t('forwardProxy.codexUsageLoadFailed'), 'error')
  } finally {
    codexUsageLoading.value = false
  }
}

// Snackbar
const snackbar = ref({
  show: false,
  text: '',
  color: 'error'
})

const showSnackbar = (text: string, color: string = 'error') => {
  snackbar.value = { show: true, text, color }
}

const clampPositiveInt = (value: unknown, fallback: number) => Math.max(1, Math.trunc(Number(value) || fallback))
const clampPositiveNumber = (value: unknown, fallback: number) => {
  const parsed = Number(value)
  return Number.isFinite(parsed) && parsed > 0 ? parsed : fallback
}

const defaultForwardProxyConfig = (): ForwardProxyConfig => ({
  available: false,
  enabled: false,
  forwardingEnabled: false,
  discoveryEnabled: false,
  interceptDomains: [],
  domainAliases: {},
  codexAccountAliases: {},
  xInitiatorOverride: {
    enabled: false,
    mode: 'fixed_window',
    durationSeconds: 300,
    overrideTimes: 1,
    totalCost: 1
  },
  xInitiatorOverrideRuntime: {
    enabled: false,
    mode: 'fixed_window',
    activeDomains: 0,
    nearestRemainingSeconds: 0,
    domains: []
  },
  running: false,
  port: 3001
})

const syncInterceptDomainRows = (cfg: ForwardProxyConfig) => {
  const rows = new Map<string, string>()

  for (const domain of cfg.interceptDomains ?? []) {
    const normalizedDomain = domain.trim().toLowerCase()
    if (!normalizedDomain) continue
    rows.set(normalizedDomain, cfg.domainAliases?.[normalizedDomain] || '')
  }

  for (const [domain, alias] of Object.entries(cfg.domainAliases ?? {})) {
    const normalizedDomain = domain.trim().toLowerCase()
    if (!normalizedDomain) continue
    rows.set(normalizedDomain, alias)
  }

  interceptDomainRows.value = Array.from(rows.entries())
    .sort((a, b) => a[0].localeCompare(b[0]))
    .map(([domain, alias]) => ({ domain, alias }))
}

// Load config when dialog opens
watch(
  () => props.modelValue,
  newVal => {
    if (newVal) {
      // A fresh open starts from what is saved, not from a previous session's typing.
      codexAccountAliasDrafts.value = {}
      claudeAccountAliasDrafts.value = {}
      loadConfig()
      loadCodexUsage()
      startQuotaClock()
      return
    }
    stopQuotaClock()
  }
)

const loadConfig = async () => {
  loading.value = true
  const revision = captureSubscriptionMetadata()
  try {
    const loaded = await api.getForwardProxyConfig()
    receiveForwardProxyConfig(loaded, revision)
    const current = forwardProxyConfig.value
    if (!current) return
    config.value = {
      ...defaultForwardProxyConfig(),
      ...current,
      domainAliases: {
        ...defaultForwardProxyConfig().domainAliases,
        ...(current.domainAliases ?? {})
      },
      codexAccountAliases: { ...(current.codexAccountAliases ?? {}) },
      xInitiatorOverride: {
        ...defaultForwardProxyConfig().xInitiatorOverride,
        ...current.xInitiatorOverride
      },
      xInitiatorOverrideRuntime: {
        ...defaultForwardProxyConfig().xInitiatorOverrideRuntime,
        ...current.xInitiatorOverrideRuntime,
        domains: current.xInitiatorOverrideRuntime?.domains ?? []
      }
    }
    syncInterceptDomainRows(config.value)
    syncAccountAliasDrafts()
  } catch (error) {
    console.error('Failed to load forward proxy config:', error)
    showSnackbar(t('forwardProxy.loadFailed'), 'error')
  } finally {
    loading.value = false
  }
}

const saveConfig = async () => {
  if (!config.value) return

  const interceptDomains: string[] = []
  const cleanedDomainAliases: Record<string, string> = {}
  for (const row of interceptDomainRows.value) {
    const domain = row.domain.trim().toLowerCase()
    const alias = row.alias.trim()
    if (!domain) continue
    interceptDomains.push(domain)
    if (alias) {
      cleanedDomainAliases[domain] = alias
    }
  }
  config.value.interceptDomains = [...new Set(interceptDomains)].sort((a, b) => a.localeCompare(b))
  config.value.domainAliases = cleanedDomainAliases

  const durationSeconds = clampPositiveInt(config.value.xInitiatorOverride.durationSeconds, 300)
  const overrideTimes = clampPositiveInt(config.value.xInitiatorOverride.overrideTimes, 1)
  const totalCost = clampPositiveNumber(config.value.xInitiatorOverride.totalCost, 1)

  config.value.xInitiatorOverride.durationSeconds = durationSeconds
  config.value.xInitiatorOverride.overrideTimes = overrideTimes
  config.value.xInitiatorOverride.totalCost = totalCost

  saving.value = true
  try {
    const savedConfig = await api.updateForwardProxyConfig({
      enabled: config.value.enabled,
      forwardingEnabled: config.value.forwardingEnabled,
      interceptDomains: config.value.interceptDomains,
      domainAliases: cleanedDomainAliases,
      xInitiatorOverride: {
        ...config.value.xInitiatorOverride,
        durationSeconds,
        overrideTimes,
        totalCost
      }
    })
    showSnackbar(t('common.success'), 'success')
    applyForwardProxyConfig(savedConfig)
    emit('update:modelValue', false)
  } catch (error) {
    console.error('Failed to save forward proxy config:', error)
    showSnackbar(t('forwardProxy.saveFailed'), 'error')
  } finally {
    saving.value = false
  }
}

const addInterceptDomainRow = () => {
  interceptDomainRows.value.push({ domain: '', alias: '' })
}

const removeInterceptDomainRow = (index: number) => {
  interceptDomainRows.value.splice(index, 1)
}

const downloadCACert = async () => {
  downloading.value = true
  try {
    const blob = await api.downloadForwardProxyCACert()
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = 'ccbridge-ca.pem'
    document.body.appendChild(a)
    a.click()
    document.body.removeChild(a)
    URL.revokeObjectURL(url)
    showSnackbar(t('forwardProxy.certDownloaded'), 'success')
  } catch (error) {
    console.error('Failed to download CA cert:', error)
    showSnackbar(t('forwardProxy.certDownloadFailed'), 'error')
  } finally {
    downloading.value = false
  }
}
</script>

<style scoped>
.settings-card {
  border: 2px solid rgb(var(--v-theme-on-surface));
  box-shadow: 6px 6px 0 0 rgb(var(--v-theme-on-surface));
  border-radius: 0 !important;
}

.v-theme--dark .settings-card {
  border-color: rgba(255, 255, 255, 0.7);
  box-shadow: 6px 6px 0 0 rgba(255, 255, 255, 0.7);
}

.section-title {
  font-weight: 600;
  font-size: 0.9rem;
  color: rgb(var(--v-theme-primary));
}

/* A banked reset lapsing within days is the same "act on this" the usage bars say in amber when a
   window nears its limit, so it reuses that meaning rather than inventing a signal. The theme
   token rather than the tooltip's fixed amber: this card renders on a light surface too, where a
   hex tuned for a dark tooltip would be unreadable. */
.codex-expiring-soon {
  color: rgb(var(--v-theme-warning));
  font-weight: 500;
}
</style>

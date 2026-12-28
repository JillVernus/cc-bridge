<template>
  <section
    class="subscription-usage mb-3"
    :aria-label="t('forwardProxy.subscriptionUsageSection')"
  >
    <div class="d-flex align-center flex-wrap ga-2 mb-2">
      <button
        type="button"
        class="d-flex align-center ga-1 text-body-2 font-weight-medium"
        :aria-expanded="!compact"
        @click="toggleCompact"
      >
        {{ t('forwardProxy.subscriptionUsageSection') }}
        <v-icon size="18">{{ compact ? 'mdi-chevron-down' : 'mdi-chevron-up' }}</v-icon>
      </button>
      <span class="text-caption quota-secondary">{{ t('forwardProxy.quotaRemaining') }}</span>
      <v-spacer />
      <v-btn
        size="x-small"
        variant="text"
        prepend-icon="mdi-crosshairs-gps"
        :disabled="!connected"
        @click="accountDialog?.identify()"
        >{{ t('forwardProxy.identifyAccount') }}</v-btn
      >
      <span v-if="!connected" class="text-caption text-medium-emphasis">{{
        t('forwardProxy.identifyNeedsLive')
      }}</span>
    </div>
    <div class="quota-grid" :class="{ compact, 'show-reset-time': showResetTime }">
      <div v-for="account in rows" :key="account.key" class="quota-account">
        <v-tooltip location="top" max-width="520" :open-on-click="!compact" :open-delay="350">
          <template v-slot:activator="{ props }">
            <div class="quota-body">
              <button
                type="button"
                v-bind="props"
                class="quota-identity"
                @click="compact && toggleCompact()"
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
                  v-if="compact && window.untilReset"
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
                  v-else-if="!compact"
                  class="quota-reset quota-secondary"
                  :aria-hidden="!window.untilReset || undefined"
                >
                  {{ window.untilReset }}
                </span>
              </span>
              <span v-if="!compact" class="quota-footer quota-secondary">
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
              :loading="hiding.has(account.key)"
            />
          </template>
          <v-list density="compact">
            <v-list-item
              prepend-icon="mdi-pencil-outline"
              :title="t('forwardProxy.renameAccount')"
              @click="accountDialog?.rename(account.key)"
            />
            <v-list-item
              prepend-icon="mdi-eye-off-outline"
              :title="t('forwardProxy.hideAccount')"
              :subtitle="t('forwardProxy.hideQuotaAccountHint')"
              @click="emit('hide', account.provider, account.accountId)"
            />
          </v-list>
        </v-menu>
      </div>
    </div>
  </section>

  <SubscriptionAccountDialog ref="accountDialog" :connected="connected" />
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { SubscriptionQuotaAccount } from '../../composables/useSubscriptionQuota'
import type { SubscriptionRequestEvent } from '../../utils/subscriptionIdentification'
import { loadStored, saveStored } from '../../utils/storage'
import { describeSubscriptionUsage } from '../../utils/subscriptionUsage'
import SubscriptionAccountDialog from '../SubscriptionAccountDialog.vue'

const COMPACT_KEY = 'requestlog-subscription-compact'

const props = defineProps<{
  accounts: SubscriptionQuotaAccount[]
  hiding: Set<string>
  connected: boolean
}>()
const emit = defineEmits<{ hide: [provider: 'codex' | 'claude', accountId: string] }>()

const { t } = useI18n()
const accountDialog = ref<InstanceType<typeof SubscriptionAccountDialog> | null>(null)

const now = ref(Date.now())
let clock: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  clock = setInterval(() => {
    now.value = Date.now()
  }, 1000)
})
onUnmounted(() => clearInterval(clock))

const rows = computed(() => props.accounts.map(account => describeSubscriptionUsage(account, now.value)))

const compact = ref(loadStored<boolean>(COMPACT_KEY) === true)
const toggleCompact = () => {
  compact.value = !compact.value
  saveStored(COMPACT_KEY, compact.value)
}
const showResetTime = ref(false)

defineExpose({
  observe: (kind: 'created' | 'updated', event: SubscriptionRequestEvent) => accountDialog.value?.observe(kind, event)
})
</script>

<style scoped>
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
</style>

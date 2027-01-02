<template>
  <section :aria-label="t('nextLogs.quota')">
    <div class="head" :class="{ open }">
      <button type="button" class="toggle" :aria-expanded="open" @click="open = !open">
        {{ t('nextLogs.quota') }}
        <small v-if="lowAccounts">{{ t('nextLogs.lowAccounts', { count: lowAccounts }, lowAccounts) }}</small>
        <v-icon size="18">{{ open ? 'mdi-chevron-up' : 'mdi-chevron-down' }}</v-icon>
      </button>
      <h2>{{ t('nextLogs.quota') }}</h2>
      <QuotaSwitch class="reading" />
      <button
        type="button"
        class="link-button identify"
        :disabled="!connected"
        :title="connected ? undefined : t('forwardProxy.identifyNeedsLive')"
        @click="accountDialog?.identify()"
      >
        <v-icon size="16">mdi-crosshairs-gps</v-icon>
        {{ t('forwardProxy.identifyAccount') }}
      </button>
    </div>
    <table :class="{ open }">
      <thead>
        <tr>
          <th>{{ t('nextLogs.account') }}</th>
          <th>{{ t('nextLogs.fiveHours') }}</th>
          <th>{{ t('nextLogs.sevenDays') }}</th>
          <th />
        </tr>
      </thead>
      <tbody>
        <tr v-for="account in rows" :key="account.key">
          <td>
            <div class="account" :title="`${account.title}\n${account.observedAge}`">
              <v-icon size="15" :icon="`custom:${account.provider}`" />
              <span class="name">{{ account.name }}</span>
              <small v-if="account.plan">{{ account.plan }}</small>
              <small v-if="account.age" class="old">{{ account.age }}</small>
            </div>
            <div
              v-if="account.bankedResets"
              class="banked"
              :class="{ expiring: account.bankedResets.expiringSoon }"
              :title="account.creditExpiries"
            >
              {{ t('forwardProxy.codexUsageBankedResets') }}: {{ account.bankedResets.value }}
              {{ account.bankedResets.expiringSoon ? account.bankedResets.countdown : '' }}
            </div>
          </td>
          <td v-for="(window, position) in account.windows" :key="window.key" :class="window.level">
            <MeterBlocks class="blocks" :percent="shownPercent(window.remaining)" />
            <small v-if="window.duration !== USUAL_WINDOWS[position]">{{ window.duration }}</small>
            <span class="percent">{{ formatCodexPercent(shownPercent(window.remaining)) }}%</span>
            <button
              v-if="window.timeLeft"
              type="button"
              class="reset"
              :title="`${showClock ? window.untilReset : window.reset}`"
              :aria-pressed="showClock"
              @click="showClock = !showClock"
            >
              {{ showClock ? window.resetTarget : window.timeLeft }}
            </button>
          </td>
          <td class="actions">
            <v-menu location="bottom end">
              <template v-slot:activator="{ props: menu }">
                <button
                  v-bind="menu"
                  type="button"
                  class="menu"
                  :disabled="hiding.has(account.key)"
                  :aria-label="t('forwardProxy.quotaActions', { account: account.title })"
                >
                  <v-icon size="16">mdi-dots-horizontal</v-icon>
                </button>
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
          </td>
        </tr>
      </tbody>
    </table>
    <SubscriptionAccountDialog ref="accountDialog" :connected="connected" />
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import SubscriptionAccountDialog from '../../components/SubscriptionAccountDialog.vue'
import type { SubscriptionQuotaAccount } from '../../composables/useSubscriptionQuota'
import { formatCodexObservedAge, formatCodexPercent } from '../../utils/codexQuotaDisplay'
import type { SubscriptionRequestEvent } from '../../utils/subscriptionIdentification'
import { describeSubscriptionUsage } from '../../utils/subscriptionUsage'
import MeterBlocks from '../MeterBlocks.vue'
import { shownPercent } from '../quotaReading'
import QuotaSwitch from '../QuotaSwitch.vue'

const LOW_PERCENT = 25
const USUAL_WINDOWS = ['5h', '7d'] // the titles of the columns
const OLD_MS = 24 * 3_600_000

const props = defineProps<{ accounts: SubscriptionQuotaAccount[]; hiding: Set<string>; connected: boolean }>()
const emit = defineEmits<{ hide: [provider: 'codex' | 'claude', accountId: string] }>()

const { t } = useI18n()
const accountDialog = ref<InstanceType<typeof SubscriptionAccountDialog> | null>(null)
const open = ref(false) // on phones only
const showClock = ref(false)

const now = ref(Date.now())
let clock: ReturnType<typeof setInterval> | undefined
onMounted(() => {
  clock = setInterval(() => {
    now.value = Date.now()
  }, 1000)
})
onUnmounted(() => clearInterval(clock))

const levelOf = (remaining: number) => {
  if (remaining <= 0) return 'empty'
  return remaining < LOW_PERCENT ? 'low' : ''
}
const rows = computed(() =>
  props.accounts.map(account => {
    const usage = describeSubscriptionUsage(account, now.value)
    const isOld = now.value - Date.parse(account.updatedAt) > OLD_MS
    return {
      ...usage,
      windows: usage.windows.map(window => ({ ...window, level: levelOf(window.remaining) })),
      age: isOld ? t('nextLogs.old', { age: formatCodexObservedAge(account.updatedAt, now.value) }) : '',
      creditExpiries: [usage.bankedResets?.expiry, ...usage.creditsExpiryRows.map(({ value }) => value)]
        .filter(Boolean)
        .join('\n')
    }
  })
)
const lowAccounts = computed(() => rows.value.filter(({ windows }) => windows.some(({ level }) => level)).length)

defineExpose({
  observe: (kind: 'created' | 'updated', event: SubscriptionRequestEvent) => accountDialog.value?.observe(kind, event)
})
</script>

<style scoped>
section {
  min-width: 0;
  padding: 12px 16px;
}

.head {
  display: flex;
  align-items: center;
  gap: 12px;
  margin: -5px 0 1px;
}

.identify {
  margin-left: auto;
}

h2 {
  margin: 0;
  font-size: 14px;
  font-weight: 600;
}

.toggle {
  display: none;
  align-items: center;
  gap: 8px;
  width: 100%;
  height: 36px;
  font-weight: 600;
}

.toggle small {
  margin-left: auto;
  color: var(--warn);
  font-size: 13px;
  font-weight: 400;
}

.toggle small + .v-icon {
  margin-left: 0;
}

.toggle .v-icon {
  margin-left: auto;
}

table {
  width: 100%;
  border-collapse: collapse;
}

th {
  padding: 0 0 2px 12px;
  color: var(--faint);
  font-size: 12px;
  font-weight: 400;
  text-align: left;
  white-space: nowrap;
}

td {
  height: 27px;
  padding: 0 0 0 12px;
  white-space: nowrap;
}

th:first-child,
td:first-child {
  padding-left: 0;
}

.account {
  display: flex;
  align-items: center;
  gap: 8px;
}

.name {
  overflow: hidden;
  max-width: 130px;
  text-overflow: ellipsis;
}

small,
.banked,
.reset {
  color: var(--faint);
  font-size: 12px;
}

.banked {
  margin: -3px 0 3px 23px;
}

.old,
.expiring {
  color: var(--warn);
}

.blocks {
  margin-right: 7px;
}

.low {
  --meter: var(--warn);
}

.percent {
  display: inline-block;
  width: 36px;
  font: 12.5px var(--mono);
}

.low .percent {
  color: var(--warn);
}

.empty {
  --meter: var(--bad);
}

.empty .percent {
  color: var(--bad);
}

.reset:hover {
  color: var(--text);
}

.actions {
  width: 24px;
  padding-left: 4px;
  text-align: right;
}

.menu {
  color: var(--faint);
}

.menu:hover {
  color: var(--text);
}

@media (max-width: 760px) {
  section {
    padding: 6px 12px;
  }

  .head {
    flex-wrap: wrap;
    gap: 0;
    margin: 0;
  }

  .reading {
    width: 100%;
    margin-bottom: 6px;
  }

  .toggle {
    display: flex;
  }

  h2,
  .head .identify,
  .head:not(.open) .reading,
  table:not(.open) {
    display: none;
  }

  th,
  td {
    padding-left: 8px;
  }

  td {
    height: 40px;
  }

  td:first-child {
    white-space: normal;
  }

  .account {
    flex-wrap: wrap;
    gap: 0 6px;
  }

  .banked {
    margin-top: 0;
  }

  .reset {
    display: block;
    margin-top: -3px;
  }

  .blocks {
    display: none;
  }
}
</style>

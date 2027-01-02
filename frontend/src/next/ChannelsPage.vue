<template>
  <PageHeader :title="t('next.channelsOf', { name })">
    <code class="endpoint">{{ ENDPOINTS[pool] }}</code>
    <label class="strategy">
      {{ t('next.strategy') }}
      <select
        class="select"
        :value="currentChannels.loadBalance"
        @change="setLoadBalance(($event.target as HTMLSelectElement).value)"
      >
        <option value="failover">{{ t('loadBalance.failover') }}</option>
        <option value="round-robin">{{ t('loadBalance.roundRobin') }}</option>
        <option value="random">{{ t('loadBalance.random') }}</option>
      </select>
    </label>
    <button type="button" class="button primary" @click="openForm(null)">
      <v-icon size="18">mdi-plus</v-icon>
      {{ t('nextChannels.addTitle') }}
    </button>
  </PageHeader>

  <CooldownNotice
    v-if="modelCooldowns.length"
    :entries="modelCooldowns"
    :channels="list"
    :now="now"
    :busy="isClearingCooldown"
    @resume="clearModelCooldown"
  />

  <section aria-labelledby="in-use">
    <div class="heading">
      <h2 id="in-use">
        {{ t('nextChannels.inUse') }}<span class="count">{{ inUse.length }}</span>
      </h2>
      <span v-if="inUse.length">{{ hint }}</span>
      <div v-if="hasQuotas" class="reading">
        {{ t('nextLogs.quota') }}
        <QuotaSwitch />
      </div>
    </div>
    <draggable
      v-if="inUse.length"
      ref="rows"
      v-model="inUse"
      class="box"
      tag="ol"
      :item-key="keyOf"
      handle=".grip"
      ghost-class="ghost"
      :animation="180"
      @start="isDragging = true"
      @end="isDragging = false"
      @change="saveOrder"
    >
      <template #item="{ element, index }: { element: Channel; index: number }">
        <ChannelRow
          :channel="element"
          :position="index + 1"
          :is-last="index === inUse.length - 1"
          :open="openChannel === keyOf(element)"
          :now="now"
          :metrics="metricsOf(element)"
          :suspension="suspensionOf(element)"
          :account="accountQuotaOf(element)"
          :usage="usageQuotaOf(element)"
          :concurrency="concurrencyOf(element)"
          :can-boost="canBoost"
          :can-delete="canDelete(element)"
          :reset-credits="resetCreditsOf(element)"
          @action="act($event, element)"
        >
          <ChannelTraffic :channel="element" :pool="pool" :metrics="metricsOf(element)" />
        </ChannelRow>
      </template>
    </draggable>
    <p v-else-if="isLoaded" class="box empty">
      {{ reserve.length ? t('nextChannels.noneInUse') : t('nextChannels.noChannels') }}
    </p>
  </section>

  <ReserveList
    v-if="list.length"
    :channels="reserve"
    :metrics-of="metricsOf"
    @enable="setStatus($event, 'active')"
    @edit="openForm"
    @account="account = $event"
    @delete="ask('delete', $event)"
  />

  <ChannelPanel
    :open="showForm"
    :pool="pool"
    :channel="editing"
    :messages-channels="channelsByPool.messages.channels"
    :responses-channels="channelsByPool.responses.channels"
    :saving="isSaving"
    @close="closeForm"
    @save="save"
  />
  <AccountPanel
    :channel="account"
    :quota="account ? accountQuotaOf(account) : undefined"
    :now="now"
    :busy="!!account && (isRefreshing(account) || isResetting(account))"
    @close="account = null"
    @refresh="account && refreshAccountQuota(account)"
    @use-reset-credit="account && ask('resetAccount', account)"
  />
  <ConfirmDialog
    v-model="isAsking"
    :title="question.title"
    :text="question.text"
    :action="question.action"
    :danger="question.kind === 'delete'"
    :busy="isAnswering"
    @confirm="confirm"
  />
</template>

<script setup lang="ts">
import { computed, nextTick, ref, toRef, useTemplateRef } from 'vue'
import { useI18n } from 'vue-i18n'
import draggable from 'vuedraggable'
import { useChannelDialogs } from '../composables/useChannelDialogs'
import { useChannelMetrics } from '../composables/useChannelMetrics'
import { useChannelQuotas } from '../composables/useChannelQuotas'
import { useChannelRefresh } from '../composables/useChannelRefresh'
import { useChannels } from '../composables/useChannels'
import { isActive, useChannelSequence } from '../composables/useChannelSequence'
import { useClock } from '../composables/useClock'
import { showToast } from '../composables/useToasts'
import type { Channel, ChannelPool } from '../services/api'
import AccountPanel from './channels/AccountPanel.vue'
import ChannelPanel from './channels/ChannelPanel.vue'
import ChannelRow, { type ChannelAction } from './channels/ChannelRow.vue'
import ChannelTraffic from './channels/ChannelTraffic.vue'
import CooldownNotice from './channels/CooldownNotice.vue'
import ReserveList from './channels/ReserveList.vue'
import { ENDPOINTS } from './channels/serviceTypes'
import { useChannelActivity } from './channels/useChannelActivity'
import ConfirmDialog from './ConfirmDialog.vue'
import PageHeader from './PageHeader.vue'
import QuotaSwitch from './QuotaSwitch.vue'

const GLIDE = { duration: 240, easing: 'cubic-bezier(0.22, 0.8, 0.3, 1)' }

const props = defineProps<{ pool: ChannelPool; name: string; isSignedIn: boolean }>()
const emit = defineEmits<{ error: [error: unknown] }>()

const { t } = useI18n()
const pool = toRef(props, 'pool')
const isSignedIn = toRef(props, 'isSignedIn')
const now = useClock()

const channels = useChannels({
  pool: computed<ChannelPool | null>(() => props.pool),
  notify: showToast,
  onError: error => emit('error', error)
})
const { channelsByPool, currentPool, currentChannels, isSaving, setLoadBalance } = channels
const { showForm, editing, openForm, closeForm, save } = useChannelDialogs({ currentPool, channels, isSignedIn })
const list = computed(() => currentChannels.value.channels ?? [])
const keyOf = ({ id, index }: Channel) => id || index

const isDragging = ref(false)
const isLoaded = ref(false)
const refresh = async () => {
  if (isDragging.value) return // a new list would move the rows under the pointer
  await channels.refresh()
  isLoaded.value = true
}
const {
  modelCooldowns,
  refresh: refreshMetrics,
  metricsOf,
  isClearingCooldown,
  clearModelCooldown
} = useChannelMetrics({ pool, onError: message => showToast(message, 'error') })
const {
  accountQuotaOf,
  refreshAccountQuota,
  isRefreshing,
  resetAccountQuota,
  isResetting,
  resetCreditsOf,
  usageQuotaOf,
  resetUsageQuota
} = useChannelQuotas({ pool, channels: list, notify: showToast })
const { inUse, reserve, saveOrder, setStatus, resume, canBoost, boost, canDelete } = useChannelSequence({
  pool,
  channels: list,
  refresh,
  notify: showToast
})
const {
  refresh: refreshActivity,
  suspensionOf,
  endSuspension,
  concurrencyOf
} = useChannelActivity({ pool, channels: list, notify: showToast })
useChannelRefresh({
  pool,
  enabled: isSignedIn,
  refreshChannels: async () => {
    await refresh()
    await refreshActivity()
  },
  refreshMetrics
})

const hint = computed(() => {
  const { loadBalance } = currentChannels.value
  if (loadBalance !== 'failover') return t(`nextChannels.hints.${loadBalance === 'random' ? 'random' : 'roundRobin'}`)
  return t(`nextChannels.hints.${inUse.value.filter(isActive).length > 1 ? 'failover' : 'single'}`)
})

const hasQuotas = computed(() => inUse.value.some(ch => accountQuotaOf(ch) || (ch.quotaType && usageQuotaOf(ch))))

const openChannel = ref<string | number | null>(null)
const account = ref<Channel | null>(null)

// The rows glide to their new places. Dragging has this built in.
const rows = useTemplateRef<{ $el: HTMLElement }>('rows')
const glide = async () => {
  if (window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) return
  const items = [...(rows.value?.$el?.children ?? [])]
  const before = items.map(item => item.getBoundingClientRect().top)
  await nextTick()
  items.forEach((item, index) => {
    const offset = before[index] - item.getBoundingClientRect().top
    if (offset) item.animate([{ transform: `translateY(${offset}px)` }, { transform: 'none' }], GLIDE)
  })
}
const move = (channel: Channel, step: number) => {
  const order = [...inUse.value]
  const from = order.indexOf(channel)
  order.splice(from + step, 0, ...order.splice(from, 1))
  void glide()
  inUse.value = order
  void saveOrder()
}

type Question = 'delete' | 'resetAccount' | 'resetUsage'
const isAsking = ref(false)
const isAnswering = ref(false)
const asked = ref<{ kind: Question; channel: Channel } | null>(null) // stays while the dialog fades out
const ask = (kind: Question, channel: Channel) => {
  asked.value = { kind, channel }
  isAsking.value = true
}
const question = computed(() => {
  const { kind, channel } = asked.value ?? { kind: 'delete' as const, channel: null }
  const about = { name: channel?.name ?? '', count: channel ? resetCreditsOf(channel) : 0 }
  return {
    kind,
    title: t(`nextChannels.questions.${kind}.title`, about),
    text: t(`nextChannels.questions.${kind}.text`, about),
    action: t(`nextChannels.questions.${kind}.action`)
  }
})
const confirm = async () => {
  if (!asked.value || isAnswering.value) return
  const { kind, channel } = asked.value
  isAnswering.value = true
  if (kind === 'delete') await channels.remove(props.pool, channel)
  else if (kind === 'resetAccount') await resetAccountQuota(channel)
  else {
    await channels.refresh() // the server only takes the number of the channel, which can have changed
    await resetUsageQuota(channel)
  }
  isAnswering.value = false
  isAsking.value = false
}

const act = (action: ChannelAction, channel: Channel) => {
  const actions: Record<ChannelAction, () => unknown> = {
    traffic: () => (openChannel.value = openChannel.value === keyOf(channel) ? null : keyOf(channel)),
    edit: () => openForm(channel),
    account: () => (account.value = channel),
    refreshAccount: () => refreshAccountQuota(channel),
    resetAccount: () => ask('resetAccount', channel),
    resetUsage: () => ask('resetUsage', channel),
    boost: () => boost(channel),
    up: () => move(channel, -1),
    down: () => move(channel, 1),
    pause: () => setStatus(channel, 'suspended'),
    resume: async () => {
      if (suspensionOf(channel) && !(await endSuspension(channel))) return
      await resume(channel)
    },
    reserve: () => setStatus(channel, 'disabled'),
    delete: () => ask('delete', channel)
  }
  void actions[action]()
}
</script>

<style scoped>
.endpoint {
  margin-right: auto;
  color: var(--faint);
  font: 13px var(--mono);
}

.page-header :deep(h1) {
  margin-right: 0;
}

.strategy {
  display: flex;
  align-items: center;
  gap: 8px;
  color: var(--soft);
}

.reading {
  display: flex;
  align-items: center;
  gap: 8px;
  margin-left: auto;
}

ol {
  margin: 0;
  padding: 0;
  list-style: none;
}

.ghost {
  z-index: 3;
  background: var(--raise);
}

.empty {
  margin: 0;
  padding: 26px;
  color: var(--soft);
  text-align: center;
}

@media (max-width: 760px) {
  .endpoint {
    display: none;
  }

  .strategy {
    margin-left: auto;
  }

  .page-header .primary {
    width: 100%;
    justify-content: center;
  }
}
</style>

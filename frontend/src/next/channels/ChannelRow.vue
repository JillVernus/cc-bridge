<template>
  <li class="channel" :class="{ paused: state.paused }">
    <div class="row">
      <span class="grip" :title="t('nextChannels.drag')" aria-hidden="true"
        ><v-icon size="18">mdi-drag-vertical</v-icon></span
      >
      <span class="position">{{ position }}</span>
      <div class="who">
        <div class="name">
          <b :title="channel.name">{{ channel.name }}</b>
          <a
            v-if="website"
            :href="website"
            target="_blank"
            rel="noopener"
            :title="t('orchestration.openWebsite')"
            :aria-label="t('nextChannels.websiteOf', { name: channel.name })"
            ><v-icon size="14">mdi-open-in-new</v-icon></a
          >
        </div>
        <div class="about" :title="channel.description">
          <v-icon size="14" :icon="serviceIcon(channel.serviceType)" />
          <span>{{ about }}</span>
        </div>
      </div>
      <div class="state" :class="state.kind" :title="state.title">
        {{ state.text }}<small v-if="state.detail">{{ state.detail }}</small>
      </div>
      <RecentCalls :calls="metrics?.recentCalls" :composite="channel.serviceType === 'composite'" />
      <div class="quota">
        <ChannelQuota
          :channel="channel"
          :now="now"
          :account="account"
          :usage-status="usage"
          :concurrency="concurrency"
          @open-account="emit('action', 'account')"
        />
      </div>
      <div class="actions">
        <button
          type="button"
          class="icon-button"
          :aria-expanded="open"
          :title="t('nextLogs.traffic')"
          :aria-label="t('nextChannels.trafficOf', { name: channel.name })"
          @click="emit('action', 'traffic')"
        >
          <v-icon size="18">mdi-chart-bar</v-icon>
        </button>
        <button type="button" class="button edit" @click="emit('action', 'edit')">{{ t('common.edit') }}</button>
        <button type="button" class="button pause" @click="emit('action', state.paused ? 'resume' : 'pause')">
          {{ state.paused ? t('orchestration.resume') : t('orchestration.pause') }}
        </button>
        <v-menu location="bottom end">
          <template #activator="{ props: menu }">
            <button
              v-bind="menu"
              type="button"
              class="icon-button"
              :aria-label="t('nextChannels.moreFor', { name: channel.name })"
            >
              <v-icon size="18">mdi-dots-vertical</v-icon>
            </button>
          </template>
          <v-list density="compact">
            <template v-for="(item, index) in menuItems" :key="item?.action ?? index">
              <v-divider v-if="!item" />
              <v-list-item
                v-else
                :prepend-icon="item.icon"
                :title="item.title"
                :disabled="item.disabled"
                :base-color="item.danger ? 'error' : undefined"
                @click="emit('action', item.action)"
              />
            </template>
          </v-list>
        </v-menu>
      </div>
    </div>
    <slot v-if="open" />
  </li>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type {
  Channel,
  ChannelConcurrencyEntry,
  ChannelMetrics,
  ChannelSuspension,
  ChannelUsageStatus,
  CodexQuotaInfo
} from '../../services/api'
import { clockLeft, timeOrDate } from '../time'
import ChannelQuota from './ChannelQuota.vue'
import RecentCalls from './RecentCalls.vue'
import { serviceIcon } from './serviceTypes'

export type ChannelAction =
  | 'traffic'
  | 'edit'
  | 'account'
  | 'refreshAccount'
  | 'resetAccount'
  | 'resetUsage'
  | 'boost'
  | 'up'
  | 'down'
  | 'pause'
  | 'resume'
  | 'reserve'
  | 'delete'

const props = defineProps<{
  channel: Channel
  position: number
  isLast: boolean
  open: boolean
  now: number
  metrics?: ChannelMetrics
  suspension?: ChannelSuspension
  account?: CodexQuotaInfo
  usage?: ChannelUsageStatus
  concurrency?: ChannelConcurrencyEntry
  canBoost: boolean
  canDelete: boolean
  resetCredits: number
}>()
const emit = defineEmits<{ action: [action: ChannelAction] }>()

const { t } = useI18n()

const isAccount = computed(() => props.channel.serviceType === 'openai-oauth')
const about = computed(() => {
  const { serviceType, compositeMappings, apiKeyCount = 0 } = props.channel
  const type = t(`nextChannels.types.${serviceType}`)
  if (serviceType === 'composite') {
    const rules = compositeMappings?.length ?? 0
    return `${type}, ${t('nextChannels.rules', { count: rules }, rules)}`
  }
  return isAccount.value ? type : `${type}, ${t('nextChannels.keys', { count: apiKeyCount }, apiKeyCount)}`
})
const website = computed(() => {
  const { website, baseUrl } = props.channel
  if (website) return website
  try {
    return new URL(baseUrl).origin
  } catch {
    return ''
  }
})

const boostLeft = computed(() =>
  props.channel.promotionUntil ? Date.parse(props.channel.promotionUntil) - props.now : 0
)
const state = computed(() => {
  const { channel, suspension, now } = props
  if (channel.status === 'suspended') return { kind: 'warn', text: t('nextChannels.paused'), paused: true }
  if (suspension && Date.parse(suspension.suspendedUntil) > now) {
    return {
      kind: 'warn',
      text: t('nextChannels.paused'),
      detail: t('nextChannels.until', { time: timeOrDate(suspension.suspendedUntil, now) }),
      title: t('nextChannels.pausedByRule', { reason: suspension.reason }),
      paused: true
    }
  }
  if (boostLeft.value > 0) {
    return {
      kind: 'boost',
      text: t('nextChannels.triedFirst'),
      detail: t('orchestration.modelCooldownRemaining', { time: clockLeft(boostLeft.value) }),
      paused: false
    }
  }
  return { kind: '', text: t('status.active'), paused: false }
})

type MenuItem = { action: ChannelAction; icon: string; title: string; disabled?: boolean; danger?: boolean }
const menuItems = computed(() => {
  const item = (action: ChannelAction, icon: string, title: string, extra = {}): MenuItem => ({
    action,
    icon,
    title,
    ...extra
  })
  const { paused } = state.value
  const groups: MenuItem[][] = [
    [
      item('edit', 'mdi-pencil-outline', t('common.edit')),
      ...(props.canBoost ? [item('boost', 'mdi-arrow-collapse-up', t('nextChannels.boost'), { disabled: paused })] : [])
    ],
    isAccount.value
      ? [
          item('account', 'mdi-shield-account-outline', t('nextChannels.accountStatus')),
          item('refreshAccount', 'mdi-refresh', t('oauth.refreshQuota')),
          item('resetAccount', 'mdi-backup-restore', t('nextChannels.useResetCredit', { count: props.resetCredits }), {
            disabled: !props.resetCredits
          })
        ]
      : [],
    props.usage ? [item('resetUsage', 'mdi-backup-restore', t('nextChannels.resetUsage'))] : [],
    [
      item('up', 'mdi-arrow-up', t('nextForm.moveUp'), { disabled: props.position === 1 }),
      item('down', 'mdi-arrow-down', t('nextForm.moveDown'), { disabled: props.isLast })
    ],
    [
      paused
        ? item('resume', 'mdi-play', t('orchestration.resume'))
        : item('pause', 'mdi-pause', t('orchestration.pause')),
      item('reserve', 'mdi-archive-outline', t('orchestration.moveToPool')),
      item('delete', 'mdi-delete-outline', props.canDelete ? t('common.delete') : t('nextChannels.deleteLast'), {
        danger: true,
        disabled: !props.canDelete
      })
    ]
  ]
  return groups.filter(group => group.length).flatMap((group, index) => (index ? [null, ...group] : group))
})
</script>

<style scoped>
.channel {
  position: relative;
  background: var(--panel);
}

.channel + .channel {
  border-top: 1px solid var(--line);
}

.row {
  display: grid;
  grid-template-columns: 24px 28px minmax(170px, 1.2fr) 118px 204px minmax(150px, 0.8fr) 212px;
  gap: 0 14px;
  align-items: center;
  min-height: 62px;
  padding: 8px 14px 8px 8px;
}

.grip {
  display: grid;
  place-items: center;
  width: 24px;
  height: 36px;
  color: var(--faint);
  cursor: grab;
  touch-action: none;
}

.grip:hover {
  color: var(--text);
}

.position {
  position: relative;
  z-index: 1;
  display: grid;
  place-items: center;
  width: 26px;
  height: 26px;
  background: var(--brand);
  color: var(--brand-ink);
  font: 700 14px var(--mono);
}

/* From one channel to the next */
.channel:not(:last-child)::before {
  position: absolute;
  top: 46px;
  bottom: -18px;
  left: 58px;
  width: 2px;
  background: repeating-linear-gradient(var(--brand) 0 5px, transparent 5px 9px);
  content: '';
}

.paused .position {
  background: var(--off);
  color: var(--soft);
}

.paused .name b {
  color: var(--soft);
}

.who {
  min-width: 0;
}

.name {
  display: flex;
  align-items: center;
  gap: 7px;
}

.name b {
  overflow: hidden;
  font-size: 15px;
  font-weight: 650;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.name a {
  flex: none;
  color: var(--faint);
}

.name a:hover {
  color: var(--text);
}

.about {
  display: flex;
  align-items: center;
  gap: 6px;
  color: var(--soft);
  font-size: 13px;
}

.about span {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.about .v-icon {
  flex: none;
}

.state small {
  display: block;
  color: var(--soft);
  font-size: 12.5px;
}

.state.warn {
  color: var(--warn);
}

.state.boost {
  color: var(--brand);
  font-weight: 600;
}

.state.boost small {
  font: 12.5px var(--mono);
}

.actions {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 4px;
}

.actions .button {
  height: 30px;
}

.actions .pause {
  justify-content: center;
  min-width: 74px;
}

.icon-button[aria-expanded='true'] {
  color: var(--brand);
}

@media (max-width: 1330px) {
  .channel:not(:last-child)::before {
    left: 54px;
  }

  .row {
    grid-template-columns: 24px 28px minmax(130px, 1fr) 100px 184px minmax(200px, 0.7fr) 156px;
    gap: 0 10px;
  }

  .actions .edit {
    display: none;
  }
}

@media (max-width: 980px) {
  .row {
    grid-template-columns: 24px 28px minmax(0, 1fr) 110px auto;
  }

  .calls,
  .quota:not(:empty) {
    grid-column: 3 / 6;
    margin-top: 6px;
  }

  .channel::before {
    display: none;
  }
}

@media (max-width: 760px) {
  .row {
    grid-template-columns: 30px 28px minmax(0, 1fr) auto;
    padding: 10px 6px;
  }

  .grip {
    width: 30px;
    height: 44px;
  }

  .state {
    grid-column: 3 / 5;
    margin-top: 4px;
  }

  .state small {
    display: inline;
    margin-left: 6px;
  }

  .calls,
  .quota:not(:empty) {
    grid-column: 3 / 5;
  }

  .actions {
    grid-row: 1;
    grid-column: 4;
  }

  .actions .button {
    display: none;
  }
}
</style>

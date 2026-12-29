<template>
  <tr
    class="row"
    :class="{
      running: isRunning,
      failed: item.status === 'error' || item.status === 'timeout',
      open,
      check: checkKind
    }"
    @click="toggle"
  >
    <td v-for="{ id, isNumber } in columns" :key="id" :class="[id, { number: isNumber }]">
      <button v-if="id === 'time'" type="button" :aria-expanded="open" :aria-label="t('nextLogs.details', { time })">
        <span v-if="withDate" class="date">{{ date }}</span>
        {{ time }}
      </button>

      <template v-else-if="id === 'model'">
        <span v-if="checkKind" class="check-badge" :title="t(`requestLog.sessionCheckHint.${checkKind}`)">
          <v-icon size="12">mdi-shield-search</v-icon>{{ t(`requestLog.sessionCheck.${checkKind}`) }}
        </span>
        <b :title="modelTitle">{{ displayModel(item) || '–' }}</b>
        <v-icon v-if="hasModelMapping(item)" size="13" class="soft" :title="modelTitle">mdi-swap-horizontal</v-icon>
        <LogEffortBadge v-if="item.reasoningEffort" class="effort" :effort="item.reasoningEffort" />
        <v-icon v-for="mark in modelMarks" :key="mark.icon" size="14" :color="mark.color" :title="mark.label">
          {{ mark.icon }}
        </v-icon>
      </template>

      <div v-else-if="id === 'channel' && channel" class="with-icon">
        <v-icon v-if="icon" size="15" :icon="icon" />
        <span class="cut" :title="channel">{{ channel }}</span>
        <v-icon v-if="isForwardProxied(item)" size="12" class="soft" :title="t('forwardProxy.title')">
          mdi-shield-lock-outline
        </v-icon>
      </div>

      <span v-else-if="id === 'apiKey'" class="cut">{{ apiKeyName }}</span>

      <div v-else-if="id === 'client'" class="with-icon">
        <span v-if="item.clientId" class="cut" :title="plainUserId(item.clientId)">{{ client }}</span>
        <v-icon v-for="mark in clientMarks" :key="mark.icon" size="13" :color="mark.color" :title="mark.label">
          {{ mark.icon }}
        </v-icon>
      </div>

      <span v-else-if="id === 'session'" class="mono" :title="item.sessionId">{{
        item.sessionId ? shortenId(item.sessionId) : ''
      }}</span>

      <template v-else-if="id === 'firstToken'">
        <span v-if="item.firstTokenTime" :class="{ slow: isSlowStart(item) }">{{
          formatSeconds(item.firstTokenDurationMs ?? 0)
        }}</span>
      </template>

      <template v-else-if="id === 'total'">
        <RunningTime v-if="isRunning" :since="item.initialTime" />
        <span v-else :class="{ slow: isSlowInTotal(item) }">{{ formatSeconds(item.durationMs) }}</span>
      </template>

      <template v-else-if="id === 'speed'">{{ speed }}</template>

      <LogTokensCell v-else-if="id === 'tokens' && hasTokens" :item="item" />

      <template v-else-if="id === 'cost' && !isRunning && item.price > 0">{{ formatCost(item.price) }}</template>

      <template v-else-if="id === 'status'">
        <v-icon v-if="item.hasDebugData" size="14" class="soft" :title="t('requestLog.hasDebugData')">
          mdi-bug-outline
        </v-icon>
        <span class="state" :class="state.kind">{{ state.label }}</span>
      </template>
    </td>
  </tr>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import LogEffortBadge from '../../components/requestLog/LogEffortBadge.vue'
import LogTokensCell from '../../components/requestLog/LogTokensCell.vue'
import type { RequestLog } from '../../services/api'
import { sessionCheckKind } from '../../utils/checkedSessions'
import {
  channelDisplayName,
  continueThinkingMark,
  degradeCheckMark,
  displayModel,
  formatLogTime,
  groupName,
  hasModelMapping,
  isAccelerated,
  isForwardProxied,
  isSlowInTotal,
  isSlowStart,
  plainUserId,
  providerIcon,
  shortenId,
  speedLabel,
  statusLabel,
  tierOverrideLabel,
  transportMark,
  xInitiatorMark,
  type LogMark,
  type LogNames
} from '../../utils/requestLogDisplay'
import { calculateRequestLogTps } from '../../utils/requestLogTps'
import { formatPeriodTime } from '../../utils/trafficBars'
import type { LogColumn } from './columns'
import { formatCost, formatSeconds } from './format'
import RunningTime from './RunningTime.vue'

const props = defineProps<{
  item: RequestLog
  columns: LogColumn[]
  names: LogNames
  open: boolean
  withDate: boolean
}>()
const emit = defineEmits<{ toggle: [] }>()

const { t } = useI18n()

const isRunning = computed(() => props.item.status === 'pending')
const time = computed(() => formatLogTime(props.item.initialTime))
const date = computed(() => formatPeriodTime(Date.parse(props.item.initialTime), { month: 'short', day: 'numeric' }))
const speed = computed(() => calculateRequestLogTps(props.item)?.toFixed(1) ?? '')

const isMark = (mark: LogMark | null | false): mark is LogMark => !!mark && !!mark.icon
const modelTitle = computed(() =>
  hasModelMapping(props.item) ? `${props.item.model} → ${props.item.responseModel}` : undefined
)
const modelMarks = computed(() =>
  [
    isAccelerated(props.item) && { icon: 'mdi-flash', color: 'warning', label: speedLabel(props.item) },
    !!props.item.serviceTierOverridden && {
      icon: 'mdi-auto-fix',
      color: 'info',
      label: tierOverrideLabel(props.item)
    },
    xInitiatorMark(props.item),
    degradeCheckMark(props.item)
  ].filter(isMark)
)
const clientMarks = computed(() => [transportMark(props.item), continueThinkingMark(props.item)].filter(isMark))

// The channel of a running request can still change.
const channel = computed(() =>
  isRunning.value && !props.item.subscriptionAccountKey && !props.item.channelName ? '' : channelDisplayName(props.item)
)
const icon = computed(() => providerIcon(props.item.type))
const checkKind = computed(() => sessionCheckKind(props.item))
// The own requests have a readable ID, which would only become longer when shortened.
const client = computed(() =>
  checkKind.value ? props.item.clientId : groupName('client', props.item.clientId ?? '', props.names)
)
const apiKeyName = computed(() => {
  const { apiKeyId } = props.item
  return apiKeyId === undefined || apiKeyId === null ? '' : (props.names.apiKeys[apiKeyId] ?? String(apiKeyId))
})
const hasTokens = computed(() => {
  const { inputTokens, outputTokens, cacheCreationInputTokens, cacheReadInputTokens } = props.item
  return !isRunning.value && inputTokens + outputTokens + cacheCreationInputTokens + cacheReadInputTokens > 0
})

const state = computed(() => {
  const label = String(statusLabel(props.item))
  switch (props.item.status) {
    case 'pending':
      return { kind: 'now', label: t('nextLogs.running') }
    case 'completed':
      return { kind: 'done', label }
    case 'failover':
    case 'retry_wait':
      return { kind: 'retried', label: t('nextLogs.retried', { status: props.item.httpStatus || '' }).trim() }
    default:
      return { kind: 'error', label: t('nextLogs.failedWith', { status: props.item.httpStatus || '' }).trim() }
  }
})

const toggle = () => {
  if (!getSelection()?.toString()) emit('toggle') // selecting text is not a click
}
</script>

<style scoped>
.row {
  cursor: pointer;
  transition: background-color 0.5s;
}

/* A request of cc-bridge itself, such as a check for model degrade */
.check {
  background: color-mix(in srgb, var(--brand) 10%, var(--panel));
}

.check td:first-child {
  box-shadow: inset 4px 0 var(--brand);
}

.row:hover,
.row.open {
  background: var(--raise);
}

td {
  height: 42px;
  padding: 0 8px;
  border-bottom: 1px solid var(--line);
  white-space: nowrap;
}

td:first-child {
  padding-left: 14px;
}

td:last-child {
  padding-right: 14px;
}

.number {
  text-align: right;
}

.time,
.mono,
.firstToken,
.total,
.speed,
.cost {
  font-family: var(--mono);
  font-variant-numeric: tabular-nums;
}

.date,
.soft {
  color: var(--soft);
}

.model b {
  font-weight: 600;
}

.model .soft,
.model .v-icon {
  margin-left: 6px;
  font-size: 12px;
}

/* It is in the model column because that one is never hidden. */
.model .check-badge {
  display: inline-flex;
  align-items: center;
  gap: 3px;
  height: 20px;
  margin-right: 7px;
  padding: 0 6px;
  border-radius: 3px;
  background: var(--brand);
  color: var(--brand-ink);
  font-size: 11px;
  font-weight: 600;
  vertical-align: middle;
}

.model .check-badge .v-icon {
  margin-left: 0;
}

/* The badge of the classic UI, in colors that are readable in both themes. */
.model .effort.effort {
  border-radius: 3px;
  background: none;
  color: var(--soft);
}

.model .effort.effort-low {
  color: var(--effort-low);
}

.model .effort.effort-medium {
  color: var(--effort-medium);
}

.model .effort.effort-high {
  color: var(--effort-high);
}

.model .effort.effort-xhigh {
  color: var(--effort-xhigh);
}

.model .effort.effort-max {
  color: var(--effort-max);
}

.model .effort.effort-ultra {
  color: var(--effort-ultra);
}

.model .effort.effort-persistent {
  color: var(--effort-persistent);
}

.with-icon {
  display: flex;
  align-items: center;
  gap: 7px;
}

.cut {
  display: inline-block;
  overflow: hidden;
  max-width: 170px;
  text-overflow: ellipsis;
  vertical-align: middle;
}

.apiKey .cut,
.client .cut {
  max-width: 120px;
}

.channel .cut {
  max-width: clamp(110px, 14cqw, 220px);
}

.slow {
  color: var(--warn);
  font-weight: 600;
}

.tokens :deep(.tokens-stacked) {
  gap: 0 6px;
}

.tokens :deep(.token-cell) {
  min-width: 62px;
  font: 12px/1.35 var(--mono);
  opacity: 1;
}

.tokens :deep(.input-color) {
  color: var(--good) !important;
}

.tokens :deep(.output-color) {
  color: var(--brand) !important;
}

.tokens :deep(.cache-create-color) {
  color: var(--soft) !important;
}

.tokens :deep(.cache-hit-color) {
  color: var(--warn) !important;
}

.state {
  margin-left: 4px;
  font-weight: 600;
}

.done {
  color: var(--faint);
  font-family: var(--mono);
  font-weight: 400;
}

.error {
  padding: 2px 7px;
  border-radius: 2px;
  background: var(--bad-bg);
  color: var(--bad);
}

.retried {
  color: var(--warn);
}

.failed td:first-child {
  box-shadow: inset 4px 0 var(--bad);
}

/* A dashed line marches along the bottom of running requests. */
.running {
  --soft: var(--run-soft);
  --faint: var(--run-soft);
  background-color: var(--run-bg);
  background-image: repeating-linear-gradient(90deg, var(--run-ink) 0 10px, transparent 10px 16px);
  background-position: -16px 100%;
  background-repeat: no-repeat;
  background-size: calc(100% + 16px) 2px;
  animation: march 0.64s steps(4) infinite;
}

.running:hover {
  background-color: var(--run-bg);
}

.running td {
  border-bottom-color: transparent;
}

.running td:first-child {
  box-shadow: inset 4px 0 var(--run-edge);
}

.running :deep(.running-time),
.now {
  color: var(--run-ink);
  font-weight: 600;
}

@keyframes march {
  to {
    background-position: 0 100%;
  }
}

@media (max-width: 900px) {
  .row {
    display: grid;
    grid-template-columns: minmax(0, 1fr) auto auto;
    gap: 3px 12px;
    padding: 10px 12px;
    border-bottom: 1px solid var(--line);
  }

  td {
    display: none;
    height: auto;
    padding: 0 !important;
    border: 0;
  }

  .model {
    display: block;
    grid-area: 1 / 1 / 2 / 3;
    overflow: hidden;
    font-size: 14px;
    text-overflow: ellipsis;
  }

  .cost {
    display: block;
    grid-area: 1 / 3;
  }

  .channel {
    display: block;
    grid-area: 2 / 1;
    overflow: hidden;
    color: var(--soft);
  }

  .total {
    display: block;
    grid-area: 2 / 2;
  }

  .status {
    display: block;
    grid-area: 2 / 3;
  }

  .time {
    display: block;
    grid-area: 3 / 1;
    color: var(--faint);
  }

  .tokens {
    display: block;
    grid-area: 3 / 2 / 4 / 4;
  }

  .check,
  .failed,
  .running {
    box-shadow: inset 4px 0 var(--edge);
  }

  .check {
    --edge: var(--brand);
  }

  .failed {
    --edge: var(--bad);
  }

  .running {
    --edge: var(--run-edge);
  }

  .row td:first-child {
    box-shadow: none;
  }
}
</style>

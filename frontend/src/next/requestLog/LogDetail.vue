<template>
  <tr class="detail">
    <td :colspan="columnCount">
      <div class="fold">
        <div class="clip">
          <div class="parts">
            <div>
              <template v-if="messages.length > 0">
                <h3>{{ t(isRetried ? 'nextLogs.whatHappened' : 'nextLogs.error') }}</h3>
                <p v-for="message in messages" :key="message" class="message">{{ message }}</p>
              </template>
              <template v-if="item.durationMs > 0">
                <h3>{{ t('nextLogs.timing') }}</h3>
                <div v-if="streaming !== null" class="timeline" aria-hidden="true">
                  <i :style="{ flex: item.firstTokenDurationMs }" /><i class="streaming" :style="{ flex: streaming }" />
                </div>
                <dl>
                  <template v-if="item.firstTokenTime">
                    <dt>{{ t('nextLogs.toFirstToken') }}</dt>
                    <dd>{{ formatSeconds(item.firstTokenDurationMs ?? 0) }}</dd>
                  </template>
                  <template v-if="streaming !== null">
                    <dt>{{ t('nextLogs.streaming') }}</dt>
                    <dd>{{ formatSeconds(streaming) }}</dd>
                  </template>
                  <dt>{{ t('nextLogs.total') }}</dt>
                  <dd>{{ formatSeconds(item.durationMs) }}</dd>
                </dl>
              </template>
              <button type="button" class="link-button" @click="emit('openRequest')">
                <v-icon size="16">mdi-bug-outline</v-icon>
                {{ t('nextLogs.openRequest') }}
              </button>
            </div>
            <div>
              <h3>{{ t('nextLogs.costTitle') }}</h3>
              <dl>
                <template v-for="part in costs" :key="part.label">
                  <dt>
                    {{ part.label }} <span class="count">{{ formatNumber(part.tokens) }}</span>
                  </dt>
                  <dd>{{ formatRequestPrice(part.cost) }}</dd>
                </template>
                <dt class="sum">{{ t('nextLogs.total') }}</dt>
                <dd class="sum">{{ formatRequestPrice(item.price) }}</dd>
              </dl>
              <p v-if="item.pricedByTargetModel" class="note">{{ t('nextLogs.pricedByTarget') }}</p>
            </div>
            <div>
              <h3>{{ t('nextLogs.request') }}</h3>
              <dl>
                <template v-for="fact in facts" :key="fact.label">
                  <dt>{{ fact.label }}</dt>
                  <dd class="fact">
                    {{ fact.value }}
                    <button
                      v-if="fact.isClient"
                      type="button"
                      class="link-button"
                      @click="emit('editAlias', item.clientId!)"
                    >
                      {{ t('nextLogs.setName') }}
                    </button>
                  </dd>
                </template>
              </dl>
            </div>
          </div>
        </div>
      </div>
    </td>
  </tr>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RequestLog } from '../../services/api'
import { sessionCheckKind } from '../../utils/checkedSessions'
import { formatNumber } from '../../utils/format'
import {
  channelDisplayName,
  continueThinkingMark,
  degradeCheckMark,
  formatLogTime,
  formatRequestPrice,
  hasModelMapping,
  isAccelerated,
  isForwardProxied,
  legacyProviderName,
  plainUserId,
  speedLabel,
  tierOverrideLabel,
  transportMark,
  xInitiatorMark,
  type LogNames
} from '../../utils/requestLogDisplay'
import { calculateRequestLogStreamingDurationMs } from '../../utils/requestLogTps'
import { dayOf } from '../time'
import { formatSeconds } from './format'

const props = defineProps<{ item: RequestLog; columnCount: number; names: LogNames }>()
const emit = defineEmits<{ openRequest: []; editAlias: [userId: string] }>()

const { t } = useI18n()

// A request that failed before the first token never streamed.
const streaming = computed(() =>
  props.item.firstTokenTime ? calculateRequestLogStreamingDurationMs(props.item) : null
)
const isRetried = computed(() => ['failover', 'retry_wait'].includes(props.item.status))
const messages = computed(() => {
  const { error, upstreamError, failoverInfo } = props.item
  // These two are shown among the facts, with a readable label.
  const isMark = continueThinkingMark(props.item) || sessionCheckKind(props.item)
  return [...new Set([error, upstreamError, isMark ? '' : failoverInfo])].filter(message => !!message)
})

const costs = computed(() => {
  const { item } = props
  return [
    { label: t('requestLog.input'), tokens: item.inputTokens, cost: item.inputCost },
    { label: t('requestLog.output'), tokens: item.outputTokens, cost: item.outputCost },
    { label: t('nextLogs.cacheRead'), tokens: item.cacheReadInputTokens, cost: item.cacheReadCost },
    { label: t('nextLogs.cacheWrite'), tokens: item.cacheCreationInputTokens, cost: item.cacheCreationCost }
  ]
})

const AFTERWARDS: Partial<Record<RequestLog['status'], string>> = { retry_wait: 'sameChannel', failover: 'nextChannel' }
const facts = computed(() => {
  const { item, names } = props
  const checkKind = sessionCheckKind(item)
  const alias = item.clientId && names.clients[item.clientId]
  const { apiKeyId } = item
  const afterwards = AFTERWARDS[item.status]
  return [
    { label: t('nextLogs.afterwards'), value: afterwards && t(`nextLogs.${afterwards}`) },
    { label: t('requestLog.channel'), value: channelDisplayName(item) },
    { label: t('requestLog.legacyProviderName'), value: legacyProviderName(item) },
    { label: t('forwardProxy.title'), value: isForwardProxied(item) && item.domain },
    { label: t('requestLog.requestedModel'), value: hasModelMapping(item) && item.model },
    { label: t('nextLogs.answeredBy'), value: hasModelMapping(item) && item.responseModel },
    {
      label: t('nextLogs.columns.apiKey'),
      value: apiKeyId !== undefined && apiKeyId !== null && (names.apiKeys[apiKeyId] ?? String(apiKeyId))
    },
    { label: t('nextLogs.clientName'), value: alias },
    { label: t('requestLog.clientId'), value: plainUserId(item.clientId), isClient: !checkKind },
    { label: t('requestLog.sessionId'), value: item.sessionId },
    { label: t('nextLogs.accountCheck'), value: checkKind && t(`requestLog.sessionCheckHint.${checkKind}`) },
    { label: t('requestLog.degradeCheck'), value: degradeCheckMark(item)?.label },
    { label: t('requestLog.upstreamAccount'), value: item.upstreamAccount },
    {
      label: t('requestLog.upstreamSession'),
      value: item.upstreamSession !== item.sessionId && item.upstreamSession
    },
    { label: t('requestLog.transport'), value: transportMark(item)?.label },
    { label: t('requestLog.continueThinking'), value: continueThinkingMark(item)?.label },
    {
      label: t('nextLogs.serviceTier'),
      value: [isAccelerated(item) && speedLabel(item), item.serviceTierOverridden && tierOverrideLabel(item)]
        .filter(Boolean)
        .join(', ')
    },
    { label: 'X-Initiator', value: xInitiatorMark(item)?.label },
    { label: t('nextReport.endpoint'), value: item.endpoint },
    {
      label: t('nextLogs.finished'),
      value:
        item.status !== 'pending' &&
        item.completeTime &&
        `${dayOf(item.completeTime)}, ${formatLogTime(item.completeTime)}`
    },
    { label: t('debugModal.stream'), value: t(item.stream ? 'common.yes' : 'common.no') },
    { label: t('nextCredits.requestId'), value: item.id }
  ].filter(({ value }) => value)
})
</script>

<style scoped>
td {
  padding: 0;
  background: var(--bg);
  white-space: normal;
}

/* A table row cannot change its height smoothly, so its content does. The classes come from the transition of LogTable. */
.fold {
  display: grid;
  grid-template-rows: 1fr;
}

.clip {
  overflow: hidden;
  min-height: 0;
}

.detail:is(.glide-enter-active, .still-enter-active, .glide-leave-active, .still-leave-active) {
  transition: opacity 0.26s;
}

.detail:is(.glide-enter-active, .still-enter-active, .glide-leave-active, .still-leave-active) .fold {
  transition: grid-template-rows 0.26s cubic-bezier(0.4, 0, 0.2, 1);
}

.detail:is(.glide-enter-from, .still-enter-from, .glide-leave-to, .still-leave-to) {
  opacity: 0;
  transform: none;
}

.detail:is(.glide-enter-from, .still-enter-from, .glide-leave-to, .still-leave-to) .fold {
  grid-template-rows: 0fr;
}

.parts {
  display: grid;
  grid-template-columns: minmax(0, 1.2fr) minmax(0, 1fr) minmax(0, 1.4fr);
  gap: 26px;
  padding: 14px 16px 16px;
  border-bottom: 1px solid var(--line);
}

h3 {
  margin: 0 0 8px;
  font-size: 13px;
  font-weight: 600;
}

.message {
  max-height: 200px;
  margin: 0 0 10px;
  padding: 8px 10px;
  overflow: auto;
  overflow-wrap: anywhere;
  border-radius: 3px;
  background: var(--bad-bg);
}

.timeline {
  display: flex;
  gap: 2px;
  height: 12px;
  margin-bottom: 8px;
}

.timeline i {
  min-width: 3px;
  background: var(--faint);
}

.timeline .streaming {
  background: var(--brand);
}

dl {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr);
  gap: 4px 14px;
  margin: 0 0 6px;
}

dt {
  color: var(--soft);
}

dd {
  margin: 0;
  overflow-wrap: anywhere;
  font-family: var(--mono);
  text-align: right;
}

.count {
  color: var(--faint);
  font-family: var(--mono);
}

.sum {
  color: var(--text);
  font-weight: 600;
}

.note {
  margin: 0;
  color: var(--soft);
}

@media (max-width: 900px) {
  .detail,
  td {
    display: block;
  }

  .parts {
    grid-template-columns: minmax(0, 1fr);
    gap: 16px;
    padding: 12px;
  }
}
</style>

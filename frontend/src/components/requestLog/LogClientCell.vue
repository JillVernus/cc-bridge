<template>
  <v-tooltip v-if="withSession || item.clientId" location="top" max-width="600">
    <template v-slot:activator="{ props: tooltip }">
      <div v-if="withSession" v-bind="tooltip" class="stacked-cell">
        <LogClientId
          v-if="item.clientId"
          :item="item"
          :alias="alias"
          :can-edit-alias="canEditAlias"
          @edit-alias="emit('editAlias', $event)"
        />
        <span v-else class="text-caption mono-text id-cell">—</span>
        <span v-if="item.sessionId" class="stacked-secondary mono-text">{{ shortenId(item.sessionId) }}</span>
      </div>
      <LogClientId
        v-else
        v-bind="tooltip"
        :item="item"
        :alias="alias"
        :can-edit-alias="canEditAlias"
        @edit-alias="emit('editAlias', $event)"
      />
    </template>
    <div class="id-tooltip">
      <div v-if="alias" class="alias-tooltip-row">
        <span class="id-label">{{ t('requestLog.alias') }}:</span> {{ alias }}
      </div>
      <div v-for="{ label, value } in details" :key="label">
        <span v-if="label" class="id-label">{{ label }}:</span> {{ value }}
      </div>
    </div>
  </v-tooltip>
  <span v-else class="text-caption mono-text id-cell">—</span>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RequestLog } from '../../services/api'
import { sessionCheckKind } from '../../utils/checkedSessions'
import {
  continueThinkingMark,
  degradeCheckMark,
  plainUserId,
  shortenId,
  transportMark
} from '../../utils/requestLogDisplay'
import LogClientId from './LogClientId.vue'

const props = defineProps<{
  item: RequestLog
  aliases: Record<string, string>
  withSession: boolean
  canEditAlias: boolean
}>()
const emit = defineEmits<{ editAlias: [userId: string] }>()

const { t } = useI18n()

const alias = computed(() => (props.item.clientId ? props.aliases[props.item.clientId] : undefined))

const clientDetails = computed(() => {
  const { item } = props
  const sessionCheck = sessionCheckKind(item)
  return [
    { label: t('requestLog.clientId'), value: plainUserId(item.clientId) },
    { label: t('requestLog.transport'), value: transportMark(item)?.label },
    { label: t('requestLog.continueThinking'), value: continueThinkingMark(item)?.label },
    { label: '', value: sessionCheck && t(`requestLog.sessionCheckHint.${sessionCheck}`) },
    { label: t('requestLog.degradeCheck'), value: degradeCheckMark(item)?.label },
    { label: t('requestLog.upstreamAccount'), value: item.upstreamAccount },
    { label: t('requestLog.upstreamSession'), value: item.upstreamSession !== item.sessionId && item.upstreamSession }
  ].filter(({ value }) => value)
})
const details = computed(() => [
  ...(props.item.clientId ? clientDetails.value : [{ label: t('requestLog.clientId'), value: '—' }]),
  ...(props.withSession ? [{ label: t('requestLog.sessionId'), value: props.item.sessionId || '—' }] : [])
])
</script>

<style scoped src="./shared.css"></style>

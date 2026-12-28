<template>
  <div v-if="item.status === 'pending' && !item.subscriptionAccountKey" class="d-flex flex-column ga-1">
    <div class="skeleton-bar" style="width: 80px; height: 12px" />
    <div class="skeleton-bar" style="width: 56px; height: 10px" />
  </div>
  <LogChannelChip v-else-if="!withModel" :item="item" />
  <v-tooltip v-else location="top" max-width="400">
    <template v-slot:activator="{ props: tooltip }">
      <div v-bind="tooltip" class="stacked-cell">
        <LogChannelChip :item="item" />
        <span v-if="item.model || item.responseModel" class="stacked-secondary">
          {{ displayModel(item) }}
          <LogEffortBadge v-if="item.reasoningEffort" :effort="item.reasoningEffort" />
          <v-icon v-else-if="hasModelMapping(item)" size="10" class="ml-1">mdi-swap-horizontal</v-icon>
          <LogModelIcons :item="item" />
        </span>
      </div>
    </template>
    <div class="stacked-tooltip">
      <div v-for="{ label, value } in details" :key="label">
        <strong>{{ label }}</strong> {{ value }}
      </div>
    </div>
  </v-tooltip>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RequestLog } from '../../services/api'
import {
  channelDisplayName,
  displayModel,
  hasModelMapping,
  isAccelerated,
  isForwardProxied,
  legacyProviderName,
  speedLabel,
  tierOverrideLabel,
  transportMark,
  xInitiatorMark
} from '../../utils/requestLogDisplay'
import LogChannelChip from './LogChannelChip.vue'
import LogEffortBadge from './LogEffortBadge.vue'
import LogModelIcons from './LogModelIcons.vue'

const props = defineProps<{ item: RequestLog; withModel: boolean }>()

const { t } = useI18n()

const details = computed(() => {
  const { item } = props
  const channel = channelDisplayName(item)
  return [
    {
      label: `${t('requestLog.channel')}:`,
      value: isForwardProxied(item) ? `${channel} (${t('forwardProxy.title')})` : channel
    },
    { label: `${t('requestLog.providerType')}:`, value: item.type },
    { label: `${t('requestLog.legacyProviderName')}:`, value: legacyProviderName(item) },
    { label: `${t('requestLog.transport')}:`, value: transportMark(item)?.label },
    { label: `${t('requestLog.model')}:`, value: displayModel(item) },
    { label: t('requestLog.reasoningEffort'), value: item.reasoningEffort },
    {
      label: `${t('requestLog.requestedModel')}:`,
      value: hasModelMapping(item) && `${item.model} → ${item.responseModel}`
    },
    { label: `${speedLabel(item)}:`, value: isAccelerated(item) && t('common.yes') },
    { label: `${tierOverrideLabel(item)}:`, value: item.serviceTierOverridden && t('common.yes') },
    { label: 'X-Initiator:', value: xInitiatorMark(item)?.label }
  ].filter(({ value }) => value)
})
</script>

<style scoped src="./shared.css"></style>

<style scoped>
/* Stacked tooltip */
.stacked-tooltip {
  font-size: 0.85rem;
  line-height: 1.5;
}

.stacked-tooltip div {
  margin-bottom: 2px;
}

.stacked-tooltip strong {
  color: rgba(255, 255, 255, 0.7);
  margin-right: 4px;
}
</style>

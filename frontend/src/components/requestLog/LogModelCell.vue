<template>
  <v-tooltip :disabled="!hasDetails" location="top" :max-width="item.reasoningEffort ? 480 : 400">
    <template v-slot:activator="{ props: tooltip }">
      <span
        v-bind="tooltip"
        class="text-caption font-weight-medium"
        :class="{ 'model-with-details': item.reasoningEffort || isMapped }"
      >
        {{ displayModel(item) }}
        <LogEffortBadge v-if="item.reasoningEffort" :effort="item.reasoningEffort" />
        <v-icon v-if="isMapped" size="12" class="ml-1">mdi-swap-horizontal</v-icon>
        <LogModelIcons :item="item" />
      </span>
    </template>

    <LogEffortDetails v-if="item.reasoningEffort" :effort="item.reasoningEffort">
      <template v-if="isMapped">
        <span class="ml-2 effort-label">{{ t('requestLog.requestedModel') }}</span>
        <span>{{ item.model }} → {{ item.responseModel }}</span>
      </template>
      <template v-if="isAccelerated(item)">
        <v-icon size="14" color="warning">mdi-flash</v-icon>
        <span class="effort-label">{{ speedLabel(item) }}</span>
      </template>
      <template v-if="item.serviceTierOverridden">
        <v-icon size="14" class="ml-2" color="info">mdi-auto-fix</v-icon>
        <span class="ml-1">{{ tierOverrideLabel(item) }}</span>
      </template>
      <template v-if="xInitiator">
        <span class="ml-2 effort-label">X-Initiator</span>
        <span>{{ xInitiator.label }}</span>
      </template>
    </LogEffortDetails>
    <div v-else-if="isMapped" class="model-mapping-tooltip">
      <span class="request-model">{{ item.model }}</span>
      <v-icon size="14" class="mx-1">mdi-arrow-right</v-icon>
      <span class="response-model">{{ item.responseModel }}</span>
      <template v-if="isAccelerated(item)">
        <v-icon size="14" class="ml-2" color="warning">mdi-flash</v-icon>
        <span class="ml-1">{{ speedLabel(item) }}</span>
      </template>
      <template v-if="item.serviceTierOverridden">
        <v-icon size="14" class="ml-2" color="info">mdi-auto-fix</v-icon>
        <span class="ml-1">{{ tierOverrideLabel(item) }}</span>
      </template>
      <span v-if="xInitiator" class="ml-2">- {{ xInitiator.label }}</span>
    </div>
    <span v-else>{{ marks.join(' - ') }}</span>
  </v-tooltip>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RequestLog } from '../../services/api'
import {
  displayModel,
  hasModelMapping,
  isAccelerated,
  speedLabel,
  tierOverrideLabel,
  xInitiatorMark
} from '../../utils/requestLogDisplay'
import LogEffortBadge from './LogEffortBadge.vue'
import LogEffortDetails from './LogEffortDetails.vue'
import LogModelIcons from './LogModelIcons.vue'

const props = defineProps<{ item: RequestLog }>()

const { t } = useI18n()

const isMapped = computed(() => hasModelMapping(props.item))
const xInitiator = computed(() => xInitiatorMark(props.item))
const marks = computed(() =>
  [
    isAccelerated(props.item) && speedLabel(props.item),
    props.item.serviceTierOverridden && tierOverrideLabel(props.item),
    xInitiator.value?.label
  ].filter(Boolean)
)
const hasDetails = computed(() => !!props.item.reasoningEffort || isMapped.value || marks.value.length > 0)
</script>

<style scoped>
/* Model mapping tooltip styles */
.model-with-details {
  cursor: pointer;
  text-decoration: underline dotted;
  text-underline-offset: 3px;
}

.model-mapping-tooltip {
  display: flex;
  align-items: center;
  font-family: 'Courier New', monospace;
  font-size: 12px;
  white-space: nowrap;
  color: #fff;
}

.model-mapping-tooltip .request-model {
  color: #64b5f6;
  font-weight: 500;
}

.model-mapping-tooltip .v-icon {
  color: rgba(255, 255, 255, 0.7);
}

.model-mapping-tooltip .response-model {
  color: #81c784;
  font-weight: 500;
}
</style>

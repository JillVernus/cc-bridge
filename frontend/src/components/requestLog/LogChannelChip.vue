<template>
  <v-chip
    size="x-small"
    variant="text"
    class="provider-chip"
    :class="{ 'subscription-channel': !!item.subscriptionAccountKey }"
  >
    <v-icon v-if="icon" start size="14" :icon="icon" class="provider-icon mr-1" />
    <span class="subscription-channel-label">{{ channelDisplayName(item) }}</span>
    <v-tooltip v-if="isForwardProxied(item)" location="top">
      <template v-slot:activator="{ props: tooltip }">
        <v-icon v-bind="tooltip" size="12" class="ml-1" color="grey">mdi-shield-lock-outline</v-icon>
      </template>
      {{ t('forwardProxy.title') }}
    </v-tooltip>
  </v-chip>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import type { RequestLog } from '../../services/api'
import { channelDisplayName, isForwardProxied, providerIcon } from '../../utils/requestLogDisplay'

const props = defineProps<{ item: RequestLog }>()

const { t } = useI18n()
const icon = computed(() => providerIcon(props.item.type))
</script>

<style scoped>
/* Subscription accounts can have long names */
.subscription-channel .subscription-channel-label {
  min-width: 0;
  white-space: normal;
  overflow-wrap: anywhere;
}

.subscription-channel {
  max-width: 100%;
  height: auto;
  min-height: 20px;
}

.subscription-channel :deep(.v-chip__content) {
  min-width: 0;
  white-space: normal;
  line-height: 1.35;
}

.provider-chip :deep(.custom-icon) {
  margin-right: 4px;
}

.provider-chip :deep(.custom-icon svg) {
  width: 14px;
  height: 14px;
}
</style>

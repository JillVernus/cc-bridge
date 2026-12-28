<template>
  <v-card variant="outlined" rounded="lg">
    <v-card-title class="d-flex align-center justify-space-between pa-4 pb-2">
      <div class="d-flex align-center ga-2">
        <v-icon color="primary">mdi-source-branch</v-icon>
        <span class="text-body-1 font-weight-bold">{{ t('addChannel.compositeMappings') }}</span>
      </div>
      <v-chip size="small" color="info" variant="tonal">{{ t('addChannel.modelRouting') }}</v-chip>
    </v-card-title>

    <v-card-text class="pt-2">
      <div class="text-body-2 text-medium-emphasis mb-4">
        {{ t('addChannel.compositeFailoverHint') }}
      </div>

      <!-- 3-Column Model Routing -->
      <div class="model-columns">
        <div v-for="pattern in COMPOSITE_PATTERNS" :key="pattern" class="model-column">
          <!-- Model Header -->
          <div class="column-header">
            <span class="model-name">{{ pattern }}</span>
            <v-icon v-if="isModelValid(pattern)" size="x-small" color="success">mdi-check-circle</v-icon>
            <v-tooltip v-else location="top">
              <template #activator="{ props }">
                <v-icon v-bind="props" size="x-small" color="error">mdi-alert-circle</v-icon>
              </template>
              {{ getModelError(pattern) }}
            </v-tooltip>
          </div>

          <!-- Vertical Channel List -->
          <div class="channel-list">
            <draggable
              :modelValue="modelChains[pattern]"
              @update:modelValue="(val: string[]) => onDragEnd(pattern, val)"
              item-key="index"
              handle=".drag-handle"
              :animation="150"
              ghost-class="drag-ghost"
              class="draggable-container"
            >
              <template #item="{ element: channelId, index }">
                <div class="channel-row">
                  <!-- Channel Select -->
                  <div class="channel-item" :class="{ 'is-draggable': channelId !== '' }">
                    <!-- Drag Handle (only for populated slots) -->
                    <v-icon v-if="channelId !== ''" size="small" class="drag-handle" color="grey"
                      >mdi-drag-vertical</v-icon
                    >
                    <div v-else class="drag-handle-placeholder"></div>
                    <v-select
                      :modelValue="channelId"
                      @update:modelValue="val => updateChannelAt(pattern, index, val)"
                      :items="getAvailableTargetsFor(pattern, index)"
                      item-title="displayName"
                      item-value="key"
                      variant="outlined"
                      density="compact"
                      hide-details
                      :placeholder="index === 0 ? t('addChannel.primary') : t('addChannel.failoverN', { n: index })"
                      class="channel-select"
                      :class="{ 'primary-select': index === 0 }"
                    >
                      <template #selection="{ item }">
                        <div class="d-flex align-center ga-2">
                          <v-icon size="14" :icon="getServiceTypeIcon(item.raw.serviceType)" :title="item.raw.serviceType" />
                          <span class="text-body-2">{{ item.raw.name }}</span>
                        </div>
                      </template>
                      <template #item="{ item, props }">
                        <v-list-item v-bind="props" :title="item.raw.name" :subtitle="item.raw.poolLabel">
                          <template #prepend>
                            <div class="d-flex align-center ga-1">
                              <v-icon size="14" :icon="getServiceTypeIcon(item.raw.serviceType)" :title="item.raw.serviceType" />
                              <v-icon size="x-small" :color="getChannelStatusColor(item.raw)">mdi-circle</v-icon>
                            </div>
                          </template>
                          <template #append>
                            <v-chip size="x-small" variant="outlined" color="primary">{{ item.raw.poolLabel }}</v-chip>
                          </template>
                        </v-list-item>
                      </template>
                    </v-select>
                    <!-- Remove button -->
                    <v-btn
                      size="x-small"
                      icon
                      variant="text"
                      color="error"
                      class="remove-btn"
                      @click="removeChannelAt(pattern, index)"
                    >
                      <v-icon size="x-small">mdi-close</v-icon>
                    </v-btn>
                  </div>

                  <!-- Arrow (except for last) -->
                  <div v-if="index < modelChains[pattern].length - 1" class="arrow-down">
                    <v-icon size="small" color="grey">mdi-arrow-down</v-icon>
                  </div>
                </div>
              </template>
            </draggable>

            <!-- Add Button -->
            <v-btn
              icon
              size="x-small"
              variant="tonal"
              color="primary"
              class="add-btn"
              @click="addChannelSlot(pattern)"
              :disabled="modelChains[pattern].length >= availableCompositeTargets.length"
            >
              <v-icon size="x-small">mdi-plus</v-icon>
            </v-btn>
          </div>
        </div>
      </div>

      <!-- Validation Errors -->
      <v-alert v-if="validationError" type="error" variant="tonal" class="mt-3" rounded="lg" density="compact">
        {{ validationError }}
      </v-alert>
    </v-card-text>
  </v-card>
</template>

<script setup lang="ts">
import { toRef } from 'vue'
import { useI18n } from 'vue-i18n'
import draggable from 'vuedraggable'
import { useMessagesCompositeChains } from '../composables/useMessagesCompositeChains'
import type { Channel, CompositeMapping } from '../services/api'
import { COMPOSITE_PATTERNS } from '../utils/compositeMappings'

const { t } = useI18n()

const props = withDefaults(
  defineProps<{
    modelValue: CompositeMapping[]
    allChannels: Channel[] // messages pool channels
    responsesChannels?: Channel[] // responses pool channels
  }>(),
  { responsesChannels: () => [] }
)

const emit = defineEmits<{
  'update:modelValue': [value: CompositeMapping[]]
}>()

const {
  modelChains,
  availableCompositeTargets,
  getAvailableTargetsFor,
  updateChannelAt,
  removeChannelAt,
  addChannelSlot,
  onDragEnd,
  isModelValid,
  getModelError,
  validationError
} = useMessagesCompositeChains({
  mappings: toRef(props, 'modelValue'),
  messagesChannels: toRef(props, 'allChannels'),
  responsesChannels: toRef(props, 'responsesChannels'),
  onChange: mappings => emit('update:modelValue', mappings)
})
const getServiceTypeIcon = (serviceType: Channel['serviceType']): string => {
  if (serviceType === 'claude' || serviceType === 'composite') {
    return 'custom:claude'
  }
  if (serviceType === 'gemini') {
    return 'custom:gemini'
  }
  if (serviceType === 'responses') {
    return 'custom:codex'
  }
  if (
    serviceType === 'openai' ||
    serviceType === 'openai_chat' ||
    serviceType === 'openaiold' ||
    serviceType === 'openai-oauth'
  ) {
    return 'custom:openai'
  }
  return 'custom:codex'
}

const getChannelStatusColor = (channel: { status?: string }): string => {
  switch (channel.status) {
    case 'active':
      return 'success'
    case 'suspended':
      return 'warning'
    default:
      return 'grey'
  }
}
</script>

<style scoped>
.model-columns {
  display: flex;
  gap: 16px;
}

.model-column {
  flex: 1;
  min-width: 0;
  display: flex;
  flex-direction: column;
  align-items: center;
}

.column-header {
  display: flex;
  align-items: center;
  gap: 6px;
  margin-bottom: 12px;
}

.model-name {
  font-size: 0.875rem;
  font-weight: 600;
  color: rgb(var(--v-theme-on-surface));
}

.channel-list {
  display: flex;
  flex-direction: column;
  align-items: center;
  width: 100%;
}

.draggable-container {
  width: 100%;
  display: flex;
  flex-direction: column;
  align-items: center;
}

.channel-row {
  width: 100%;
  display: flex;
  flex-direction: column;
  align-items: center;
}

.channel-item {
  display: flex;
  align-items: center;
  gap: 4px;
  width: 100%;
}

.channel-item.is-draggable {
  cursor: default;
}

.drag-handle {
  cursor: grab;
  flex-shrink: 0;
  opacity: 0.5;
  transition: opacity 0.15s ease;
}

.drag-handle:hover {
  opacity: 1;
}

.drag-handle:active {
  cursor: grabbing;
}

.drag-handle-placeholder {
  width: 20px;
  flex-shrink: 0;
}

.drag-ghost {
  opacity: 0.5;
  background: rgba(var(--v-theme-primary), 0.1);
  border-radius: 4px;
}

.channel-select {
  flex: 1;
  min-width: 0;
}

.channel-select.primary-select :deep(.v-field) {
  border-color: rgb(var(--v-theme-primary));
}

.remove-btn {
  flex-shrink: 0;
  margin-left: -4px;
}

.arrow-down {
  display: flex;
  justify-content: center;
  padding: 2px 0;
}

.add-btn {
  margin-top: 4px;
}

/* Responsive: stack on small screens */
@media (max-width: 600px) {
  .model-columns {
    flex-direction: column;
    gap: 24px;
  }

  .model-column {
    padding-bottom: 16px;
    border-bottom: 1px solid rgba(var(--v-theme-on-surface), 0.1);
  }

  .model-column:last-child {
    border-bottom: none;
    padding-bottom: 0;
  }
}
</style>

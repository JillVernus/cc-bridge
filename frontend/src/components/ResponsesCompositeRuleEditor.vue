<template>
  <v-card variant="outlined" rounded="lg">
    <v-card-title class="d-flex align-center justify-space-between pa-4 pb-2 flex-wrap ga-2">
      <div class="d-flex align-center ga-2">
        <v-icon color="primary">mdi-source-branch</v-icon>
        <span class="text-body-1 font-weight-bold">{{ t('responsesComposite.title') }}</span>
      </div>
      <v-chip size="small" color="info" variant="tonal">{{ t('responsesComposite.badge') }}</v-chip>
    </v-card-title>

    <v-card-text class="pt-2">
      <div class="text-body-2 text-medium-emphasis mb-4">{{ t('responsesComposite.hint') }}</div>

      <v-alert
        v-if="availableTargets.length === 0"
        type="warning"
        variant="tonal"
        density="compact"
        rounded="lg"
        class="mb-4"
      >
        {{ t('responsesComposite.noTargets') }}
      </v-alert>

      <v-alert v-if="hasLegacyRules" type="info" variant="tonal" density="compact" rounded="lg" class="mb-4">
        {{ t('responsesComposite.legacyNotice') }}
      </v-alert>

      <!-- Rule table -->
      <div class="rule-table">
        <div class="rule-head">
          <span class="rule-col-match">{{ t('responsesComposite.colMatch') }}</span>
          <span class="rule-col-channel">{{ t('responsesComposite.colChannel') }}</span>
          <span class="rule-col-actions"></span>
        </div>

        <div v-if="rules.length === 0" class="rule-empty text-body-2 text-medium-emphasis">
          {{ t('responsesComposite.noRules') }}
        </div>

        <div v-for="(rule, index) in rules" :key="rule.uid" class="rule-group">
          <div class="rule-row" :class="{ 'rule-row-open': expanded === rule.uid }">
            <div class="rule-col-match">
              <v-chip size="x-small" variant="tonal" :color="matchTypeColor(rule.matchType)" class="mr-2">
                {{ matchTypeLabel(rule.matchType) }}
              </v-chip>
              <span class="rule-pattern text-body-2">
                {{ rule.matchType === 'fallback' ? t('responsesComposite.anyModel') : rule.pattern || '—' }}
              </span>
            </div>
            <div class="rule-col-channel text-body-2">
              {{ targetLabel(rule.targetChannelId) }}
              <v-chip v-if="rule.backupChannelIds.length" size="x-small" variant="tonal" color="info" class="ml-1">
                {{ t('responsesComposite.backupCount', { count: rule.backupChannelIds.length }) }}
              </v-chip>
            </div>
            <div class="rule-col-actions">
              <v-btn
                size="x-small"
                icon
                variant="text"
                :aria-label="t('responsesComposite.moveRuleUp')"
                :disabled="index === 0"
                @click="moveRule(index, -1)"
              >
                <v-icon size="small">mdi-arrow-up</v-icon>
              </v-btn>
              <v-btn
                size="x-small"
                icon
                variant="text"
                :aria-label="t('responsesComposite.moveRuleDown')"
                :disabled="index === rules.length - 1"
                @click="moveRule(index, 1)"
              >
                <v-icon size="small">mdi-arrow-down</v-icon>
              </v-btn>
              <v-btn
                size="x-small"
                icon
                variant="text"
                :aria-label="t('responsesComposite.editRule')"
                @click="toggleExpanded(rule.uid)"
              >
                <v-icon size="small">{{ expanded === rule.uid ? 'mdi-chevron-up' : 'mdi-pencil' }}</v-icon>
              </v-btn>
              <v-btn
                size="x-small"
                icon
                variant="text"
                color="error"
                :aria-label="t('responsesComposite.removeRule')"
                @click="removeRule(index)"
              >
                <v-icon size="small">mdi-close</v-icon>
              </v-btn>
            </div>
          </div>

          <!-- Expanded editor -->
          <div v-if="expanded === rule.uid" class="rule-editor">
            <v-row dense>
              <v-col cols="12" md="4">
                <v-select
                  :model-value="rule.matchType"
                  :items="matchTypeOptionsFor(rule)"
                  item-title="title"
                  item-value="value"
                  :label="t('responsesComposite.matchType')"
                  variant="outlined"
                  density="compact"
                  hide-details
                  @update:model-value="value => setMatchType(index, value)"
                />
              </v-col>
              <v-col cols="12" md="8">
                <v-combobox
                  v-if="rule.matchType === 'exact'"
                  :model-value="rule.pattern"
                  :items="modelSuggestions"
                  :label="t('responsesComposite.exactModel')"
                  :hint="t('responsesComposite.exactModelHint')"
                  persistent-hint
                  variant="outlined"
                  density="compact"
                  @update:model-value="value => setPattern(index, value)"
                />
                <v-text-field
                  v-else-if="rule.matchType === 'prefix'"
                  :model-value="rule.pattern"
                  :label="t('responsesComposite.prefix')"
                  :hint="t('responsesComposite.prefixHint')"
                  persistent-hint
                  variant="outlined"
                  density="compact"
                  @update:model-value="value => setPattern(index, value)"
                />
                <v-text-field
                  v-else-if="!rule.matchType"
                  :model-value="rule.pattern"
                  :label="t('responsesComposite.legacyPattern')"
                  :hint="t('responsesComposite.legacyPatternHint')"
                  persistent-hint
                  readonly
                  variant="outlined"
                  density="compact"
                />
                <div v-else class="text-body-2 text-medium-emphasis pt-2">
                  {{ t('responsesComposite.fallbackHint') }}
                </div>
              </v-col>

              <v-col v-if="!rule.matchType" cols="12">
                <v-alert type="info" variant="tonal" density="compact" class="text-body-2">
                  {{ t('responsesComposite.legacyReadOnly') }}
                </v-alert>
              </v-col>

              <v-col v-if="rule.matchType" cols="12" md="6">
                <v-select
                  :model-value="rule.targetChannelId"
                  :items="targetOptions"
                  item-title="name"
                  item-value="channelId"
                  :label="t('responsesComposite.assignedChannel')"
                  variant="outlined"
                  density="compact"
                  hide-details
                  @update:model-value="value => setRuleChannel(index, value)"
                />
              </v-col>
              <v-col v-if="rule.matchType" cols="12" md="6">
                <v-combobox
                  :model-value="rule.targetModel"
                  :items="modelSuggestions"
                  :label="t('responsesComposite.targetModel')"
                  :hint="t('responsesComposite.targetModelHint')"
                  persistent-hint
                  clearable
                  variant="outlined"
                  density="compact"
                  @update:model-value="value => setTargetModel(index, value)"
                />
              </v-col>

              <v-col v-if="rule.matchType" cols="12">
                <v-combobox
                  :model-value="rule.acceptedResponseModels"
                  :items="modelSuggestions"
                  :label="t('responsesComposite.acceptedModels')"
                  :hint="t('responsesComposite.acceptedModelsHint')"
                  persistent-hint
                  multiple
                  chips
                  closable-chips
                  clearable
                  variant="outlined"
                  density="compact"
                  @update:model-value="value => setAcceptedModels(index, value)"
                />
              </v-col>

              <v-col v-if="rule.matchType" cols="12">
                <div class="text-body-2 font-weight-medium mb-1">{{ t('responsesComposite.backupTitle') }}</div>
                <div class="text-caption text-medium-emphasis mb-2">{{ t('responsesComposite.backupHint') }}</div>

                <div v-for="(backupId, position) in rule.backupChannelIds" :key="position" class="backup-row">
                  <span class="backup-order text-caption text-medium-emphasis">{{ position + 1 }}</span>
                  <v-select
                    :model-value="backupId"
                    :items="backupOptionsFor(rule, position)"
                    item-title="name"
                    item-value="channelId"
                    :label="t('responsesComposite.backupChannel')"
                    variant="outlined"
                    density="compact"
                    hide-details
                    @update:model-value="value => setBackup(index, position, value)"
                  />
                  <v-btn
                    size="x-small"
                    icon
                    variant="text"
                    :aria-label="t('responsesComposite.moveBackupUp')"
                    :disabled="position === 0"
                    @click="moveBackup(index, position, -1)"
                  >
                    <v-icon size="small">mdi-arrow-up</v-icon>
                  </v-btn>
                  <v-btn
                    size="x-small"
                    icon
                    variant="text"
                    :aria-label="t('responsesComposite.moveBackupDown')"
                    :disabled="position === rule.backupChannelIds.length - 1"
                    @click="moveBackup(index, position, 1)"
                  >
                    <v-icon size="small">mdi-arrow-down</v-icon>
                  </v-btn>
                  <v-btn
                    size="x-small"
                    icon
                    variant="text"
                    color="error"
                    :aria-label="t('responsesComposite.removeBackup')"
                    @click="removeBackup(index, position)"
                  >
                    <v-icon size="small">mdi-close</v-icon>
                  </v-btn>
                </div>

                <div v-if="rule.backupChannelIds.length === 0" class="text-caption text-medium-emphasis mb-2">
                  {{ t('responsesComposite.backupNone') }}
                </div>

                <v-btn
                  size="x-small"
                  variant="tonal"
                  prepend-icon="mdi-plus"
                  :disabled="!canAddBackup(rule)"
                  @click="addBackup(index)"
                >
                  {{ t('responsesComposite.addBackup') }}
                </v-btn>
              </v-col>
            </v-row>
          </div>
        </div>
      </div>

      <v-btn
        size="small"
        variant="tonal"
        color="primary"
        prepend-icon="mdi-plus"
        class="mt-3"
        :disabled="availableTargets.length === 0"
        @click="addRule"
      >
        {{ t('responsesComposite.addRule') }}
      </v-btn>

      <!-- Unmatched models -->
      <v-divider class="my-4" />
      <div class="text-body-2 font-weight-medium mb-1">{{ t('responsesComposite.unmatchedTitle') }}</div>
      <div class="text-body-2 text-medium-emphasis mb-2">{{ t('responsesComposite.unmatchedHint') }}</div>
      <v-select
        :model-value="fallbackChannelId"
        :items="fallbackOptions"
        item-title="name"
        item-value="channelId"
        :label="t('responsesComposite.unmatchedBehavior')"
        variant="outlined"
        density="compact"
        hide-details
        @update:model-value="setFallbackChannel"
      />

      <!-- Routing preview -->
      <v-divider class="my-4" />
      <div class="text-body-2 font-weight-medium mb-2">{{ t('responsesComposite.previewTitle') }}</div>
      <div class="preview-row">
        <v-text-field
          v-model="previewModel"
          :label="t('responsesComposite.previewModel')"
          :placeholder="modelSuggestions[0] || 'gpt-5.1-codex'"
          variant="outlined"
          density="compact"
          hide-details
          @keyup.enter="runPreview"
        />
        <v-btn
          size="small"
          variant="tonal"
          color="primary"
          :loading="previewLoading"
          :disabled="!canPreview"
          @click="runPreview"
        >
          {{ t('responsesComposite.previewRun') }}
        </v-btn>
      </div>
      <div v-if="!channelIndexForPreview" class="text-caption text-medium-emphasis mt-1">
        {{ t('responsesComposite.previewSaveFirst') }}
      </div>
      <div v-else-if="isDirty" class="text-caption text-warning mt-1">
        {{ t('responsesComposite.previewDirty') }}
      </div>
      <div v-else class="text-caption text-medium-emphasis mt-1">
        {{ t('responsesComposite.previewSavedOnly') }}
      </div>
      <v-alert v-if="previewError" type="error" variant="tonal" density="compact" rounded="lg" class="mt-2">
        {{ previewError }}
      </v-alert>
      <v-alert
        v-else-if="preview"
        :type="preview.matched ? 'success' : 'warning'"
        variant="tonal"
        density="compact"
        rounded="lg"
        class="mt-2"
      >
        <template v-if="preview.matched">
          <div>
            {{ t('responsesComposite.previewRule') }}:
            <strong>{{ t(`responsesComposite.match.${preview.rule?.matchType || 'legacy'}`) }}</strong>
            <template v-if="preview.rule?.pattern"> — {{ preview.rule.pattern }}</template>
          </div>
          <div>
            {{ t('responsesComposite.previewEffectiveModel') }}: <strong>{{ preview.resolvedModel }}</strong>
          </div>
          <div>
            {{ t('responsesComposite.previewTarget') }}:
            <strong>{{ preview.target?.name || preview.target?.channelId || '—' }}</strong>
          </div>
        </template>
        <!-- The backend distinguishes an explicit rejection from a legacy fall-through. -->
        <template v-else>{{ preview.message || t('responsesComposite.previewRejected') }}</template>
      </v-alert>

      <v-alert v-if="validationError" type="error" variant="tonal" class="mt-3" rounded="lg" density="compact">
        {{ validationError }}
      </v-alert>
    </v-card-text>
  </v-card>
</template>

<script setup lang="ts">
import { ref, toRef } from 'vue'
import { useI18n } from 'vue-i18n'
import { useResponsesCompositeRules, type EditableMatchType } from '../composables/useResponsesCompositeRules'
import type { Channel, CompositeMapping } from '../services/api'

const { t } = useI18n()

const props = withDefaults(
  defineProps<{
    modelValue: CompositeMapping[]
    responsesChannels: Channel[]
    modelSuggestions?: string[]
    channelIndex?: number
  }>(),
  { modelSuggestions: () => [], channelIndex: undefined }
)

const emit = defineEmits<{
  'update:modelValue': [value: CompositeMapping[]]
}>()

const {
  rules,
  availableTargets,
  targetLabel,
  matchTypeOptionsFor,
  hasLegacyRules,
  targetOptions,
  addRule: appendRule,
  removeRule,
  moveRule,
  setMatchType,
  setPattern,
  setAcceptedModels,
  setTargetModel,
  setRuleChannel,
  backupOptionsFor,
  addBackup,
  setBackup,
  removeBackup,
  moveBackup,
  canAddBackup,
  fallbackChannelId,
  fallbackOptions,
  setFallbackChannel,
  validationError,
  previewModel,
  preview,
  previewError,
  previewLoading,
  isDirty,
  channelIndexForPreview,
  canPreview,
  runPreview
} = useResponsesCompositeRules({
  mappings: toRef(props, 'modelValue'),
  channels: toRef(props, 'responsesChannels'),
  channelIndex: toRef(props, 'channelIndex'),
  onChange: mappings => emit('update:modelValue', mappings)
})

const expanded = ref<number | null>(null)

const toggleExpanded = (uid: number) => {
  expanded.value = expanded.value === uid ? null : uid
}

const addRule = () => {
  expanded.value = appendRule()
}

const matchTypeLabel = (matchType: EditableMatchType) =>
  matchType ? t(`responsesComposite.match.${matchType}`) : t('responsesComposite.match.legacy')

const matchTypeColor = (matchType: EditableMatchType) => {
  if (matchType === 'exact') return 'primary'
  if (matchType === 'prefix') return 'secondary'
  if (matchType === 'fallback') return 'warning'
  return 'grey'
}
</script>

<style scoped>
.rule-table {
  border: 1px solid rgba(var(--v-theme-on-surface), 0.12);
  border-radius: 8px;
  overflow: hidden;
}

.rule-head,
.rule-row {
  display: grid;
  grid-template-columns: minmax(0, 1.6fr) minmax(0, 1.4fr) auto;
  gap: 8px;
  align-items: center;
  padding: 8px 12px;
}

.rule-head {
  font-size: 0.75rem;
  text-transform: uppercase;
  letter-spacing: 0.04em;
  color: rgba(var(--v-theme-on-surface), 0.6);
  background: rgba(var(--v-theme-on-surface), 0.04);
}

.rule-row {
  border-top: 1px solid rgba(var(--v-theme-on-surface), 0.08);
}

.rule-row-open {
  background: rgba(var(--v-theme-primary), 0.06);
}

.rule-empty {
  padding: 16px 12px;
  text-align: center;
}

.rule-col-match,
.rule-col-channel {
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.rule-col-actions {
  display: flex;
  justify-content: flex-end;
  gap: 2px;
}

.rule-pattern {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
}

.rule-editor {
  padding: 12px;
  border-top: 1px dashed rgba(var(--v-theme-on-surface), 0.12);
  background: rgba(var(--v-theme-on-surface), 0.02);
}

.preview-row {
  display: flex;
  align-items: center;
  gap: 8px;
}

.backup-row {
  display: flex;
  align-items: center;
  gap: 4px;
  margin-bottom: 8px;
}

/* Fixed width so the pickers stay aligned as the chain grows past single digits */
.backup-order {
  width: 16px;
  flex: none;
  text-align: right;
}

/* Narrow screens: stack the row into labelled blocks */
@media (max-width: 720px) {
  .rule-head {
    display: none;
  }

  .rule-row {
    grid-template-columns: 1fr;
    gap: 4px;
  }

  .rule-col-match,
  .rule-col-channel {
    white-space: normal;
  }

  .rule-col-actions {
    justify-content: flex-start;
  }

  .preview-row {
    flex-direction: column;
    align-items: stretch;
  }

  .backup-row {
    flex-wrap: wrap;
  }
}
</style>

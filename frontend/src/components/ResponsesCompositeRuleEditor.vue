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
import { computed, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { api } from '../services/api'
import type { Channel, CompositeMapping, CompositeMatchType, CompositeRoutingPreview } from '../services/api'
import { isCompositePreviewCurrent } from './compositePreviewGuard'

const { t } = useI18n()

interface Props {
  modelValue: CompositeMapping[]
  responsesChannels: Channel[]
  modelSuggestions?: string[]
  channelIndex?: number
}

const props = withDefaults(defineProps<Props>(), {
  modelSuggestions: () => [],
  channelIndex: undefined
})

const emit = defineEmits<{
  'update:modelValue': [value: CompositeMapping[]]
}>()

// Responses composites route inside the Responses pool only.
const responsesCompatibleTypes = ['responses', 'openai-oauth']

const UNMATCHED_REJECT = ''

// '' marks a rule stored before explicit match types existed. It keeps the original
// "contains" matching until an admin deliberately converts it.
type EditableMatchType = CompositeMatchType | ''

type EditableRule = {
  uid: number
  matchType: EditableMatchType
  pattern: string
  targetChannelId: string
  targetModel: string
  // Backups tried, in this order, when the channel before them cannot serve the request.
  backupChannelIds: string[]
  // Model-name prefixes this rule accepts back from the upstream. Empty leaves the check off.
  acceptedResponseModels: string[]
  // Original record for legacy rules. Emitted verbatim so opening the editor never
  // rewrites a rule's pattern semantics or its (possibly cross-pool) targets.
  legacySource?: CompositeMapping
}

// failoverTargets is the current shape; failoverChain is the legacy one and is only read
// when no pool-aware targets are stored.
const readBackupIds = (mapping: CompositeMapping): string[] => {
  const stored = mapping.failoverTargets?.length
    ? mapping.failoverTargets.map(target => target.channelId)
    : mapping.failoverChain || []
  return stored.map(channelId => String(channelId || '').trim()).filter(channelId => !!channelId)
}

let uidCounter = 0
const nextUid = () => ++uidCounter

const rules = reactive<EditableRule[]>([])
const expanded = ref<number | null>(null)

// Numeric-aware so "codex-2" sorts before "codex-10" rather than after it.
const targetNameCollator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' })

// Sorted by name rather than left in pool order: this list feeds the primary, backup and
// unmatched-fallback pickers alike, and pool order is priority order, which shuffles under the
// admin as channels are reprioritised. A name is the only stable thing to hunt a channel by.
const availableTargets = computed(() =>
  props.responsesChannels
    .filter(channel => !!channel.id && responsesCompatibleTypes.includes(channel.serviceType))
    .map(channel => ({
      channelId: channel.id as string,
      name: channel.name,
      status: channel.status || 'active'
    }))
    .sort((a, b) => targetNameCollator.compare(a.name, b.name))
)

const targetNames = computed(() => new Map(availableTargets.value.map(target => [target.channelId, target.name])))

// Drops target ids a legacy rule may hold that this editor cannot address, e.g. a
// Messages-pool channel. Returns '' so the admin has to pick a valid replacement.
const validTargetId = (channelId: string): string => (targetNames.value.has(channelId) ? channelId : '')

const targetLabel = (channelId: string): string => {
  if (!channelId) return t('responsesComposite.noChannel')
  return targetNames.value.get(channelId) || t('responsesComposite.missingChannel')
}

// Sync prop -> local state. Rules the user is editing keep their identity via uid.
watch(
  () => props.modelValue,
  mappings => {
    const next = (mappings || []).map((mapping, index) => ({
      uid: rules[index]?.uid ?? nextUid(),
      matchType: (mapping.matchType || '') as EditableMatchType,
      pattern: String(mapping.pattern || '').trim(),
      targetChannelId: String(mapping.targetChannelId || '').trim(),
      targetModel: String(mapping.targetModel || '').trim(),
      backupChannelIds: readBackupIds(mapping),
      acceptedResponseModels: (mapping.acceptedResponseModels || [])
        .map(entry => String(entry || '').trim())
        .filter(entry => !!entry),
      legacySource: mapping.matchType ? undefined : mapping
    }))
    rules.splice(0, rules.length, ...next)
  },
  { immediate: true, deep: true }
)

const emitChanges = () => {
  const mappings: CompositeMapping[] = rules.map(rule => {
    // A rule that still has no match type keeps its stored shape byte for byte, including
    // any Messages-pool targets a legacy record may point at.
    if (!rule.matchType && rule.legacySource) {
      return rule.legacySource
    }
    // A rule routes to its channel and then, in order, to the backups it declares.
    const backups = rule.backupChannelIds.filter(channelId => !!channelId)
    return {
      matchType: rule.matchType || undefined,
      pattern: rule.matchType === 'fallback' ? '' : rule.pattern.trim(),
      targetPool: 'responses' as const,
      targetChannelId: rule.targetChannelId,
      targetModel: rule.targetModel.trim() || undefined,
      failoverTargets: backups.length
        ? backups.map(channelId => ({ pool: 'responses' as const, channelId }))
        : undefined,
      acceptedResponseModels: rule.acceptedResponseModels.length ? [...rule.acceptedResponseModels] : undefined
    }
  })
  emit('update:modelValue', mappings)
}

// Legacy rules stay selectable only while a rule is still legacy, so converting one is
// always a deliberate choice and never happens by simply opening the editor.
const matchTypeOptionsFor = (rule: EditableRule) => {
  const options = [
    { title: t('responsesComposite.match.exact'), value: 'exact' },
    { title: t('responsesComposite.match.prefix'), value: 'prefix' }
  ]
  if (!rule.matchType) {
    options.unshift({ title: t('responsesComposite.match.legacy'), value: '' })
  }
  return options
}

const matchTypeLabel = (matchType: EditableMatchType) =>
  matchType ? t(`responsesComposite.match.${matchType}`) : t('responsesComposite.match.legacy')

const matchTypeColor = (matchType: EditableMatchType) => {
  if (matchType === 'exact') return 'primary'
  if (matchType === 'prefix') return 'secondary'
  if (matchType === 'fallback') return 'warning'
  return 'grey'
}

const hasLegacyRules = computed(() => rules.some(rule => !rule.matchType))
const hasExplicitRules = computed(() => rules.some(rule => !!rule.matchType))

const targetOptions = computed(() => availableTargets.value)

const toggleExpanded = (uid: number) => {
  expanded.value = expanded.value === uid ? null : uid
}

const addRule = () => {
  const rule: EditableRule = {
    uid: nextUid(),
    matchType: 'exact',
    pattern: '',
    targetChannelId: availableTargets.value[0]?.channelId || '',
    targetModel: '',
    backupChannelIds: [],
    acceptedResponseModels: []
  }
  // Keep the fallback rule last so the table reads in precedence order.
  const fallbackIndex = rules.findIndex(existing => existing.matchType === 'fallback')
  if (fallbackIndex === -1) {
    rules.push(rule)
  } else {
    rules.splice(fallbackIndex, 0, rule)
  }
  expanded.value = rule.uid
  emitChanges()
}

const removeRule = (index: number) => {
  rules.splice(index, 1)
  emitChanges()
}

const moveRule = (index: number, delta: number) => {
  const target = index + delta
  if (target < 0 || target >= rules.length) return
  const [moved] = rules.splice(index, 1)
  rules.splice(target, 0, moved)
  emitChanges()
}

const setMatchType = (index: number, value: EditableMatchType | null) => {
  const rule = rules[index]
  if (!rule || value === null || value === undefined) return
  rule.matchType = value
  if (value === 'fallback') rule.pattern = ''
  if (value) {
    // Converting is deliberate, so the rule stops being emitted verbatim and its targets
    // are re-normalized to the Responses pool.
    rule.legacySource = undefined
    rule.targetChannelId = validTargetId(rule.targetChannelId)
    rule.backupChannelIds = rule.backupChannelIds.map(validTargetId).filter(channelId => !!channelId)
  }
  emitChanges()
}

const setPattern = (index: number, value: string | null) => {
  const rule = rules[index]
  if (!rule) return
  rule.pattern = String(value ?? '').trim()
  emitChanges()
}

// Blank and duplicate entries are dropped here rather than saved: an empty entry would
// read as "accept nothing" to a reader, while the backend treats it as no rule at all.
const setAcceptedModels = (index: number, value: unknown) => {
  const rule = rules[index]
  if (!rule) return
  const entries = Array.isArray(value) ? value : []
  const seen = new Set<string>()
  rule.acceptedResponseModels = entries
    .map(entry => String(entry ?? '').trim())
    .filter(entry => {
      if (!entry || seen.has(entry.toLowerCase())) return false
      seen.add(entry.toLowerCase())
      return true
    })
  emitChanges()
}

const setTargetModel = (index: number, value: string | null) => {
  const rule = rules[index]
  if (!rule) return
  rule.targetModel = String(value ?? '').trim()
  emitChanges()
}

const setRuleChannel = (index: number, value: string | null) => {
  const rule = rules[index]
  if (!rule) return
  rule.targetChannelId = String(value ?? '')
  emitChanges()
}

// Backups a rule falls over to, in order. Channels already used by the rule are kept out
// of each picker, so a chain cannot be built that retries somewhere it has already been.
const backupOptionsFor = (rule: EditableRule, position: number) => {
  const taken = new Set(
    [rule.targetChannelId, ...rule.backupChannelIds.filter((_, i) => i !== position)].filter(channelId => !!channelId)
  )
  return availableTargets.value.filter(
    target => !taken.has(target.channelId) || target.channelId === rule.backupChannelIds[position]
  )
}

const addBackup = (index: number) => {
  const rule = rules[index]
  if (!rule) return
  const next = backupOptionsFor(rule, rule.backupChannelIds.length)[0]
  if (!next) return
  rule.backupChannelIds.push(next.channelId)
  emitChanges()
}

const setBackup = (index: number, position: number, value: string | null) => {
  const rule = rules[index]
  if (!rule) return
  rule.backupChannelIds.splice(position, 1, String(value ?? ''))
  emitChanges()
}

const removeBackup = (index: number, position: number) => {
  const rule = rules[index]
  if (!rule) return
  rule.backupChannelIds.splice(position, 1)
  emitChanges()
}

const moveBackup = (index: number, position: number, delta: number) => {
  const rule = rules[index]
  if (!rule) return
  const target = position + delta
  if (target < 0 || target >= rule.backupChannelIds.length) return
  const [moved] = rule.backupChannelIds.splice(position, 1)
  rule.backupChannelIds.splice(target, 0, moved)
  emitChanges()
}

// A rule with no backups left is exhausted at its primary, which is the pre-existing
// behaviour and stays the default.
const canAddBackup = (rule: EditableRule) => backupOptionsFor(rule, rule.backupChannelIds.length).length > 0

// Unmatched models: reject by default, or route through a single fallback rule.
const fallbackChannelId = computed(
  () => rules.find(rule => rule.matchType === 'fallback')?.targetChannelId ?? UNMATCHED_REJECT
)

const fallbackOptions = computed(() => [
  { channelId: UNMATCHED_REJECT, name: t('responsesComposite.unmatchedReject') },
  ...availableTargets.value.map(target => ({
    channelId: target.channelId,
    name: t('responsesComposite.unmatchedRoute', { channel: target.name })
  }))
])

const setFallbackChannel = (channelId: string | null) => {
  const value = String(channelId ?? '')
  const index = rules.findIndex(rule => rule.matchType === 'fallback')

  if (!value) {
    if (index !== -1) rules.splice(index, 1)
    emitChanges()
    return
  }

  if (index === -1) {
    rules.push({
      uid: nextUid(),
      matchType: 'fallback',
      pattern: '',
      targetChannelId: value,
      targetModel: '',
      backupChannelIds: [],
      acceptedResponseModels: []
    })
  } else {
    rules[index].targetChannelId = value
  }
  emitChanges()
}

const validationError = computed(() => {
  if (rules.length === 0) return t('responsesComposite.errorNoRules')
  if (hasLegacyRules.value && hasExplicitRules.value) return t('responsesComposite.errorMixedLegacy')

  const seen = new Set<string>()
  let fallbackCount = 0

  for (const rule of rules) {
    const pattern = rule.pattern.trim()
    if (!rule.matchType) {
      if (!pattern) return t('responsesComposite.errorEmptyPattern')
    } else if (rule.matchType === 'fallback') {
      fallbackCount += 1
      if (fallbackCount > 1) return t('responsesComposite.errorMultipleFallback')
    } else {
      if (!pattern) return t('responsesComposite.errorEmptyPattern')
      const key = `${rule.matchType}:${pattern.toLowerCase()}`
      if (seen.has(key)) return t('responsesComposite.errorDuplicateRule', { pattern })
      seen.add(key)
    }

    if (!rule.targetChannelId) return t('responsesComposite.errorChannelRequired')
    if (!targetNames.value.has(rule.targetChannelId)) return t('responsesComposite.errorMissingChannel')

    // Legacy rules are emitted verbatim, backups included, so their (possibly cross-pool)
    // targets are the backend's to judge — this editor cannot even address them.
    if (!rule.matchType) continue

    const used = new Set([rule.targetChannelId])
    for (const backupId of rule.backupChannelIds) {
      if (!backupId) return t('responsesComposite.errorBackupRequired')
      if (!targetNames.value.has(backupId)) return t('responsesComposite.errorMissingChannel')
      if (used.has(backupId)) {
        return t('responsesComposite.errorBackupDuplicate', { channel: targetLabel(backupId) })
      }
      used.add(backupId)
    }
  }

  return ''
})

// Routing preview: the backend resolves against the *saved* channel, so a preview would
// silently describe rules the admin has already changed. The editor tracks what was
// loaded and refuses to preview — and discards any previous result — while the draft
// differs from it.
const previewModel = ref('')
const preview = ref<CompositeRoutingPreview | null>(null)
const previewError = ref('')
const previewLoading = ref(false)

const savedSnapshot = ref('')
let snapshotChannelIndex: number | null | undefined
let snapshotTaken = false

// The modal may populate channelIndex and modelValue in either order, so the snapshot is
// taken when the channel changes and again as soon as its rules first arrive. After that
// every change is the admin's, which is what makes the draft dirty.
watch(
  [() => props.channelIndex, () => props.modelValue],
  ([channelIndex, mappings]) => {
    const changedChannel = channelIndex !== snapshotChannelIndex
    const rulesJustArrived = !snapshotTaken && (mappings?.length || 0) > 0
    if (!changedChannel && !rulesJustArrived) return

    snapshotChannelIndex = channelIndex
    snapshotTaken = (mappings?.length || 0) > 0
    savedSnapshot.value = JSON.stringify(mappings || [])
    preview.value = null
    previewError.value = ''
  },
  { immediate: true, deep: true }
)

const isDirty = computed(() => JSON.stringify(props.modelValue || []) !== savedSnapshot.value)

watch(isDirty, dirty => {
  if (dirty) {
    // A stale preview is worse than none: it would describe the saved rules.
    preview.value = null
    previewError.value = ''
  }
})

const channelIndexForPreview = computed(() => typeof props.channelIndex === 'number')
const canPreview = computed(
  () => channelIndexForPreview.value && !isDirty.value && previewModel.value.trim().length > 0
)

// Every request gets a token. A response is only applied when its token is still the
// latest one, so an answer that arrives after the admin edited a rule, changed the model,
// or switched channel is discarded instead of overwriting the cleared preview.
let previewRequestToken = 0

const runPreview = async () => {
  if (!canPreview.value || typeof props.channelIndex !== 'number') return
  const token = ++previewRequestToken
  const requestedChannel = props.channelIndex
  const requestedModel = previewModel.value.trim()

  previewLoading.value = true
  previewError.value = ''
  preview.value = null
  try {
    const result = await api.testResponsesCompositeMapping(requestedChannel, requestedModel)
    if (!isPreviewCurrent(token, requestedChannel, requestedModel)) return
    preview.value = result
  } catch (error) {
    if (!isPreviewCurrent(token, requestedChannel, requestedModel)) return
    previewError.value = error instanceof Error ? error.message : String(error)
  } finally {
    if (token === previewRequestToken) previewLoading.value = false
  }
}

const isPreviewCurrent = (token: number, requestedChannel: number, requestedModel: string) =>
  isCompositePreviewCurrent(
    { token, channelIndex: requestedChannel, model: requestedModel },
    {
      latestToken: previewRequestToken,
      channelIndex: props.channelIndex,
      model: previewModel.value.trim(),
      dirty: isDirty.value
    }
  )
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

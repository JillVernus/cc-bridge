import { computed, reactive, ref, watch, type Ref } from 'vue'
import i18n from '../plugins/i18n'
import { api } from '../services/api'
import type { Channel, CompositeMapping, CompositeMatchType, CompositeRoutingPreview } from '../services/api'
import { isCompositePreviewCurrent } from '../components/compositePreviewGuard'
import { COMPOSITE_TARGET_TYPES } from '../utils/compositeMappings'

const UNMATCHED_REJECT = ''

// '' marks a rule stored before explicit match types existed. It keeps the original
// "contains" matching until an admin deliberately converts it.
export type EditableMatchType = CompositeMatchType | ''

export type EditableRule = {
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

interface UseResponsesCompositeRulesOptions {
  mappings: Ref<CompositeMapping[]>
  channels: Ref<Channel[]> // of the Responses pool
  channelIndex: Ref<number | undefined> // of the saved composite, none for a new one
  onChange: (mappings: CompositeMapping[]) => void
}

// The rules of a Responses composite while an admin edits them: which channel gets a model, and the backups.
export const useResponsesCompositeRules = ({
  mappings,
  channels,
  channelIndex,
  onChange
}: UseResponsesCompositeRulesOptions) => {
  const { t } = i18n.global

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
  // Numeric-aware so "codex-2" sorts before "codex-10" rather than after it.
  const targetNameCollator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' })

  // Sorted by name rather than left in pool order: this list feeds the primary, backup and
  // unmatched-fallback pickers alike, and pool order is priority order, which shuffles under the
  // admin as channels are reprioritised. A name is the only stable thing to hunt a channel by.
  const availableTargets = computed(() =>
    channels.value
      .filter(channel => !!channel.id && COMPOSITE_TARGET_TYPES.responses.includes(channel.serviceType))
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
    () => mappings.value,
    saved => {
      const next = (saved || []).map((mapping, index) => ({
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
    const changed: CompositeMapping[] = rules.map(rule => {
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
    onChange(changed)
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

  const hasLegacyRules = computed(() => rules.some(rule => !rule.matchType))
  const hasExplicitRules = computed(() => rules.some(rule => !!rule.matchType))

  const targetOptions = computed(() => availableTargets.value)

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
    emitChanges()
    return rule.uid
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
    [() => channelIndex.value, () => mappings.value],
    ([openIndex, saved]) => {
      const changedChannel = openIndex !== snapshotChannelIndex
      const rulesJustArrived = !snapshotTaken && (saved?.length || 0) > 0
      if (!changedChannel && !rulesJustArrived) return

      snapshotChannelIndex = openIndex
      snapshotTaken = (saved?.length || 0) > 0
      savedSnapshot.value = JSON.stringify(saved || [])
      preview.value = null
      previewError.value = ''
    },
    { immediate: true, deep: true }
  )

  const isDirty = computed(() => JSON.stringify(mappings.value || []) !== savedSnapshot.value)

  watch(isDirty, dirty => {
    if (dirty) {
      // A stale preview is worse than none: it would describe the saved rules.
      preview.value = null
      previewError.value = ''
    }
  })

  const channelIndexForPreview = computed(() => typeof channelIndex.value === 'number')
  const canPreview = computed(
    () => channelIndexForPreview.value && !isDirty.value && previewModel.value.trim().length > 0
  )

  // Every request gets a token. A response is only applied when its token is still the
  // latest one, so an answer that arrives after the admin edited a rule, changed the model,
  // or switched channel is discarded instead of overwriting the cleared preview.
  let previewRequestToken = 0

  const runPreview = async () => {
    if (!canPreview.value || typeof channelIndex.value !== 'number') return
    const token = ++previewRequestToken
    const requestedChannel = channelIndex.value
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
        channelIndex: channelIndex.value,
        model: previewModel.value.trim(),
        dirty: isDirty.value
      }
    )

  return {
    rules,
    availableTargets,
    targetLabel,
    matchTypeOptionsFor,
    hasLegacyRules,
    targetOptions,
    addRule,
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
  }
}
